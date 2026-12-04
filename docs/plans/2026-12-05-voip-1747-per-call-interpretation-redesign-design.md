# VOIP-1747 Redesign: per-call speaker-side interpretation (design)

Supersedes the pair-session parts of `2026-12-04-voip-1747-realtime-voice-interpretation-design.md` (sections 3, 4, 5, 6 and the AC mapping). Everything not named here stays as in that document.

## 1. Ticket review result (first section)

Verdict: valid, with corrections.

- Valid: one session drives two calls (`pkg/interprethandler/create.go` `start()` calls TranscribeStart, TTSV1SpeakingCreate and CallV1CallVolumeSet for both the origin and the peer call; `end.go`, `reaper.go` and `event.go` also set or restore the volume of both calls). The join leg is a PJSIP leg that is a member of the call bridge (`bin-call-manager/pkg/confbridgehandler/join.go`, `callhandler/start.go` `startContextJoinCall`). The default translation model is `gemini-2.5-flash-lite` in `internal/config/config.go`, `komodo/docker-compose.yml` and `docs/operations.md`; bin-ai-manager defaults to `gemini-3.8-flash`.
- Correction 1: the cause of the 404 is not provable from code. `translatehandler` drops the response body of a failed request by design, so only the status is known. This design records a provider status enum (see 6.3). Whether the key in use serves `gemini-3.8-flash` was not verified at design time (the key is not readable from the developer environment); it is verified after deploy before the feature is called working.
- Correction 2: the websocket duplicate delivery is outside the interpret code until proven otherwise; see 6.4.
- Usage history: none by customers (checked read-only before this design). The public API and the Flow fields are therefore replaced without a compatibility layer.

Measured facts that gate the design (local Asterisk 24.0.0, loopback SIP join leg, no cost). Method: two call bridges, one conf bridge (type mixing, two members), the call side leg is originated over loopback SIP to a second SIP transport of the same Asterisk and put into the call bridge, its incoming leg is put into the conf bridge. Speaker A plays 440 Hz continuously, speaker B plays 1000 Hz continuously, the injected voice is 880 Hz played through a snoop with whisper out on A's join leg. Levels are Goertzel magnitudes per second of channel recordings (a full level tone reads about 2000).

| Item | Result |
|---|---|
| Whisper-out snoop on the call-side join leg reaches the other party through the conf bridge | yes (880 Hz about 1000 at B) |
| The speaker does not hear its own injected audio, and does hear the other party (positive control) | yes (A hears 1000 Hz at about 2000, 880 Hz and 440 Hz at 0 to 9) |
| `VOLUME(RX) = -10` (integer divisor, the form the platform uses) on A's call channel reduces A's original voice that reaches B | yes (440 Hz 2007 -> 200, exactly one tenth), the injected 880 Hz stays about 1000 |
| A spy on A's channel (STT, recording In) sees the audio before the attenuation | yes (440 Hz stays about 4000 in the spy recording) |
| B's call recording Out (spy out on B's channel) holds the injected voice and the attenuated original | yes |
| The two member conf bridge (type mixing) runs as `simple_bridge`; audio hooks on the join leg are still processed | yes |
| The snoop on the join leg is destroyed with the join leg | yes (rejoin needs a new snoop) |

Limits of the measurement: both Asterisk roles run in one process locally (production uses a call side and a conf side Asterisk), the injected source is a fixed tone (no codec change, no jitter, no real TTS frame timing), the recordings are spy recordings and not the recording service output, and nothing was run on the production Asterisk. The final check on the production topology and with real TTS audio belongs to the verification after deploy and to the media review of this change.

## 2. Principle and scope

One session is one call. A session touches only its own call: its call channel (spy in for STT, VOLUME RX), its call bridge membership, and the join channel of its own call (whisper out). It never creates, snoops, records, or sets volume on a channel, bridge or recording of the peer call. The only cross-call interaction is data: the echo cache key of the peer call (R2).

```
A --1--> Call Bridge(A) --3--> Conf Bridge
   spy(A channel, in)  -> STT(language A) -> translate -> TTS(peer_language)
   VOLUME(RX) of A channel (after the spy)
   whisper out on A's join channel (call side)  -> Conf Bridge
```

## 3. Data model (non-destructive expand; the contract step is a later change)

