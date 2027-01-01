# bin-tts-manager Dependencies

## Upstream Service Dependencies

Modules that the code imports directly. RPC calls go only to `bin-call-manager`, `bin-flow-manager` and the per-pod queue of another replica:

| Service | Purpose |
|---------|---------|
| `bin-common-handler` | Shared models (identity, outline), sockhandler, requesthandler, notifyhandler |
| `bin-call-manager` | External media models for streaming setup (WebSocket `MediaURI` of Asterisk) |
| `bin-flow-manager` | Reads the variables of an activeflow (`FlowV1VariableGet`) |

`bin-flow-manager` is called through `requesthandler`; only test files import its types. The other modules in `go.mod` (`replace` lines and `// indirect` requires) are there because packages of `bin-common-handler` import their types.

## External Service Dependencies

| Service | Purpose |
|---------|---------|
| Google Cloud TTS | Primary batch synthesis provider (ADC auth) |
| AWS Polly | Fallback batch synthesis provider (access key/secret auth) |
| ElevenLabs | Real-time streaming TTS via WebSocket |

## Infrastructure Dependencies

| Component | Purpose |
|-----------|---------|
| MySQL | TTS session persistence |
| Redis | Connected at startup; no cached value is used |
| RabbitMQ | RPC transport (shared + per-pod queues) |
| `/shared-data` volume | Audio file storage shared with Python HTTP sidecar |
| Python HTTP sidecar (port 80) | Serves generated audio files from `/shared-data` |
| Asterisk WebSocket (`chan_websocket`) | Media delivery of streaming sessions; this service dials out |

## Downstream Consumers

Consumed (queue `bin-manager.tts-manager.subscribe`): `call-manager` `call_hangup` and `confbridge_terminated`. The session end also reads the call or confbridge from `bin-call-manager` over RPC (`CallV1CallGet`, `CallV1ConfbridgeGet`). Published events are listed in [domain.md](domain.md).
