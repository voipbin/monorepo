# tts-manager: say failure metric by vendor and reason

## 1. Problem

When a TTS provider refuses a streaming say message (for example ElevenLabs closes the WebSocket with
`quota_exceeded`), tts-manager only writes a log line. The existing counter
`tts_manager_streaming_error_total{vendor}` is increased in two places only: `start.go` (external
media creation failed, vendor `unknown`) and `stop.go` (Stop failed). A provider that refuses every
message therefore produces no metric and no alert.

Goal: one new counter that counts say failures at the provider by vendor and a closed set of reasons,
so that alert rules can be written against it. The alert rules are a separate change; this change only
adds the metric and its documentation.

Out of scope: showing the failure to the interpretation UI, polling provider usage APIs, changing the
provider fallback behavior, and the recovery behavior of other services.

## 2. Metric contract (fixed)

```
tts_manager_say_failure_total{vendor, reason}   Counter
vendor: elevenlabs | gcp | aws | piper          (streaming.VendorName value; never the request string)
reason: quota_exceeded | auth_failed | unavailable | other
```

- One failed say message adds 1, however many signals it produced.
- All 16 vendor x reason series are created with `Add(0)` at start, so that the first failure is seen
  by `increase()`.
- `streaming_error_total` is not changed.

## 3. Where a failure is counted

Counting is inside the vendor handlers, not in `say.go`: only the handler can tell a provider refusal
from our own teardown.

| Vendor | Counted | Not counted |
|--------|---------|-------------|
| elevenlabs | JSON frame with a non-empty `error` field; read error that ends `runProcess` (abnormal close, network error; an ambiguous one only after real text was sent, see below) | normal close (1000, 1001); nil error from the closed `errCh`; `net.ErrClosed` left by our own `terminate`; session context already cancelled (SayStop, hang-up); Asterisk write errors; JSON parse and base64 decode errors; later `SayAdd`/`SayFlush` "ConnWebsock is nil" and `WriteJSON` errors (the reader reports the cause); `SayFinish` |
| piper | error of `synthesize` (connect, timeout, status other than 200, read) | session context cancelled; `send()` errors (cancel, "already finished"); Asterisk write errors |
| aws | error of `SynthesizeSpeech` and of the audio stream read | session context cancelled; `send()` errors; Asterisk write errors |
| gcp | error returned by `SayAdd` (connect, send, reconnect); `Recv` error whose gRPC code is a refusal | session context cancelled; `Recv` ended by `streamCtx`; idle end of the stream (not a refusal code); `SayFlush`; keepalive failures; Asterisk write errors |

Init failure (connect, credentials) is the one case counted outside a handler method body: it is
counted in one place, `run.go` `runStreamer`, from the error that `handler.Init` returns, because the
vendor is resolved there (`getStreamerByProvider`). It still uses the same message mark as every
other path (section 4), so a caller that retries `SayInit` for the same message is not counted again.
The handlers do not count their own `Init`; the classifier is vendor specific and lives in
`sayfailure.go`. The vendor label is the `VendorName` returned by `getStreamerByProvider`, not the
request string (an empty or unknown provider is served by elevenlabs). The classifier unwraps the
handshake error of elevenlabs `connect` with `errors.As`. A key that is not
configured is counted as `auth_failed` where the code shows it: elevenlabs dials with an empty key and
the provider answers 401 (assumed, see section 7); AWS passes `createClient` and fails later in
`SayAdd` (`SynthesizeSpeech`, signing step) with `StaticCredentialsEmptyError`, so it is counted by the
AWS `SayAdd` path and not by `run.go`. An AWS key pair with only one variable set returns
`ttsconfig.ErrKeyUnavailable` from `createClient`, an `Init` failure counted by `run.go`; both are
`auth_failed`. Init errors that carry no provider signal (piper endpoint not configured, GCP
`NewClient` credential errors, a missing key supplier) are `other`.

Cancel rule, the same on every path: nothing is counted when the context of the operation is done
(`cf.Ctx.Err() != nil` for session operations, the request context for `Init`), so a request
deadline or a hang-up is never a provider failure. A timeout of the provider call itself (the Piper
client timeout, a dial that times out with a live context) is `unavailable`.

