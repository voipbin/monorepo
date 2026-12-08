# bin-interpret-manager

Real-time voice interpretation for two party calls. A session listens to what each party of a connected call says (speech to text), translates every final sentence, and speaks the translation to the other party only (text to speech). A session is created through the API, by the `connect` options of a flow, or by the `interpret_start` flow action.

## Key Concepts

- **Session** (`interpret_interprets`): one interpretation of one requested leg (`call_id`) of a connect confbridge. `peer_call_id` is the other leg and is only read. Status: `initiating`, `starting`, `progressing`, `ending`, `ended`, `failed`.
- **Direction**: `out` (default) the peer hears the leg interpreted, `in` the leg hears the peer interpreted, `both` both. `voice_id` is the voice the leg hears, `peer_voice_id` the voice the peer hears. A `both` session uses two slots of the concurrent session limit. Only the requested leg is touched: the in flow reads the join channel of the leg and plays on the leg, the peer call is never a media target.
- **Voice flow**: speaker call to listener call. One session interprets a flow at a time (`ALREADY_INTERPRETING`).
- **Utterance** (`interpret_utterances`): one translated sentence of a session, with the speaker call, the listener call, the text and the times.
- **Languages**: `en-US`, `en-GB`, `es-ES`, `fr-FR`, `de-DE`, `it-IT`, `pt-BR`, `ja-JP`, `ko-KR`, `zh-CN`.
- **Events**: `interpret_created`, `interpret_ended`, `interpret_deleted`, `interpret_utterance_created`, `interpret_utterance_failed`.

## Status

The domain models, the database and cache layers, the configuration and the daemon skeleton are in place. The orchestration, the RPC endpoints and the event handling follow. The design is `docs/plans/2026-12-04-voip-1747-realtime-voice-interpretation-design.md`.

## Dependencies

- **MySQL**: `interpret_interprets`, `interpret_utterances` (owned by this service, migrated at startup)
- **Redis**: helper keys of the session state
- **RabbitMQ**: listen queue `bin-manager.interpret-manager.request`
- **Translation API**: `GOOGLE_API_KEY` (not used until the orchestration is added)

## Local Development

```bash
cd bin-interpret-manager
go build -o ./bin/ ./cmd/...
go test ./...
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m
```