Only `ADD COLUMN` and `CREATE INDEX`, each statement in its own migration file with `ALGORITHM=INPLACE, LOCK=NONE`: `000002_..add_call_id`, `000003_..add_language`, `000004_..add_transcribe_id`, `000005_..add_prev_transcribe_id`, `000006_..add_speaking_id`, `000007_..add_speaking_pod_id`, `000008_..add_call_id_index` (exact names follow the file naming rule). No drop, rename, type change, default change or data rewrite, so there is no `[DESTRUCTIVE]` marker.

`interpret_interprets` new nullable columns: `call_id` (the session call; NULL while a peer session waits to be bound, see 5), `language` (language spoken on the call), `transcribe_id`, `prev_transcribe_id`, `speaking_id`, `speaking_pod_id`. Index on `call_id`.

Reused with the meaning that fits a per-call session: `peer_call_id` (the other call of the connect, read-only reference, see 3.1; when it is filled: an origin row sets it at promotion, a peer row of a connect has it from creation (the origin call id) and it is not recomputed at the bind, a row created by the API has the other call of the confbridge from creation; no code assumes a non-null `peer_call_id` means promoted), `peer_language` (language the peer hears), `peer_voice_id` (voice the peer hears, spoken in `peer_language`), `confbridge_id`, `activeflow_id`, `keep_original_audio`, `attenuation_db`, `provider`, status and counter columns, `tm_rotate`, `transcribe_generation`.

Legacy columns that are no longer written or read: `origin_call_id`, `origin_language`, `origin_voice_id`, `origin_transcribe_id`, `peer_transcribe_id`, `origin_speaking_id`, `peer_speaking_id`, `origin_speaking_pod_id`, `peer_speaking_pod_id`, `origin_prev_transcribe_id`, `peer_prev_transcribe_id`. They stay for the contract step. Rows of the old pair model have `call_id` NULL and are terminal in practice; list and get tolerate them.

`interpret_utterances` is unchanged (`speaker_call_id` = the session call, `listener_call_id` = `peer_call_id`).

Impact analysis:
- Destructive operations: none (no DROP, TRUNCATE, data-changing statements, type narrowing, default change, rename, new NOT NULL, UNIQUE, FK or CHECK, enum removal, NOT NULL without default).
- Rolling deploy: the previous image reads the table with the explicit field list of its struct and ignores extra columns; a new column is never required by an INSERT of the previous image. The reverse is not clean: a previous-image pod that finds a row of the new model treats it as a call it cannot find (its reconcile reads `origin_call_id`) and may end it, and its cleanup restores the volume of `peer_call_id` only. During the rolling window (two replicas) a new-model session created on a new pod can therefore be ended by an old pod, and the original voice of its call may stay lowered until the call ends. Accepted: the feature has no customer usage, the window is short, and no sessions exist across the deploy. A previous-image pod reads only the string key `interpret:confbridge:<id>`, so it never receives the events of a new-model session at all: the event handling of a new session happens on new pods only (an automatic end that was missed this way is handled again by the reaper once the pod is replaced).
- Lock and duration: the production table holds a handful of rows (read-only count), so an online `ADD COLUMN` completes immediately.
- Rollback: revert and redeploy the previous code; it works on the expanded schema. The down files drop the added columns and the index and carry the `-- DOWN-LOSSY:` marker line.
- Data loss: none on upgrade; down drops values of the new columns.

### 3.1 Media isolation rule (code level)

Every media operation of a session uses `call_id` only: transcribe start and stop, speaking create and delete, `CallV1CallVolumeSet` (start, end, reaper reconcile, failure cleanup, rotation). `peer_call_id` is used for exactly two things: a structure check (reading the call or the confbridge) and the echo cache key. Places to change in the current code: `create.go` (start volume, speaking, transcribe loops), `end.go` (restore loop), `reaper.go` (`reconcileOne`, the restore and stuck cleanup loops), `event.go` (call hangup and structure handling), `utterance.go`, `main.go` helper functions. A test with a strict mock request handler asserts that no request names the peer call id except the permitted reads.

## 4. Public contract

