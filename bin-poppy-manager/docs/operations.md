# bin-poppy-manager Operations

## Tables and migrations

The service owns the `poppy_*` tables. `migrations/` is applied at startup (version table `poppy_schema_migrations`);
`poppy-control migrate` runs the same migrations by hand. If the baseline stopped half way the state is dirty: run
`poppy-control migrate force -- -1` and then `poppy-control migrate up` (every statement of the baseline can run again).
Do not use `force 1`, it would record missing tables as created.

## The one time copy of the webchat-manager data

The rows of the six `webchat_popp*` tables of bin-webchat-manager are copied into the `poppy_*` tables once. The service
tries it every 5 seconds until it succeeds; until then every request is answered with 503 (`POPPY_DATA_NOT_READY`) and
no periodic job runs. The copy waits until `webchat_schema_migrations` shows version 11 or higher and not dirty, so on a
new installation it happens after bin-webchat-manager started once. The copy and its marker (`poppy_data_imports`, row
`webchat`) are committed together. With the marker present the old tables are not read again, whether they exist or not.

Confirm that it is done: the log message `Copied the Poppy data of webchat-manager.` with the row count of each table
(an instance that did not copy logs `The Poppy data of webchat-manager was copied before.`), or
`SELECT * FROM poppy_data_imports;`. While it is not done the service logs
`Could not copy the Poppy data of webchat-manager. It is tried again.` with the reason.

### Upgrading from a version in which both services served Poppy

Instances of the earlier version keep working on the old tables until they are stopped, and a write they make after the
copy is not in the new tables. Check before the upgrade that there is no live sign-in and no configuration change in
progress (read only). `grants` and `refresh_tokens` have to be 0. The third count lists configurations created or
written in the last hour; the periodic domain check also writes `tm_update`, so for a value above 0 look whether a
person changed them:

```sql
SELECT 'grants' AS item, COUNT(*) AS live FROM webchat_poppy_grants WHERE tm_revoke IS NULL AND tm_expire > UTC_TIMESTAMP(6)
UNION ALL SELECT 'refresh_tokens', COUNT(*) FROM webchat_poppy_refresh_tokens WHERE tm_used IS NULL AND tm_expire > UTC_TIMESTAMP(6)
UNION ALL SELECT 'recent configuration changes', COUNT(*) FROM webchat_poppies WHERE tm_create > UTC_TIMESTAMP(6) - INTERVAL 1 HOUR
  OR tm_update > UTC_TIMESTAMP(6) - INTERVAL 1 HOUR OR tm_delete > UTC_TIMESTAMP(6) - INTERVAL 1 HOUR;
```

With live sign-ins, stop bin-poppy-manager before the upgrade, so that no write can be lost. After an upgrade without a
stop, look for writes to the old tables after the copy (read only):

```sql
SET @t := (SELECT tm_complete FROM poppy_data_imports WHERE name = 'webchat');

SELECT 'poppies' AS item, COUNT(*) AS hits FROM webchat_poppies WHERE tm_create > @t OR tm_update > @t OR tm_delete > @t
UNION ALL SELECT 'keys', COUNT(*) FROM webchat_poppy_keys WHERE tm_create > @t
UNION ALL SELECT 'grants', COUNT(*) FROM webchat_poppy_grants WHERE tm_create > @t OR tm_update > @t OR tm_revoke > @t
UNION ALL SELECT 'authorization_codes', COUNT(*) FROM webchat_poppy_authorization_codes WHERE tm_create > @t OR tm_used > @t
UNION ALL SELECT 'device_codes', COUNT(*) FROM webchat_poppy_device_codes WHERE tm_create > @t OR tm_last_poll > @t
UNION ALL SELECT 'refresh_tokens', COUNT(*) FROM webchat_poppy_refresh_tokens WHERE tm_create > @t OR tm_used > @t
UNION ALL SELECT 'keys removed on the old side', COUNT(*) FROM poppy_keys n
  WHERE n.tm_create <= @t AND NOT EXISTS (SELECT 1 FROM webchat_poppy_keys o WHERE o.id = n.id);
```

A hit is not always a lost write: the old bin-webchat-manager jobs can still write check results and remove ended items
in that time, and a device code approval has no time column. Nothing is copied back automatically; judge each hit,
because copying a row can restore a deleted key.

## Rollback of the data move

First, for every case: hold changes that would deploy bin-poppy-manager again, **remove the containers** of its stack (a
stopped container with `restart: always` comes back with the Docker daemon), and only then read the marker. The marker,
not the earlier symptom, selects the procedure.

