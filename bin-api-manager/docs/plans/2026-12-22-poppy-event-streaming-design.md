# bin-api-manager: Poppy conversation event streaming

Date: 2026-12-22

`GET /poppies/{slug}/conversations/{id}/events` answers a Personal Agent that sends `Accept: text/event-stream` with server-sent events (Personal Agent Protocol 1.0, section 8.6).

## 1. Analysis

The statements below follow the code of the main branch and the published protocol page (https://personalagentprotocol.org/docs/1.0/spec, sections 8.5 and 8.6).

### 1.1 Premises

| Subject | Fact |
|---|---|
| The route today | `GetConversationEvents` of `server/poppy_conversation.go` does not read `Accept` and answers JSON. `docsdev/source/poppy_conversations.rst` says so and changes with this work. |
| Framing | An event is `id: <event id>` and `data: <the event JSON of the read>` with no `event` name. `working` is `event: working` with `data: {"working":<bool>}` and no `id`, sent when the stream opens and each time it changes. `Last-Event-ID` replaces `cursor` and wins when both are present. The company may close a stream at any time, and a company that does not stream answers JSON. |
| Source of the events | `ConversationV1PoppyConversationEventList(owner, id, cursor, size)` returns the events after the cursor (an event id) oldest first, at most 100, with `has_more` and the four state fields, so bin-conversation-manager needs no change. The sequence number of an event is assigned while the transaction holds the row lock of the conversation state (`dbhandler.poppyApplyChange`), so events become visible in sequence order: a read after the last delivered id neither skips nor repeats one. The read is a database read, so every instance gives the same answer. |
| State and events of one read | The state is read before the events (`poppyhandler.EventList`), and a read holds at most 100 events. The state fields can be trusted for the events of a read only when `has_more` is false (protocol 8.5). `working` can also become false without a new message (the 5 minute limit of `WorkingTimeout`, a close), and a company message can follow a `working` false (a company message of a Flow counts one request down, a message of a person resets the count). The stream therefore reads until `has_more` is false, sends the events first and `working` after them, and keeps delivering events whatever `working` says. |
| End of the delegation | `poppysession.Claims` and `poppy.Access` carry no expiry today. The delegation is verified with its `exp` in this service, so the value can be passed on. A Session JWT has no `exp` (protocol 5.2). |
| Checks of a stream | The configuration gate and the Session check run when a request starts. A stream is a longer request, so it has a short maximum lifetime and the reconnect runs the full checks again. |
| Long responses | The server sets no write timeout that would cut a long response, and serves HTTP/1.1 and HTTP/2. The global middlewares (access log and recovery, request id, CORS, context value) neither buffer nor compress, and the per address rate limit counts a request once. A stream bounds each of its writes with a write deadline (`http.ResponseController`; the gin writer unwraps). In HTTP/2 that deadline resets one stream, but a write can also wait for the connection itself. A stream therefore guards each block with a timer that closes its connection, which needs the connection in the request context: an `http.Server` value with `ConnContext` in place of `gin.Engine.RunTLS`, with the same handler and TLS files. The service sits behind a proxy, so the idle comment has to be well below a proxy idle timeout and the answer asks not to be buffered. |
| Reads | The requests of a stream to bin-conversation-manager are the reads of the long poll. Each is one RPC with its own timeout, and a stream has at most one read in flight. |
| Stop of the process | `cmd/api-manager` returns from `runDaemon` on a signal. Telling the stream loops to stop, refusing new streams and waiting a short time before returning ends the open streams normally, without changing how the server stops. A dropped connection is resumed with `Last-Event-ID`. |

### 1.2 Scope

In `bin-api-manager`: the stream answer of the events route, resume with `Last-Event-ID`, limits (lifetime, concurrent streams per conversation, per agent `client_id` and per instance), idle comments, end at the delegation expiry, end at shutdown, tests over a real HTTP server, `docsdev/source/poppy_conversations.rst` with its built HTML, `docs/routing.md`, `docs/architecture.md`, `docs/operations.md`.

Not part of this change: `text-delta` events (optional in the protocol; the answers of a Flow are complete messages), any change of the JSON read or of the `POST` routes, new services, new RPC and new required configuration.

### 1.3 Input rules

Meaning of `Accept` (several values, `q=0`, letter case); `wait` together with a stream; an empty, repeated or oversized `Last-Event-ID`; `Last-Event-ID` on a request that does not ask for a stream (ignored: the JSON read does not change); a read that fails while the stream is open; a closed conversation after its events are delivered; the answer over a limit; the values of the limits, which count per instance.

### 1.4 Impact

* The change adds behavior for one request header on one route. A request without `text/event-stream` in `Accept` is handled as before, including `wait`.
* No other component of the platform consumes the stream.
* Shared surfaces of this service: the `ServiceHandler` interface and its mock, `poppysession.Claims`, `poppy.Access`, `cmd/api-manager` (shutdown call).

### 1.5 Approach

The request goroutine polls the existing event read, as the long poll of the same route does. It needs no subscription and behaves the same on every instance.

## 2. Design

### 2.1 Choosing the stream

A read is a stream when an `Accept` header of the request names the media type `text/event-stream` with a quality above zero. All header lines and all comma separated entries count, the type is matched without regard to letter case, and a wildcard (`*/*`, `text/*`) does not select the stream. Every other request takes the JSON path, unchanged. The `POST` routes do not read `Accept`.

### 2.2 Order of a stream request

1. The checks of the JSON read, unchanged: configuration gate, Session, conversation id, `cursor` and `wait`. `wait` is validated and then has no effect on a stream.
2. `Last-Event-ID`: a non empty value replaces `cursor`; a value over 256 bytes, or a repeated header, is `invalid_cursor`. It is read only on a stream request.
3. The first event read. Its errors (`conversation_not_found`, `invalid_cursor`, a service failure) are the same JSON answers as before: nothing has been written yet. The read also proves that the conversation belongs to the caller.
4. Admission. A stream takes one place of the conversation, of the agent (`client_id`) and of the instance. A request over a limit is answered as a JSON read (with its `wait`, from the cursor of step 2), which protocol 8.6 allows. A request that arrives while the process stops is answered the same way, without holding for `wait`.
5. The stream starts: status 200, `Content-Type: text/event-stream`, `Cache-Control: no-store`, `X-Accel-Buffering: no`.

### 2.3 The stream

Each turn reads the events after the cursor and writes them in order, one `id` / `data` block each; `data` is the JSON of the event as the JSON read writes it. The cursor then is the cursor of the read. While `has_more` is true the next read follows at once. Otherwise the next read follows after one second.

`working` is written after the events of a read, when its value differs from the value written last (the first value counts as different). A `false` is written only when `has_more` is false, so it is not sent while events of the answer are still to come; a stream that opens on a longer history therefore sends its first `false` after that history.

A closed conversation ends the stream once its events are delivered and `working` is written. A read that fails ends the stream; the client reconnects with `Last-Event-ID` and receives the normal error of the JSON path if the cause remains. A stream only ends between two written blocks, never inside one.

A comment line is written when nothing was written for 15 seconds.

### 2.4 Lifetime

A stream ends at the earliest of: 5 minutes after it started; the `exp` of the delegation of the Session; the disconnect of the client; a failed write; the stop of the process. No event is written after the end time, also when a read returns after it. A stream lasts at most five minutes, and the reconnect runs the full checks again.

Every block has its own write deadline of 10 seconds, so a client that stops reading ends its stream. The deadline is set right before the write and flush of a block and removed right after the flush: in HTTP/2 a write deadline is a timer of the stream that would reset an idle stream, and on a kept alive HTTP/1.1 connection it would reach a later request. In HTTP/2 the write of a block can also wait for the connection, which the deadline of the stream does not end. A timer therefore covers each block: a write and flush that has not returned after 60 seconds closes the TCP connection of the request. The API server is built as an `http.Server` whose `ConnContext` keeps the connection in the request context; it has no other new setting, and no connection without a stream is touched. A failed write or flush ends the stream.

Each read is bounded by the timeout of its RPC and is allowed to finish; the end conditions are looked at between reads and after each read.

### 2.5 Limits

Per instance: 256 streams in total, 64 per agent `client_id`, 4 per conversation. The values are defaults in the code; there is no new configuration. A stream has one read in flight at a time and reads once a second after it has caught up, so the steady read rate that streams add is at most 256 a second, the same order as the waiting long polls. Without a subscription there is nothing else to release: the stream runs in the request goroutine, and its end releases its places and timers.

### 2.6 Stop of the process

On a termination signal (SIGINT, SIGTERM or SIGHUP), `cmd/api-manager` tells the stream registry to stop before it returns: new streams are refused (they get the JSON answer), running loops end, and the process waits at most 2 seconds for them plus a short moment for the last bytes. The HTTP server and the handling of other requests are unchanged.

### 2.7 Layers

The service handler owns the loop, the limits and the end conditions and works with domain values. The server package owns `Accept`, `Last-Event-ID` and the SSE framing, and passes the service handler a sink that writes one event, one `working` value or one comment.

### 2.8 Verification

Every requirement has a test: the framing, the order of the checks, resume without loss or repetition while events are being added, the `working` rule, each limit and the fallback, each end condition, the write deadline, the release of places, and tests with a real TLS server behind the global middlewares, over HTTP/1.1 and HTTP/2: an event is received while the handler is still running, a server write timeout shorter than the stream does not cut it, a stream that stays idle longer than the write deadline delivers the next block, and the stream of a client that stops reading ends (HTTP/1.1; HTTP/2 when only the stream is not read; HTTP/2 when the whole connection is not read), which releases its places. A large response to a client that reads slowly over HTTP/2, on a connection without a stream, completes as before. The deadline, the idle comment interval and the lifetime can be set by a test.

## 3. Detailed design

### 3.1 Files

| File | Change |
|---|---|
| `models/poppy/session.go` | field `Access.DelegationExpiry time.Time`; errors `ErrStreamLimit` and `ErrStreamStopping` next to `ErrBusy`; constant `HeaderLastEvent = "Last-Event-ID"` |
| `pkg/poppysession/main.go`, `verify.go` | field `Claims.DelegationExpiry`, set from the `exp` of the verified delegation |
| `pkg/servicehandler/poppy_conversation.go` | `PoppyConversationAccess` copies `DelegationExpiry` into `Access` |
| `pkg/servicehandler/poppy_stream.go` (new) | `PoppyStreamSink`, `PoppyConversationEventStream`, `PoppyStreamShutdown`, the stream registry |
| `pkg/servicehandler/main.go`, `mock_main.go` | the two methods of the interface; fields of the handler |
| `server/poppy_stream.go` (new) | `Accept` and `Last-Event-ID` reading, the SSE writer, `ConnContext`, `NewHTTPServer` |
| `server/poppy_conversation.go` | `GetConversationEvents` takes the stream branch |
| `cmd/api-manager/main.go` | serve with `server.NewHTTPServer(":443", app.Handler()).ListenAndServeTLS`; `run` returns the function that stops the streams, `runDaemon` calls it after the signal |
| `docsdev/source/poppy_conversations.rst`, `docsdev/build/`, `docs/routing.md`, `docs/architecture.md`, `docs/operations.md` (also: the watchdog closes a connection, with every request on it) | documentation |

`bin-common-handler`, `bin-conversation-manager`, `bin-openapi-manager`, the generated server code and `go.mod` do not change.

### 3.2 Service handler

```go
// PoppyStreamSink writes the blocks of an event stream. Every call writes one block and flushes it.
type PoppyStreamSink interface {
	Event(ev *cvpoppy.Event) error
	Working(working bool) error
	Comment() error
}

PoppyConversationEventStream(ctx context.Context, a *poppy.Access, conversationID uuid.UUID, cursor string, sink PoppyStreamSink) error
PoppyStreamShutdown(ctx context.Context)
```

A non nil error of `PoppyConversationEventStream` means that nothing was written: an error of the first read, `poppy.ErrStreamLimit` or `poppy.ErrStreamStopping`. After admission the result is nil, however the stream ends.

```
res = read(cursor)                      // error: return it
release = registry.acquire(client, conversation)   // error: return it
defer release()
end = now + lifetime, or the delegation expiry when that is earlier
loop:
    for each event of res: return if ended; sink.Event
    if res.Cursor != "": cursor = res.Cursor
    if (no working value written yet, or res.Working differs from it) and (res.Working or !res.HasMore):
        return if ended; sink.Working
    if res.Closed and !res.HasMore: return
    if !res.HasMore or res has no event:
        wait one poll interval; return on the end time, the client context or the stop signal;
        return if ended; sink.Comment when the idle interval has passed since the last block
    stop if ended; res = read(cursor)   // error: log and return
```

"Ended" is: the end time has passed, the context of the request is done, or the registry is stopping; it is looked at before every block. A zero `DelegationExpiry` sets no end of its own, the lifetime applies. A sink error returns. Reads use `context.WithoutCancel(ctx)`, so each one runs to its answer or to the RPC timeout.

The registry is a value field of the handler that works as a zero value: a mutex, the counts in total, per `client_id` and per conversation id (an entry is deleted at zero), a `stopping` flag, a stop channel and a `sync.WaitGroup`. The maps and the channel are made under the mutex on first use, by `acquire` or by shutdown. `acquire` returns `ErrStreamStopping` when stopping and `ErrStreamLimit` when a count is at its limit; otherwise it counts, adds to the group in the same critical section, and returns a release function. `PoppyStreamShutdown` sets the flag and closes the channel once (a second call only waits), then waits for the group or for the context.

Settings (fields of the handler, zero means the default, set by tests): lifetime 5 minutes, idle 15 seconds, limits 256, 64 and 4. The poll interval is the one of the long poll (1 second).

### 3.3 Server

`poppyWantsStream(values []string) bool` implements 2.1 with `mime.ParseMediaType` on each comma separated entry; an entry without `q` counts as 1, a `q` that is not a number above zero does not select.

In `GetConversationEvents`, after the existing access, id and query checks, a stream request:

1. reads `Last-Event-ID`: more than one line, or a value over `poppy.CursorMaxBytes`, is `invalid_cursor`; a non empty value replaces `cursor`;
2. calls `PoppyConversationEventStream` with the SSE writer;
3. nil: if no block was written the writer still sends the headers, and the handler returns; `ErrStreamLimit`: continue with the JSON read of the handler (same `cursor` and `wait`); `ErrStreamStopping`: the same with `wait` zero; any other error: `abortPoppy`.

The SSE writer sends the headers of 2.2 with the first block (a stream that wrote no block sends them under the same guards as a block). The write deadline and the watchdog delay are fields of `PoppyPublicServer` (zero means 10 and 60 seconds), set by tests. Framing:

```
id: <event id>\ndata: <json.Marshal(event)>\n\n
event: working\ndata: {"working":<bool>}\n\n
: keep-alive\n\n
```

`json.Marshal` produces one line. An event id that holds a line break ends the stream with an error instead of being written. Per block: start the watchdog timer (60 seconds, closes the TCP connection of the request), set the write deadline (10 seconds), write, `WriteHeaderNow`, flush the writer under the gin writer through `http.ResponseController` so that a flush error is returned, clear the deadline, stop the timer. A request context that is done after the flush is an error too. A writer that does not support deadlines (a test recorder) is written without them.

`ConnContext(ctx, conn)` stores the connection; the watchdog closes `NetConn()` of a TLS connection, so that no close message waits behind the blocked write. `NewHTTPServer(addr, handler)` returns `&http.Server{Addr, Handler, ConnContext}` and nothing else, which serves as `gin.Engine.RunTLS` did.

### 3.4 Stop

`run` returns `func(ctx)` that calls `serviceHandler.PoppyStreamShutdown(ctx)` and then sleeps 200 milliseconds for the closing bytes. `runDaemon` calls it with a 2 second context after the signal and returns.

### 3.5 Tests

* `pkg/poppysession`: `Claims.DelegationExpiry` equals the `exp` of the delegation; `PoppyConversationAccess` copies it.
* `pkg/servicehandler` (mock requesthandler, a sink that records the blocks): order of events and `working`; `has_more` pages read at once; `false` held back while `has_more`; `working` only on change; a conversation whose events are appended while it is read gives every event once; a closed conversation ends; a read error ends; a sink error ends; lifetime, delegation expiry, client disconnect (the read context is not cancelled), comment after the idle interval; first read error writes nothing and takes no place; no block after a read that returns past the end; shutdown without any stream and twice, and concurrent with new streams; each limit, release after every end, the registry empty afterwards; shutdown ends running streams, refuses new ones and returns at its context. Run with `-race`.
* `server`: `Accept` table; `Last-Event-ID` precedence, empty, repeated, oversized, ignored without a stream; framing and headers; an event id with a line break; the limit fallback reads from the `Last-Event-ID` cursor; the watchdog of a finished block does not close the connection; fallback on limit and on stop (with and without `wait`); errors before the stream are the JSON errors; a request without the stream header never calls the stream method.
* `server`, real TLS server with `NewHTTPServer` settings and the global middlewares (access log, request id, CORS, rate limit), HTTP/1.1 and HTTP/2: a block arrives while the handler runs; a short server `WriteTimeout` does not cut the stream; an idle time longer than the write deadline; a client that stops reading a stream (both protocols) and one that stops reading the whole HTTP/2 connection end the handler; a kept alive HTTP/1.1 connection serves a request after a stream; a slow large response on a connection without a stream completes.
* `cmd/api-manager`: none (wiring only).

Names follow the repository rules (`Test_` prefix, `mc` for the gomock controller).

### 3.6 Compatibility and rollout

Only the answer to `Accept: text/event-stream` changes. The server value replaces `RunTLS` with the same handler, address and certificate files. There is no new configuration and no change of another service. Rollback is deploying the previous image.