Option type shared by flow-manager, api-manager and common-handler (`bin-interpret-manager/models/interpret.Options`): `Language`, `PeerLanguage`, `KeepOriginalAudio`, `OriginalAttenuationDB`, `Provider`, `PeerVoiceID`. The origin side fields are removed.

Session API (api-manager, top level, admin or manager permission, customer ownership checks as before):
- `POST /interprets` `{call_id, language, peer_language, keep_original_audio, original_attenuation_db, provider, peer_voice_id}` starts the session of one call. `language` is spoken on `call_id`, `peer_language` is what the peer hears. Rejected: unknown or foreign call, call not progressing, call not in a two party connect confbridge, unsupported language, `language == peer_language`, an active session already exists for the call, provider or key unavailable, invalid voice, concurrent limit reached.
- `GET /interprets` (filter `call_id` replaces `origin_call_id`), `GET /interprets/{id}`, `POST /interprets/{id}/stop`, `DELETE /interprets/{id}`, `GET /interprets/{id}/utterances`; resource fields `call_id`, `peer_call_id`, `language`, `peer_language`, `peer_voice_id`. `origin_call_id`, `origin_language`, `origin_voice_id` are removed.
- Events and webhooks keep their types; the utterance event fields are unchanged except the new `error` of the failed event (6.3).

Flow connect option mapping (flat fields keep their names, plus one new field `interpret_speakers`: `both` default, `origin`, `peer`; an unknown value is a start failure):

| connect field | origin session (speaker = the call that runs connect) | peer session (speaker = the connected call) |
|---|---|---|
| `interpret_origin_language` | `Language` | `PeerLanguage` |
| `interpret_peer_language` | `PeerLanguage` | `Language` |
| `interpret_origin_voice_id` | not used | `PeerVoiceID` (what the origin hears) |
| `interpret_peer_voice_id` | `PeerVoiceID` (what the peer hears) | not used |
| `interpret_keep_original_audio`, `interpret_original_attenuation_db`, `interpret_provider` | same value | same value |

`interpret_speakers = origin` creates only the origin session, `peer` only the peer session, `both` both (R1). Both language fields empty: nothing happens. One language only, an unsupported language, same languages or an unknown speakers value: connect proceeds and failed session rows with `interpret_ended` (`start_failed`) are produced, as before.

`interpret_start` (non-blocking): options `language`, `peer_language`, `keep_original_audio`, `original_attenuation_db`, `provider`, `peer_voice_id`; it acts on the call of the activeflow only. `interpret_stop` stops the session of that call only (AC23). Both old origin/peer option names are removed.

RPC (common-handler requesthandler, interpret-manager listen):
- `InterpretV1InterpretCreate(customerID, activeflowID, callID, opts)`: one session for the call (API and `interpret_start`).
- `InterpretV1InterpretCreateForConfbridge(customerID, activeflowID, confbridgeID, originCallID, originOpts, peerOpts)`: either options pointer may be nil (that side has no session); returns the created rows (`[]*Interpret`). The origin row has `call_id = originCallID`; the peer row has `call_id` NULL and is bound later (5). Both rows carry the activeflow of the connect.
- `InterpretV1InterpretStopByCall(callID)` stops the session of that call. `InterpretV1InterpretStopByConfbridge(confbridgeID)` stops every active session of the confbridge and returns the list.
- `peer_call_id` stays a field of the row. The language pair of two sessions is not validated against each other.

Language pair mismatch (one side `peer_language` differs from the other side `language`): not rejected; each session runs as configured and the echo suppression of 6.5 does not match across the pair. No warning event: the connect option always builds a matching pair and the API path is an explicit per-call choice; a warning log line at promotion records it.

## 5. Session start, promotion and reservation

