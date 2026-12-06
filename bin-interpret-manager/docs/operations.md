# bin-interpret-manager Operations

## Configuration

| Variable | Flag | Meaning |
|----------|------|---------|
| `DATABASE_DSN` | `database_dsn` | MySQL DSN |
| `RABBITMQ_ADDRESS` | `rabbitmq_address` | RabbitMQ address |
| `REDIS_ADDRESS` | `redis_address` | Redis address (default `127.0.0.1:6379`) |
| `REDIS_PASSWORD` | `redis_password` | Redis password |
| `REDIS_DATABASE` | `redis_database` | Redis database index (default `1`) |
| `PROMETHEUS_ENDPOINT` | `prometheus_endpoint` | Metrics path (default `/metrics`) |
| `PROMETHEUS_LISTEN_ADDRESS` | `prometheus_listen_address` | Metrics listen address (default `:2112`) |
| `GOOGLE_API_KEY` | `google_api_key` | Translation API key. Empty or an unresolved `[[...]]` placeholder disables the interpretation. Never logged |
| `INTERPRET_TRANSLATE_MODEL` | `translate_model` | Translation model (default `gemini-3.5-flash-lite`). The `reasoning_effort` field is omitted from the request for exactly this model name, because the model rejects it; any other name keeps the field |
| `INTERPRET_MAX_SESSIONS_PER_CUSTOMER` | `max_sessions_per_customer` | Concurrent active sessions per customer (default `20`, a value below 1 uses the default). Sessions are per call and a two party connect uses two, so the default is 20 |

## Database load notes

- A call hangup of the platform runs `InterpretListUnboundByPeerCall` (`status = initiating AND call_id IS NULL AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL AND peer_call_id = ?`) because with a peer only connect no session has the hanging up call. It uses the `idx_interpret_interprets_peer_call_id` index, so every hangup event may cost one indexed query.
- The reaper bind retry reads at most a bounded number of unbound peer rows per pass (`InterpretListUnbound`).
- The migrations 000002 to 000008 only add nullable columns and the `call_id` index with `ALGORITHM=INPLACE, LOCK=NONE`. Their down files drop them and are marked lossy.

## Metrics

The orchestration step adds `interpret_session_total{result}`, `interpret_session_active`, `interpret_utterance_total{result}`, `interpret_latency_seconds{stage}` (stages `stt_final_to_say`, `say_to_play_est` and `translate`; `translate` is the time of one successful translation call, a failed call is not observed), `interpret_echo_dropped_total` and `interpret_store_error_total`. The request handler adds its own `interpret_manager_*` request and circuit breaker metrics.

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| The startup log says `translate_key_configured: false` | `GOOGLE_API_KEY` is empty or the deployment variable is not resolved | Bind the variable of the deployment and restart the stack |
| The daemon exits at startup with a migration error | A dirty or locked migration state | See the next section |

## Schema Migration Failures

Migrations run at startup before the service connects the cache. A failure exits the process with a non-zero code. The recovery steps (dirty database, lock timeout) are in `docs/workflows/service-owned-migrations.md`; the CLI is `interpret-control migrate status|up|down|force`.

## Debugging Guide

```bash
cd bin-interpret-manager && go build -o ./bin/ ./cmd/...
go test ./...
golangci-lint run -v --timeout 5m

# Migration status against a local throwaway database
./bin/interpret-control migrate status
```