Idle disconnect: the ElevenLabs session is opened by `SayInit` and stays open between messages. A
read error is ambiguous when it is a network error that is not a close error, or a close with code
1005, 1006 or 1015 (no status or an abnormal end). An ambiguous error is counted only after real text
was sent in the session. A close that carries an explicit signal (a text that names the quota, 1011 to
1014, or any other code, for example 1008) is counted without that condition, because a refusal can
arrive right after connect, before the first text. `SayAdd` sets an atomic `hasText` flag after a
successful write when `strings.TrimSpace(text) != ""`, so the keepalive blank (`runKeepAlive` calls
`SayAdd(cf, " ")`) never sets it. Known limit: once text was sent, a drop while the session is idle
between messages is also counted as `unavailable`; the session is lost and the next say hits the same
loss, so it is accepted rather than tracking "response pending" state (`TotalCount` cannot be used,
the keepalive increments it). A JSON `error` frame is an explicit refusal and is counted without the
`hasText` condition; a frame whose code is unknown is `other`.

## 4. One count per message

The contract is one count per failed message, not one per signal, because one refusal produces
several signals (a JSON error frame and a close, repeated failed `SayAdd` calls, a `Recv` refusal and
the failed reconnect). A plain "+1 per signal" would count one refused message two or three times and
would make a count of 5 mean fewer than 5 messages. The guard is the smallest mechanism that keeps the
contract; the alert rules still read the count as a threshold and not as an exact number of messages
(section 8).

The message mark lives in the model, `Streaming`, not in a vendor config: a vendor config does not
exist yet when `Init` fails, it is reused by the next message when no `SayFinish` ended the previous
one (GCP always, piper and aws after a failed `SayAdd`), and it is rebuilt after a teardown. The
mark is `Streaming.ClaimSayFailure()`: under a dedicated unexported mutex of the model it compares
the current `MessageID` with the last claimed one, records it, and returns true only the first time.
The compare and the record are one critical section, so concurrent signals (the GCP `Recv`
goroutine and `SayAdd`) cannot both claim. The same mutex guards `SetMessageID` (used by
`UpdateMessageID`), so the id read is race free. `VendorLock` is not used because `SayFlush` holds it
while it takes the GCP stream lock, and the GCP `SayAdd` holds the stream lock when it fails, which
would be a lock order inversion. The existing unlocked reads of `MessageID` in `say.go` are not touched.

- Non-nil MessageID: a second failure of the same message is not counted, whatever the vendor config
  or the path (so a retried `SayInit` after a failed `Init` is not counted again); the next message is.
- `uuid.Nil` MessageID: the speaking API (`speakinghandler`) calls `SayInit` and `SayAdd` with
  `uuid.Nil` and never `SayFinish`, and `SayStop` resets the id to `uuid.Nil`. There is no message
  identity, so `ClaimSayFailure` always returns true: every failed call is one failed message.
- elevenlabs: a JSON `error` frame does not end `runProcess` (it only logs), and the close that
  usually follows does. So that the pair is one failure also with a `uuid.Nil` message, `runProcess`
  keeps a local flag, used only when the message id is `uuid.Nil` (with a non-nil id the mark
  already stops the repeat, and a flag would hide a later message): a read error after a counted JSON
  frame of the same `runProcess` is not counted again. With a `uuid.Nil` message each frame is one failure report (two error frames are two
  counts), accepted because the same applies to every other `uuid.Nil` path.

Known limits: (a) a `Recv` refusal of GCP is asynchronous and is attributed to the message that is
current when it arrives; (b) with a `uuid.Nil` MessageID, a GCP `Recv` refusal followed by the failed
`SayAdd` that reconnects is counted twice; (c) a message that reuses a config that already failed
(`ConnWebsock is nil` before `VendorConfig` is cleared) is not counted; (d) a gRPC `Send` that fails
with `io.EOF` only says that the stream ended, the real status is only on `Recv` (read by the
`runProcess` goroutine, which `SayAdd` cannot call concurrently), so a GCP refusal that `SayAdd`
sees first is counted `unavailable` and the `Recv` report of the same message is then stopped by the
mark. `SayAdd` waits for `runProcess` to finish (`processDone`, closed in its defer) before it reconnects,
so a `Recv` refusal is normally reported before the failing `SayAdd`; only the race where `Recv` is
late or sees `Canceled` after `Client.Close` is counted `unavailable`. This limits the GCP reason, not
the count; a test fixes the normal order. (e) A failed `Init` marks the message, so a later refusal of
a retried `SayInit` of the same message is not counted again.

## 5. Reason mapping

`quota_exceeded` means "the provider refuses for a limit", which includes an exhausted quota and a
momentary concurrency or rate limit; it does not by itself mean that credits are used up.

