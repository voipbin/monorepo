# billing-manager

Billing-manager for billing related process and webhook event notification.

## CLI Tool: billing-control

A command-line tool for managing billing accounts and viewing billing records. All output is JSON format for easy parsing and scripting.

### Build
```bash
go build -o ./bin/billing-control ./cmd/billing-control/
```

### Commands

**Account Operations:**
```bash
# Create account - returns created account JSON
billing-control account create --customer-id <uuid> [--name N] [--detail D] [--payment-type T] [--payment-method M]

# Get account by ID - returns account JSON
billing-control account get --id <uuid>

# List accounts - returns JSON array
billing-control account list [--limit 100] [--token T] [--customer-id <uuid>]

# Delete account - returns deleted account JSON
billing-control account delete --id <uuid>

# Add balance - returns updated account JSON
billing-control account add-balance --id <uuid> --amount <micros>

# Subtract balance - returns updated account JSON
billing-control account subtract-balance --id <uuid> --amount <micros>
```

**Billing Operations:**
```bash
# Get billing record by ID - returns billing JSON
billing-control billing get --id <uuid>

# List billing records - returns JSON array
billing-control billing list [--limit 100] [--token T] [--customer-id <uuid>] [--account-id <uuid>]
```

### Output

- **stdout**: JSON formatted results only
- **stderr**: Log messages (DEBUG, ERROR, etc.)

Example:
```bash
# Redirect JSON to file, logs visible in terminal
./billing-control account list --customer-id <uuid> > accounts.json
```

### Configuration

Uses the same environment variables as billing-manager:
- `DATABASE_DSN` - Database connection string
- `RABBITMQ_ADDRESS` - RabbitMQ server address
- `REDIS_ADDRESS` - Redis server address
- `REDIS_PASSWORD` - Redis password (optional)
- `REDIS_DATABASE` - Redis database index (default: 0)

# RUN
```
Usage:
  billing-manager [flags]

Flags:
      --database_dsn string                   Database connection DSN
  -h, --help                                  help for billing-manager
      --paddle_price_id_basic string          Paddle price ID for basic plan
      --paddle_price_id_professional string   Paddle price ID for professional plan
      --prometheus_endpoint string            Prometheus metrics endpoint
      --prometheus_listen_address string      Prometheus listen address
      --rabbitmq_address string               RabbitMQ server address
      --redis_address string                  Redis server address
      --redis_database int                    Redis database index
      --redis_password string                 Redis password

Every flag also reads an environment variable with the same name in upper case, for example `DATABASE_DSN`.
```

# EXAMPLE
```
./billing-manager \
        --database_dsn '<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager' \
        --prometheus_endpoint /metrics \
        --prometheus_listen_address :2112 \
        --rabbitmq_address amqp://<user>:<password>@<rabbitmq-host>:5672 \
        --redis_address <redis-host>:6379 \
        --redis_database 1
```

<!-- Updated dependencies: 2026-02-20 -->

# Deploy

bin-billing-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern). See
[docs/operations.md](docs/operations.md#deployment) for the Stack
definition, CI path, and full design/cutover procedure.
