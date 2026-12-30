# Operations: bin-call-manager

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|--------------|------------|
| Calls stuck in `dialing` or `ringing` forever | ARI event delivery stopped (RabbitMQ queue `bin-manager.call-manager.subscribe`, bound to the `asterisk.all.event` exchange, is not being consumed) | Check RabbitMQ connection; verify `voip-asterisk-proxy` is running and publishing events; check that `call_manager_ari_event_listen_total` increases |
| `recording_start` returns error immediately | Recording already active on the resource (another `recording_id` is set) | Call `/recording_stop` first; check `recording_id` field on the call/confbridge |
| Calls created but media does not flow | Confbridge or bridge was not created in Asterisk; mismatch between DB state and Asterisk state | Check `bridge_id` on the confbridge; verify Asterisk bridge exists via asterisk-proxy; use `call-control` CLI to inspect DB state |
| `external-media` requests fail with Asterisk error | Asterisk snoop channel creation failed; Asterisk WebSocket port not reachable | Verify `asterisk_ws_port` configuration; check Asterisk logs for snoop channel errors; verify network connectivity between the call-manager container and Asterisk |
| High call create latency | MySQL slow queries on `call_calls` table; Redis cache miss storm | Check `call_create_total` and `receive_request_process_time` metrics; run `EXPLAIN` on slow queries; verify Redis is reachable |
| Confbridge does not terminate when last call leaves | `no_auto_leave` flag is set, or `conference` type (does not auto-terminate) | Check confbridge `flags` and `type`; send explicit `/terminate` if stuck in `progressing` |
| Calls orphaned after an Asterisk container died | Calls left in `progressing` status with no Asterisk channels | Call recovery (automatic on container death, or `/v1/recovery`) moves the calls it can. For the rest, the channel health check declares the channel dead about 30 to 40 s after the container dies and runs the hangup for it (fake `ChannelDestroyed`); the call health check finishes a call about 30 to 40 s after its channel ended. If a call is still stuck, see "Stale non-final calls"; as a last resort use `call-control call update-status` to force `hangup` status (the real destroy event still runs the full cleanup for it, because the call has no `tm_hangup`) |
| Outbound call fails immediately | Destination country not in the whitelist; no dial route, or all dial routes exhausted; outbound config codec mismatch (SIP destinations only) | Check `call_outbound_whitelist_rejected_total` metric; verify the `destination_whitelist` and `codecs` of the outbound config; check route-manager for routing entries |

## Stale non-final calls

A call must end in `hangup`. Two health checks make sure of it, one per call (`callhandler/health.go`) and one per channel (`channelhandler/health.go`). Each checks every 10 s and acts after more than 2 failed checks, so a stuck call is finished about 30 to 40 s after its channel ended, or about 40 s after its creation when its channel row never appeared.

- A `canceling` or `terminating` call whose channel ended, but whose `ChannelDestroyed` event was dropped (for example the event arrived before `StasisStart` and the channel type was still empty), is finished through `Hangup`: hangup reason `cancel`, `hangup_by` `local`.
- A `dialing` or `canceling` call that never got a channel row (the channel create request failed) is finished as `failed` (`hangup_by` `local`) with the activeflow stopped. The groupcall is not notified: the groupcall caller already updates its counters on the create error.
- A channel that stops answering Asterisk is ended by a fake `ChannelDestroyed` event, which runs `Hangup` for the call channel. The check cannot tell a dead Asterisk from a failing ARI request, so an ARI request outage that lasts longer than about 40 s while the event WebSocket still works can end live calls in the database (the media may continue) and mark their channels deleted; real events that arrive later do not change the finished calls.
- `Hangup` returns at once for a call that has `tm_hangup`, so a late real `ChannelDestroyed` event does not hang up a finished call a second time. A call forced to the `hangup` status with `call-control` has no `tm_hangup` and still gets the full cleanup.

Log lines that show the mechanism: `Exceeded max call health check retry count`, `Exceeded max channel health check retry count`, `The call has no channel. Hanging up the call.`, `The call has hungup already. Skipping.`

Detection query (read-only). After each bin-call-manager or Asterisk deploy, check for calls that are not final after 2 hours (the longest answered call seen in 90 days was 3599 s):

```sql
SELECT status, COUNT(*) FROM call_calls WHERE tm_hangup IS NULL AND status <> 'hangup' AND tm_create < NOW() - INTERVAL 2 HOUR GROUP BY status;
```