Server text is never a label; it is only used to look up a reason. Provider codes below come from the
public provider documentation and bug reports, not from calls to the providers.

### elevenlabs

| Input | Reason | Code evidence |
|-------|--------|---------------|
| JSON frame `error` (or handshake body `detail.status`): `quota_exceeded`, `too_many_concurrent_requests` | quota_exceeded | `ElevenlabsResponse.Error` |
| `invalid_api_key`, `needs_authorization` | auth_failed | same |
| `system_busy` | unavailable | same |
| any other code | other | same |
| handshake refused: body code above wins; else HTTP 401, 403 | auth_failed | `connect` (changed here) keeps the HTTP response of a failed dial; today it discards it |
| handshake refused: HTTP 402, 429 | quota_exceeded | same |
| handshake refused: HTTP 408, 5xx | unavailable | same |
| handshake refused: other status | other | same |
| dial error from the network (net.Error, deadline) | unavailable | same |
| empty key (the supplier returns an empty key and no error) | auth_failed through the handshake 401 | `ttsconfig.ElevenlabsKey` |
| close error, text contains `quota` | quota_exceeded | `websocket.CloseError.Text` |
| close code 1005, 1006, 1011, 1012, 1013, 1014, 1015 | unavailable (1005, 1006, 1015 are ambiguous, see section 3) | same |
| other close code (1008 without a known text, 1002, 1003, ...) | other | 1008 is a policy violation in general |
| read error that is not a close error and not `net.ErrClosed` | unavailable | `readConnWebsock` |

### gcp

| Input | Reason |
|-------|--------|
| gRPC `ResourceExhausted` | quota_exceeded |
| `PermissionDenied`, `Unauthenticated` | auth_failed |
| `Unavailable`, `DeadlineExceeded`, `io.EOF`, network error (`SayAdd` and `Init` only) | unavailable |
| other error | other |

`Recv` counts only the three refusal codes (`ResourceExhausted`, `PermissionDenied`,
`Unauthenticated`): the idle end of a stream after about 5 seconds is normal and its code is not
verified, so `Unavailable` and the rest are not counted there.

### aws

| Input | Reason |
|-------|--------|
| API error code `ThrottlingException`, `TooManyRequestsException` | quota_exceeded |
| `AccessDeniedException`, `UnrecognizedClientException`, `InvalidSignatureException`, `ExpiredTokenException` | auth_failed |
| `ServiceFailureException`, `ServiceUnavailableException` | unavailable |
| other API error: HTTP status 401, 403 / 402, 429 / 408, 5xx | auth_failed / quota_exceeded / unavailable |
| network error, deadline | unavailable |
| `credentials.StaticCredentialsEmptyError` (no key configured; arises in `SayAdd`) | auth_failed |
| `ttsconfig.ErrKeyUnavailable` (half key pair; arises in `Init`) | auth_failed |
| anything else | other |

### piper

| Input | Reason |
|-------|--------|
| connect failure, timeout, any status other than 200, body read failure | unavailable |
| request could not be built, audio over the bound, endpoint not configured (`Init`) | other |

All non-200 answers are unavailable on purpose: the sidecar answers 400 for an unknown voice or a
language it does not serve, which the provider resolution already prevents, and 503 when busy.

## 6. Code changes

- `pkg/streaminghandler/sayfailure.go` (new): the counter, the `Add(0)` initialization, the `report` helper that
  claims the message and counts, and the classifiers.
- `main.go`: register the counter and call the initialization in `init()`.
- `run.go`: count a failed `Init` with the vendor name (the only place for `Init` failures).
- `models/streaming`: unexported mutex, `SetMessageID` and `ClaimSayFailure`; `UpdateMessageID` uses
  `SetMessageID`.
- `elevenlabs.go`: `ElevenlabsConfig` gets an atomic `hasText`; `connect` keeps
  the handshake status and body code (typed error); `runProcess` counts the JSON error frame and the
  read error through the methods `countErrorFrame` and `countReadFailure` (they hold the cancel rule,
  the `hasText` rule and the local flag, so that they can be tested without a race on the select), and
  the message mark. The mark stops a repeat for the same non-nil
  message; the local flag covers a `uuid.Nil` message, where there is no message identity, so that an
  error frame followed by the close that ends `runProcess` is one failure.
- `sayfailure.go` also holds the ambiguity rule: `classifyElevenlabsRead` returns whether the signal
  is ambiguous (a non-close read error, close 1005, 1006, 1015), and only an ambiguous signal needs `hasText`.
