# bin-tts-manager Domain

## Domain Entities

### Speech (Batch TTS)

A pre-recorded audio file generated from text and stored locally. Served via Python HTTP sidecar.

| Field | Type | Description |
|-------|------|-------------|
| `provider` | string | Provider that made the audio (`gcp` or `aws`) |
| `voice_id` | string | Voice of the provider; empty when none was requested or the fallback provider made it |
| `text` | string | Normalized input text |
| `language` | string | BCP47 language code |
| `media_filepath` | string | HTTP URL of the file, served by the Python sidecar |

The result is not stored in MySQL. The file name is a hash of the text, language, provider and voice, and an existing file is reused.

### Streaming Session

An in-memory real-time TTS session anchored to one replica. Coordinates TTS provider ↔ Asterisk WebSocket frame delivery.

| Field | Type | Description |
|-------|------|-------------|
| `id` | UUID | Session identifier |
| `customer_id` | UUID | Owning tenant |
| `pod_id` | string | `HOSTNAME` of the owning container — used for per-pod queue routing |
| `provider` / `voice_id` | string | Streaming provider and its voice |
| `language` | string | BCP47 language code |

## Key Business Rules

### Provider Selection (Batch Mode)

The `audiohandler` attempts TTS providers in sequence:
1. **Google Cloud TTS** (primary): Uses Application Default Credentials (ADC). Endpoint: `texttospeech.googleapis.com:443` unless `GCP_TTS_ENDPOINT` is set.
2. **AWS Polly** (fallback): Uses the `AWS_ACCESS_KEY` and `AWS_SECRET_KEY` credentials of the environment.

If the primary provider fails, the fallback is tried automatically. The `speech_fallback_total` metric counts fallback invocations.

### Local streaming provider (piper)

`piper` is an opt-in streaming provider (never the default). The streaming handler calls the local sidecar (`scripts/localtts`, GPL components isolated in that separate image) with `POST /v1/synthesize` and plays the returned 16 kHz PCM as slin16 frames. `ResolveProvider(provider, language)` runs when the record is created (`speakinghandler.Create` and `createWithID`): `piper` for a language other than en and es, or with no `LOCAL_TTS_ENDPOINT`, becomes the explicit value `elevenlabs` with the voice id cleared (log `piper_fallback`, metric `tts_manager_provider_fallback_total{from,reason}`), so the Asterisk format always matches the vendor.

### Say failure mark

`Streaming` keeps the current `MessageID` and the last message whose say failure was counted, behind a
dedicated unexported mutex (`SetMessageID`, `GetMessageID`, `ClaimSayFailure`; the mutex is a leaf lock
and is never held together with another lock). The existing unlocked reads of `MessageID` in `say.go` are not covered by it. `ClaimSayFailure` returns true the first time for a
non-nil message and false for every later failure of the same message, so that one failed message is
one count in `tts_manager_say_failure_total` however many signals it produced. The `uuid.Nil` message
(the speaking API sends every text with it and never finishes the message) has no identity and always
claims, so each failed call is one failure. The mark lives in `Streaming` and not in a vendor config
because a failed `Init` has no config, and a config is reused by the next message of the session.

### Streaming Session Lifecycle

1. **Create**: Client calls `POST /v1/streamings` (on shared queue) — returns session ID and `pod_id`.
2. **Control**: Client routes subsequent control RPCs (`say_init`, `say_add`, `say_stop`, `say_finish`) to the per-pod queue for the owning replica's `pod_id`.
3. **Audio delivery**: The service dials the `MediaURI` of Asterisk over WebSocket; the streaming handler writes the audio of the TTS provider to it as 20 ms frames.
4. **Cleanup**: An explicit stop ends the session: the external media is stopped and the WebSocket is closed. `say_finish` only finishes the current message.

### Per-Pod Session Anchoring

Streaming sessions live in a mutex-protected in-memory map on the replica that created them. Follow-up RPCs must be routed to the same replica via the per-pod queue (`bin-manager.tts-manager.request.<HOSTNAME>`). The `pod_id` field on the session record tells callers which queue to use.

### Keep-Alive Management

ElevenLabs sessions send a blank text every 10 seconds as keep-alive. If the ElevenLabs WebSocket disconnects, the vendor connection is closed, the next message opens a new one, and a failed message is counted in `tts_manager_say_failure_total`.

### Audio File Serving

