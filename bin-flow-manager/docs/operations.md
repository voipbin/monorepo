# Operations: bin-flow-manager

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|--------------|------------|
| Activeflow stuck in `executing` with no progress | Action dispatch RPC call to downstream service (e.g., call-manager) timed out or returned an error | Check logs for the specific action type; verify the target service (call-manager, tts-manager, etc.) is healthy; check RabbitMQ queue depth |
| `next` endpoint returns error after action completes | The activeflow's `current_action_id` has no successor (last action in the stack) and no stack frame to pop | This is expected at end-of-flow; verify the flow has a terminal action (`hangup`) to avoid callers being left connected |
| Variable substitution returning raw `{{var}}` tokens | Variable was never set (action that should set it failed, or `gather` timed out without input) | Check activeflow variable state; verify gather action received input; check for upstream action errors |
| Activeflow not created when call arrives | Call-manager failed to invoke flow-manager; flow ID not found or customer quota exceeded | Check call-manager logs for RPC errors to flow-manager; verify flow_id exists and belongs to the customer |
| `push_actions` not advancing execution | Pushed stack frame has zero actions, or the activeflow was stopped concurrently | Verify the action list in the push request; check for concurrent `stop` calls; check `activeflow_running` metric |
| High latency on `/execute` or `/next` requests | MySQL slow queries or Redis cache miss on activeflow lookup | Check `receive_request_process_time` histogram; inspect slow query logs; verify Redis connectivity |
| Flow CRUD operations slow | Large action arrays on flows; MySQL table scan on `flows` | Check `flow_crud_total` metric; ensure proper indexing on `customer_id`; consider breaking large flows into sub-flows |

## Schema Migration Failures

Migrations run at startup, before the service connects the cache and the message broker. A failure exits the process with a non-zero code and the container is restarted. Version table: `flow_schema_migrations`.

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. Run `flow-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so, then start again. The image has no shell, so run the command in a one-off container of the same image: `docker run --rm --entrypoint ./flow-control -e DATABASE_DSN=<dsn> <image> migrate force <N>` (the container must reach the database; quote a DSN that holds special characters) |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | The restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | A long transaction holds a metadata lock on a flow table (even `CREATE TABLE IF NOT EXISTS` takes it briefly) | Find the long transaction, then restart. If the database is marked dirty, follow the dirty row |
| `CREATE command denied ... flow_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during a rollback; no action |

`flow-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table when it is missing).

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The service account also needs permission to create tables (for the version table). The database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`, like the install scripts do.

## Debugging Guide

### Key Log Patterns

```bash
# Trace all operations for a specific activeflow UUID
kubectl logs -n voipbin deploy/bin-flow-manager | grep <activeflow-uuid>

# Find action dispatch errors
kubectl logs -n voipbin deploy/bin-flow-manager | grep "actionhandler" | grep -i "error\|fail"

# Find execution loop iterations (each action advance)
kubectl logs -n voipbin deploy/bin-flow-manager | grep "activeflowhandler" | grep -E "next|execute|continue"

# Find variable substitution issues
kubectl logs -n voipbin deploy/bin-flow-manager | grep "variablehandler" | grep -i "error\|missing\|not found"
```

### Tracing an Activeflow

1. **Get the activeflow state** by checking logs or querying via API:
   ```bash
   # Via API (requires auth)
   curl -H "Authorization: Bearer <token>" https://api.voipbin.net/v1/activeflows/<uuid>
   ```

2. **Check the current action** — `current_action_id` in the activeflow shows where execution is paused.

3. **Inspect the stack map** — nested stacks appear in `stack_map`; a non-empty stack indicates a sub-flow is executing.

4. **Check for stuck executions** using the `activeflow_running` gauge — if this is unusually high and `activeflow_ended_total` has stopped increasing, flows may be stuck.

5. **Verify downstream services** — use `action_error_total` metric to identify which action types are failing most often.

### Metrics Checklist

```bash
# Rate of new activeflows created
kubectl exec -n voipbin deploy/bin-flow-manager -- curl -s localhost:9090/metrics | grep activeflow_created_total

# Count of currently running activeflows
kubectl exec -n voipbin deploy/bin-flow-manager -- curl -s localhost:9090/metrics | grep activeflow_running

# Action dispatch errors
kubectl exec -n voipbin deploy/bin-flow-manager -- curl -s localhost:9090/metrics | grep action_error_total
```

## Deployment

