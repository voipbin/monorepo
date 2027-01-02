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
| `INTERPRET_TRANSLATE_MODEL` | `translate_model` | Translation model (default `gemini-3.5-flash-lite`). The `reasoning_effort` field is omitted from the request for exactly this model name, because the model rejects it; any other name keeps the field with the value `none`. Check that a new model accepts `none` before switching to it: `gemini-helium` does, `gemini-3.8-flash` rejects it |
| `INTERPRET_MAX_SESSIONS_PER_CUSTOMER` | `max_sessions_per_customer` | Concurrent active session slots per customer (default `20`, a value below 1 uses the default). Sessions are per call; a `both` session uses two slots, any other session one |

## Database load notes

- A call hangup of the platform runs `InterpretListUnboundByPeerCall` (`status = initiating AND call_id IS NULL AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL AND peer_call_id = ?`) because with a peer only connect no session has the hanging up call. It uses the `idx_interpret_interprets_peer_call_id` index, so every hangup event may cost one indexed query.
- The reaper bind retry reads at most a bounded number of unbound peer rows per pass (`InterpretListUnbound`).
- The migrations 000002 to 000008 only add nullable columns and the `call_id` index with `ALGORITHM=INPLACE, LOCK=NONE`. Their down files drop them and are marked lossy.
- The migrations 000010 to 000017 add the columns of the leg scoped direction one statement per file with `ALGORITHM=INPLACE, LOCK=NONE`: `direction varchar(8) NOT NULL DEFAULT 'out'`, `voice_id varchar(128) NOT NULL DEFAULT ''`, `in_transcribe_id`, `in_prev_transcribe_id`, `in_speaking_id` (binary(16) NULL), `in_speaking_pod_id` (varchar(255) NULL), `in_transcribe_generation` (int NOT NULL DEFAULT 0) and `in_tm_rotate` (datetime(6) NULL). No destructive step, no data conversion. Their down files drop the columns and are marked lossy (the direction and the in flow columns of in and both sessions are lost). The old image lists its columns explicitly, so it ignores the new ones.
- The reaper scan of the rotations (`InterpretReapCandidates`) filters on `tm_rotate <= ? OR in_tm_rotate <= ?` and orders by `LEAST(COALESCE(tm_rotate, in_tm_rotate), COALESCE(in_tm_rotate, tm_rotate))`; it runs every reaper tick on the `status` index and the table holds a row per interpretation, so the scan is small.
- The limit count is a `SUM(CASE ...)` over the active rows of one customer (the `customer_id` index).

## Rolling deploy

The columns are added before the code that needs them (the migrations run at startup, before the service listens). An out session is identical to a session of the previous image in its columns and keys, so any replica handles it. An in or both session is invisible to a replica of the previous image for events (the separate `confbridge_set_dir` set) and for transcripts (the separate `transcribe_in` key). The flow keys are additional and not read by the old replicas, so while a session that an old replica created is still `starting` an overlapping in session can pass (the legacy fallback judges progressing sessions only). A start of an in flow fails closed when transcribe-manager does not know `call_join` or call-manager does not know `join_volume`; the whole row fails and the out flow is cleaned up. Rollback is forward only (revert the commit and redeploy): the reaper expires the in rows that an old image treats as out rows without media.
## Metrics

The service has `interpret_manager_interpret_session_total{result}`, `interpret_manager_interpret_session_active`, `interpret_manager_interpret_utterance_total{result}`, `interpret_manager_interpret_latency_seconds{stage}` (stages `stt_final_to_say`, `say_to_play_est` and `translate`; `translate` is the time of one successful translation call, a failed call is not observed), `interpret_manager_interpret_echo_dropped_total`, `interpret_manager_interpret_store_error_total`, `interpret_manager_interpret_out_of_order_total` and `interpret_manager_subscribe_event_process_time{publisher,type}`. The request handler adds its own request and circuit breaker metrics with the same prefix.

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| The startup log says `translate_key_configured: false` | `GOOGLE_API_KEY` is empty or the deployment variable is not resolved | Bind the variable of the deployment and redeploy the stack |
| The daemon exits at startup with a migration error | A dirty or locked migration state | See the next section |
| A start with `in` or `both` ends `start_failed` | transcribe-manager or call-manager of an older image rejects `call_join` or `join_volume` | Deploy the other services of the change |
| A request fails with `ALREADY_INTERPRETING` although the call has no session | The flow of the call is interpreted from the other leg (an out session on the peer call covers the in flow) | Stop the session of the other leg |

## Schema Migration Failures

Migrations run at startup before the service connects the cache. A failure exits the process with a non-zero code. For a dirty database, stop the container, check whether the statement of migration N was applied, run `interpret-control migrate force <N>` if so or `force <N-1>` if not (for N=1 use `force -- -1`), then start again. A lock timeout is retried by the restart. The CLI is `interpret-control migrate status|up|down|force`.

## Debugging Guide

```bash
cd bin-interpret-manager && go build -o ./bin/ ./cmd/...
go test ./...
golangci-lint run -v --timeout 5m

# Migration status against a local throwaway database
./bin/interpret-control migrate status
```
