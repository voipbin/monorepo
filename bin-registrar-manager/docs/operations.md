# bin-registrar-manager — Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| Extension creation fails | Asterisk DB unreachable or schema mismatch | Check `DATABASE_DSN_ASTERISK`; verify `ps_endpoints` table exists |
| SIP registrations not visible | Phone not registered, or Asterisk DB read error | Check `ps_contacts` directly in Asterisk DB; check the service log for query errors |
| Trunk domain rejected on create | Domain name fails regex validation | Use only alphanumeric, `-`, `.` chars; max 31 chars; must start with a letter |
| Extension delete leaves Asterisk orphans | A step failed part way (the delete is not one transaction) | Manually delete the `ps_endpoints`, `ps_auths`, `ps_aors` rows with the id `<extension>@<realm>` in the Asterisk DB |
| `customer_deleted` cascade not completing | Subscribe consumer stopped | Check `subscribehandler` logs; verify RabbitMQ queue binding |
| Domain names not set at startup | `domain_name_extension` or `domain_name_trunk` config missing | Set both; the service exits at startup when either is empty or not a valid domain name |
| Contact/endpoint lookups fail for ONE customer | Missing `registrar_customer_domains` row | See [Runbook: missing customer domain row](#runbook-missing-customer-domain-row) |

## Runbook: Missing Customer Domain Row

**Invariant:** every ACTIVE customer has exactly one `registrar_customer_domains`
row; `EndpointGet` and the realm lookup fail-close when the row is missing
(the legacy computed-realm fallback was removed post-cutover, VOIP-1385
step 6). Verified in production at cleanup time (2026-08-23): active
extensions with a NULL/empty realm = 0; active extensions lacking a
`registrar_customer_domains` row = 13, ALL belonging to deleted/expired
customers (0 for non-deleted customers). The hard-error path therefore
affects only orphan data — if it ever fires for an active customer, the
invariant has been broken and needs manual recovery.

**Symptom:** for a single customer only — `EndpointGet`/contact lookups
return `could not get customer domain: not found`, and incoming-call realm
lookups (`GET /v1/customer_domains/realm/{realm}`) miss. Other customers are
unaffected.

**Recovery (preferred, one command):**

```bash
./bin/registrar-control domain-migrate --customer-id <uuid> --execute --log /var/tmp/domain-recover-<uuid>.jsonl
```

`domain-migrate` handles the no-row case directly: it creates a fresh
4-char base36 short-label row (`MigrateToShortDomain` → `createShortDomain`,
unique-index collision retry included) and re-provisions the customer's
extensions (ps_* rows, sipauth realm, extension row) consistently under the
new realm — recovering each extension's previous realm from its STORED
fields (stored `realm`, else the endpoint id's domain part). Run with
`--dry-run` first to preview. Keep the `--log` journal; it is the rollback
source for `domain-migrate-rollback`.

**Background (why not raw SQL):** the equivalent manual fix would be an
INSERT into `registrar_customer_domains` with a fresh 4-char base36
`domain_label` and `realm = '<label>.reg.voipbin.net'`, respecting the
unique indexes on `customer_id`, `domain_label`, and `realm` — followed by
re-provisioning every extension of that customer by hand. `domain-migrate
--customer-id` performs exactly that sequence without a transaction but
idempotently (safe to re-run after a failure), so prefer the command; use SQL only to
inspect, not to repair.

## Debugging Guide

**Check service health:**
```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-registrar-manager-registrar-manager-1):2112/metrics" | grep registrar_manager
```

**Inspect extensions/trunks (CLI tool — no RPC to the service; connects to RabbitMQ at start):**
```bash
./bin/registrar-control extension list --customer-id <uuid>
./bin/registrar-control extension get --id <extension-uuid>
./bin/registrar-control trunk list --customer-id <uuid>
```

**Check Asterisk tables directly:**
```sql
-- Active PJSIP endpoints
SELECT id, aors, auth FROM ps_endpoints WHERE id = '<extension>@<realm>';

-- Active registrations
SELECT id, uri, expiration_time, endpoint FROM ps_contacts
WHERE endpoint = '<endpoint-id>' ORDER BY expiration_time DESC;

-- AOR status
SELECT id, max_contacts, remove_existing FROM ps_aors WHERE id = '<extension>@<realm>';
```

**Check RabbitMQ queue depth:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers | grep registrar
```

## Database Migrations

The service applies the migrations of its four bin tables (`registrar_customer_domains`, `registrar_extensions`, `registrar_sip_auths`, `registrar_trunks`) itself (`migrations/`, embedded) on every start, right after the bin database connection (`DATABASE_DSN_BIN`) and before the asterisk connection, the cache and RabbitMQ; version table `registrar_schema_migrations`. The asterisk database (`DATABASE_DSN_ASTERISK`, `ps_*` tables) is not touched by this mechanism.

| Situation | Behavior | Action |
|-----------|----------|--------|
| No pending migration | log `no pending migrations`, normal start | none |
| Pending migration | applied under a MySQL named lock, then normal start; two instances serialize | none |
| Database version higher than the image | skipped with a warning, normal start | none |
| Database marked dirty (a migration failed half way) | the start is refused, the container restarts in a loop | stop the container, check whether the failed file was applied, then `registrar-control migrate force <version>` against that database (the image is distroless, so there is no shell for `docker exec`: run the control binary of the same image in a one-off container with the same environment, `--entrypoint /app/bin/registrar-control <image> migrate force <version>`) |
| Lock not obtained within 10 seconds | the start fails and the container restarts | none, a restart retries |

Check the state with `./bin/registrar-control migrate status` (bin database only; like every registrar-control command it loads the whole configuration, so `DOMAIN_NAME_EXTENSION` and `DOMAIN_NAME_TRUNK` must be set). The new database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`. File rules and checks: [docs/workflows/service-owned-migrations.md](../../docs/workflows/service-owned-migrations.md).

## Deployment

bin-registrar-manager deploys via Komodo (VOIP-1348 Tier 2 rollout,
following the VOIP-1342/bin-call-manager pilot and VOIP-1347/Tier 1
pattern) instead of the older SSH + `versions.lock` (`ssh-deploy.sh`)
path. Its Komodo Stack definition sets **both** `DATABASE_DSN_BIN` and
`DATABASE_DSN_ASTERISK` (the only Tier 2 service with two database
DSNs).

- **Stack definition:** `bin-registrar-manager/komodo/docker-compose.yml`
  (git is the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-registrar-manager-deploy` job's poll/running checks.
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier2-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier2-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

Set the environment variables. `registrar-manager` lists the flags in `-h` but they have no effect, because the configuration is read before the command line is parsed. `registrar-control` does not accept them.

| Flag | Environment Variable | Default | Description |
|------|---------------------|---------|-------------|
| `--database_dsn_bin` | `DATABASE_DSN_BIN` | required | bin-manager MySQL connection string |
| `--database_dsn_asterisk` | `DATABASE_DSN_ASTERISK` | required | Asterisk MySQL connection string |
| `--rabbitmq_address` | `RABBITMQ_ADDRESS` | required | RabbitMQ server |
| `--redis_address` | `REDIS_ADDRESS` | required | Redis server |
| `--redis_password` | `REDIS_PASSWORD` | `` | Redis auth password |
| `--redis_database` | `REDIS_DATABASE` | `0` | Redis DB index |
| `--domain_name_extension` | `DOMAIN_NAME_EXTENSION` | required | Base domain for SIP extensions (e.g., `ext.voipbin.net`) |
| `--domain_name_trunk` | `DOMAIN_NAME_TRUNK` | required | Base domain for SIP trunks |
| `--domain_short_label_enabled` | `DOMAIN_SHORT_LABEL_ENABLED` | `false` | Generate short 4-char labels for NEW customer domains (VOIP-1385). Production runs `true` since the short-domain cutover; while `false`, new customers get a `<uuid>.<base>` realm (uuid label shape). The `domain-migrate` batch always produces short labels regardless of this flag |
| `--prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | required | Metrics path (`/metrics` in the compose file); the service panics at startup when it is empty |
| `--prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `` | Metrics listen address (`:2112` in the compose file) |

## Prometheus Metrics

Metrics are served at `<prometheus_listen_address><prometheus_endpoint>` (`:2112/metrics` in the compose file).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `registrar_manager_extension_create_total` | Counter | — | Extensions successfully created |
| `registrar_manager_extension_delete_total` | Counter | — | Extensions successfully deleted |
| `registrar_manager_trunk_create_total` | Counter | — | Trunks successfully created |
| `registrar_manager_trunk_delete_total` | Counter | — | Trunks successfully deleted |
| `registrar_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing latency |
| `registrar_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event subscription processing latency |

**Useful PromQL:**
```promql
# Extension creation rate
rate(registrar_manager_extension_create_total[5m])

# P99 RPC latency
histogram_quantile(0.99, rate(registrar_manager_receive_request_process_time_bucket[5m]))
```