bin-flow-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-flow-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-flow-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `rabbitmq_address` | `RABBITMQ_ADDRESS` | _(required)_ | RabbitMQ server address (amqp URL) |
| `prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | _(empty)_ | HTTP path for Prometheus metrics scrape |
| `prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | _(empty)_ | Listen address for metrics HTTP server |
| `database_dsn` | `DATABASE_DSN` | _(required)_ | MySQL DSN (`user:pass@tcp(host:port)/db`) |
| `redis_address` | `REDIS_ADDRESS` | _(required)_ | Redis server address (`host:port`) |
| `redis_password` | `REDIS_PASSWORD` | _(empty)_ | Redis password (optional) |
| `redis_database` | `REDIS_DATABASE` | `0` | Redis logical database index |

## Prometheus Metrics

All metric names are prefixed with `flow_manager_` at runtime.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `action_dispatch_total` | Counter | Total action dispatch calls (labels: `type`) |
| `action_error_total` | Counter | Total action dispatch errors (labels: `type`) |
| `action_executed_total` | Counter | Total actions successfully executed (labels: `type`) |
| `action_exeucte_duration` | Histogram | Action execution duration in seconds (labels: `type`) |
| `activeflow_created_total` | Counter | Total activeflows created |
| `activeflow_duration_seconds` | Histogram | Duration of completed activeflows in seconds |
| `activeflow_ended_total` | Counter | Total activeflows that reached terminal state |
| `activeflow_execute_iterations` | Counter | Total execution step iterations across all activeflows |
| `activeflow_running` | Gauge | Number of activeflows currently in `executing` state |
| `flow_crud_total` | Counter | Total flow CRUD operations (labels: `method`) |
| `receive_request_process_time` | Histogram | RPC request processing time (labels: `type`, `method`) |
| `receive_subscribe_event_process_time` | Histogram | Event subscription processing time (labels: `publisher`, `type`) |

### Shared channel reuse metrics

Metrics of the shared channel reuse (VOIP-1783), exported without the service prefix because `bin-common-handler` registers them once per process. A metric has series only after its first use.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `rabbitmqhandler_rpc_duration_seconds` | Histogram | Time of one RPC from the request to the response or the error (label: `result` = `ok`, `timeout`, `canceled`, `error`) |
| `rabbitmqhandler_rpc_publish_lock_wait_seconds` | Histogram | Wait for the RPC channel lock before the request is published |
| `rabbitmqhandler_rpc_channel_opened_total` | Counter | Opens of the RPC channel (label: `reason` = `initial`, `closed`, `connection_changed`, `publish_error`). Rarely grows in a steady state |
| `rabbitmqhandler_rpc_channel_open_duration_seconds` | Histogram | One RPC channel open and consume (label: `reason`) |
| `rabbitmqhandler_rpc_unmatched_reply_total` | Counter | Responses with no waiting RPC. Growth above the rate of `result="timeout"` is abnormal |
| `rabbitmqhandler_rpc_aborted_total` | Counter | Waiting RPCs ended because the RPC channel closed |
| `rabbitmqhandler_rpc_channel_error_total` | Counter | Closes of the RPC channel with an error by amqp code (label: `code`). Includes the connection level closes of a reconnect |
| `rabbitmqhandler_rpc_error_total` | Counter | Failed open and publish of the RPC channel (label: `stage`). Right after a deploy a growing `open` count can mean that the broker refuses the direct reply-to |
| `rabbitmqhandler_publisher_*`, `rabbitmqhandler_replier_*` | Histogram, Counter | Publish and channel metrics of the event channel and the response channel (labels: `result`, `reason`, `code`, `stage`) |
| `rabbitmqhandler_publisher_publish_at_risk_total`, `rabbitmqhandler_replier_publish_at_risk_total` | Counter | Estimated publishes written in the one to two seconds before a channel close with an error (an upper bound). They can have been discarded by the broker; each increment also writes an error log. Normal value: 0 |

## Webchat SMS verification (sms_code_issue, sms_code_verify, verification_check, phone_number_collect, sms_verification, visitor_verification)

Redis keys (prefix `verify:`, all with a TTL, nothing is persisted elsewhere):

| Key | TTL | Purpose |
|---|---|---|
| `verify:state:<conversation_id>` | pending: 5 min + 60 s (`sms_verification`: `code_timeout` + 24 h), verified: 24 h from the verification (fixed, not extended by later messages) | state hash |
| `verify:cooldown:<conversation_id>` | 30 s | minimum interval between two codes |
| `verify:conv:<conversation_id>` | 24 h | codes issued for the conversation |
| `verify:num10m:<customer_id>:<hash>:<bucket>` | 20 min | codes per customer and number, 10 minutes window |
| `verify:num24h:<customer_id>:<hash>:<bucket>` | 48 h | codes per customer and number, 24 hours window |
| `verify:widget:<widget_id>:<bucket>` | 48 h | codes per widget and UTC day |
| `verify:widgetcap:<widget_id>:<bucket>` | 48 h | marks that the cap notice of the day was given |
| `verify:failed:<conversation_id>` | 24 h | the reason of the failure of `sms_verification` (written by `sms_verification` and `visitor_verification` with method `sms` only, read by them and by `verification_check`) |

