# bin-interpret-manager Dependencies

## Upstream Services (consumed via RabbitMQ RPC)

`bin-call-manager` (call and confbridge reads, the channel volume `CallV1CallVolumeSet`, the join channel volume `CallV1CallJoinVolumeSet`), `bin-transcribe-manager` (transcribe start, stop, get, delete; the in flow uses the reference type `call_join` with direction `in`), `bin-tts-manager` (speaking create with the reference type `call` or `call_join`, say, stop, get, delete) and `bin-customer-manager` (the system customer ids) through `requesthandler`. The request handler registers its metrics, so it is built once per process in `cmd/interpret-manager`.

## Events Subscribed

Queue `bin-manager.interpret-manager.subscribe`, bound to `bin-manager.event`. See `docs/architecture.md` for the list.

## Events Published

On `bin-manager.event`. See `docs/architecture.md` for the list.

## Infrastructure Dependencies

| Dependency | Use |
|-----------|-----|
| RabbitMQ | RPC request queue and event intake |
| MySQL | `interpret_interprets`, `interpret_utterances` (owned, migrated at startup) |
| Redis | Helper keys of the session state (database 1) |
| Translation API (Gemini through the OpenAI compatible endpoint) | Translation of the final transcripts, key `GOOGLE_API_KEY` |

## Monorepo Module Dependencies

Key local imports:
- `monorepo/bin-common-handler` - sockhandler, requesthandler, utilhandler, databasehandler, migrationhandler, identity model
- `monorepo/bin-customer-manager` - the system customer ids `IDInterpretManager` and `IDInterpretManagerRotate` (owners of a session's transcribes; its speakings use `IDInterpretManager`)

## Reverse Dependencies

Through `InterpretV1*` of the `bin-common-handler` `requesthandler`: `bin-flow-manager` (connect options, `interpret_start`, `interpret_stop`), `bin-api-manager` (`/interprets`).

## Webhook Delivery

Webhooks are published through `notifyhandler.PublishWebhookEvent` of `bin-common-handler`. The webhook request does not follow the cancellation or deadline of the caller's context (its values are kept), so a handler may cancel its context right after publishing; the request is bounded by its own timeout (VOIP-1755).
