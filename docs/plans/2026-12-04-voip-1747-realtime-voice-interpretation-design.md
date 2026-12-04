# VOIP-1747 Real-time bidirectional voice interpretation (design)

Status: design for review. Product requirements: AC1~AC24 of the ticket. Base: origin/main d91b6cd18.

## 1. Ticket review result (first section)

Partially valid. Verified against main: no translation feature exists, the `interpret*` flow action names are unused, 1:1 calls are confbridge TypeConnect, connect is synchronous (`actionHandleConnect` pushes `confbridge_join`; the next action runs only after the peer leaves). Corrections found while reading code:

- Media primitives exist (STT: bin-transcribe-manager streaming over a snoop spy; TTS: bin-tts-manager speaking over a snoop whisper). Both work for connect pairs (measured in production, section 5).
- `isCallBridgeEligible` excludes connect calls, so the whisper path is the snoop path.
- There is no per-channel volume control in call-manager; `AstChannelVariableSet` exists in common-handler but has no caller.

Out of scope for this PR: bin-transcribe-manager is not changed. Finding only: `gcp.go gcpInit` sends `UseEnhanced:true` without a model for every language and `gcpProcessResult` swallows `Recv` errors at debug level, a hypothesis for ko-KR transcript 0. Korean interpretation depends on the separate ticket. Verification uses en-US/es-ES.

## 2. Service placement (new bin-interpret-manager, one PR)

New service `bin-interpret-manager` (Class A RPC service, service-owned migrations, Redis for counters). It owns the session, the utterance store, the orchestration STT -> translate -> TTS, events and usage. Changes in other services are limited to:

| Service | Change |
|---|---|
| bin-common-handler | queue names, service name, requesthandler `InterpretV1*` (session/utterance), `CallV1ChannelVolumeSet` |
| bin-call-manager | new RPC `POST /v1/calls/<id>/volume` (set RX gain on the call channel via `ChannelHandler.VariableSet`) |
| bin-flow-manager | connect option `interpret_*` fields, new actions `interpret_start`, `interpret_stop`, registry/meta/openapi enums |
| bin-api-manager | `/interprets` routes (servicehandler + openapi) |
| bin-openapi-manager | paths/schemas + generated code |
| CI/deploy | `.circleci` workflow for the new service + `auto-deploy-services.txt`, `bin-interpret-manager/komodo`, Dockerfile, docs |

Deployment steps outside this PR: the deployment stack for the new service and the binding of its translation API key variable (the same variable name that bin-ai-manager uses).

## 3. Data model (service-owned migrations, version table `interpret_schema_migrations`)

`interpret_interprets` (session):
`id`, `customer_id`, `activeflow_id`, `confbridge_id`, `origin_call_id`, `peer_call_id`, `origin_language`, `peer_language`, `keep_original_audio` (bool), `attenuation_db` (int), `provider`, `origin_voice_id`, `peer_voice_id`, `status` (`initiating|starting|progressing|ending|ended|failed`), `end_reason` (`api_stop|flow_stop|call_hangup|structure_changed|failure|start_failed`), `error_message`, `origin_transcribe_id`, `peer_transcribe_id`, `origin_speaking_id`, `peer_speaking_id`, `origin_speaking_pod_id`, `peer_speaking_pod_id` (speak requests are pod addressed), `transcribe_generation`, `tm_rotate`, `origin_prev_transcribe_id`, `peer_prev_transcribe_id` (rotation, section 6), usage: `utterance_count`, `translate_in_chars`, `translate_out_chars`, `tts_chars`, `tm_start`, `tm_end`, `tm_create`, `tm_update`, `tm_delete`.

`interpret_utterances`: `id`, `customer_id`, `interpret_id`, `speaker_call_id`, `listener_call_id`, `speaker_language`, `listener_language`, `speech_text`, `translated_text`, `tm_speech_start`, `tm_speech_end`, `tm_play_start_est`, `latency_ms`, `tm_create`, `tm_delete`.

Field naming: `origin_*`/`peer_*` are raw facts (the call that was given/executed connect, and its connected counterpart). They are not "source/destination" so they cannot be mistaken for the connect `source` address. `speaker_call_id`/`listener_call_id` are raw facts, not identities.

Soft delete (`tm_delete` sentinel `9999-01-01`), session delete cascades to its utterances and publishes `interpret_deleted`; customer deletion event cascades. AC20 proposal: clear `speech_text` and `translated_text` on delete. This PR implements plain soft delete only and lists the proposal.

