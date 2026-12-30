# bin-route-manager — Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| Outbound calls failing with "no route" | Customer has no route + no default (`CustomerIDBasicRoute`) route for target | Add a route for `target=all` under `CustomerIDBasicRoute` as fallback |
| Provider lookup returns stale data | Redis cache not updated after a provider change | Delete the key `provider:<uuid>` in Redis or wait for its 24 hour expiry; dialroutes themselves are read from the database |
| Provider calls not tracked | `route_providercalls` table growth / write errors | Check DB disk space; verify provider call insert in logs |
| All outbound calls going to wrong carrier | Route priority misconfigured | List routes for customer + target; check priority ordering |
| RPC requests timing out | Slow database queries or a backed up request queue | Check the DB slow query log and the depth of `bin-manager.route-manager.request`; the service sets no connection pool limit |

## Debugging Guide

**Check service health:**
```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-route-manager-route-manager-1):2112/metrics" | grep route_manager
```

**Inspect routes (CLI tool — no RPC to the service; connects to RabbitMQ at start):**
```bash
./bin/route-control route list --customer-id <uuid>
./bin/route-control route list-by-target --customer-id <uuid> --target +1
./bin/route-control route dialroute-list --customer-id <uuid> --target +1
```

**Inspect providers:**
```sql
SELECT HEX(id), name, hostname, health_status FROM route_providers WHERE tm_delete IS NULL;
```

**Check system default routes:**
```sql
-- System-default routes (all customers)
SELECT HEX(id), target, HEX(provider_id), priority FROM route_routes
WHERE customer_id = UNHEX('00000000000000000000000000000001')
  AND tm_delete IS NULL
ORDER BY target, (priority IS NULL), priority, tm_create DESC, id DESC;
```

**Check RabbitMQ queue depth:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers | grep route
```

**Trace dialroute merge:**
```sql
-- Customer routes for target
SELECT HEX(r.id), r.target, p.hostname, r.priority FROM route_routes r
JOIN route_providers p ON r.provider_id = p.id
WHERE r.customer_id = UNHEX(REPLACE('<uuid>', '-', '')) AND r.target IN ('+<country_code>', 'all')
  AND r.tm_delete IS NULL
ORDER BY (r.priority IS NULL), r.priority, r.tm_create DESC, r.id DESC;

-- Default routes for same target
SELECT HEX(r.id), r.target, p.hostname, r.priority FROM route_routes r
JOIN route_providers p ON r.provider_id = p.id
WHERE r.customer_id = UNHEX('00000000000000000000000000000001')
  AND r.target IN ('+<country_code>', 'all')
  AND r.tm_delete IS NULL
