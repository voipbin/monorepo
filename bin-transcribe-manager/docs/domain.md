# bin-transcribe-manager Domain

## Domain Entities

### Transcribe (Session)

A transcription session associating a call/conference/recording with an STT provider. Stored in MySQL.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key. Caller-settable (optional) on `Start`: if the caller supplies a non-nil `id`, it is used as-is (subject to the pre-check/TOCTOU handling below); if omitted, the server generates one, unchanged from prior behavior. |
| `customer_id` | UUID | Owning tenant |
| `reference_type` | string | Type of resource being transcribed (`call`, `confbridge`, `recording`, and the internal `call_join`: the join channel of a call, direction `in` only) |
| `reference_id` | UUID | ID of the resource being transcribed |
| `language` | string | BCP47 language code (e.g., `en-US`, `ko-KR`) |
| `direction` | enum | Audio direction: `in`, `out`, or `both` |
| `status` | enum | `progressing`, `done`, or `failed` (recording transcriptions only) |
| `host_id` | UUID | Random UUID generated at process startup (`uuid.NewV4()`), not `POD_IP` — used for per-pod queue routing; changes on every process restart |
| `tm_create` | timestamp | Creation time |
| `tm_update` | timestamp | Last update time |
| `tm_delete` | timestamp | Soft-delete marker |

### Transcript (Segment)

An individual transcribed text segment from an STT provider.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Primary key |
| `transcribe_id` | UUID | FK to parent session |
| `direction` | enum | `in` or `out` |
| `message` | string | Transcribed text |
| `offset_ms` | int64 | Offset in milliseconds from the start of the transcription when this segment was spoken |
| `tm_create` | timestamp | When segment was received |
| `tm_delete` | timestamp | Soft-delete timestamp (NULL = active) |

## Key Business Rules

### Provider Selection

The GCP client is created once at startup. The AWS credential is read for every streaming session start. At session creation time:
- Default order: `gcp` → `aws`
- Callers may pass a `provider` field (`"gcp"`, `"aws"` or `"moonshine"`) to prefer a specific provider
- `moonshine` is the local provider: a sidecar (`scripts/localstt`, Moonshine, English and Spanish only) reached over a WebSocket at `LOCAL_STT_ENDPOINT`. It is opt-in only (never in the default order `gcp`, `aws`); a language other than en or es, an unset endpoint, a refused or failed start all go on to the default order. The stored `provider` is the requested value; the provider that ran is in the logs (`Starting the STT stream`) and in the metric `transcribe_manager_stt_stream_run_total{provider,switch,result}`. The sidecar must end each utterance that had an interim result with a text final (the stall detector contract), and sends `progress` messages (about once per second of audio that the model has processed) that the stall detector takes as the sign that the model is alive while the audio is not a speech
- Fallback to the next available provider if preferred is unavailable
- A stalled stream (speech evidence, no text final for 8 s) is replaced inside the same streaming by the next provider, or by the same provider when no other can start; see [operations](operations.md)

Both providers use 8 kHz, 16-bit mono signed linear PCM (slin) audio:
- **GCP**: `speech.Client`, LINEAR16 encoding
- **AWS**: `transcribestreaming.Client`, PCM encoding

### Per-Pod Session Anchoring

Streaming sessions live in memory on the replica that created them (`mapStreaming`, mutex-protected via `muSteaming`). The session's `host_id` — a random UUID generated once when the process starts, not `POD_IP` — is persisted to MySQL so follow-up RPCs (`stop`, `health-check`) can be routed to the correct process. Because `host_id` is regenerated on every restart, a restart invalidates routing to any of that process's prior sessions.

Always lock/unlock the session map when accessing it. Implement proper cleanup in `Stop()` to prevent goroutine and WebSocket leaks.

### Audio Transport

The streaming handler dials out to Asterisk's `chan_websocket` endpoint (MediaURI from `ExternalMediaStart`). Asterisk pushes raw 8 kHz slin binary frames over WebSocket; these frames are forwarded to the STT provider stream.

WebSocket connection is `client` side (Go dials Asterisk), connection type `server`, transport `websocket`, encapsulation `none`.

### Caller-Specified id

`Start` accepts an optional caller-supplied `id` (see the `Transcribe` table above). A caller-supplied `id` is single-use and non-idempotent: a retried request with the exact same `id` always returns `TRANSCRIBE_ID_ALREADY_EXISTS`, never the original result. New error reasons introduced by this:

- `TRANSCRIBE_ID_ALREADY_EXISTS` (409): the pre-check (or a TOCTOU race resolved via a DB duplicate-key error) found that the caller-supplied `id` is already in use by some row (any customer, any status, soft-deleted or not).
- `TRANSCRIBE_ID_GENERATION_COLLISION` (500, internal): a server-generated `id` collided with an existing row — not a caller error.
- `TRANSCRIBE_ALREADY_EXISTS_DIFFERENT_ID` (on the recording path, 409-class `FailedPrecondition`): the caller supplied an `id`, but a transcribe already exists for that recording/language under a different `id`. Unlike the no-`id` case (which returns the existing transcribe), this is always a conflict.

See `docs/plans/2026-09-03-caller-specified-transcribe-id-design.md` for the full design, including the TOCTOU handling and streaming-session rollback.

### Status Transitions

The valid transitions are `progressing` to `done` and `progressing` to `failed` (`models/transcribe/transcribe.go:IsUpdatableStatus`). Both are final. The service changes the status with `updateStatus`, which uses a conditional UPDATE (progressing and not deleted), so only one caller publishes the event. The exported `UpdateStatus` does not check the current status.

### Recording transcription

A recording request creates a `progressing` transcribe. With `async` in the request the response is immediate and the transcription runs in the background; without it the request waits and succeeds only if the transcribe ends as `done`. A replica runs at most 10 transcriptions at a time (wait for a slot 10 minutes, transcription 30 minutes). An error, a timeout or a panic makes the transcribe `failed` and removes its transcripts. A sweep that runs every minute fails the recording transcribes that stayed `progressing` for more than 60 minutes (a restart interrupted them). A recording transcribe gets `tm_update` on creation; one without it was made by an earlier version and is failed without an event.

### Event-Driven Cleanup

- `call_hangup` (from call-manager): Finalizes any active transcription session associated with the call.
- `confbridge_terminated` (from call-manager): Finalizes any active transcription session associated with the confbridge.
- `customer_deleted` (from customer-manager): Cascading deletion of all the customer's transcribe sessions.

### Events Published

Every event below is published only to the global topic exchange `bin-manager.event`, with the routing key `transcribe-manager.<resource>.<transcribe-id>.<action>`. The third key segment is the *subscription address*: it is always the transcribe-id, across all three resource namespaces, so one transcription session is followed with `transcribe-manager.transcribe.<id>.#`, `transcribe-manager.transcript.<id>.#`, and `transcribe-manager.streaming.<id>.#`.

| Event | Data | Trigger | Topic routing key |
|-------|------|---------|-------------------|
| `transcribe.EventTypeTranscribeCreated` | `*transcribe.Transcribe` | Session successfully created | `transcribe-manager.transcribe.<transcribe-id>.created` |
| `transcribe.EventTypeTranscribeProgressing` | `*transcribe.Transcribe` | Not published at present (nothing updates the status to `progressing`) | `transcribe-manager.transcribe.<transcribe-id>.progressing` |
| `transcribe.EventTypeTranscribeDone` | `*transcribe.Transcribe` | Session finalized/stopped | `transcribe-manager.transcribe.<transcribe-id>.done` |
| `transcribe.EventTypeTranscribeFailed` | `*transcribe.Transcribe` | A recording transcription failed or was interrupted | `transcribe-manager.transcribe.<transcribe-id>.failed` |
| `transcribe.EventTypeTranscribeDeleted` | `*transcribe.Transcribe` | Session deleted | `transcribe-manager.transcribe.<transcribe-id>.deleted` |
| `streaming.EventTypeSpeechStarted` | `*streaming.Speech` | Voice activity started on a streaming leg | `transcribe-manager.transcribe.<transcribe-id>.speech_started` |
| `streaming.EventTypeSpeechInterim` | `*streaming.Speech` | Interim (non-final) STT result | `transcribe-manager.transcribe.<transcribe-id>.speech_interim` |
| `streaming.EventTypeSpeechEnded` | `*streaming.Speech` | Voice activity ended on a streaming leg | `transcribe-manager.transcribe.<transcribe-id>.speech_ended` |
| `streaming.EventTypeStreamingStarted` | `*streaming.Streaming` | Streaming leg registered in the session map | `transcribe-manager.streaming.<transcribe-id>.started` |
| `streaming.EventTypeStreamingStopped` | `*streaming.Streaming` | Streaming leg removed from the session map | `transcribe-manager.streaming.<transcribe-id>.stopped` |
| `transcript.EventTypeTranscriptCreated` | `*transcript.Transcript` | Final STT result persisted | `transcribe-manager.transcript.<transcribe-id>.created` |
| `transcript.EventTypeTranscriptDeleted` | `*transcript.Transcript` | Transcript deleted | `transcribe-manager.transcript.<transcribe-id>.deleted` |

`Speech`, `Streaming`, and `Transcript` all implement `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `TranscribeID`, because their own ids are either regenerated per event (`Speech`, `Transcript`) or address the wrong resource (`Streaming`). `Transcribe` needs no override — its own id already is the subscription address.