A non-zero result means a case the health checks do not cover (a call forced to `hangup` with `call-control` has no `tm_hangup` by design and is excluded by the status condition). There is no periodic job that cleans such rows and no alert; add one only if this query returns rows again after this behavior is deployed. This does not look at `call_groupcalls`, whose call count a failed group member can leave above zero (existing behavior).

## Debugging Guide

### Key Log Patterns

```bash
# Trace a specific call by UUID
docker compose -p bin-call-manager logs --since 1h call-manager | grep <call-uuid>

# Find ARI event processing errors
docker compose -p bin-call-manager logs --since 1h call-manager | grep "processEventAsteriskProxy\|EventHandler" | grep '"severity":"ERROR"'

# Find confbridge join/leave events
docker compose -p bin-call-manager logs --since 1h call-manager | grep "confbridge" | grep -iE "join|leave|terminat"

# Find recording failures
docker compose -p bin-call-manager logs --since 1h call-manager | grep "recording" | grep -i "error\|fail"

# Find outbound dial route failures
docker compose -p bin-call-manager logs --since 1h call-manager | grep "dialroute\|whitelist"
```

### Tracing a Call

1. **Get call state from DB/cache** using the `call-control` CLI:
   ```bash
   ./bin/call-control call get --id <uuid>
   ```

2. **Check the call's channel and bridge IDs** — if `channel_id` is empty but status is `progressing`, the call is likely orphaned.

3. **Check confbridge membership** — if `confbridge_id` is set, fetch the confbridge to see `channel_call_ids`.

4. **Check metrics** for the time window:
   - `call_create_total` — rate of new calls
   - `call_hangup_total` — rate of hangups
   - `ari_event_listen_total{type="ChannelDestroyed"}` — Asterisk channel destruction rate
   - `call_duration_seconds` — histogram of call durations (p99 spike indicates stuck calls)

5. **Check RabbitMQ** for queue depth on `bin-manager.call-manager.request` — if depth is growing, the service is overloaded or stuck.

### call-control CLI

Direct DB/cache tool for emergency inspection or repair (connects to RabbitMQ at start):

```bash
# Get call
./bin/call-control call get --id <uuid>

# Force-update call status (use only for orphaned calls)
./bin/call-control call update-status --id <uuid> --status hangup

# Delete call record
./bin/call-control call delete --id <uuid>
```

All output is JSON (stdout); logs go to stderr.

## Dial route statistics

`POST /v1/calls/dialroute-stats` (used by the provider diagnosis `history.calls` step) runs one aggregate query on `call_calls`. `dialroute_id` has no index, so the cost is bounded by the request limits: at most 500 route ids, a window of at most 25 hours, an end not more than 5 minutes ahead, 2 queries at once per replica (a third gets `429` reason `DIALROUTE_STATS_BUSY`) and a 10 second query timeout. A log line holds the id count, the window and the elapsed time only. The server side may keep running a query after the client timeout; watch the database slow query log if the step is used often.

## Database Migrations

The service applies the migrations of its seven tables itself (`migrations/`, embedded) on every start, after the database connection and before the cache and RabbitMQ; version table `call_schema_migrations`.

| Situation | Behavior | Action |
|-----------|----------|--------|
| No pending migration | log `no pending migrations`, normal start | none |
| Pending migration | applied under a MySQL named lock, then normal start; two instances serialize | none |
| Database version higher than the image | skipped with a warning, normal start | none |
| Database marked dirty (a migration failed half way) | the start is refused, the container restarts in a loop | stop the container, check whether the failed file was applied, then `call-control migrate force <version>` against that database |
| Lock not obtained within 10 seconds | the start fails and the container restarts | none, a restart retries |
| Database account may not create tables | the start fails and the container restarts | grant CREATE on the service database |

Check the state with `./bin/call-control migrate status` (database only). The new database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`. File rules and checks: [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md).

## Deployment

bin-call-manager is the Komodo-managed deploy pilot (VOIP-1342) — the first
`bin-*-manager` service to move off `voipbin/voipbin`'s `install/`
(`versions.lock`/`ssh-deploy.sh`) mechanism. VOIP-1347 (Tier 1 rollout)
followed with 16 more services on the same pattern, and the other deployed
`bin-*-manager` services followed after it.

- **Stack definition:** `bin-call-manager/komodo/docker-compose.yml` (git
  is the source of truth for structure; Komodo only executes it on
  request — no polling/webhook auto-deploy).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes the
  built image tag, then `.circleci/scripts/komodo-api-deploy.sh` pushes
  the file's content to Komodo (`UpdateStack`) and triggers a deploy
  (`DeployStack`) over `https://<komodo-domain>`, gated by the
  `bin-call-manager-deploy` job's poll/running checks.
