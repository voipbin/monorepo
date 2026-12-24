# bin-poppy-manager Dependencies

## Upstream Services

None. The service sends no RPC request and publishes no event. It connects with HTTPS to the domains of the customers
for the domain check (`pkg/domaincheckhandler`, address guarded).

## Infrastructure Dependencies

| Dependency | Use |
|-----------|-----|
| RabbitMQ | RPC request queue |
| MySQL | `webchat_poppies`, `webchat_poppy_keys`, `webchat_poppy_grants`, `webchat_poppy_authorization_codes`, `webchat_poppy_device_codes`, `webchat_poppy_refresh_tokens`. bin-webchat-manager owns and migrates them; this service creates and alters nothing |
| Redis | Configuration cache, keys `webchat:poppy:<id>` (database 1), shared with bin-webchat-manager |

The service starts without the tables. Requests and jobs fail until bin-webchat-manager has migrated them.

## Monorepo Module Dependencies

- `monorepo/bin-common-handler` - sockhandler, listenerror, databasehandler, cachehelper, secretcrypto, envsecret, identity model

## Reverse Dependencies

`bin-common-handler` `requesthandler` (`PoppyV1*`). The callers (bin-api-manager, bin-conversation-manager) still use
the `WebchatV1Poppy*` methods and move in a later change.
