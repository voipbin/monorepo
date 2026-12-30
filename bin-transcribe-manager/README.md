# transcribe-manager

Speech-to-text service.

# Queues
* bin-manager.transcribe-manager.request : Listening queue for all transcribe-managers
* bin-manager.transcribe-manager-<uuid>.request : Listening queue for specific transcribe-manager.
* bin-manager.event : Exchange that the events are published to

# Example
```
GOOGLE_APPLICATION_CREDENTIALS=<service-account-key.json> ./transcribe-manager \
    --database_dsn "<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager" \
    --rabbitmq_address "amqp://<user>:<password>@<rabbitmq-host>:5672" \
    --redis_address "<redis-host>:6379" \
    --redis_database "1" \
    --prometheus_endpoint "/metrics" \
    --prometheus_listen_address ":2112"
```

<!-- Updated dependencies: 2026-02-20 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-transcribe-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.