ORDER BY (r.priority IS NULL), r.priority, r.tm_create DESC, r.id DESC;
```

## Deployment

bin-route-manager deploys via Komodo (VOIP-1347 Tier 1 rollout, following the
VOIP-1342/bin-call-manager pilot pattern) instead of the older SSH +
`versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-route-manager/komodo/docker-compose.yml` (git is
  the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-route-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier1-design.md)
  (in the monorepo root, not this service's own `docs/`).
- **Route-manager-specific deviation:** this service runs a background
  health-check ticker (`pkg/healthcheckhandler`) that, for every configured
  carrier, calls `voip-kamailio-proxy` over RPC on an interval; it is
  `voip-kamailio-proxy`, not route-manager, that sends the outbound SIP
  OPTIONS probe. During old/new container overlap this doubles the RPC
  probe requests sent to `voip-kamailio-proxy`, so — unlike the other Tier
  1 services — cut over **promptly** once the new container is confirmed
  healthy at the log level; do not leave both containers running for an
  extended soak. See the design doc's cutover section for the full
  rationale.
- **P23b — standing 2-replica operation:** since the fleet rollout
  (docs/plans/2026-08-28-bin-manager-two-replica-rollout-design.md), this
  service normally runs 2 replicas, guarded by a redsync cross-replica
  lock around the healthcheck cycle (`pkg/healthcheckhandler/health.go`)
  so only one replica issues the RPC health-check calls per tick. The lock
  fails **open** on a Redis error (proceeds unlocked rather than skipping
  the cycle) — this is a deliberate tradeoff, since
  `ProviderUpdateHealthStatus` is a blind UPDATE with no CAS, so a
  concurrent unlocked write is harmless and the only cost is the same
  transient doubled RPC-call traffic already accepted above for cutover
  overlaps. An **extended** Redis outage would make that doubled RPC-call
  traffic persist for the outage's duration rather than a brief window —
  watch for `WARN`-level "healthcheck lock" log lines during a Redis
  incident, which is the passive signal this is happening.

## Provider Diagnosis

- **Lock behavior:** one diagnosis per provider runs at a time. The lock (`route:diagnosis:lock:<provider-id>`) has a TTL of 480 seconds and is released when the runner ends, also after a panic or a service stop. If a container is killed while a runner is up, the lock stays until the TTL ends, so the provider answers `409 diagnosis_running` for at most 8 minutes. The report of that run is shown as `failed` (`runner_lost`) once its `tm_update` is 8 minutes old. A real call that was up in the killed container ends by the call timeouts of call-manager; its temporary flow (`tmp`) is not deleted (the same limit as `providercallhandler`).
- **Limits:** `invite_probe` and `real_call` are limited to 5 per provider per hour each (counters `route:diagnosis:cnt:invite_probe:<provider-id>` and `route:diagnosis:cnt:real_call:<provider-id>`, window 1 hour). The numbers are initial defaults with no measured basis; change them in `pkg/diagnosishandler/main.go` (`limitPerHour`) when usage shows a need. The window is fixed: a burst at the border of two windows can reach 10 in an hour. Redis errors refuse the request (fail closed), so a Redis outage disables new diagnoses (`503`), not the health check.
- **History and health:** `static.health` reads the stored health check result (stale after the larger of 10 minutes and 20 health check intervals). `history.calls` lists the routes of the provider (at most 500), asks call-manager for the counts of the calls created in the last 24 hours that have ended. A call that is still running is not counted, and the calls of a route deleted in the window are missed; both can only hide a warning (RPC timeout 10 s, a busy call-manager gives `probe_busy`, an older one without the route, a provider with more than 500 routes or a failed route list gives `check_unavailable`; failed hangups are the reason `failed`) and warns at 20 percent or more failed hangups from 20 calls. The thresholds (`rttWarnMs`, `historyFailedPct`, `historyMinCalls`, `mosWarn`, `lossWarnPct`, `jitterWarn`, `mediaMinPackets` in `rules.go`) have no measured basis yet. Deploy call-manager before route-manager.
- **Metric labels:** `route_manager_diagnosis_total{scenario}` is the worst verdict of the steps of a scenario. `static.health` adds a warn (provider unhealthy or health check stale) or a skip (no health check result yet) to the `static` scenario, so the `static` label shows `warn` or `skipped` for a provider that used to show `pass`. An IPv6 only hostname moves the `inbound` label from `fail` to `warn`. The `history` label is new. `static.tech` can add `warn` or `fail` to `static`, `high_latency` moves `signal` from `pass` to `warn`, and `media_quality_poor` or `codec_not_offered` move `real_call` from `pass` to `warn`. An alert that expects `static` to be `pass` for every healthy provider needs the new values.
- **Report consumers:** `static.tech` and `static.health` are in every default report, so a client that keeps a fixed list of step ids (such as an admin page catalog) gets two step ids it may not know until it is updated. The API contract already says to treat unknown ids and hint codes as opaque.
- **Deployment order:** call-manager, then route-manager, then api-manager. Rollback goes the other way (api-manager, route-manager, call-manager), so no api-manager accepts `history` while route-manager has gone back. A route-manager that runs before call-manager shows `history.calls` as `check_unavailable`; an api-manager that runs before route-manager accepts `history` and route-manager refuses it.
- **Cost:** the `invite_probe` scenario can reach a real phone and be billed when the destination exists; the `real_call` scenario is a call of the requesting customer that VoIPBin does not bill: the call metadata `provider_diagnosis=true` (set only by the diagnosis runner) makes call-manager skip the balance validation and billing-manager create no billing record, so an account with no balance can run it (the other outgoing call checks, such as the customer status, the identity verification and the destination whitelist, still apply). The carrier can still charge the call (evidence `voipbin_billed=false`, `carrier_cost_possible=true` on `real_call.connect`). The call keeps its `route_providercalls` record and the `providercall_created` event. The default scenarios send nothing that costs money.
- **Logs:** the diagnosis routes are logged without the request body and the response, and the runner logs ids only. Numbers, header values and addresses are in the report only.
- **Reports:** Redis only, 7 days. `latest` is per provider, so another super admin of the project sees the same report, including the numbers.
- **Reading a failure:** a step `skipped` with `check_unavailable` means the check could not run and says nothing about the provider; `probe_unavailable` means the Kamailio probe API is not configured or not reachable; `probe_busy` means the probe service is at its limit.

## Database Migrations

The service applies the migrations of its three tables itself (`migrations/`, embedded) on every start, after the database connection and before the cache and RabbitMQ; version table `route_schema_migrations`.

| Situation | Behavior | Action |
|-----------|----------|--------|
| No pending migration | log `no pending migrations`, normal start | none |
| Pending migration | applied under a MySQL named lock, then normal start; multiple instances serialize | none |
| Database version higher than the image | skipped with a warning, normal start | none |
| Database marked dirty (a migration failed half way) | the start is refused, the container restarts in a loop | stop the container, check whether the failed file was applied, then `route-control migrate force <version>` against that database |
| Lock not obtained within 10 seconds | the start fails and the container restarts | none, a restart retries |

Check the state with `./bin/route-control migrate status` (database only). The new database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`. File rules and checks: [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md).

