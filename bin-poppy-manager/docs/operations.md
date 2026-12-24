# bin-poppy-manager Operations

## Tables

The service has no migrations. It works on the `webchat_popp*` tables of bin-webchat-manager and must not create them:
a finished table made by another service would break the unconditional `ALTER` migrations of bin-webchat-manager.
On a new installation the requests fail until bin-webchat-manager has migrated.

## Signing key check

At the start the service logs `Checked the signing keys.` with `checked` and `failed`, `Some signing keys can not be
used.` (wrong or missing version in `POPPY_ENCRYPTION_KEYS`), or `Could not check the signing keys.` (no encryption key
configured, or the table can not be read). The service keeps running in all cases.

## Debugging Guide

```bash
cd bin-poppy-manager && go build -o ./bin/ ./cmd/...
go test ./...
golangci-lint run -v --timeout 5m
```

## Deployment

Komodo stack `bin-poppy-manager` (`komodo/docker-compose.yml`), 2 replicas, deployed automatically on merge. The
Poppy settings have to be the same as in the bin-webchat-manager stack. Removing the service from the repository does
not stop a running stack.

## Configuration

| Flag / Env | Description | Default |
|-----------|-------------|---------|
| `DATABASE_DSN` | MySQL connection string | `testid:testpassword@tcp(127.0.0.1:3306)/test` |
| `RABBITMQ_ADDRESS` | RabbitMQ server | `amqp://guest:guest@localhost:5672` |
| `REDIS_ADDRESS` | Redis server | `127.0.0.1:6379` |
| `REDIS_PASSWORD` | Redis auth | empty |
| `REDIS_DATABASE` | Redis DB index | `1` |
| `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |
| `POPPY_ENCRYPTION_KEYS` | Keys the issuer signing keys are encrypted with: `<version>:<base64 of 32 bytes>[,...]`. The highest version encrypts new keys, keep the earlier ones. Unset, empty or an unresolved placeholder: the service starts, and turning sign-in on and signing are refused. A value that is not a valid list stops the start | empty |
| `API_PUBLIC_BASE_URL` | Public address of the API. The issuers of the Poppy configurations are below it when `POPPY_PUBLIC_BASE_URL` is empty | `https://api.voipbin.net` |
| `POPPY_PUBLIC_BASE_URL` | Public address of Poppy. The issuers are `<address>/poppies/<poppy-id>`. It has to be an `https` address of a host name on port 443 without path, otherwise Poppy configurations can not be verified or served; a value that is set and not usable is not replaced by the API address | empty |

## Prometheus Metrics

Exposed at `PROMETHEUS_LISTEN_ADDRESS/PROMETHEUS_ENDPOINT` (default `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `poppy_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request latency |
| `poppy_manager_poppy_token_reuse_total` | Counter | `item` | Used single use items of a Poppy sign-in presented again: `authorization_code`, `device_code`, `refresh_token` |
| `poppy_manager_poppy_domain_check_total` | Counter | `result` | Domain checks of Poppy configurations: `verified`, `failed`, `unverified`, `error` |

## Changing the Poppy Encryption Key

1. Add the new version to `POPPY_ENCRYPTION_KEYS` and keep the earlier one. Deploy every replica in one go.
2. Run `poppy-control poppy-key reencrypt`. It needs `DATABASE_DSN` and `POPPY_ENCRYPTION_KEYS`, prints the number of keys per version and exits non-zero when a key could not be moved.
3. When no key is left on the earlier version, remove it from the list.

While replicas hold different lists, a signing key created in that window (sign-in turned on for the first time, or a rotation) is stored under the version of the replica that created it. A replica without that version can not sign with it and answers the token request with `temporarily_unavailable`; an authorization or device code used in that request may be consumed, so the sign-in has to be started again. A refresh token can be sent again within 60 seconds.
