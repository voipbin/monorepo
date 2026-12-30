# registrar-manager

Registrat manager for the voipbin project

# Usage
```
$ ./registrar-manager -h
Usage:
  registrar-manager [flags]

Flags:
      --database_dsn_asterisk string       Database connection DSN
      --database_dsn_bin string            Database connection DSN
      --domain_name_extension string       Base domain name for extension realm
      --domain_name_trunk string           Base domain name for trunk realm
      --domain_short_label_enabled         Generate short 4-char domain labels for new customer domains (default false: legacy uuid labels)
  -h, --help                               help for registrar-manager
      --prometheus_endpoint string         Prometheus metrics endpoint
      --prometheus_listen_address string   Prometheus listen address
      --rabbitmq_address string            RabbitMQ server address
      --redis_address string               Redis server address
      --redis_database int                 Redis database index
      --redis_password string              Redis password
```

These flags have no effect: the configuration is read before the command line is parsed. Set the environment variables (the same names in upper case, see [docs/operations.md](docs/operations.md)). `-h` also needs `DOMAIN_NAME_EXTENSION` and `DOMAIN_NAME_TRUNK`; without them the command fails before it prints the help.

## Example
```
$ DATABASE_DSN_ASTERISK="<db-user>:<db-password>@tcp(<db-host>:3306)/asterisk" \
    DATABASE_DSN_BIN="<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager" \
    RABBITMQ_ADDRESS="amqp://<user>:<password>@<rabbitmq-host>:5672" \
    REDIS_ADDRESS="<redis-host>:6379" \
    REDIS_DATABASE="1" \
    DOMAIN_NAME_EXTENSION="reg.example.com" \
    DOMAIN_NAME_TRUNK="trunk.example.com" \
    PROMETHEUS_ENDPOINT="/metrics" \
    PROMETHEUS_LISTEN_ADDRESS=":2112" \
    ./registrar-manager
```

# Customer SIP domains (VOIP-1385)

Each customer gets one SIP domain, stored in `registrar_customer_domains`
(customer_id, domain_label, realm). Label generation is gated by
`DOMAIN_SHORT_LABEL_ENABLED` (env, default `false`):

- `false` (default): new customers get the uuid label, e.g.
  `<uuid>.reg.voipbin.net`
- `true` (production setting since the short-domain cutover): new customers
  get a random 4-char base36 label, e.g. `ab12.reg.voipbin.net`

The base suffix comes from `DOMAIN_NAME_EXTENSION`. The extension API's
`domain_name` always serves the full realm. Realm-to-customer lookup:
`GET /v1/customer_domains/realm/{realm}` (used by bin-call-manager).

## registrar-control domain migration commands

```
registrar-control domain-migrate [--dry-run|--execute] [--customer-id <uuid>] --log <path>
registrar-control domain-migrate-rollback --log <path> [--execute]
```

`domain-migrate` re-provisions every extension to a short label under
the configured base, preserving extension id/password/direct hash, and writes
a JSON-lines rollback journal BEFORE mutating (log-before-execute).
`domain-migrate-rollback` replays the journal in reverse using only the
stored/logged data. Production runs are executed by the operator, not CI.

# RabbitMQ queues
## Request Listen Queue
bin-manager.registrar-manager.request

## Event Exchange
bin-manager.event


<!-- Updated dependencies: 2026-02-20 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-registrar-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.