- **Break-glass fallback:** `.circleci/scripts/komodo-api-deploy-ssh-fallback.sh`
  (SSH tunnel to <prod-host>, unchanged from VOIP-1341) for use if the public
  HTTPS endpoint itself is unreachable.
- **Full design, cutover sequencing, and rollback procedure:**
  [docs/plans/2026-08-16-komodo-call-manager-cutover-design.md](../../docs/plans/2026-08-16-komodo-call-manager-cutover-design.md)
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
| `homer_api_address` | `HOMER_API_ADDRESS` | _(empty)_ | Homer SIP capture API base URL (optional) |
| `homer_auth_token` | `HOMER_AUTH_TOKEN` | _(empty)_ | Homer API authentication token (optional) |
| `homer_whitelist` | `HOMER_WHITELIST` | _(empty)_ | Comma-separated IPs whose capture rows Homer excludes from the recovery query (the Kamailio outer interface). Call recovery reconstructs the dialog from the remaining rows and fails closed when copies of the same message differ, so this must exclude the hops that rewrite Contact or Record-Route |
| `asterisk_ws_port` | `ASTERISK_WS_PORT` | `8088` | Asterisk WebSocket port for ARI/external-media connections |

Call recovery always runs (no on/off setting). A recovered call logs `Switched the call to the recovery channel`. Expected noise during a switch: the old channel's late destroy after a switch (real, or the fake destroy that the channel health check publishes for the old channel), and a recovery leg the remote refused. No call is owned by such a channel, so `Hangup` finds no call at its first lookup by channel, writes `The channel owns no call` at debug level and returns `ErrCallNotFoundByChannel`; `ARIChannelDestroyed` turns that into no error, so no error line is logged on the way up. The same holds for the destroy of an incoming call that was rejected before a call was made. A failure of that lookup other than not found, or a failure after the call was found, is still logged as an error and returned. The event is not redelivered.

## Prometheus Metrics

All metric names are prefixed with `call_manager_` at runtime, except the shared channel reuse metrics and the DB pool metrics below.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `ari_event_listen_process_time` | Histogram | Time to process one ARI event (labels: `asterisk_id`, `type`) |
| `ari_event_listen_total` | Counter | Total ARI events received (labels: `type`, `asterisk_id`) |
| `bridge_create_total` | Counter | Total bridge rows created, counted when the row is inserted (before the Asterisk request when the service creates the bridge, or at the `BridgeCreated` event for a bridge it did not create). A bridge whose creation failed is counted here but not in `bridge_destroy_total` |
| `bridge_destroy_total` | Counter | Total bridge rows ended by the Asterisk `BridgeDestroyed` event, counted once per bridge. A row ended by the cleanup of a failed start, or by a delete that the Asterisk answered with not found, is not counted |
| `call_action_process_time` | Histogram | Time to execute a call action |
| `call_action_total` | Counter | Total call actions executed |
| `call_create_total` | Counter | Total calls created |
| `call_duration_seconds` | Histogram | Duration of completed calls in seconds |
| `call_hangup_total` | Counter | Total calls hung up |
| `outbound_config_fetch_error_total` | Counter | Outbound config lookup errors |
| `call_outbound_whitelist_rejected_total` | Counter | Outbound calls rejected by whitelist |
| `channel_create_total` | Counter | Total Asterisk channels created |
| `channel_hangup_total` | Counter | Total Asterisk channels hung up |
| `channel_transport_direction_total` | Counter | Channels by transport direction (labels: `direction`) |
| `confbridge_close_total` | Counter | Total confbridges closed |
| `confbridge_create_total` | Counter | Total confbridges created |
| `confbridge_duration_seconds` | Histogram | Duration of completed confbridges in seconds |
| `confbridge_join_total` | Counter | Registered, but no code increments it |
| `conference_leave_total` | Counter | Registered, but no code increments it |
| `external_media_start_total` | Counter | Total external media streams started |
| `external_media_stop_total` | Counter | Total external media streams stopped |
| `media_stream_push_total` | Counter | Push media stream (`media_stream_start`) setups by `result` |
| `groupcall_create_total` | Counter | Registered, but no code increments it |
| `receive_request_process_time` | Histogram | RPC request processing time (labels: `type`, `method`) |
| `recording_end_total` | Counter | Total recordings ended |
| `recording_start_total` | Counter | Total recordings started |
| `subscribe_event_process_time` | Histogram | Event subscription processing time (labels: `publisher`, `type`) |
| `subscribe_event_process_seconds` | Histogram | Same interval as `subscribe_event_process_time`, in seconds, buckets from 0.5 ms (labels: `publisher`, `type`) |
| `ari_event_listen_process_seconds` | Histogram | Same interval as `ari_event_listen_process_time`, in seconds, buckets from 0.5 ms (labels: `asterisk_id`, `type`) |
| `db_query_seconds` | Histogram | Time of one database statement (labels: `op`, `result`) |
| `cache_op_seconds` | Histogram | Time of one Redis command (labels: `op`, `result`) |
| `stasis_start_stage_seconds` | Histogram | Time of one stage of the StasisStart handling (labels: `level`, `stage`) |