- API and `interpret_start`: resolve the call; require status `progressing`, confbridge `TypeConnect` with status `progressing` and exactly two distinct joined calls of the same customer; `peer_call_id` is the other call. One active session per `call_id`.
- Reservation is per call, not per confbridge: the single confbridge reservation (`ConfbridgeSessionAcquire`) and the reservation of the peer call by the origin session (the call key loop of `create.go`) are removed. Each session reserves only its own call key, in the existing pattern "reserve first, holder equal to the session id is allowed" (`interpret:call:<call_id>`). A duplicate on the call is `ALREADY_INTERPRETING`.
- Event routing: a new Redis key `interpret:confbridge_set:<id>` holds the set of the session ids of that confbridge (a new cache primitive adds a member and refreshes the expiry together; call sites: `create.go` acquire and refresh, `end.go` release, `reaper.go` recovery re-add, `event.go` `sessionByConfbridge`, `crud.go` `StopByConfbridge`, the cachehandler interface and its mock), so an event still costs one cache read. The old string key `interpret:confbridge:<id>` is no longer written or read, which avoids a type clash between old and new pods during a rolling deploy. Each event is applied to every session of the set (`sessionByConfbridge` returns a list). The database list of active sessions by `confbridge_id` (new dbhandler query, uses the existing index) is used by the reaper and the bind retry only.
- connect option: flow-manager calls `InterpretV1InterpretCreateForConfbridge` right after the confbridge is created (existing code path, best effort, 2 second timeout, errors ignored). interpret-manager inserts the origin row (`call_id` known) and, when a peer side exists, a peer row in `initiating` with `call_id` NULL and `peer_call_id` set to the origin call id (a raw fact known at creation; it is what the bind excludes and what the hangup rule below looks up, so both work when `interpret_speakers` is `peer` and no origin row exists). If the origin insert fails nothing is created; if the peer insert fails the origin session continues and the failure is logged. The limit check is `count + rows to create <= limit` (same non atomic count then insert as today).
- Lazy bind of the peer row (the answering call is not known at creation: a connect with several destinations becomes a groupcall and a destination without a registered contact is a push ring). "Unbound peer row" means `status = initiating AND call_id IS NULL AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL` (the hangup query, the bind retry and the reaper use the same condition, pinned by a golden SQL test and a database test, so rows of the old pair model are never matched: they have `call_id` NULL and a filled `peer_call_id` and `origin_call_id` but a NULL `language`, while a new peer row always has a `language`; soft deleted rows are excluded, and the bind compare-and-set also requires `tm_delete IS NULL`). A bind is attempted (a) right after the rows are inserted, against the calls currently joined to the confbridge (an event that arrived before the row existed is not lost), (b) on every `call_progressing` and `confbridge_joined` event of the confbridge, and (c) on every reaper pass over `initiating` rows. Condition: `peer_call_id` is one of the two joined calls and `progressing`, the bound call is the other one, same customer as the row, `progressing`, joined to the confbridge that has exactly two joined calls. Order: reserve the call key (a failure ends the peer row with `start_failed`), then compare-and-set `call_id` where `call_id IS NULL AND status = initiating`, then promote. Losing the compare-and-set (another event bound it first, or the row has ended meanwhile) is a no-op and not a failure, and the key just reserved is released (`CallSessionRelease`) unless the winner is this same row id. A crash between the reservation and the compare-and-set leaves a key that expires by its TTL; the reaper re-acquires reservations from the `call_id` column.
- `initiating -> starting -> progressing` keeps the existing rules per session. The two sessions of one connect have no media interaction and promote independently. An origin session whose peer never answers and a peer row that is never bound expire with the existing 120 second rule.
- End rules: call hangup ends the session whose `call_id` is that call, and ends the unbound peer rows whose `peer_call_id` is that call (a new dbhandler query; the call itself is not used to find the confbridge because a call forgets its confbridge when it leaves). The structure rule keeps the existing guard: while a session is `initiating`, joins and leaves of the confbridge are ignored for ending purposes (early media and ringing legs of a multi destination connect come and go before the answer) and a leave only triggers a bind retry. `confbridge_terminated` ends every active session of the confbridge in any state, including `initiating` and unbound rows (as the current code does). For a `starting` or `progressing` session a leave of its own call or of its `peer_call_id` ends that session with `structure_changed` (as today; AC3: the connect is no longer a two party call; the rule decides when a session ends and performs no media operation on the other call; both sessions of the confbridge end by the same event because it applies to each). A third call joining is not an end trigger, as today (it only affects promotion, which needs exactly two joined calls); this limit is listed in section 10. A transfer or a rejoin removes the join leg, which destroys the whisper snoop, so the session ends and is not reattached.
- The hangup query runs for every call hangup of the platform (it is not behind the session lookup, because with `interpret_speakers = peer` no session has the origin call); it uses the existing `peer_call_id` index and is noted in `docs/operations.md`. If a promotion fails right after a bind (the origin hung up in between), the row ends with `start_failed` at once, otherwise at the 120 second expiry.
- The confbridge set key keeps the same expiry refresh sites as today's string key (acquire and reaper recovery), and members are removed individually at end.
- Partial result: the two sessions of one connect are independent in start and in failure (a failed one does not end the other, each publishes its own events); only the structure rule above ends both.