Storage failure never blocks interpretation (logged, metric `interpret_store_error_total`).

## 4. API contract

HTTP via api-manager (top-level resources, admin/manager permission, customer ownership check, not-found for foreign ids):

- `POST /interprets` `{call_id, origin_language, peer_language, keep_original_audio, original_attenuation_db, provider, origin_voice_id, peer_voice_id}`; `call_id` is the origin side, the connected peer is found through the confbridge.
- `GET /interprets`, `GET /interprets/{id}`, `POST /interprets/{id}/stop`, `DELETE /interprets/{id}`, `GET /interprets/{id}/utterances`.

Flow:

- connect option fields (flat): `interpret_origin_language` (language of the call that executed connect), `interpret_peer_language` (connected side), `interpret_keep_original_audio`, `interpret_original_attenuation_db`, `interpret_provider`, `interpret_origin_voice_id`, `interpret_peer_voice_id`. Both language fields empty: nothing happens. Exactly one given or any validation/start failure: connect proceeds unchanged, flow does not fail, a failed session row and `interpret_ended` (reason `start_failed`) event are produced so the reason is visible.
- `interpret_start` (non-blocking, origin = activeflow reference call) and `interpret_stop`: same fields. Usage scenario for `interpret_start`: an activeflow whose call is already joined to a connect confbridge by another path (queue-connected agent calls, API/transfer-created connects, a flow attached to the origin call that runs a `sleep`/`gather` beside connect via a second flow) and the case where a customer decides to start/stop interpretation mid-call from the call's own flow (e.g. DTMF branch). The temporary peer flow of connect is fixed (`confbridge_join`, `hangup`), so the peer never runs it.

Languages (BCP-47, constant list `models/language`): en-US, en-GB, es-ES, fr-FR, de-DE, it-IT, pt-BR, ja-JP, ko-KR, zh-CN. ko-KR is listed; it works only after the STT ticket.

Providers/voices (AC24): realtime-capable TTS set is `elevenlabs|gcp|aws` (tts-manager `VendorName`), default empty = tts-manager default. Voices are per direction: `origin_voice_id` is what the origin hears (spoken in `origin_language`), `peer_voice_id` what the peer hears. Validation: charset/length check; for gcp the voice name language prefix must equal the language. Existence is verified by creating the speaking sessions before the session becomes `progressing`; any failure is a start failure.

Events/webhooks (WebhookMessage owned in `models/*/webhook.go`): `interpret_created`, `interpret_ended` (with `end_reason`), `interpret_deleted`, `interpret_utterance_created` (speaker_call_id, languages, text, translated text, speech start/end, play start), `interpret_utterance_failed` (stage `stt|translate|tts|queue`, direction).