### Subscribe event processing metrics (VOIP-1794)

These metrics split the time of one subscribed event into the parts that the older `*_process_time` histograms cannot show. Design: [plans/2026-12-16-voip-1794-subscribe-event-instrumentation-design.md](../../docs/plans/2026-12-16-voip-1794-subscribe-event-instrumentation-design.md).

- `subscribe_event_process_seconds` and `ari_event_listen_process_seconds` observe the same intervals as the millisecond histograms. The first one covers the whole `processEventAsteriskProxy` for ARI events (the ARI parse included) and the second one only the handler call, so for `publisher="asterisk-proxy"` over a window where the two counts are equal the difference of the sums is the parse and dispatch preparation. An ignored event (publisher or type not matched) is observed by neither metric. An ARI type without a handler is observed by the subscribe metric only (as before). The handler error is logged and swallowed, so there is no `result` label.
- `db_query_seconds{op,result}`: `op` is `<verb>.<table>` (`select`, `insert`, `update`, `delete` on the seven tables of the service, for example `select.call_calls`), `tx_begin`, `tx_commit`, `tx_rollback` or `other` (a statement that the parser does not recognize; the test run fails when the existing tests produce one). The time contains the wait for a pool connection and the round trip, and ends when the rows are available (the row scan is not included). The time that a transaction holds its row locks is not an observation.
- `cache_op_seconds{op,result}`: `op` is the Redis command (`get`, `set`, `setnx`, `del`, `hget`, `hgetall`, `hmget`, `mget`, `ping`, `hset`, `expire`, `eval`, `evalsha`), `pipeline`, `tx_pipeline` or `other`. The time contains the pool wait and the client retries. A missing key is `ok`. A `NOSCRIPT` answer of `evalsha` is `ok` and is followed by an `eval` observation (after a Redis or process restart one script call can appear as two observations).
- `stasis_start_stage_seconds{level,stage}`: level `top` stages (`channel_get`, `channel_update`, `context_start`, `error_hangup`) do not overlap each other. Level `sub` stages run inside `context_start` and do not overlap each other: `delayed_hangup_set`, `number_lookup`, `customer_validate`, `balance_validate`, `bridge_add`, `owner_resolve`, `activeflow_create`, `call_create`, `variables_set`, `action_next`, `bridge_id_set`, `dial`. `context_start` minus the sum of the sub stages is the part that is not explained by them: the lookups of the domain types other than PSTN, the error hangups inside the call handler and the other contexts (service, recording, external media, join, application, recovery). `action_next` runs the first flow action synchronously and can be the longest sub stage. A stage is observed each time it is reached.

