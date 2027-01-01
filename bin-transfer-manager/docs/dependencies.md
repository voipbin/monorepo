# bin-transfer-manager Dependencies

## Upstream Service Dependencies

Modules that the code imports directly. RPC calls go only to `bin-call-manager` and `bin-flow-manager`:

| Service | Purpose |
|---------|---------|
| `bin-common-handler` | Shared models (address, identity, outline), sockhandler, requesthandler |
| `bin-call-manager` | Confbridge flag management, call muting, MOH, groupcall creation and termination |
| `bin-flow-manager` | Creates the temporary flow that joins the transferee to the confbridge |

The other modules in `go.mod` (`replace` lines and `// indirect` requires) are there because packages of `bin-common-handler` import their types.

## Event Queue Subscriptions

| Queue | Events Consumed |
|-------|----------------|
| `bin-manager.transfer-manager.subscribe` (bound to exchange `bin-manager.event`) | `groupcall_progressing`, `groupcall_hangup`, `call_hangup` |

## Infrastructure Dependencies

| Component | Purpose |
|-----------|---------|
| MySQL | Connected at startup; no transfer record is stored in it |
| Redis | Transfer records (24 hours), with lookups by `transferer_call_id` and `groupcall_id` |
| RabbitMQ | RPC transport + event subscription |

## Downstream Consumers

None. This service publishes no events.
