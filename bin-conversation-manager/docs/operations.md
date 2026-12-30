# bin-conversation-manager Operations

## Deployment

bin-conversation-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-conversation-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-conversation-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## LINE Webhook Signature

The service verifies `X-Line-Signature` of every LINE webhook with the `secret` of the account (the channel secret). `bin-hook-manager` forwards the header.

- **Deployment order:** deploy `bin-hook-manager` first or both services together. If this service is deployed before `bin-hook-manager` forwards `X-Line-Signature`, LINE webhooks are rejected until it does.
- **Rollback:** roll back this service first or both together. Rolling back only `bin-hook-manager` stops the receipt of LINE messages.
- **Self-hosted installations:** upgrade both images together. The `voipbin/voipbin` installation pins the two images separately, so its image update that brings this check must raise both and say so in `install/CHANGELOG.md`.
- **Symptom:** a rejected webhook is answered 200, so the LINE console shows no error. The only sign is the warning `Rejected the LINE webhook. reason: <reason>` with the `account_id`:

| Reason | Action |
|---|---|
| `the channel secret is empty` | Set the channel secret on the account |
| `the signature is missing` | Check that `bin-hook-manager` forwards the header, and that the request comes from LINE |
| `the signature does not match` | Check that the account `secret` is the channel secret of this channel, without leading or trailing spaces, and save it again. Saving also refreshes the cached account and registers the webhook URL `<HOOK_PUBLIC_BASE_URL>/v1.0/conversation/accounts/<account_id>` (see [LINE Webhook Address](#line-webhook-address)) at LINE again, so an installation that changed the URL in the LINE console must set it again |

## LINE Webhook Address

Creating or updating a LINE account registers `<base>/v1.0/conversation/accounts/<account_id>` at LINE as its webhook URL. `<base>` comes from `HOOK_PUBLIC_BASE_URL`:

| Value | `<base>` |
|---|---|
| unset or empty | `https://hook.voipbin.net` (the VoIPBin Cloud address) |
| `https://<host>` or `https://<host>:<port>`, a trailing `/` is allowed | the value without the trailing `/` |
| anything else (not `https`, no host, a path, an empty port, a query, a fragment, user information) | none |

- **Self-hosted installations** must set their own public address. Without it nothing fails, but LINE sends the messages to the Cloud address. The address must be reachable by LINE and must reach `bin-hook-manager`.
- **Start log:** `Using the LINE webhook base URL. base_url: <base>`, or the error `Invalid HOOK_PUBLIC_BASE_URL. LINE webhook registration fails until it is fixed. err: <reason>`.
- **Unusable value:** the service starts, and no webhook is registered at LINE. Creating a LINE account fails. An update of a LINE account is stored but answered with an error, and no `account_updated` event is published. Other account types are not affected.
- **Existing accounts** keep the address that is registered at LINE until they are saved again.
- **`conversation-control`** registers the webhook too (`account create`, `account update`), so run it with the same value as the service.

## Schema Migration Failures

Migrations run at startup, before the service listens. A failure exits the process with a non-zero code.

| Symptom (log) | Meaning | Action |
|---|---|---|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. `conversation-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so, then start again. See the migration section of `CLAUDE.md` |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | The restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | Only for ALTER style migrations after the baseline: a long transaction holds the table; the migration left the database dirty | Find the long transaction, then force `N-1` and restart |
| `CREATE command denied ... conversation_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during rollback; no action |

Run the `conversation-control migrate` commands with the DSN in the `DATABASE_DSN` environment variable (for example `DATABASE_DSN=<dsn> conversation-control migrate force 1`); the `--database_dsn` flag is not accepted after `migrate`. `conversation-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table if missing).

### Order on a New Database

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The new database must be created with the default character set `utf8` (collation `utf8_general_ci`), because the baseline gives no table options. The service account also needs permission to create tables (for the version table).

## Configuration

All flags support equivalent `UPPER_SNAKE_CASE` environment variables.

| Flag | Env | Description | Required |
|------|-----|-------------|----------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | RabbitMQ connection URL | yes |
| `database_dsn` | `DATABASE_DSN` | MySQL DSN | yes |
| `redis_address` | `REDIS_ADDRESS` | Redis host:port | yes |
| `redis_password` | `REDIS_PASSWORD` | Redis auth | no |
| `redis_database` | `REDIS_DATABASE` | Redis DB index | no |
| `hook_public_base_url` | `HOOK_PUBLIC_BASE_URL` | Public `https` address of the webhook receiver, registered at LINE (see [LINE Webhook Address](#line-webhook-address)) | no (`https://hook.voipbin.net`) |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

## Prometheus Metrics

Exposed at `PROMETHEUS_LISTEN_ADDRESS/PROMETHEUS_ENDPOINT` (default `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `account_create_total` | Counter | — | Messaging platform accounts created |
| `receive_request_process_time` | Histogram | `type`, `method` | RPC request latency |
| `receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event processing latency |
| `conversation_manager_poppy_conversation_total` | Counter | `kind` | Created Poppy conversations: `main`, `direct` |
| `conversation_manager_poppy_message_total` | Counter | `role`, `author` | Stored messages of Poppy conversations: `user` or `company`, `agent` or `human` |

## CLI Tool: conversation-control

`cmd/conversation-control` — direct DB/cache management (connects to RabbitMQ at start). All output is JSON on stdout; logs go to stderr.

```bash
# Conversation commands
./bin/conversation-control conversation get  --id <uuid>
./bin/conversation-control conversation list --customer-id <uuid> [--limit 100] [--token] [--type]

# Account commands
./bin/conversation-control account create --customer-id <uuid> --type <line|sms> --secret <secret> --token <token> [--name] [--detail]
./bin/conversation-control account get    --id <uuid>
./bin/conversation-control account list   --customer-id <uuid> [--limit 100] [--token] [--type]
./bin/conversation-control account update --id <uuid> [--name] [--detail] [--secret] [--token]
./bin/conversation-control account delete --id <uuid>

# Migration commands (database only, DSN from DATABASE_DSN)
./bin/conversation-control migrate status

# Message commands
./bin/conversation-control message get  --id <uuid>
./bin/conversation-control message list --customer-id <uuid> [--limit 100] [--token] [--conversation-id] [--direction] [--status]
```

## Common Commands

```bash
# Build
go build -o bin/conversation-manager ./cmd/conversation-manager

# Test with coverage
go test -coverprofile cp.out -v $(go list ./...)
go tool cover -html=cp.out -o cp.html

# Regenerate mocks
go generate ./...

# Full verification (mandatory before every commit)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m

# Docker build (from monorepo root)
docker build -f bin-conversation-manager/Dockerfile -t conversation-manager:latest .
```

## Database Setup (local development)

Test schemas in `scripts/database_scripts_test/`:

```bash
mysql -u root -p voipbin < scripts/database_scripts_test/table_conversation_accounts.sql
mysql -u root -p voipbin < scripts/database_scripts_test/table_conversation_conversations.sql
mysql -u root -p voipbin < scripts/database_scripts_test/table_conversation_messages.sql
mysql -u root -p voipbin < scripts/database_scripts_test/table_conversation_medias.sql
```
