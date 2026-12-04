# bin-interpret-manager Domain

## Domain Entities

### Interpret
One interpretation session of one connect confbridge. Table `interpret_interprets`.

Fields:
- `id`, `customer_id` - identity
- `activeflow_id`, `confbridge_id`, `origin_call_id`, `peer_call_id` - the flow, the confbridge and the two calls. `origin` is the call that was given (or executed) the connect, `peer` its connected counterpart (raw facts, not source and destination)
- `origin_language`, `peer_language` - BCP-47 language spoken on each call
- `keep_original_audio`, `attenuation_db` (JSON `original_attenuation_db`) - keep the original voice audible, attenuated by this many dB, instead of silencing it
- `provider`, `origin_voice_id`, `peer_voice_id` - TTS provider and the voice each side hears
- `status` - `initiating`, `starting`, `progressing`, `ending`, `ended`, `failed`
- `end_reason` - `api_stop`, `flow_stop`, `call_hangup`, `structure_changed`, `failure`, `start_failed`
- `error_message` - internal detail, never part of the webhook message
- `origin_transcribe_id`, `peer_transcribe_id`, `origin_speaking_id`, `peer_speaking_id`, `origin_speaking_pod_id`, `peer_speaking_pod_id` - the internal media sessions (speak requests are pod addressed). Internal, not part of the webhook message
- `transcribe_generation`, `tm_rotate`, `origin_prev_transcribe_id`, `peer_prev_transcribe_id` - transcribe rotation (make-before-break). Internal
- `utterance_count`, `translate_in_chars`, `translate_out_chars`, `tts_chars` - usage counters
- `tm_start`, `tm_end`, `tm_create`, `tm_update`, `tm_delete` - lifecycle. `tm_delete` is NULL while active. `tm_update` is also the heartbeat that the reaper looks at

### Utterance
One translated sentence. Table `interpret_utterances`.

Fields:
- `id`, `customer_id`, `interpret_id`
- `speaker_call_id`, `listener_call_id` - the call the words came from and the call that heard the translation
- `speaker_language`, `listener_language`
- `speech_text`, `translated_text` - customer content
- `tm_speech_start`, `tm_speech_end` - receive times at the transcribe service (best effort, null when not seen)
- `tm_play_start_est` - estimated playback start
- `latency_ms` - from the final transcript to the say response
- `tm_create`, `tm_delete`

### Options
The settings given by the API, the connect option and the `interpret_start` action: `origin_language`, `peer_language`, `keep_original_audio`, `original_attenuation_db`, `provider`, `origin_voice_id`, `peer_voice_id`. This is a contract with `bin-flow-manager` and `bin-api-manager`.

## Key Business Rules

- **Compare-and-set transitions.** A status change is one `UPDATE ... WHERE status IN (<from>)`. The caller that changed the row owns the step; the others do nothing.
- **Soft delete cascades.** Deleting a session soft deletes its utterances in one transaction.
- **Active session limit.** `INTERPRET_MAX_SESSIONS_PER_CUSTOMER` (default 10) counts the sessions in `initiating`, `starting`, `progressing` or `ending` that are not deleted.
- **Languages.** The two languages of a session must be supported and different (`models/language`).
- **Rotation.** A progressing session rotates its transcribes every 240 seconds: `InterpretRotateLease` claims it, `InterpretRotateCommit` publishes the new transcribe only while the session is still `progressing` at the generation that the caller read.
