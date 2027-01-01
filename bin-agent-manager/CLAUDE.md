# bin-agent-manager

## Overview

`bin-agent-manager` manages call-center agents in VoIPbin: their identity, authentication, contact addresses, permissions, real-time status (available/away/busy/offline), and tag-based routing membership. It is a Class A standard Go RPC manager.

> Cross-cutting rules (verification workflow, branch/commit format, worktree usage, Alembic, RST sync) live in the root [CLAUDE.md](../CLAUDE.md). This file documents only what is specific to `bin-agent-manager`.

## Key Concepts

- **Agent**: A call-center operator with status, contact addresses, permission flags, ring method, and tag IDs
- **Status**: Real-time availability — `available`, `away`, `busy`, `offline`; call-manager `groupcall_progressing` sets `busy`, everything else is set through the API
- **Ring method**: `ringall` (all addresses simultaneously) or `linear` (addresses tried in sequence)
- **Permission**: Bitfield with project-level and customer-level flags (agent/admin/manager)
- **Tag IDs**: Used by queue-manager to filter eligible agents for routing; changing tags immediately affects queue membership
- **Password reset**: Uses the `password_reset_base_url` config (default `https://api.voipbin.net`) and email-manager for delivery

## Common Commands

| Command | Purpose |
|---------|---------|
| `cd bin-agent-manager && go build ./...` | Compile |
| `go test ./...` | Run all tests |
| `go test -v ./pkg/agenthandler/...` | Test a specific package |
| `golangci-lint run -v --timeout 5m` | Lint |
| `go generate ./...` | Regenerate mocks |

## Database Migrations

The schema of `agent_agents` and `agent_addresses` is owned by this service and applied at startup (golang-migrate, embedded with `go:embed`, shared code in `bin-common-handler/pkg/migrationhandler`). It does not use Alembic. Tested engines: MariaDB and MySQL 8.0, so do not use engine specific syntax. The full rules (file naming, one DDL statement per file, `-- DESTRUCTIVE:` and `-- DOWN-LOSSY:` markers, immutable merged files, expand/contract, baseline text rules) are in [docs/workflows/service-owned-migrations.md](../docs/workflows/service-owned-migrations.md).

- Files: `migrations/NNNNNN_<table>_<verb>_<type>_<items>.up.sql` and `.down.sql`. `000001_baseline` is the schema at the time of the conversion (`CREATE TABLE IF NOT EXISTS`, no table options, down is the no-op `SELECT 1`). Version table: `agent_schema_migrations`.
- `cmd/agent-manager` runs `migrationhandler.Run` right after the database connection, before the cache and RabbitMQ. Failure stops the start (non-zero exit).
- `agent-control migrate status|up|down|force <version>` talks to the database only (no Redis or RabbitMQ). AI agents run `up`, `down` and `force` only against a local throwaway database. On every other database only a human runs them, as the recovery step in [docs/operations.md](docs/operations.md).
- A new database is created with `CHARACTER SET utf8 COLLATE utf8_general_ci` (like the install scripts do).
- New database: the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first.
- Update `scripts/database_scripts_test/*.sql` (the sqlite test schema) by hand when the schema changes.
- Verification: `go test ./migrations/` (structure) and, from the repo root, `scripts/verify-service-migrations.sh bin-agent-manager` (both engines).

## Architecture
→ [docs/architecture.md](docs/architecture.md)

## Domain / Business Logic
→ [docs/domain.md](docs/domain.md)

## Dependencies
→ [docs/dependencies.md](docs/dependencies.md)

## Operations
→ [docs/operations.md](docs/operations.md)

## CRITICAL Rules

### `busy` is Event-Driven

Agent status changes to `busy` are driven by call-manager events received in `subscribehandler` (`groupcall_progressing` sets `busy` on answer; nothing sets it back when the call ends). During dial before answer, the agent is excluded from re-selection by the method B reservation fields (`reserve_reference_id`), not by a status change. Do not rely on polling or timeouts for status recovery. If subscribehandler is down, answered calls do not set `busy`.

### Password Reset Base URL

The `password_reset_base_url` config flag is the base of the link in the password reset email. The default is `https://api.voipbin.net`. Set it when the API has another public URL; a wrong value puts a wrong link in the email.

### Address Lookup Exactness

The `get_by_customer_id_address` endpoint does an exact-match lookup on the address type and target. The target is normalized with `commonaddress.NormalizeTarget` when it is stored and when it is looked up; the port and the parameters of a SIP address are kept, so they must be the same. The target of an `extension` address is the extension ID.