## 6. Media and processing

### 6.1 Per-session media (own call only)
1. STT: `TranscribeV1TranscribeStart(reference call = call_id, language, direction in)`. One transcribe per session; rotation (make-before-break) works on that one transcribe with the existing generation and lease.
2. TTS: `TTSV1SpeakingCreate(reference_type = call_join, reference_id = call_id, language = peer_language, voice = peer_voice_id, direction outgoing)`.
3. Original voice: `CallV1CallVolumeSet(call_id, gain)` after the spy and the speaking exist (fail closed, as now), restored at end for `call_id` only.

### 6.2 call-manager and tts-manager (join leg injection)
- `externalmedia.ReferenceTypeCallJoin = "call_join"` and `tts streaming ReferenceTypeCallJoin = "call_join"`; `reference_id` is the call id. These are internal constants used over RPC by interpret-manager only. The public OpenAPI enums and the api-manager speaking and external media handlers stay unchanged, so no public path can create a `call_join` media. A `call_join` speaking is owned by the interpret-manager service identity, not by the customer, so it does not appear in the customer's speaking list; the speaking RST notes that the value is platform created.
- call-manager `startReferenceTypeCallJoin`: read the call (must be `progressing` and have a bridge), list its join channel with the database `ChannelList` (filters `type = join`, `bridge_id = <call bridge id>`, `deleted = false`, page size at least 2 so that several matches are detected; exposed to the external media handler through a small `channelHandler` method). None or more than one is an error. Create the snoop channel on that channel with spy none and whisper out in its own mixing bridge and start the external media in that bridge with `direction_listen = none`, `direction_speak = out`, as the existing snoop path does. The external media is recorded with reference type `call_join` and the call id; stop and cleanup are by external media id through the existing snoop cleanup (`ari_channel.go`). The `call.ExternalMediaIDs` list is not involved because tts-manager uses the external media RPC directly. No channel, bridge or recording of any other call is touched.
- Known limit, unchanged by this change: the external media cache key is `external_media:reference_id:<id>`, so the speech-to-text external media and the `call_join` one of the same call share the reference key and a lookup by reference id returns one of them. Both sides stop by external media id.
- No join channel (the call is not in a confbridge) is a clear error, so the session start fails cleanly.
- tts-manager: the real change is the new reference type constant. Validation, de-duplication (`customer, type, id`) and the pass-through to `CallV1ExternalMediaStart` are already type agnostic; because the type differs from `call`, a `call_join` speaking does not collide with a user speaking on the same call.

### 6.3 Translation model and error recording
- `DefaultTranslateModel`, the deployment definition and `docs/operations.md`: `gemini-3.8-flash`.
- The request adds `reasoning_effort: "none"` as bin-ai-manager does for the same model (same provider endpoint), so the thinking time is not added to the latency; the request timeout stays 6 seconds. If the model or the field is rejected the status is recorded (below); this is the first thing the verification after deploy looks at. Latency (AC17) is re-measured there; this change does not claim it.
- A failed translation records the HTTP status and the provider `error.status` enum (for example `NOT_FOUND`, accepted only when it matches `^[A-Z_]{1,40}$`), never the provider message text, never the request text, never the key. Customer-visible places get this class only: a new `error` field of `interpret_utterance_failed` (WebhookMessage, OpenAPI and RST change together; stage `translate`) and, when consecutive failures end the session, `error_message` with the last stage and class. The provider message is not logged either (it may quote the input).

### 6.4 Websocket event duplicates
To be established by reading and reproducing in the implementation step, starting from the subscription topics of the session id and of the customer scope in the api-manager websocket path and the `notifyhandler` topic publish. Rule: fix in this change only when the cause is in the interpret events or their subscription address; otherwise report it without changing other services.