**Marker absent.** The copy never succeeded: the old tables are untouched and the new ones are empty. Delete the
`webchat:poppy:*` cache keys and deploy the partial revert below. Do not run the script: it would replace the old tables
with empty ones.

**Marker present.** Changes made since the copy are only in the new tables, and a plain revert would bring back deleted
signing keys and revoked grants.

1. Back up the six old and the six new tables.
2. Save the script below to a file and run it from that file (`mariadb <database> < rollback.sql`, or `mysql` the
   same way). Run from a file, the client stops at the first error and nothing is committed. Do not paste it at a
   prompt, do not use `source` and do not use `--force`: those go on after an error and can commit a half done move.
   The script replaces the content of the old tables with the content of the new ones,
   empties the new ones and removes the marker. A second run changes nothing.
3. Delete the cache keys `webchat:poppy:*` and `poppy:poppy:*`.
4. Deploy the partial revert.

```sql
START TRANSACTION;

-- the guard: the statements below change nothing unless this run removed the marker
DELETE FROM poppy_data_imports WHERE name = 'webchat';
SET @n := ROW_COUNT();

DELETE FROM webchat_poppies WHERE @n = 1;
INSERT INTO webchat_poppies (id, customer_id, name, slug, status, organization_name, agent_description, domains, session_flow_id, message_flow_id, domain_status, tm_domain_check, blocked_client_ids, tm_create, tm_update, tm_delete, sign_in_enabled, sign_in_source_number, sign_in_scopes, sign_in_daily_send_limit)
  SELECT id, customer_id, name, slug, status, organization_name, agent_description, domains, session_flow_id, message_flow_id, domain_status, tm_domain_check, blocked_client_ids, tm_create, tm_update, tm_delete, sign_in_enabled, sign_in_source_number, sign_in_scopes, sign_in_daily_send_limit
  FROM poppy_poppies WHERE @n = 1;
DELETE FROM poppy_poppies WHERE @n = 1;

DELETE FROM webchat_poppy_keys WHERE @n = 1;
INSERT INTO webchat_poppy_keys (id, poppy_id, kid, public_jwk, private_key_ciphertext, encryption_key_version, tm_create)
  SELECT id, poppy_id, kid, public_jwk, private_key_ciphertext, encryption_key_version, tm_create
  FROM poppy_keys WHERE @n = 1;
DELETE FROM poppy_keys WHERE @n = 1;

DELETE FROM webchat_poppy_grants WHERE @n = 1;
INSERT INTO webchat_poppy_grants (id, customer_id, poppy_id, client_id, phone_number, scopes, tm_create, tm_update, tm_expire, tm_revoke)
  SELECT id, customer_id, poppy_id, client_id, phone_number, scopes, tm_create, tm_update, tm_expire, tm_revoke
  FROM poppy_grants WHERE @n = 1;
DELETE FROM poppy_grants WHERE @n = 1;

DELETE FROM webchat_poppy_authorization_codes WHERE @n = 1;
INSERT INTO webchat_poppy_authorization_codes (code_hash, grant_id, redirect_uri, code_challenge, tm_create, tm_expire, tm_used)
  SELECT code_hash, grant_id, redirect_uri, code_challenge, tm_create, tm_expire, tm_used
  FROM poppy_authorization_codes WHERE @n = 1;
DELETE FROM poppy_authorization_codes WHERE @n = 1;

DELETE FROM webchat_poppy_device_codes WHERE @n = 1;
INSERT INTO webchat_poppy_device_codes (device_code_hash, poppy_id, user_code_hash, client_id, scopes, status, grant_id, tm_last_poll, tm_create, tm_expire)
  SELECT device_code_hash, poppy_id, user_code_hash, client_id, scopes, status, grant_id, tm_last_poll, tm_create, tm_expire
  FROM poppy_device_codes WHERE @n = 1;
DELETE FROM poppy_device_codes WHERE @n = 1;

DELETE FROM webchat_poppy_refresh_tokens WHERE @n = 1;
INSERT INTO webchat_poppy_refresh_tokens (token_hash, grant_id, tm_create, tm_expire, tm_used, successor_seed)
  SELECT token_hash, grant_id, tm_create, tm_expire, tm_used, successor_seed
  FROM poppy_refresh_tokens WHERE @n = 1;
DELETE FROM poppy_refresh_tokens WHERE @n = 1;

COMMIT;
```

**Partial revert.** bin-poppy-manager gets the old table names and cache prefix back, without the copy, the gate and the
migration run at startup. The `migrations` directory stays, because merged migration files are not removed. The callers
stay on bin-poppy-manager, so bin-webchat-manager does not need its Poppy code back; going back further needs the revert
of its removal first. After the deploy, confirm that the marker is still absent. A marker that is present then was
written by a new attempt in between: do not run the script again, only delete the marker and the rows of the new tables.

