# bin-billing-manager

Manages billing accounts, balance tracking, billing record creation, and Paddle payment integration for VoIPbin.

> Cross-cutting rules (verification workflow, branch/commit format, worktrees, Alembic, RST sync) live in the root [CLAUDE.md](../CLAUDE.md).

## Docs

- [docs/architecture.md](docs/architecture.md) — components, layers, request routing
- [docs/domain.md](docs/domain.md) — Account, Billing, FailedEvent entities; billing event flows; Paddle integration rules
- [docs/dependencies.md](docs/dependencies.md) — subscribed events, monorepo deps, external services
- [docs/operations.md](docs/operations.md) — failure modes, debugging, config reference, metrics

## CRITICAL: Access Control

**The billing account of the customer (`/billing_account`) and its billings (`/billings`) require `CustomerAdmin`. `/billing_accounts` requires `ProjectSuperAdmin`.** Authorization is enforced by `bin-api-manager`, not by this service.

## CRITICAL: Unlimited-Plan Bypass

Accounts with `plan_type = unlimited` pass every balance check unless the account is frozen or deleted — do not add metering logic that bypasses this check.

## Key Commands

```bash
# Build
go build -o ./bin/billing-manager ./cmd/billing-manager/
go build -o ./bin/billing-control ./cmd/billing-control/

# Test
go test -coverprofile cp.out -v $(go list ./...)

# Verification (mandatory before commit)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m

# billing-control — direct DB/cache access; connects to RabbitMQ at start
billing-control account get --id <uuid>
billing-control account add-balance --id <uuid> --amount 10000000       # micros: 10 USD
billing-control account subtract-balance --id <uuid> --amount 5000000   # micros: 5 USD
billing-control billing list --customer-id <uuid> --limit 20

# Run locally
DATABASE_DSN="user:pass@tcp(127.0.0.1:3306)/bin_manager" \
RABBITMQ_ADDRESS="amqp://guest:guest@localhost:5672" \
REDIS_ADDRESS="127.0.0.1:6379" \
./bin/billing-manager
```

## Database Migrations

The schema of `billing_accounts`, `billing_billings`, `billing_failed_events`, `billing_configs` and `billing_config_histories` is owned by this service and applied at startup (golang-migrate, embedded with `go:embed`, shared code in `bin-common-handler/pkg/migrationhandler`). It does not use Alembic. Tested engines: MariaDB and MySQL 8.0, so do not use engine specific syntax. The full rules (file naming, one DDL statement per file, `-- DESTRUCTIVE:` and `-- DOWN-LOSSY:` markers, immutable merged files, expand/contract, baseline text rules) are in [docs/workflows/service-owned-migrations.md](../docs/workflows/service-owned-migrations.md). `billing_configs` and `billing_config_histories` are no longer read or written by the code.

- Files: `migrations/NNNNNN_<table>_<verb>_<type>_<items>.up.sql` and `.down.sql`. `000001_baseline` is the schema at the time of the conversion (`CREATE TABLE IF NOT EXISTS`, no table options; its down is the no-op `SELECT 1`). Version table: `billing_schema_migrations`.
- `cmd/billing-manager` runs `migrationhandler.Run` right after the database connection, before the cache and RabbitMQ. Failure stops the start (non-zero exit).
- `billing-control migrate status|up|down|force <version>` talks to the database only (no Redis or RabbitMQ). AI agents run `up`, `down` and `force` only against a local throwaway database. On every other database only a human runs them, as the recovery step in [docs/operations.md](docs/operations.md).
- A new database is created with `CHARACTER SET utf8 COLLATE utf8_general_ci` (like the install scripts do).
- Update `scripts/database_scripts_test/table_billing*.sql` in this service (the sqlite test schema) by hand when the schema changes.
- Verification: `go test ./migrations/` (structure) and, from the repo root, `scripts/verify-service-migrations.sh bin-billing-manager` (both engines).

## Paddle credentials are read from the environment

The Paddle API key (`PADDLE_API_KEY`) and the Paddle webhook secret (`PADDLE_WEBHOOK_SECRET`) are read from environment variables, for every use, through `internal/billingconfig` (`Supplier`, `PaddleKeys`, which use `bin-common-handler/pkg/envsecret`). The names are the `Env...` constants of `internal/configkeys`. Never cache the values. Nothing is stored in the database and no admin API writes them. A variable that is unset, empty or an unresolved placeholder (`[[...`) is not configured: the supplier returns an empty value without an error, and the caller answers with `paddlehandler.ErrCredentialNotConfigured`. `billingconfig.LogStates` logs the state of each variable once at start (never a value).

- The API key is read by `paddlehandler.CreatePortalSession` before the HTTP request is built; a key that is not configured means no request leaves.
- `processV1HooksPaddlePost` calls `paddleHandler.VerifyWebhook` after the hook envelope is parsed. This is the only signature check (the hook service does not verify it). No secret is `ErrCredentialNotConfigured` and a 500 (fail closed), a rejected signature is 401. Never log the signature or the body in this path: use a new `WithField("func", ...)` entry, not the entry that holds `"request": m`.
- The code does not read `BILLING_CONFIG_ENCRYPTION_KEYS`; the deployment definition still passes it until a later change removes the line.
- The `PaddleAPIKey` config field and the `--paddle_api_key` flag do not exist.
- Both variables must exist in the deployment before this version is deployed; rollback is the previous image together with the previous deployment definition. See docs/operations.md, "Paddle credentials".

## Architecture Summary

- **ListenHandler**: consumes `bin-manager.billing-manager.request`; routes to accounthandler / billinghandler
- **SubscribeHandler**: consumes events from call/message/email/number/customer/tts managers; creates billing records
- **FailedEventHandler**: persists and retries billing ops that fail; hard-deletes on success
- **Cache**: Redis fronts MySQL for account lookups; written again after mutations

## Testing

Uses `go.uber.org/mock` (gomock). Table-driven tests. Mocks co-located with interfaces (`mock_main.go`).

```bash
go test -v ./pkg/accounthandler -run Test_IsValidBalance
```

## Database Tables

- `billing_accounts` — billing accounts with balance (soft-delete with `tm_delete`)
- `billing_billings` — billing records per event (soft-delete with `tm_delete`)
- `billing_failed_events` — retry queue (hard-deleted on success)
- `billing_configs`: no longer read or written by the code (earlier stored platform settings)
- `billing_config_histories`: no longer read or written by the code