### 6.5 Echo suppression (R2)
Already the behavior of the code: the recognized sentence is checked against the cache key of the speaker call (`utterance.go` read) and each translation is recorded in the key of the listener call (write). With one call per session the listener is `peer_call_id`. The change is the constraint and its test: a session reads only its own call key and writes only the `peer_call_id` key.

## 7. Failure, limits and usage

- Utterance failures: skip the utterance, publish the failed event with the stage (stt, translate, tts, queue), keep the session (AC12). Five consecutive failures end the session with `failure`, restore the session call's volume, publish `interpret_ended` (AC13).
- Concurrent limit: sessions are per call, a two party connect uses two. The built-in default of 10 and the value in the deployment definition (`INTERPRET_MAX_SESSIONS_PER_CUSTOMER`) both become 20 so the number of interpreted conversations stays the same; the setting still overrides the default, and `initiating` rows count.
- Usage counters per session are unchanged.
- Reaper, rotation and lease queries stay keyed on the session; the reaper's call lookup and volume restore use `call_id` only (3.1), and the reaper retries the bind of unbound peer rows (5).
- Version mix during deploy: the contracts (`Options`, `CreateForConfbridge`) change in one PR for all services; a flow-manager of the previous version calling a new interpret-manager (or the reverse) fails the best effort call, connect proceeds, and a failed start row may be produced. Accepted for the same reason as in 3 (no customer usage).

## 8. Acceptance mapping (redesign v3 section 4)

AC1, AC2, AC4, AC23: sections 4 and 5. AC3: the redesign analysis words it as ending only the own call's session; this design ends the sessions of the confbridge that are no longer part of a two party connect, as a lifecycle rule without any media operation on the other call (section 5, an intended difference). The structure end rule is otherwise the current behavior (own or peer call leaves, terminated ends all). AC12 to AC14: sections 5 and 7. AC5, AC22: section 4 (flow). AC6, AC19: per speaker utterance record, unchanged shape. AC7, AC8: 6.1 item 3 and the measurement table. AC9, AC9-1: queue per session unchanged, echo 6.5. AC10: the redesign analysis proposes accepting that a call recording keeps its own original voice at In and the peer's interpretation voice at Out while the peer's original voice stays in the peer's recording and in the stored utterance text; this is not decided by this change and stays flagged for confirmation (the implementation does not depend on it). AC11: unchanged exclusions. AC15, AC16: per session counters and metrics. AC17: re-measured after deploy. AC18, AC20, AC21: unchanged apart from the limit in section 7. AC24: `peer_voice_id` and the connect voice fields.

## 9. Test and verification plan (goals)

- Unit tests for every changed function; the media isolation test of 3.1; reservation, lazy bind (a groupcall answer by a different call, a bind failure, the event arriving before the row, two events racing, a call of another customer, a confbridge with three calls), events routed to two sessions of one confbridge, the structure rule (including the early media multi destination connect where a losing leg leaves while the sessions are `initiating`, and a third call joining), the interleaving of an end and a bind (no leaked call key), the hangup of the origin ending the unbound peer row (also with `interpret_speakers = peer`, where no origin row exists), `confbridge_terminated` ending `initiating` and unbound rows, a peer row never binding to the call in its `peer_call_id`, stop by confbridge returning a list, the reaper bind retry, and that `ADD COLUMN ... ALGORITHM=INPLACE, LOCK=NONE` statements pass the migration structure check and the scratch runs on both engines.
- call-manager: join channel lookup (zero, one, several, deleted), stop and cleanup, `call_join` rejection for a call without a confbridge.
- tts-manager: the new reference type passes through.
- Migrations: upgrade, downgrade, upgrade on scratch MariaDB 12.3 and MySQL 8.0, the existing normalized dump comparison, and a check on a database that already holds rows.
- OpenAPI, api-manager, docsdev and the flow option registry change together; docsdev is rebuilt clean.
- Real execution: the local Asterisk experiment (section 1); the production topology check is left to the verification after deploy.

## 10. Not done or reported

- The key answer for `gemini-3.8-flash` is not verified at design time (1, 6.3).
- Dropping the legacy columns is a later change.
- The final production topology audio check and the latency re-measure belong to the verification after deploy.
- AC10 confirmation is open (8).
- A third call joining a two party connect does not end the sessions (as today); the structure rule only reacts to leaves and termination.