## Configuration

| Flag | Environment Variable | Default | Description |
|------|---------------------|---------|-------------|
| `--database_dsn` | `DATABASE_DSN` | `testid:testpassword@tcp(127.0.0.1:3306)/test` | MySQL connection string |
| `--rabbitmq_address` | `RABBITMQ_ADDRESS` | `amqp://guest:guest@localhost:5672` | RabbitMQ server |
| `--redis_address` | `REDIS_ADDRESS` | `127.0.0.1:6379` | Redis cache |
| `--redis_password` | `REDIS_PASSWORD` | `` | Redis auth password |
| `--redis_database` | `REDIS_DATABASE` | `1` | Redis DB index |
| `--health_check_interval` | `HEALTH_CHECK_INTERVAL` | `30s` | Provider health check ticker interval |
| `--external_sip_gateway_fqdn_for_pstn` | `EXTERNAL_SIP_GATEWAY_FQDN_FOR_PSTN` | `` | Public SIP gateway FQDN:port (e.g. `pstn.voipbin.net:5060`) registered on Telnyx as an FQDN connection for provider setup |
| `--signaling_public_address` | `SIGNALING_PUBLIC_ADDRESS` | `` | Optional public signaling address of the platform. A text value shown in the evidence of a diagnosis step when the carrier refuses OPTIONS with 401, 403 or 407. Not a flag that turns anything on or off |
| `--prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | Metrics path |
| `--prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Metrics listen address |

## Prometheus Metrics

Metrics are served at `<prometheus_listen_address><prometheus_endpoint>` (default: `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `route_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing latency |
| `route_manager_diagnosis_total` | Counter | `scenario`, `result` | Finished diagnosis scenarios; `result` is the worst step verdict of the scenario (`pass`, `warn`, `fail`, `skipped`) |
| `route_manager_diagnosis_refused_total` | Counter | `reason` | Refused diagnosis requests: `diagnosis_running`, `rate_limit_invite_probe`, `rate_limit_real_call`, `invalid_input`, `provider_not_found`, `unavailable` |

**Useful PromQL:**
```promql
# P99 RPC latency
histogram_quantile(0.99, rate(route_manager_receive_request_process_time_bucket[5m]))

# Request rate
rate(route_manager_receive_request_process_time_count[5m])
```
