# call-manager
Manage the call resource.
Handling the call.
Execute the atomic call actions.

Incoming customer (registrar) calls are classified by the `.reg.<base>`
domain suffix and resolved to a customer via registrar-manager's
realm lookup (fail-closed: unknown realms are rejected). The legacy
`.registrar.<base>` suffix is not accepted since the VOIP-1385 short
domain cutover. See docs/architecture.md for details.

RabbitMQ RPC and events

# Usage
```
Usage:
  call-manager [flags]

Flags:
      --asterisk_ws_port int               Asterisk WebSocket media port (default 8088)
      --database_dsn string                Database connection DSN
  -h, --help                               help for call-manager
      --homer_api_address string           Homer API server address
      --homer_auth_token string            Homer API authentication token
      --homer_whitelist string             Comma-separated list of whitelisted IPs for Homer
      --prometheus_endpoint string         Prometheus metrics endpoint
      --prometheus_listen_address string   Prometheus listen address
      --rabbitmq_address string            RabbitMQ server address
      --redis_address string               Redis server address
      --redis_database int                 Redis database index
      --redis_password string              Redis password

Every flag also reads an environment variable with the same name in upper case, for example `DATABASE_DSN`.
```

## Example
```
$ ./call-manager \
--prometheus_endpoint /metrics \
--prometheus_listen_address :2112 \
--database_dsn '<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager' \
--rabbitmq_address amqp://<user>:<password>@<rabbitmq-host>:5672 \
--redis_address <redis-host>:6379 \
--redis_database 1
```

# RabbitMQ queues
## Request Listen Queue
bin-manager.call-manager.request

## Listen request

####

## Event Exchange
bin-manager.event

# Build

```
$ go mod vendor
$ go build ./cmd/...
```

# Actions
## answer
Answer the call(Incoming call only).

## play
Play the music file(url).

## echo
Echo back. Sound only.

## stream_echo
Echo back. Sound/DTMF.

# Events
## call_created
Notification event for call creating.

## call_updated
Notification event for call's status updating.

## call_hangup
Notification event for call's hangup.

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test → build
on every branch push, test → build → deploy on main only).
`bin-call-manager-deploy` runs after `bin-call-manager-build` and deploys the
stack with `.circleci/scripts/komodo-api-deploy.sh`. See
[docs/operations.md](docs/operations.md).

# Note

<!-- Updated dependencies: 2026-04-09 -->