## Dropping the old tables

Optional, by hand, and the end of the rollback path: no migration drops them, because services migrate at their own
start and an installation that skips versions could drop them before the copy. Before: the marker exists, the row counts
logged by the copy match the old tables or every difference is explained, the signing key check below passes, and a
backup of the old tables exists. bin-webchat-manager does not create them again.

```sql
DROP TABLE webchat_poppy_refresh_tokens, webchat_poppy_device_codes, webchat_poppy_authorization_codes,
  webchat_poppy_grants, webchat_poppy_keys, webchat_poppies;
```

## Restoring a backup taken before the data move

With the service stopped, drop the `poppy_*` tables including `poppy_schema_migrations`, and delete the `poppy:poppy:*`
and `webchat:poppy:*` cache keys, so that the copy runs on the restored data.

## Signing key check

After the copy of the data is in place the service logs `Checked the signing keys.` with `checked` and `failed`, `Some signing keys can not be
used.` (wrong or missing version in `POPPY_ENCRYPTION_KEYS`), or `Could not check the signing keys.` (no encryption key
configured, or the table can not be read). The service keeps running in all cases.

## Debugging Guide

```bash
cd bin-poppy-manager && go build -o ./bin/ ./cmd/...
go test ./...
golangci-lint run -v --timeout 5m
```

## Deployment

Komodo stack `bin-poppy-manager` (`komodo/docker-compose.yml`), 2 replicas, deployed automatically on merge. Removing the service from the repository does
not stop a running stack.

## Configuration

Set the environment variables. Flags have no effect in `poppy-manager`: `config.Bootstrap` reads the values before the arguments are parsed. `poppy-control` accepts the flags.

| Environment variable | Description | Default |
|----------------------|-------------|---------|
| `DATABASE_DSN` | MySQL connection string | `testid:testpassword@tcp(127.0.0.1:3306)/test` |
| `RABBITMQ_ADDRESS` | RabbitMQ server | `amqp://guest:guest@localhost:5672` |
| `REDIS_ADDRESS` | Redis server | `127.0.0.1:6379` |
| `REDIS_PASSWORD` | Redis auth | empty |
| `REDIS_DATABASE` | Redis DB index | `1` |
| `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |
| `POPPY_ENCRYPTION_KEYS` | Keys the issuer signing keys are encrypted with: `<version>:<base64 of 32 bytes>[,...]`. The highest version encrypts new keys, keep the earlier ones. Unset, empty or an unresolved placeholder: the service starts, and turning sign-in on and signing are refused. A value that is not a valid list stops the start | empty |
| `API_PUBLIC_BASE_URL` | Public address of the API. The issuers of the Poppy configurations are below it when `POPPY_PUBLIC_BASE_URL` is empty | `https://api.voipbin.net` |
| `POPPY_PUBLIC_BASE_URL` | Public address of Poppy. The issuers are `<address>/poppies/<poppy-id>`. It has to be an `https` address of a host name on port 443 without path, otherwise Poppy configurations can not be verified or served; a value that is set and not usable is not replaced by the API address | empty |

## Prometheus Metrics

Exposed at `PROMETHEUS_LISTEN_ADDRESS/PROMETHEUS_ENDPOINT` (default `:2112/metrics`).

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `poppy_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request latency |
| `poppy_manager_poppy_token_reuse_total` | Counter | `item` | Used single use items of a Poppy sign-in presented again: `authorization_code`, `device_code`, `refresh_token` |
| `poppy_manager_poppy_domain_check_total` | Counter | `result` | Domain checks of Poppy configurations: `verified`, `failed`, `unverified`, `error` |

## Changing the Poppy Encryption Key

1. Add the new version to `POPPY_ENCRYPTION_KEYS` and keep the earlier one. Deploy every replica in one go.
2. Run `poppy-control poppy-key reencrypt`. It needs `DATABASE_DSN` and `POPPY_ENCRYPTION_KEYS`, refuses to run while the data of
   bin-webchat-manager is not copied, prints the number of keys per version and exits non-zero when a key could not be moved.
3. When no key is left on the earlier version, remove it from the list.

While replicas hold different lists, a signing key created in that window (sign-in turned on for the first time, or a rotation) is stored under the version of the replica that created it. A replica without that version can not sign with it and answers the token request with `temporarily_unavailable`; an authorization or device code used in that request may be consumed, so the sign-in has to be started again. A refresh token can be sent again within 60 seconds.
