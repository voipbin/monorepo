# agent-manager
The agent-manager manages the agents.

# Usage
```
Usage:
  agent-manager [flags]

Flags:
      --database_dsn string                Database connection DSN
  -h, --help                               help for agent-manager
      --password_reset_base_url string     Base URL for password reset links (default "https://api.voipbin.net")
      --prometheus_endpoint string         Prometheus metrics endpoint
      --prometheus_listen_address string   Prometheus listen address
      --rabbitmq_address string            RabbitMQ server address
      --redis_address string               Redis server address
      --redis_database int                 Redis database index
      --redis_password string              Redis password

Every flag also reads an environment variable with the same name in upper case, for example `DATABASE_DSN`.
```

# RabbitMQ RPC

## Queues
Request queue
```
bin-manager.agent-manager.request
```

Event exchange
```
bin-manager.event
```

## Events

### agent_created
Event for agent's create.

### agent_updated
Event for agent's update.

### agent_status_updated
Event for agent's status change.

### agent_deleted
Event for agent's delete.

# Agent
agent is a person who handles incoming or outgoing calls. Normally, they will answer the calls where in the queue.

## Status
Agent has status.

```
	StatusAvailable Status = "available" // available
	StatusAway      Status = "away"      // away
	StatusBusy      Status = "busy"      // busy
	StatusOffline   Status = "offline"   // offline
```

# Tag
Represents agent's skills and groups.


<!-- Updated dependencies: 2026-02-20 -->

# Deploy

bin-agent-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern). See
[docs/operations.md](docs/operations.md#deployment) for the Stack
definition, CI path, and full design/cutover procedure.

Production deploy runs only from `main` (see `deploy_filters` in `.circleci/config_work.yml`).