Batch audio files are written to `/shared-data` by the Go service. The Python HTTP sidecar (port 80) serves these files to callers. The shared volume is the only coupling between the two containers.

### Events Published

Every event below is published only to the global topic exchange `bin-manager.event`, with the routing key `tts-manager.<resource>.<subscription-id>.<action>`. The third key segment is the *subscription address*: for the `streaming` and `message` namespaces it is always the **streaming-id**, so one TTS session is followed with `tts-manager.streaming.<streaming-id>.#` plus `tts-manager.message.<streaming-id>.#`. The `speaking` namespace is an independent persistent resource addressed by its own id.

| Event | Data | Trigger | Topic routing key |
|-------|------|---------|-------------------|
| `speaking.EventTypeSpeakingStarted` | `*speaking.Speaking` | Speaking session moved to `active` | `tts-manager.speaking.<speaking-id>.started` |
| `speaking.EventTypeSpeakingStopped` | `*speaking.Speaking` | Speaking session stopped by a request, a delete or the end of its call or confbridge | `tts-manager.speaking.<speaking-id>.stopped` |
| `streaming.EventTypeStreamingCreated` | `*streaming.Streaming` | Streaming session registered in the session map | `tts-manager.streaming.<streaming-id>.created` |
| `streaming.EventTypeStreamingDeleted` | `*streaming.Streaming` | Streaming session removed from the session map | `tts-manager.streaming.<streaming-id>.deleted` |
| `message.EventTypeInitiated` | `*message.Message` | Vendor streamer initialized for an utterance | `tts-manager.message.<streaming-id>.initiated` |
| `message.EventTypePlayStarted` | `*message.Message` | Synthesized audio started playing | `tts-manager.message.<streaming-id>.play_started` |
| `message.EventTypePlayFinished` | `*message.Message` | Synthesized audio finished playing | `tts-manager.message.<streaming-id>.play_finished` |

`*message.Message` implements `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `StreamingID`. Its own id is captured once at streamer init and is never refreshed, so from the second utterance of a session on it diverges from `streaming.MessageID` and addresses nothing. `Streaming` and `Speaking` need no override — their own ids already are the subscription address.

`streaming.EventTypeStreamingFinished`, `streaming.EventTypeStreamingPlayStarted` and `streaming.EventTypeStreamingPlayFinished` are declared in `models/streaming/event.go` but have no publish site — they are dead constants and are deliberately absent from the table above and from the golden routing-key table in `models/streaming/routingkey_golden_test.go`. Their live twins are the `message_play_*` types (published by all three vendor backends: gcp, aws, elevenlabs).

## Key Business Rules Summary

| Rule | Details |
|------|---------|
| Provider fallback | GCP → AWS Polly; `speech_fallback_total` tracks fallbacks |
| Per-pod routing | Use `HOSTNAME` as `pod_id`; route streaming RPCs to per-pod queue |
| Session isolation | Each streaming session owns a goroutine + provider stream + Asterisk WebSocket connection |
| Keep-alive | ElevenLabs: blank text every 10 seconds; failure closes the vendor connection |
| Session ends with its reference | `call_hangup` ends the `call` and `call_join` sessions of the call, `confbridge_terminated` those of the confbridge. `stop` and `DELETE` end at the end of the reference when it already ended, and fail when it cannot be read |
| One `speaking_stopped` per session | Only the caller whose conditional status change stops the session publishes it |
| End time | `speaking_stopped` carries the end of the use in `tm_update`; `tm_end` is also set when that time is the earlier end of the reference or the deletion |

## Reference types

`streaming.ReferenceType` values: `call`, `confbridge`, and `call_join` (internal, used over RPC by interpret-manager only; `reference_id` is the call id and the audio is injected into the join leg of that call). Speaking de-duplication is keyed by `(customer, reference_type, reference_id)`, so a `call_join` speaking does not collide with a `call` speaking on the same call. The value is passed unchanged to call-manager `CallV1ExternalMediaStart`.

## Events Consumed

Queue `bin-manager.tts-manager.subscribe`, bound to the global topic exchange `bin-manager.event`. A failed event is retried by the shared consumer.

| Publisher | Event | Effect |
|-----------|-------|--------|
| `call-manager` | `call_hangup` | Stops the `call` and `call_join` speaking sessions of the call |
| `call-manager` | `confbridge_terminated` | Stops the `confbridge` speaking sessions of the confbridge |