- `piper.go`: `synthesize` returns typed errors; `SayAdd` counts a synthesis failure.
- `aws.go`: `SayAdd` counts a `SynthesizeSpeech` or audio read failure.
- `gcp.go`: `SayAdd` counts its error; `runProcess` counts a refusal code of `Recv`.
- `docs/operations.md`: metric table and failure table. `docs/domain.md`: the message mark of
  `Streaming` (mutex, `ClaimSayFailure`), as the service docs sync rule requires for `models/`.
- `bin-tts-manager/go.mod`: `github.com/aws/smithy-go` becomes a direct requirement (error codes).

## 7. Verification

Unit tests use fake servers and fake streams only; no provider is called. The counter is a global, so
each test reads the value before and checks the difference.

1. ElevenLabs: JSON error frame plus close 1008 counts once with the reason of the JSON code; close
   text `quota` without a JSON frame counts quota_exceeded; close 1008 with an unknown text counts
   other; normal close, going away, ctx cancelled, `net.ErrClosed`, and nil from the closed channel
   count nothing; later `SayAdd` and `SayFlush` on a torn-down config count nothing (pins known
   limit (c)). Also: error frames of two different messages count twice; a `quota` close before any
   text counts, a 1011 to 1014 close, a 1008 close with an unknown text and an error frame before any
   text count, a 1005, 1006 or 1015 close or a network read error before any text counts nothing, and after
   real text counts; a `uuid.Nil` session with an error frame and the close counts once; a
   blank `SayAdd` does not set `hasText`; the `hasText` write and the `runProcess` read pass `-race`; `ClaimSayFailure` called concurrently
   by many goroutines for one message returns true once (`-race`).
2. ElevenLabs connect: handshake 401 with a body status `quota_exceeded` counts quota_exceeded; 401
   without body counts auth_failed; 429 quota_exceeded; 503 unavailable; unreachable server
   unavailable; request cancelled counts nothing. (Through `runStreamer`, the only place that counts `Init` failures, with a fake server.)
3. Piper: connection failure and a non-200 answer count vendor=piper reason=unavailable; two failed
   `SayAdd` of one message count once; the next message counts again; `uuid.Nil` message counts each
   call; failure after the session was cancelled (SayStop) counts nothing; audio too long counts
   other; `send()` errors count nothing.
4. AWS: throttling, access denied, service failure, a plain network error and an unknown error map to
   the table; no key configured (`StaticCredentialsEmptyError` from `SayAdd`, fake Polly endpoint)
   counts auth_failed once; two failures of one message count once; cancel counts nothing.
5. GCP: `Recv` with `ResourceExhausted` counts; `Recv` with an idle-style code, with `io.EOF` and with
   a cancelled `streamCtx` count nothing; two messages of one session that fail count twice; one
   message with a `Recv` refusal and a failed `SayAdd` counts once; `SayAdd` failure maps by gRPC
   code; cancelled session counts nothing.
6. Init failure counts once, in `runStreamer`, with the vendor of the resolved streamer; an unknown
   provider string counts as elevenlabs; a cancelled context counts nothing; a retried `SayInit` of the same message after a failed `Init`
   counts once; a half AWS key pair
   (`ErrKeyUnavailable`) counts auth_failed; piper without endpoint counts other.
7. All 16 series exist with value 0 after start, and no other label values appear.
8. Request deadline: an `Init` whose request context is past its deadline counts nothing; a dial that
    times out with a live context counts unavailable.
9. The existing tests and `golangci-lint` pass; `streaming_error_total` tests are unchanged.

Run with `-race`: the GCP two-message test changes the message id while `runProcess` reads it.

Not verified here: the exact error strings of the providers for each refusal (no provider is called);
the gRPC code of the GCP idle end of a stream; that the provider answers an empty ElevenLabs key with
a handshake 401. These are why unknown inputs map to `other` or are not
counted.

## 8. Notes for the alert rules

- `uuid.Nil` paths (the speaking API) count every failed `SayAdd` call, that is one per text chunk, so
  a provider outage inflates the count by the chunk count. Use "any increase" or a ratio against
  `tts_manager_streaming_message_total` (increased in `SayInit`), never an absolute count as a number
  of messages.
- `quota_exceeded` is a limit refusal, not necessarily exhausted credits. A rule should group by
  `vendor` and `reason` and keep a `for` window or a ratio.
- A missing `auth_failed` series is not proof that credentials are fine: an empty ElevenLabs key is
  expected to show as a handshake 401 but this was not verified against the provider.
