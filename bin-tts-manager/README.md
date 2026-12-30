# tts-manager

text-to-speech manager.

# Usage
```
Usage:
  tts-manager [flags]

Flags:
      --database_dsn string                MySQL database connection string
      --gcp_tts_endpoint string            GCP TTS endpoint
  -h, --help                               help for tts-manager
      --prometheus_endpoint string         Prometheus metrics endpoint
      --prometheus_listen_address string   Prometheus listen address
      --rabbitmq_address string            RabbitMQ server address
      --redis_address string               Redis server address
      --redis_db int                       Redis database number
      --redis_password string              Redis server password
```

# Example
```
POD_IP=<media-http-host> HOSTNAME=<instance-name> GOOGLE_APPLICATION_CREDENTIALS=<service-account-key.json> ./tts-manager \
    --database_dsn "<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager" \
    --rabbitmq_address "amqp://<user>:<password>@<rabbitmq-host>:5672" \
    --redis_address "<redis-host>:6379" \
    --prometheus_endpoint "/metrics" \
    --prometheus_listen_address ":2112"
```

<!-- Updated dependencies: 2026-02-20 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-tts-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.
