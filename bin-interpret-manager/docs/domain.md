# bin-interpret-manager Domain

## Domain Entities

### Interpret
One interpretation session of one call. A two party connect has up to two sessions, one per speaking call. Table `interpret_interprets`.

Fields:
- `id`, `customer_id` - identity
- `activeflow_id`, `confbridge_id`, `call_id`, `peer_call_id` - the flow, the confbridge, the session call and the other call of the connect. `call_id` is the only call the session touches (media, volume). It is NULL while a peer session of a connect waits to be bound to the call that answers. `peer_call_id` is a read-only reference and the key of the echo cache, never the target of a media operation
- `language`, `peer_language` - BCP-47 language spoken on the session call, and the language the peer hears
- `keep_original_audio`, `attenuation_db` (JSON `original_attenuation_db`) - keep the original voice audible, attenuated by this many dB, instead of silencing it
- `provider`, `peer_voice_id` - TTS provider (`elevenlabs`, `gcp`, `aws`, `piper`) and the voice the peer hears (spoken in `peer_language`, used by the out flow). The stored provider is the requested value. At the start of a flow (`startFlowMedia`) an empty provider with an empty voice and an English or Spanish listener language is sent as `piper` (`flow.ttsProvider`)
- `voice_id` - the voice the session call hears (spoken in `language`, used by the in flow)
- `direction` - `in`, `out` or `both`, relative to the session call. `out`: the peer hears the call interpreted (the first behavior). `in`: the call hears the peer interpreted. `both`: both flows. An empty value (a row of the previous image) is `out`; a new row always stores the value
- `stt_provider` - STT provider of the transcribe (`gcp`, `aws`, `moonshine`; empty is the transcribe-manager default order). It is passed to every transcribe start of the session, including the rotation start (`reaper.go`), so it is kept after a rotation
- `status` - `initiating`, `starting`, `progressing`, `ending`, `ended`, `failed`
- `end_reason` - `api_stop`, `flow_stop`, `call_hangup`, `structure_changed`, `failure`, `start_failed`
- `error_message` - internal detail, never part of the webhook message
- `transcribe_id`, `speaking_id`, `speaking_pod_id` - the internal media session of the out flow (speak requests are pod addressed). Internal, not part of the webhook message
- `transcribe_generation`, `tm_rotate`, `prev_transcribe_id` - transcribe rotation (make-before-break) of the out flow. Internal
- `in_transcribe_id`, `in_prev_transcribe_id`, `in_speaking_id`, `in_speaking_pod_id`, `in_transcribe_generation`, `in_tm_rotate` - the same fields of the in flow. A row without an in flow leaves them empty and a row without an out flow leaves the out fields empty (an in row must not be rotated as out). Internal
- `utterance_count`, `translate_in_chars`, `translate_out_chars`, `tts_chars` - usage counters
- `tm_start`, `tm_end`, `tm_create`, `tm_update`, `tm_delete` - lifecycle. `tm_delete` is NULL while active. `tm_update` is also the heartbeat that the reaper looks at

The webhook message exposes `call_id`, `peer_call_id`, `language`, `peer_language`, `peer_voice_id`, `voice_id` and `direction` (no media ids, pod ids, rotation fields or error message).

Legacy columns: `origin_call_id`, `origin_language`, `origin_voice_id`, `origin_transcribe_id`, `peer_transcribe_id`, `origin_speaking_id`, `peer_speaking_id`, `origin_speaking_pod_id`, `peer_speaking_pod_id`, `origin_prev_transcribe_id`, `peer_prev_transcribe_id` still exist in the table from the pair model. They are neither read nor written and are dropped in a later change. A row of the pair model has `call_id` NULL, a filled `origin_call_id` and `peer_call_id`, and a NULL `language`, so the `language IS NOT NULL` condition keeps it from being matched as an unbound peer row.

Unbound peer row: `status = initiating AND call_id IS NULL AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL` (soft deleted rows are excluded). The hangup lookup (`InterpretListUnboundByPeerCall`), the bind retry (`InterpretListUnbound`) and the tests use this one condition. `InterpretBindCall` sets `call_id` with a compare-and-set (`WHERE id = ? AND call_id IS NULL AND status = 'initiating' AND tm_delete IS NULL`) and reports whether the caller won.

### Utterance
One translated sentence. Table `interpret_utterances`. For the out flow `speaker_call_id` is the session call and `listener_call_id` is `peer_call_id`, for the in flow the opposite (the peer speaks, the session call hears the translation).

Fields:
- `id`, `customer_id`, `interpret_id`
- `speaker_call_id`, `listener_call_id` - the call the words came from and the call that heard the translation
- `speaker_language`, `listener_language`
- `speech_text`, `translated_text` - customer content
- `tm_speech_start`, `tm_speech_end` - receive times at the transcribe service (best effort, null when not seen)
- `tm_play_start_est` - estimated playback start
- `latency_ms` - from the final transcript to the say response
- `tm_create`, `tm_delete`

The `interpret_utterance_failed` event carries the stage and an `error` class (a provider status enum such as `NOT_FOUND`, never the provider message, the text or a key).

### Options
The settings given by the API, the connect option and the `interpret_start` action: `language`, `peer_language`, `keep_original_audio`, `original_attenuation_db`, `provider`, `stt_provider`, `peer_voice_id`, `voice_id`, `direction`. The options describe one session. `direction` is `in`, `out` or `both` (empty is `out`, anything else is `INVALID_DIRECTION`). A voice that the direction does not use is `INVALID_VOICE` (`peer_voice_id` for `in`, `voice_id` for `out`); the voice names of the `gcp` provider must start with the language that they are spoken in (`voice_id` with `language`, `peer_voice_id` with `peer_language`). This is a contract with `bin-flow-manager` and `bin-api-manager`.

## Key Business Rules

- **Compare-and-set transitions.** A status change is one `UPDATE ... WHERE status IN (<from>)`. The caller that changed the row owns the step; the others do nothing.
- **Soft delete cascades.** Deleting a session soft deletes its utterances in one transaction.
- **One call, one session.** A session touches only its own call. At most one active session exists per `call_id` (the cache key `interpret:call:<call id>` is reserved first and the holder equal to the session id is allowed).
- **Active session limit.** `INTERPRET_MAX_SESSIONS_PER_CUSTOMER` (default 20) counts the slots of the sessions in `initiating`, `starting`, `progressing` or `ending` that are not deleted. A `both` session uses two slots, any other session one (`InterpretCountActiveByCustomer` sums `COALESCE(SUM(CASE WHEN direction = 'both' THEN 2 ELSE 1 END), 0)`). The count and the insert are not atomic, so a weight of two widens the possible overshoot.
- **One interpretation per voice flow.** A flow (speaker call to listener call) is interpreted by one session at a time, on top of the call key. A conflict is `ALREADY_INTERPRETING`. See "Leg scoped direction" in the architecture document.
- **Languages.** The two languages of a session must be supported and different (`models/language`).
- **Rotation.** A progressing session rotates its one transcribe every 240 seconds: `InterpretRotateLease` claims it, `InterpretRotateCommit` publishes the new transcribe only while the session is still `progressing` at the generation that the caller read.

Rolling deploy: a replica of the previous image reads only the string key `interpret:confbridge:<id>`, so it never receives the events of a new-model session. The events of a new session are handled by new replicas only. An automatic end that was missed is handled again by the reaper.
