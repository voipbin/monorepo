# bin-poppy-manager Dependencies

## Upstream Services

None. The service sends no RPC request and publishes no event. It connects with HTTPS to the domains of the customers
for the domain check (`pkg/domaincheckhandler`, address guarded).

## Infrastructure Dependencies

| Dependency | Use |
|-----------|-----|
| RabbitMQ | RPC request queue |
| MySQL | `poppy_poppies`, `poppy_keys`, `poppy_grants`, `poppy_authorization_codes`, `poppy_device_codes`, `poppy_refresh_tokens`, `poppy_data_imports`, owned by this service. For the one time copy it reads `webchat_schema_migrations` and the `webchat_popp*` tables |
| Redis | Configuration cache, keys `poppy:poppy:<id>` (database 1) |

Requests are answered with 503 and no job runs until the data of the old tables is copied (on a new installation: until
bin-webchat-manager has migrated once).

## Monorepo Module Dependencies

- `monorepo/bin-common-handler` - sockhandler, listenerror, databasehandler, cachehelper, secretcrypto, envsecret, identity model
- `monorepo/bin-flow-manager` - `models/verification`, the form of an email address

## Reverse Dependencies

`bin-common-handler` `requesthandler` (`PoppyV1*`), used by bin-api-manager and bin-conversation-manager.
