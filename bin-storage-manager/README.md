# storage-manager

# Usage
```
Usage:
  storage-manager [flags]

Flags:
      --database_dsn string                Data Source Name for database connection (e.g., user:password@tcp(localhost:3306)/dbname) (default "testid:testpassword@tcp(127.0.0.1:3306)/test")
      --gcp_bucket_name_media string       GCP bucket name for media storage.
      --gcp_bucket_name_tmp string         GCP bucket name for tmp storage.
      --gcp_project_id string              GCP project id.
  -h, --help                               help for storage-manager
      --prometheus_endpoint string         URL for the Prometheus metrics endpoint (default "/metrics")
      --prometheus_listen_address string   Address for Prometheus to listen on (e.g., localhost:8080) (default ":2112")
      --rabbitmq_address string            Address of the RabbitMQ server (e.g., amqp://guest:guest@localhost:5672) (default "amqp://guest:guest@localhost:5672")
      --redis_address string               Address of the Redis server (e.g., localhost:6379) (default "127.0.0.1:6379")
      --redis_database int                 Redis database index to use (default is 1) (default 1)
      --redis_password string              Password for authenticating with the Redis server (if required)
```

These flags have no effect, and the defaults shown for the database, RabbitMQ and Redis are not applied. The service reads the environment variables (see [docs/operations.md](docs/operations.md)).

# Example
```
GOOGLE_APPLICATION_CREDENTIALS=<service-account-key.json> \
    DATABASE_DSN="<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager" \
    RABBITMQ_ADDRESS="amqp://<user>:<password>@<rabbitmq-host>:5672" \
    REDIS_ADDRESS="<redis-host>:6379" \
    REDIS_DATABASE="1" \
    GCP_PROJECT_ID="<project-id>" \
    GCP_BUCKET_NAME_MEDIA="<media-bucket>" \
    GCP_BUCKET_NAME_TMP="<tmp-bucket>" \
    PROMETHEUS_ENDPOINT="/metrics" \
    PROMETHEUS_LISTEN_ADDRESS=":2112" \
    ./storage-manager
```

<!-- Updated dependencies: 2026-03-30 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-storage-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.
