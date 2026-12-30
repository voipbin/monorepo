# bin-hook-manager Operations

## Configuration

Set these values with the environment variables. The `hook-manager` flags are listed but have no effect: the configuration is read before the command line is parsed. The same flags work in `hook-control`.

| Flag | Env | Description | Required |
|------|-----|-------------|----------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | RabbitMQ connection URL | yes |
| `database_dsn` | `DATABASE_DSN` | MySQL DSN (connected but not used on request path) | yes |
| `ssl_cert_base64` | `SSL_CERT_BASE64` | Base64-encoded SSL certificate | yes |
| `ssl_privkey_base64` | `SSL_PRIVKEY_BASE64` | Base64-encoded SSL private key | yes |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

SSL certificates are decoded from base64 at startup and written to `/tmp/`. Ensure `/tmp/` is writable in the container.

## Paddle webhooks

The hook service does not verify the Paddle signature and has no Paddle secret setting. It checks the body size and that the `Paddle-Signature` header exists, and forwards the request to the billing service, which verifies the signature with the secret stored for it (see `bin-billing-manager/docs/operations.md`, "Webhook signature check").

Deployment order: the Paddle signature is verified by the billing service only, with `PADDLE_WEBHOOK_SECRET`, which the billing service reads from its environment. Set that variable and `PADDLE_API_KEY` for the billing service before it is deployed, then deploy this service. This service reads no Paddle variable. Rollback: roll back the image together with its deployment definition.

## LINE webhooks

The conversation service rejects a LINE webhook without a valid `X-Line-Signature`, and this service forwards that header (see `bin-conversation-manager/docs/operations.md`, "LINE Webhook Signature").

- **Deployment order:** deploy this service first or together with `bin-conversation-manager`.
- **Rollback:** rolling back only this service stops the receipt of LINE messages. Roll back `bin-conversation-manager` first or both together.
- **Self-hosted installations:** upgrade both images together. The `voipbin/voipbin` installation pins the two images separately, so its image update that brings this check must raise both and say so in `install/CHANGELOG.md`.

## Prometheus Metrics

This service has no custom application metrics in the extracted JSON. Standard Go runtime metrics are available via the Prometheus endpoint.

## CLI Tool: hook-control

`cmd/hook-control` — sends test webhook payloads for end-to-end testing.

```bash
./bin/hook-control send-email        --uri <host>/v1.0/emails/<provider> --data '<json>'
./bin/hook-control send-message      --uri <host>/v1.0/messages/<provider> --data '<json>'
./bin/hook-control send-conversation --uri <host>/v1.0/conversation/accounts/<account-id> --file <payload-file>
```

`send-conversation` adds no signature header, so a LINE account rejects the request.

## Common Commands

```bash
# Build
go build -o hook-manager ./cmd/hook-manager

# Test
go test ./...
go test -v ./api/v1.0/emails
go test -v ./pkg/servicehandler
go test -run TestEmailsPOST ./api/v1.0/emails

# Regenerate mocks
go generate ./...

# Full verification (mandatory before every commit)
go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m
```

## Deployment Notes

- Service listens on both `:80` (HTTP) and `:443` (HTTPS) simultaneously
- Must be accessible from external internet — DNS and firewall rules must allow inbound HTTPS
- Logging uses logrus + joonix Stackdriver formatter
- The gin access log and recovery use `pkg/hookpath` (not `gin.Default()`): the path is logged only up to the account id of `/v1.0/conversation/accounts/<account_id>/...` and the query is dropped, because the path of a KakaoTalk counseling talk hook carries a webhook secret; a panic is logged without a request dump
- CORS allows all origins — expected behavior for a public webhook receiver

## Deployment (Komodo)

Komodo-managed (VOIP-1353), deployed via `.circleci/scripts/komodo-api-deploy.sh`
from `komodo/docker-compose.yml` — same mechanism as the other `bin-*-manager`
services (VOIP-1342 pilot, VOIP-1347/VOIP-1348 tiers). Runs as 2 replicas
(P12 fleet rollout, `docs/plans/2026-08-28-bin-manager-two-replica-rollout-design.md`).
`hook.voipbin.net`'s public traffic is routed by `monorepo-etc/infra-caddy`'s
Caddyfile, which resolves the Compose service name `hook-manager` via a
`dynamic a` upstream and load-balances across whatever replica IPs Docker's
embedded DNS returns (`lb_policy round_robin`) — no fixed container name is
involved, so this service can be scaled or redeployed without any
Caddy-side companion change. With 2 replicas, Caddy's round-robin
distribution across them is the closest thing this service has to a
competing-consumer safety net: unlike the other `bin-*-manager` services
(which get that redundancy from RabbitMQ competing consumers on a request
queue), hook-manager has no inbound RabbitMQ queue, so HTTP-layer
load-balancing is the only redundancy mechanism it gets.