Start rules (AC2): customer owns call; call `progressing`; confbridge TypeConnect with exactly 2 joined calls both `progressing` (conference-manager/TypeConference rejected; a connect with several destinations is accepted once one leg answered and is the confbridge's second call); languages valid, different; no active session on either call; per-customer concurrent limit; Gemini key present (`GOOGLE_API_KEY` empty/unresolved placeholder => start error, AC18 for self-hosted).

Connect start timing: flow-manager creates the session row `initiating` with `confbridge_id` right after the confbridge is created (RPC `InterpretV1InterpretCreateForConfbridge`, called from a goroutine with a 2 s timeout and errors ignored, so connect is neither delayed nor failed; at row creation interpret-manager re-reads the call states and promotes immediately if both are already progressing, covering events missed before the row existed). If the later call creation of connect fails, flow-manager calls stop on that session (best effort). interpret-manager subscribes call-manager events `confbridge_joined`, `call_progressing`, `call_hangup`, `confbridge_leaved`, `confbridge_terminated` and promotes the session when both calls are `progressing` and joined. This keys on the answer (early media joins the confbridge before the answer; the push-ring app answer also ends as `call_progressing` of the joined call, so one rule covers both). `initiating` sessions ignore join/leave structure events (early media and groupcall legs come and go before the answer); only `call_hangup` of the origin call or expiry ends them. Pending sessions expire 120 s after creation with `start_failed`.

## 5. Media path and measured behaviour (measured with two temporary SIP extensions and extension-to-extension calls, then cleaned up)

Facts (three measurement runs: mute directions, whisper injection, STT during mute):

1. API mute is a framehook before the spy audiohooks: `mute in` on a call silences that call's own spy (recording In and STT input) and what the peer hears; `mute out` stops all RTP to that call, whisper included. Therefore mute cannot be used for interpretation (STT input lost or injected voice lost).
2. Whisper injection (`tts speaking direction=out` on the listener call) is heard only by the listener, mixes with the other audio and takes ~1.06 s from say to first audio; it does not appear in that call's recording Out (snoop path).
3. STT on a call with direction `in` keeps working while the peer is muted `out` (E4/E5).
4. Asterisk source (master; the production version is unverified) shows `ast_audiohook_write_list` runs spy hooks, then whisper, then manipulate hooks, and `VOLUME(RX|TX)` is a manipulate audiohook whose gain is a linear ratio (positive multiplies, negative divides by |n|). `pbx_builtin_setvar_helper` executes `FUNC(...)` names, and ARI `POST /channels/{id}/variable` goes through it. So `VOLUME(RX)=-N` on the speaker channel divides the speaker's audio after the spies took it: STT and the speaker's own recording In keep the original; the peer hears the attenuated audio.

Design from these facts (AC7, AC8, AC10):

- STT: one `transcribe` per call, `direction=in`, language = that call's speaking language (two transcribes per session, both via `TranscribeV1TranscribeStart` with a distinct language per call).
- Interpreted voice: one tts `speaking` per listener call (`direction=out`, provider/voice per listener). A speaker never hears its own translation (AC7).
- Original-audio control: after the session is `progressing`, call-manager `ChannelVolumeSet(call, rx_gain)` on each speaker call: delete mode (default) uses divisor 10000 (-80 dB, practically silent for speech peaks (a full-scale sample keeps a value of about 3)), keep mode divides by `10^(db/20)`. `original_attenuation_db` default 12, range 6..40 (rounded divisor). On every end path (hangup, stop, failure, structure change) both calls get `VOLUME(RX)=0`. The call-manager RPC fails soft when the channel is already hung up.
- Verification state: items 1-3 measured; item 4 is from the Asterisk source and is NOT measured, because no public API can set a channel variable (a deployed call-manager RPC is required). The first post-deploy action is a measurement with two temporary extensions (volume divisor effect on peer RX; spy unaffected). If the measured result contradicts item 4, the session start (`volume set`) is verified by the integration test script and the card is reported to the maintainer.
- AC10 (recording): the speaker's original is fully kept in the speaker call's recording In file (spy before the volume hook). The peer-side Out file of the other call carries the attenuated or removed original (it is what the peer actually hears). The interpreted voice is not in any recording (snoop whisper, measured). Consequence: recording only one call does not retain the other party's full-level original, recording both calls does. This partially meets AC10; the limitation is a release gate for the maintainer to accept (mitigation: the API documentation tells customers to record both calls when they need the full-level originals of both parties); the alternative (TX attenuation on the listener) would also attenuate the injected voice (whisper is mixed before manipulate hooks) and is rejected.
- AC11 hold/mute/talk/play/DTMF: hold replaces the audio path (no speech, nothing to translate); a user `mute in` silences the spy so that party is not interpreted (documented, consistent with "muted party says nothing"); `talk`/`play` run on the call and are not attenuated (TX side) or interpreted (they enter after the spy of the other direction); DTMF is not touched; AI talk is excluded by AC2; transcribe by the customer coexists but a customer transcribe with the same reference and language collides with the transcribe duplicate filter (documented).
- AC9-1 echo: drop an STT final whose normalised text has similarity >= 0.8 (Levenshtein ratio) with any of the last 5 translated texts played to that call within 45 s (the queue delay of 20 s and the playing time), emit nothing but a metric `interpret_echo_dropped_total`. Speakerphone behaviour is covered by this software filter only and is not measured in this PR (reported as unverified).

## 6. Orchestration (stateless handlers, DB state machine, Redis helper keys, 2 replicas)

State machine (DB column `status`, every transition is a compare-and-set `UPDATE ... WHERE status = <from>`; the winner of a CAS owns that step):

`initiating -> starting -> progressing -> ending -> ended`; `initiating|starting|progressing -> ending` on any end trigger; `starting` failure goes to `ending` with reason `start_failed`/`failure`; `failed` is the terminal state when the end reason is `failure` or `start_failed`, `ended` otherwise.

Promotion (any replica receiving the event): CAS `initiating -> starting`. The winner (1) re-reads both calls, (2) saves generated ids first (caller-assigned transcribe ids; speaking ids and pod ids right after create) and sets the Redis keys, (3) starts two transcribes (`direction=in`, one per call, language of that call) and creates two speakings (`direction=out`, one per listener call), (4) re-reads the row status as a fence and only then sets the volume (section 5), (5) CAS `starting -> progressing` and publishes `interpret_created`. Whenever a CAS or a fence read shows that the session is already `ending`, `ended` or `failed`, the winner runs the idempotent cleanup itself with the stored ids (restore volume, stop transcribes/speakings, delete Redis keys) instead of continuing. Losers do nothing. If the volume call fails the start fails closed with reason `start_failed` (stage `volume`): the original audio is never left unmanaged.

Ending: the end trigger (stop API/flow, hangup, structure change, failure) does CAS `<active> -> ending` and sets `end_reason`; the winner runs cleanup in this order: restore both volumes (`VOLUME(RX)=0`, hung-up channel counts as success), stop both transcribes (`TranscribeV1TranscribeStop` with the host of the transcribe fetched via Get, fallback `TranscribeV1TranscribeDelete`), stop and delete both speakings (pod id fetched via Get), then CAS `ending -> ended|failed`, write `tm_end`, publish `interpret_ended`. Cleanup and promotion run in their own goroutines (not on the event worker) and refresh `tm_update` as a heartbeat. A reaper in each replica runs every 10 s and claims sessions stuck in `ending` or `starting` with `tm_update` older than 150 s (the transcribe stop RPC alone can take 30 s per call) by a CAS on `tm_update`, so only one replica takes it, and reruns the idempotent cleanup; this covers a replica crash after the volume was lowered. It also expires `initiating` sessions older than 120 s. Events of our own stop (`speaking_stopped`, transcribe stop) are ignored for sessions not in `progressing`.

Event routing: subscribe by event type (`eventtopic.PatternForEventType`, no per-session bindings) to call-manager `confbridge_joined|confbridge_leaved|confbridge_terminated|call_progressing|call_hangup`, transcribe-manager `transcript_created|transcribe_speech_started|transcribe_speech_ended|transcribe_done|streaming_stopped` and customer-manager `customer_deleted`. Redis keys filter them without a database query: `interpret:call:<call_id>`, `interpret:confbridge:<confbridge_id>` and `interpret:transcribe:<transcribe_id>`, each -> session id (the transcribe key is the JSON value above), set at row creation for call and confbridge (SETNX, which is also the race-free "call already has a session" check, released at end; TTL 6 h safety). Redis is a cache of DB truth: if the key is lost (Redis flush), the reaper (every 10 s) re-registers keys of `progressing` sessions from the DB and checks that both calls are still `progressing`, ending the session otherwise, so a lost hangup event cannot leave a session running (and the volume lowered) indefinitely. Additionally the stop of the transcribes that transcribe-manager performs on hangup is subscribed as a fatal signal.

Per final transcript (`transcript_created` from transcribe-manager; `transcribe_id` identifies session and speaker side):

0. dedupe with `SETNX interpret:seen:<transcript_id>` (events are at-least-once; handled failures return nil so the message is not retried 2 minutes later); 1. ignore unless the session is `progressing`; echo filter; 2. translate with Gemini through the OpenAI-compatible endpoint (`go-openai`, model default `gemini-2.5-flash-lite`, env `INTERPRET_TRANSLATE_MODEL`, temperature 0, translate-only prompt, 6 s timeout); 3. take the per-direction Redis lock `interpret:lock:<speaking_id>` (SET NX, 10 s), then `Say` on the listener speaking (`TTSV1SpeakingSay` to the stored pod); the lock serialises the say calls of one direction. Transcribe-manager consumes events with parallel workers, so two finals less than one translation latency apart can be said out of order; finals are normally at least one endpointing interval apart, the residual risk is accepted and counted by `interpret_out_of_order_total`; 4. store the utterance; 5. publish `interpret_utterance_created`.

Time fields (AC6): transcribe-manager publishes `transcribe_speech_started` and `transcribe_speech_ended` (with an event time) per speech, addressed by transcribe id. interpret-manager records the latest start and end time per transcribe in Redis and copies them into `tm_speech_start`/`tm_speech_end` of the utterance (best effort, null when the events were not seen). These are the receive times at transcribe-manager (first interim and final), later than the real speech, documented as such. tts-manager emits `message_play_started/finished` once per speaking session, not per text, and returns no per-text id, so the playback start is an estimate (`tm_play_start_est`).

Playback queue (AC9) without tts-manager changes: tts-manager plays texts in order. A Redis value `interpret:playuntil:<speaking_id>` holds the estimated end of the queued audio (estimate: characters / 14 per second for alphabetic languages, / 5 per second for ja-JP, ko-KR, zh-CN, plus 0.4 s start latency measured in production). `tm_play_start_est = max(now, playuntil) + 0.4 s`. The key has a 10 minute TTL and is only written under the per-direction lock. When `playuntil - now` exceeds 20 s (or a translated text exceeds the tts text limit of 5000 characters) the new utterance is discarded with `interpret_utterance_failed` stage `queue` (a `Flush` of the speaking would also cut the current playback, so the policy is to drop the new one). The two directions use separate keys. The estimate is documented as approximate; its error only affects the discard threshold and the reported estimate.

Failure of any step: publish `interpret_utterance_failed` (stage `stt|translate|tts|queue`), increment `interpret:fail:<session_id>` (reset on success). 5 consecutive failures end the session with reason `failure` (AC13). Fatal signals: transcribe-manager `transcribe_done` or `streaming_stopped` for the session's transcribes while it is `progressing` end it. Before classifying, the call is re-read (`CallV1CallGet`): when a call is hung up the reason is `call_hangup`, otherwise `failure`, because transcribe-manager stops its transcribes itself on hangup and those events can arrive before the hangup event. `speaking_stopped` is not used as a signal (it only exists for the API stop). Known risks of the STT service: it swallows a Google `Recv` error at debug level without any event, and the Google v1 streaming API has a stream duration limit of about 5 minutes and `gcp.go` has no reconnect. Measured: a live transcribe on a 7-minute extension-to-extension call returned results for speech at 10, 100, 200 and 280 s and nothing for the speech at 300, 320, 340, 380 and 420 s, with no event and the transcribe still `progressing`. Mitigation without changing transcribe-manager: rotation of each call's transcribe every 240 s, make-before-break.

- Trigger and ownership: the reaper loop (every 10 s) picks `progressing` sessions whose `tm_rotate` is due and claims the rotation with a lease (`UPDATE ... SET tm_rotate = now+15s WHERE id = ? AND status = 'progressing' AND tm_rotate <= now`). Only the winner rotates; if it dies the lease expires after 15 s and another replica retries. The generation is bumped only when the new transcribe really exists: step order is (1) start the new transcribe under the owner id of parity g+1, (2) write the Redis value of the new id (`active`) before the row update, so a first final arriving in between is not dropped, (3) `UPDATE ... SET transcribe_generation = g+1, <side>_prev_transcribe_id = old, <side>_transcribe_id = new, tm_rotate = now+240s WHERE id = ? AND status = 'progressing' AND transcribe_generation = g`; if that update affects no row (the session started ending) the new transcribe is stopped and deleted immediately. If the owner dies between steps 1 and 3 the new transcribe is an orphan with the same parity; later retries meet the duplicate filter, the session ends by `failure` at 290 s and the orphan sweep removes it (accepted rare path). A transient database error in step 3 is handled like a lost CAS: the new transcribe is stopped and deleted. The retry interval after a failure is the lease length (15 s). Retries after a failure repeat step 1 with the same parity g+1, never g+2. Model additions: `transcribe_generation`, `tm_rotate`, `origin_prev_transcribe_id`, `peer_prev_transcribe_id` (also in the table definition in section 3 and in the migration baseline). The `interpret:speech:<transcribe_id>` start/end values are per transcribe id and are not inherited.
- Duplicate filter: the filter (same customer, reference, language, progressing) would reject the second transcribe of the same owner, so the owner alternates between two system customer ids by generation parity (`IDInterpretManager` even, `IDInterpretManagerRotate` odd). The new transcribe starts first, then the row is updated (new id becomes active, the old id is stored as prev) and the Redis value of the old id switches to `retiring`.
- Redis value of `interpret:transcribe:<id>` is JSON `{session, side(origin|peer), state(active|retiring)}`, written at the same step that stores the id in the row (promotion step 2 or rotation); the call and confbridge keys are written at row creation.
- Overlap rule: let H = start time of the new transcribe + 3 s. A final from the retiring id is processed only if its receive time at transcribe-manager (the `transcribe_speech_ended` event time, the same clock for both ids) is <= H, a final from the new id only if that receive time is > H. The old transcribe is stopped at H + 5 s (its late finals are still handled by this rule until then) and deleted after the stop. An utterance straddling H can lose its beginning in the new stream (documented edge case, at most one utterance per rotation).
- Failure: if starting the new transcribe fails (duplicate filter, the limit of 5 external media per call, provider error), the old transcribe is kept and the rotation is retried every 15 s (lease) until the old one is 290 s old; after that the session ends with reason `failure`. Rotation failures are not counted in the 5-consecutive-utterance-failure counter. The external media budget per call is 5: one snoop for each of the interpretation transcribe, its overlapping successor and the speaking, so a customer's own transcribe, recording, AI summary may also compete; exhaustion is reported as start failure stage `media_limit`.
- Fatal signals (`transcribe_done`, `streaming_stopped`) apply only to the transcribe marked `active`; events of a `retiring` id are ignored. Cleanup stops and deletes the active, the retiring and the prev ids stored in the row.
- Rotation also bounds a silently dead stream to 240 s. The rotation logic is covered by unit tests; the duplicate filter and the external media budget during overlap are checked in the post-deploy call longer than 6 minutes.

Ownership (AC11, privacy): the internal transcribes and speakings are created under a dedicated system customer id (precedent: bin-ai-manager uses `cmcustomer.IDAIManager` for its internal transcribes; this PR adds `IDInterpretManager` and `IDInterpretManagerRotate` in bin-customer-manager models as well-formed 12-digit-group UUIDs; the `IDAIManager` string is malformed and parses to the nil UUID, which must not be copied, and a unit test asserts both ids parse to non-nil and are distinct). The transcribe and speaking duplicate filters are per customer, so a customer's own transcribe or speaking on the same call does not collide, and the internal transcripts and webhooks are not visible to the customer (`GET /transcripts`). The internal transcribes are deleted (with their transcripts) at cleanup; the utterance table is the only copy and follows AC20. Because customer-deleted cascades never reach the system ids, orphan sweep: every 5 minutes one replica (lock `interpret:sweep`) lists progressing transcribes and active speakings of the two system ids that have no `interpret:transcribe:<id>` / speaking mapping and are older than 10 minutes, and stops and deletes them. Internal transcribe events still publish webhook RPCs, which are dropped by webhook-manager because the system customers have no webhook configuration. Other redis keys: `interpret:seen:<transcript_id>`, `interpret:lock:<speaking_id>`, `interpret:playuntil:<speaking_id>`, `interpret:fail:<session_id>`, `interpret:speech:<transcribe_id>`, `interpret:sweep`. The billing-manager reacts to `speaking_started` by `BillingStart(customer)`; for the system ids it must not create noise (checked at implementation: unknown account returns without a failed-event row; if it does not, the speaking of the interpretation uses the real customer id instead and the one-speaking-per-call limitation of AC11 applies).

Latency (AC17): measured PoC final p50 about 2.4 s, summed p95 about 3.6 s (target: p50 within 3 s, p95 ceiling 4 s). Metrics: `interpret_latency_seconds{stage}` with stage `stt_final_to_say` (measured: transcript creation to Say response) and `say_to_play_est`. Endpointing: the Google v1 streaming config has `single_utterance` and `voice_activity_timeout`; changing them is a bin-transcribe-manager change and is a follow-up. A post-deploy p95 above 4 s is reported to the maintainer.

Abuse limit (AC21): at most 10 concurrent active sessions per customer (`INTERPRET_MAX_SESSIONS_PER_CUSTOMER`, a numeric limit, not an on/off flag), counted from the DB. Each session holds 2 STT streams, 2 TTS sessions and an LLM call per utterance; 10 is a starting value to tune from metrics.

Usage (AC15): counters on the session: STT seconds are the session duration times the 2 streams (`tm_start`/`tm_end`; no finer data exists), translate chars in/out, TTS chars, utterance count.

Metrics (AC16): `interpret_session_total{result}`, `interpret_session_active`, `interpret_utterance_total{result}`, `interpret_latency_seconds`, `interpret_echo_dropped_total`, `interpret_store_error_total`.

Self-hosted (AC18): without the translation key the feature behaves as disabled (start error). No change to the install repository; proposal: add the key variable to the install environment of the new service.

## 7. Failure and security notes

- Customer ownership is enforced in api-manager and again in the interpret-manager handlers (customer id in every query).
- Transcript text and translated text are customer content: never logged at info level, never placed in metrics labels.
- All transport DTOs stay in `pkg/listenhandler/models`; handlers take domain values (root CLAUDE.md layering rule).
- Unit tests mock STT, translation, TTS and call-manager; no real calls or cost.

## 8. Verification plan (goals)

1. Unit tests per handler with gomock, table driven; migration structure test; `go test ./...` for every touched service.
2. Regression-style tests: start rules (AC2 matrix), pending promotion, echo filter, queue limit, five-failure end, cleanup idempotency, connect option validation never fails the flow.
3. Real production check after deployment (cannot be done pre-merge): two temporary extensions, session started by API on a connect call, en-US <-> es-ES, volume divisor, utterance events and p95 latency. Reported as unverified in the summary until performed.

## 9. Not done / reported

monorepo-javascript OpenAPI sync (suggest one follow-up), voipbin/voipbin install env, Komodo stack and secret binding (production change), STT endpointing and the ko-KR STT fix (separate tickets), RST docs for the new resource are included in this PR.

## Appendix A. Contracts shared between the changed services

Packages: `bin-interpret-manager/models/interpret` (type `Interpret`, `Status`, `EndReason`, `Options`, `WebhookMessage`, event type constants `interpret_created`, `interpret_ended`, `interpret_deleted`) and `bin-interpret-manager/models/utterance` (type `Utterance`, `WebhookMessage`, event type constants `interpret_utterance_created`, `interpret_utterance_failed`). `interpret.Options` fields: `OriginLanguage`, `PeerLanguage`, `KeepOriginalAudio`, `OriginalAttenuationDB`, `Provider`, `OriginVoiceID`, `PeerVoiceID`.

Queues: request `bin-manager.interpret-manager.request`, subscribe `bin-manager.interpret-manager.subscribe`, event `bin-manager.interpret-manager.event`.

interpret-manager RPC (listenhandler, wire DTOs only under `pkg/listenhandler/models`):

| Method and URI | Body | Result |
|---|---|---|
| POST `/v1/interprets` | customer_id, activeflow_id, call_id, options | `Interpret` (API start: promoted synchronously, returns `progressing`, or an error) |
| POST `/v1/interprets/confbridge` | customer_id, activeflow_id, confbridge_id, origin_call_id, options | `Interpret` (`initiating`; validation failure returns a `failed` row, never an RPC error) |
| GET `/v1/interprets` | list with `filters`, page_size, page_token | list |
| GET `/v1/interprets/{id}` | | `Interpret` |
| POST `/v1/interprets/{id}/stop` | | `Interpret` |
| POST `/v1/interprets/stop` | call_id or confbridge_id | `Interpret` or not found |
| DELETE `/v1/interprets/{id}` | | `Interpret` |
| GET `/v1/interprets/{id}/utterances` | page_size, page_token | list of `Utterance` |

requesthandler (bin-common-handler): `InterpretV1InterpretCreate`, `InterpretV1InterpretCreateForConfbridge`, `InterpretV1InterpretGet`, `InterpretV1InterpretList`, `InterpretV1InterpretStop`, `InterpretV1InterpretStopByCall`, `InterpretV1InterpretStopByConfbridge`, `InterpretV1InterpretDelete`, `InterpretV1UtteranceList`, and `CallV1CallVolumeSet(ctx, callID, rxGain float64)`.

call-manager RPC: `POST /v1/calls/{id}/volume` body `{"rx_gain": <float>}`; sets the channel variable `VOLUME(RX)` (0 restores, positive multiplies, negative divides by |value|). A call that is already hung up returns success. Not part of the public OpenAPI.

flow-manager: connect option fields (json) `interpret_origin_language`, `interpret_peer_language`, `interpret_keep_original_audio`, `interpret_original_attenuation_db`, `interpret_provider`, `interpret_origin_voice_id`, `interpret_peer_voice_id`; actions `interpret_start` (option fields without the prefix: `origin_language`, `peer_language`, `keep_original_audio`, `original_attenuation_db`, `provider`, `origin_voice_id`, `peer_voice_id`) and `interpret_stop` (no option).

api-manager (top-level resources, admin and manager permission): `POST /interprets`, `GET /interprets`, `GET /interprets/{id}`, `POST /interprets/{id}/stop`, `DELETE /interprets/{id}`, `GET /interprets/{id}/utterances`.