- `other` is the catch-all for unknown codes, including error frames that may be non-refusals; an
  alert should not be built on `other` alone.
- All non-200 answers of the Piper sidecar are `unavailable`; a persistent answer of 400 (voice or
  language not served) therefore also reads as an outage of the sidecar.

## 9. Alternative considered: pass the message id into the handler

Changing `streamer.SayAdd(vendorConfig, text)` to carry the message id would let the handlers read it
without a model change, but it touches all four handlers, the generated mock and every test that calls
`SayAdd`, and does not help the asynchronous GCP `Recv` and ElevenLabs reader, which have no call to
carry the id. A small lock in the model covers all paths with a localized change.

## 10. Implementation outline

```go
// models/streaming
func (s *Streaming) SetMessageID(id uuid.UUID)       // under the model mutex; UpdateMessageID uses it
func (s *Streaming) ClaimSayFailure() bool           // true the first time for the current non-nil id; always true for uuid.Nil

// streaminghandler/sayfailure.go
func reportSayFailure(st *streaming.Streaming, vendor streaming.VendorName, reason string) // Claim + Inc
func classifyElevenlabsRead(err error) (reason string, count bool, ambiguous bool)
func classifyElevenlabsCode(code string) string
func classifyElevenlabsConnectError(err error) string
func classifyGRPCRefusal(err error) (string, bool)   // Recv: ResourceExhausted, PermissionDenied, Unauthenticated
func classifyGCPError(err error) string               // SayAdd, Init: refusal codes plus Unavailable, DeadlineExceeded, io.EOF, network
func classifyAWSError(err error) string
func classifyPiperError(err error) string
func classifyInitError(vendor, err) (string, bool)
```

Every report site first checks the cancel rule, then the classifier, then `reportSayFailure`.
Nothing is logged with provider text in this change; existing log lines are not changed.

## 11. Implementation rules from the technical design review

- `reportSayFailure(st, ...)` (the helper called `report` earlier) with a nil `st` counts without a claim (only tests build such configs);
  with a non-nil `st` it counts only when `st.ClaimSayFailure()` is true.
- gRPC codes are read with `status.FromError` (it unwraps `errors.Wrapf` chains); a test wraps a
  status error to prove it. `Send` and `Init` errors that are plain `io.EOF` are `unavailable`.
- GCP `SayAdd` is split into an outer function and an inner locked body; the outer function classifies
  and reports after the stream lock is released. `ClaimSayFailure` is a leaf lock: it takes only the
  model mutex and never `muStreaming`, `VendorLock` or `muStream`; lock edges are
  `muStreaming -> model mutex` (`UpdateMessageID`) and `VendorLock -> muStream` (`SayFlush`), with no
  reverse edge.
- ElevenLabs `connect` reads `resp.Body` only when `Dial` returned an error and `resp != nil`
  (gorilla leaves at most 1024 body bytes, already buffered); `detail` may be a string or an array
  (422), so it is decoded as raw JSON and read only when it is an object; a truncated or malformed body
  falls back to the HTTP status. The typed handshake error keeps the original message and unwraps to
  `websocket.ErrBadHandshake`, because existing tests assert the text (`bad handshake`, `failed to
  connect to ElevenLabs WebSocket`); its name ends in `Error` (errname lint).
- The error frame is counted before the audio handling in `runProcess`; a frame that carries audio and
  an error is counted too.
- Piper `synthesize` returns the typed `piperStatusError`, `piperRequestError` and
  `errPiperAudioTooLong`; the status error keeps the existing message text.
- AWS: the target for `errors.As` is `*credentials.StaticCredentialsEmptyError` (pointer receiver); a
  test calls `SayAdd` against a fake Polly endpoint with empty static credentials to prove that the
  real wrapping chain is caught.
- Tests set the id with `SetMessageID`, never by assigning `MessageID` while another goroutine reads
  it. The ElevenLabs handshake timeout test uses a short `HandshakeTimeout` on the replaced dialer; the
  GCP `Recv` tests use the existing `fakeGCPRecvStream`.
- The counter variable lives in `sayfailure.go` and is registered in the `init()` list of `main.go`,
  where `initSayFailureSeries()` is called.
- A closed `msgCh` delivers a nil message that fails to parse; parse errors are not counted (test).
- `classifyInitError(vendor streaming.VendorName, err error) (string, bool)`; a nil key supplier of
  elevenlabs is `other`. `go mod tidy` moves `smithy-go` to the direct block; `go.sum` does not change (the checksum is already there).