The queue side metrics of the subscribe queue (`rabbitmqhandler_consume_*`) are in the shared metrics below.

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
| `rabbitmqhandler_consume_deliver_to_start_seconds`, `rabbitmqhandler_consume_unmarshal_seconds`, `rabbitmqhandler_consume_ack_or_retry_seconds`, `rabbitmqhandler_consume_total_seconds` | Histogram | Event worker stages of one message (label: `queue`; `ack_or_retry` also has `kind` = `ack`, `retry`, `drop`, `requeue`). `total` is the time a worker is occupied by one message (taken until `ackOrRetry` returns). The event workers only, VOIP-1794 |
| `rabbitmqhandler_consume_inflight` | Gauge | Messages held by the event workers of the queue (taken, not yet finished). Read it against the configured worker count of the queue, which is not a metric |
| `rabbitmqhandler_consume_queue_sojourn_seconds` | Histogram | Time from the publish of a message to the moment a worker took it, event and RPC workers (label: `queue`). The publish time travels in the header `x-published-at-ns`; it is the difference of two wall clocks, exact only if the clocks of the publisher host and this host are synchronized. A message without the header (a publisher that is not upgraded, a delayed publish, a retry copy) is not observed |
| `rabbitmqhandler_consume_sojourn_skipped_total` | Counter | Deliveries not observed in the sojourn (labels: `queue`, `reason` = `missing`, `invalid`, `future`, `redelivered`). `missing` counts both a publisher that is not upgraded and the messages that carry no header by design. `future` means the clock of the publisher is ahead of this host: the short end of the distribution is cut |
| `rabbitmqhandler_publisher_*`, `rabbitmqhandler_replier_*` | Histogram, Counter | Publish and channel metrics of the event channel and the response channel (labels: `result`, `reason`, `code`, `stage`) |
| `rabbitmqhandler_publisher_publish_at_risk_total`, `rabbitmqhandler_replier_publish_at_risk_total` | Counter | Estimated publishes written in the one to two seconds before a channel close with an error (an upper bound). They can have been discarded by the broker; each increment also writes an error log. Normal value: 0 |

### DB pool metrics and sizing

The connection pool statistics of the database are exported as `go_sql_*` metrics (no `call_manager_` prefix, constant label `db_name="call-manager"`) by the standard Prometheus database collector.

| Metric Name | Type | Description |
|-------------|------|-------------|
| `go_sql_max_open_connections`, `go_sql_open_connections`, `go_sql_in_use_connections`, `go_sql_idle_connections` | Gauge | Pool limit, open, in use and idle connections |
| `go_sql_wait_count_total`, `go_sql_wait_duration_seconds_total` | Counter | Number and total time of waits for a free connection. Growth means the pool is saturated |
| `go_sql_max_idle_closed_total`, `go_sql_max_idle_time_closed_total`, `go_sql_max_lifetime_closed_total` | Counter | Connections closed by the idle limit, the idle time and the lifetime |

The pool (`databasePool` in `cmd/call-manager/main.go`) is sized from the worker counts: the open limit covers the subscribe workers (`subscribehandler.ConsumerWorkers`, one connection each) plus the RPC workers (`listenhandler.ConsumerWorkers`, two connections each when a worker holds a transaction), and the idle limit is the two worker counts plus a spare. `Test_databasePool_sizing` pins these relations, so change the worker counts and the pool together. The subscribe queue prefetch equals the subscribe worker count (the shared consumer sets the prefetch to the worker count), so the number of unacknowledged messages of one instance is bounded by it. The worker occupation of the event queue and of the RPC listen queue mentioned under the bridge row lifecycle below is the occupation of these workers.

## Bridge row lifecycle and leftovers

- `bridgehandler.Start` inserts the bridge row before it sends the create request, so events of the bridge (`ChannelEnteredBridge`, `ChannelJoin`, `BridgeDestroyed`) always find the row, and `Start` does not wait for the `BridgeCreated` event.
- When `Start` fails after the insert (including a response timeout of the create request), the row is ended and the bridge is deleted in Asterisk with a separate bounded context (2 s for the row, 3 s for the delete). A `BridgeCreated` that arrives for an ended row deletes the bridge again.
- The row that `Start` inserts holds the asterisk id `Start` was given, and the `BridgeCreated` event replaces it with the id of the Asterisk that reported the bridge (an ended row is never updated, so the late delete uses the event's id). The confbridge path starts with a routing alias, so after `Start` it waits up to 3 s (polling the row in the database every 150 ms) for the real id before it publishes the bridge to the confbridge; when the id does not arrive or the row is ended, the bridge is destroyed and the join fails. A rate of the log line `The bridge did not report its asterisk id` above normal means the event queue is behind; check the queue length and the worker occupation of the event queue and of the RPC listen queue (the wait can hold a worker of either for up to 3 s, only where a conference bridge is created).
- Leftovers that remain possible: a process crash between the insert and the request leaves an open row without an Asterisk bridge, and a failed cleanup delete together with a failed row end leaves an open row with an empty Asterisk bridge. Check by listing Asterisk bridges that have no channel and are older than the maximum call duration (read only), and open `call_bridges` rows older than the maximum call duration. Add a sweep only if such rows are found.
