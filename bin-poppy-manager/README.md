# bin-poppy-manager

Storage and rules of the Personal Agent Protocol ("Poppy"): configurations of a company, its public documents and
domain check, the issuer signing keys and the sign-in of Personal Agents.

- **RabbitMQ**: listen queue `bin-manager.poppy-manager.request`
- **MySQL**: the `webchat_popp*` tables, owned by bin-webchat-manager
- **Redis**: configuration cache

See [docs/architecture.md](docs/architecture.md), [docs/domain.md](docs/domain.md),
[docs/operations.md](docs/operations.md) and [docs/dependencies.md](docs/dependencies.md).

## Local Development

```bash
cd bin-poppy-manager
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m
```
