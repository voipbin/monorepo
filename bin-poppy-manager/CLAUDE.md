# bin-poppy-manager

Personal Agent Protocol ("Poppy") service.

> Cross-cutting rules (verification workflow, branch/commit format, worktrees, RST sync) live in the root [CLAUDE.md](../CLAUDE.md). This file covers only what is specific to `bin-poppy-manager`.

## Key facts

- **RabbitMQ queue**: `bin-manager.poppy-manager.request`
- **Tables**: the `webchat_popp*` tables, owned and migrated by bin-webchat-manager. This service has no `migrations` directory and must not create or alter them.
- **Redis**: `webchat:poppy:<id>`, shared with bin-webchat-manager.
- **Duplicate code**: bin-webchat-manager still serves the same requests on the same data. Change Poppy behavior in both services in one change, or not at all. `bin-api-manager/pkg/poppyintegration` runs against both.
- Request and response bodies carry codes, tokens and phone numbers and are not logged.

## Package layout

| Package | Role |
|---------|------|
| `cmd/poppy-manager` | Daemon entry point and periodic jobs |
| `cmd/poppy-control` | Admin CLI: `poppy-key reencrypt` (database only) |
| `pkg/listenhandler` | RabbitMQ RPC router |
| `pkg/poppyhandler` | Configurations, documents, domain check, public state |
| `pkg/signinhandler`, `pkg/keyhandler` | Grants, codes, refresh tokens; issuer signing keys |
| `pkg/domaincheckhandler` | Fetches and compares the documents of a customer domain |
| `pkg/dbhandler`, `pkg/cachehandler` | MySQL and Redis |

## Common commands

```bash
go build -o ./bin/ ./cmd/...
go test ./...
go generate ./...
golangci-lint run -v --timeout 5m
```

## Further reading

- [docs/architecture.md](docs/architecture.md)
- [docs/operations.md](docs/operations.md), configuration table
- [Split design](../docs/plans/2026-12-24-poppy-manager-split-design.md)