Limits (constants in `models/verification`): code 5 minutes, 3 wrong codes, verified 24 hours (it must not be shorter than the 24 hours of the counter of the codes of a conversation, which starts earlier and so ends first), 30 seconds between codes of a conversation, 5 codes per conversation, 3 per 10 minutes and 10 per 24 hours per customer and number, 300 per widget and UTC day. The windows are fixed windows, so a number can get up to twice the limit around a window edge.

Metrics: `flow_manager_verification_issue_total{result}`, `flow_manager_verification_verify_total{result}`, `flow_manager_sms_verification_total{outcome}` (the steps that `sms_verification` handled; outcome is verified, code_sent, wrong_code, retry, failed or error), `flow_manager_verification_check_total{outcome}` (the runs of `verification_check`; outcome is verified, pending, failed (the conversation has failed, goes to the same target as pending; `flow_manager_sms_verification_total` has an outcome with the same name for the step of that action), none or error), `flow_manager_phone_number_collect_total{outcome}` (the runs of `phone_number_collect`; outcome is collected, invalid_number, ask_phone, ignored or error), `flow_manager_verification_widget_cap_total` (the first time a widget reaches the cap of a day; the widget id is in the warning log).

`visitor_verification` counts in `flow_manager_sms_verification_total` or `flow_manager_email_verification_total` by its `method`, so both counters hold the two actions together. The steps with no code waiting that `phone_number_collect` and `email_collect` count in their own counters have these outcomes there: `ask_phone` and `invalid_number` (sms), `ask_email` and `invalid_email` (email). A step with an option that has no usable `method` is not counted.

Logs: the service logs at debug level, and the shared debug logs print the substituted action options and the variable maps. A logrus hook (`pkg/logredact`, registered in `initLog`) replaces the full phone number, the issued code and the code entered by the visitor with `[REDACTED]` in the log entries (message, fields, errors, nested option and variable maps). The log level and the other variables are not changed. Known limits: a visitor message that is only a phone number shape (7 digits or more) or a number of 4 to 8 digits (a possible code) is also redacted in its variable, and a registered code of 4 to 8 digits redacts the same standalone number in any log line for 2 hours, and the same input logged by other services or inside a free text sentence is not covered (see the design document, 3.11).

If redis loses the keys, every conversation is `none` and the visitor asks for a new code. Deploying an older image makes the two action types skipped without an error, and `verify.*` variables are not set.

The code is sent through `POST /v1/messages/redacted` of message-manager, so the stored message, its events and the conversation message hold `[redacted]`.

Deploy and rollback of the redacted send:

- Deploy message-manager before flow-manager. Until message-manager has the route, a send answers 404, no code is sent (`verify.issue_reason` is `internal`) and the send is not given back to the counters.
- While instances of an older flow-manager still run, the messages that they send store the code.
- A rollback of flow-manager stores the code again. Prefer a forward fix. When message-manager must be rolled back too, roll flow-manager back before message-manager.

## Webchat email verification (email_collect, email_verification, verification_check with method email)

The keys are the ones of the SMS verification with the prefix `verifyemail:` (state, cooldown, conv, num10m, num24h, widget, widgetcap, failed), with the same lives and limits. The two methods share no key: not the state, not a failure and not a counter, so the widget cap is counted per method. The `num10m` and `num24h` keys hold a hash of the lower case address without the `+` part of the local part.

Metrics: `flow_manager_email_verification_total{outcome}`, `flow_manager_email_collect_total{outcome}`. The widget cap is counted by `flow_manager_verification_widget_cap_total`.

The code is sent through `POST /v1/emails/redacted` of email-manager, so the stored email, its events and the conversation message hold placeholders.

Deploy and rollback:

- Deploy email-manager before flow-manager, and the flow editor after them. Until email-manager has the route, a send answers 404 and no code is sent.
- Create flows with the new actions only after all instances run the new version. An older flow-manager skips `email_collect` and `email_verification` and ignores `method`, so the gate of such a flow is open while versions are mixed.
- A rollback of flow-manager opens the gate of the email verification flows in the same way. Prefer a forward fix. When a rollback is needed, roll flow-manager back before email-manager.

## visitor_verification: deploy and rollback

- Create flows with `visitor_verification` only after all flow-manager instances run a version that has it. An older flow-manager skips an action type that it does not know, so the gate of such a flow is open while versions are mixed.
- A rollback of flow-manager opens the gate of these flows in the same way. Prefer a forward fix.
