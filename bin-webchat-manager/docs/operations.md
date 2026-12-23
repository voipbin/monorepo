# bin-webchat-manager Operations

## Schema Migration Failures

Migrations run at startup, before the RPC listener starts. A failure exits the process with a non-zero code.

| Symptom (log) | Meaning | Action |
|---|---|---|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. `webchat-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so (`force -- -1` resets to unversioned), then start again. See the migration section of `CLAUDE.md` |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | The restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | Only for ALTER style migrations after the baseline (the baseline does not block on an existing table): a long transaction holds the table; the migration left the database dirty | Find the long transaction, then force `N-1` and restart |
| `CREATE command denied ... webchat_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during rollback; no action |

`webchat-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table if missing). `webchat-control` reads `DATABASE_DSN` and opens only the database. In the runtime image (distroless, no shell) run it as a one-off container with the same image and environment: `docker run --rm --entrypoint ./webchat-control <image> migrate status`.

## Order on a New Database

Create the database with `CHARACTER SET utf8 COLLATE utf8_general_ci` (as the install scripts do). On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The service account also needs permission to create tables (for the version table).

## Debugging Guide

```bash
# Build
cd bin-webchat-manager && go build -o ./bin/ ./cmd/...

# Migration state of a local database
DATABASE_DSN='<user>:<password>@tcp(127.0.0.1:3306)/<database>' ./bin/webchat-control migrate status

# Run tests
go test ./...

# Lint
golangci-lint run -v --timeout 5m

# Generate mocks
go generate ./...
```

## Deployment

bin-webchat-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the VOIP-1342/bin-call-manager pilot pattern).

- **Stack definition:** `bin-webchat-manager/komodo/docker-compose.yml`.
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes the built image tag, then `.circleci/scripts/komodo-api-deploy.sh` pushes the file's content to Komodo and triggers a deploy, gated by the `bin-webchat-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:** [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md) (in the monorepo root, not this service's own `docs/`).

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
| `webchat_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request latency |
| `webchat_manager_poppy_token_reuse_total` | Counter | `item` | Used single use items of a Poppy sign-in presented again: `authorization_code`, `device_code`, `refresh_token` |
| `webchat_manager_poppy_domain_check_total` | Counter | `result` | Domain checks of Poppy configurations: `verified`, `failed`, `unverified`, `error` |

## Changing the Poppy Encryption Key

1. Add the new version to `POPPY_ENCRYPTION_KEYS` and keep the earlier one. Deploy every replica in one go.
2. Run `webchat-control poppy-key reencrypt`. It needs `DATABASE_DSN` and `POPPY_ENCRYPTION_KEYS`, prints the number of keys per version and exits non-zero when a key could not be moved.
3. When no key is left on the earlier version, remove it from the list.

While replicas hold different lists, a signing key created in that window (sign-in turned on for the first time, or a rotation) is stored under the version of the replica that created it. A replica without that version can not sign with it and answers the token request with `temporarily_unavailable`; an authorization or device code used in that request may be consumed, so the sign-in has to be started again. A refresh token can be sent again within 60 seconds.
