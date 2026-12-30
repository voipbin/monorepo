# flow-manager

The flow-manager manages the flows.

# Usage
```
$ ./flow-manager -h
Usage:
  flow-manager [flags]

Flags:
      --database_dsn string                Database connection DSN
      --prometheus_endpoint string         Prometheus metrics endpoint
      --prometheus_listen_address string   Prometheus listen address
      --rabbitmq_address string            RabbitMQ server address
      --redis_address string               Redis server address
      --redis_database int                 Redis database index
      --redis_password string              Redis password
```

## Example
```
$ ./flow-manager \
--prometheus_endpoint /metrics \
--prometheus_listen_address :2112 \
--database_dsn '<db-user>:<db-password>@tcp(<db-host>:3306)/bin_manager' \
--rabbitmq_address 'amqp://<rabbitmq-user>:<rabbitmq-password>@<rabbitmq-host>:5672' \
--redis_address <redis-host>:6379 \
--redis_database 1
```

# RabbitMQ RPC

## Qeueue
Queue name: bin-manager.flow-manager.request

## Request
RPC request
```
{
  "uri": "<string>",
  "method": "<string>",
  "data_type": "<string>"
  "data": {...},
}
```
* uri: The target uri destination.
* method: Capitalized http methods. POST, GET, PUT, DELETE, ...
* data_type: Type of data. Mostly, "application/json".
* data: data

## Response
RPC response
```
{
  "status_code": <number>,
  "data_type": "<string>"
  "data": "{...}"
}
```
* status_code: Status code.
* data_type: Type of data.
* data: data.

# URI string

# Restful APIs

## /activeflows POST
Creates a new activeflow.

### example
```
request
{
  "uri": "/v1/activeflows",
  "method": "POST",
  "data_type": "application/json"
  "data": {"customer_id": "<customer-id>", "reference_type": "call", "reference_id": "1eb4ed62-05ef-11eb-9354-eb6fe8497be5", "flow_id": "2f68edd4-05ef-11eb-8beb-0f9f9c21b69c"}
}

response
{
  ...
}
```

## /activeflows/<id>/next GET
Returns next action of the given activeflow.

### example
```
request
{
  "uri": "/v1/activeflows/cec5b926-06a7-11eb-967e-fb463343f0a5/next",
  "method": "GET",
  "data_type": "application/json"
  "data": {"current_action_id": "6a1ce642-06a8-11eb-a632-978be835f982"}
}

response
{
  ...
}
```

## /flows/<flow-id>
Returns registered flow info.

## /flows/<flow-id>/actions PUT
Replaces the actions of the flow.

## /flows/<flow-id>/actions/<action-id>
Returns registered action.

### example
```
request
{
  "uri": "/v1/flows/3271831e-880f-11ea-bc66-4f3de31bc41e/actions/7e4ae910-880f-11ea-b08b-dbc017c70055",
  "method": "GET",
  "data_type": "application/json"
  "data": {},
}

response
{
  "status_code": 200,
  "data": {
    "id": "7e4ae910-880f-11ea-b08b-dbc017c70055",
    "next_id": "93835308-880f-11ea-97f7-f71252fc3528",
    "type": "answer",
    "tm_execute": null
  }
}
```

# Build

```
$ go mod vendor
$ go build ./cmd/...
```

# Resources

## flow

See `models/flow/flow.go`.

## activeflow

See `models/activeflow/activeflow.go`.

## action
See `TypeListAll` in `models/action/action.go`.

<!-- Updated dependencies: 2026-02-20 -->

# Deploy

bin-flow-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern). See
[docs/operations.md](docs/operations.md#deployment) for the Stack
definition, CI path, and full design/cutover procedure.
