# bin-storage-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|-----------|
| `POST /v1/files/content` rejected | `FILE_CONTENT_INVALID` (empty content or more than 2 MiB), or the quota error of `Create` | The caller (bin-message-manager for received MMS attachments) counts it; a rolled back storage-manager image answers 404 for this route. The request body is never logged. |
| File upload rejected | Customer storage quota (10 GB) exceeded | Check account usage; delete old files or contact customer |
| Signed URL expired | The expiry passed (7 days for a file, 24 hours for a recording or compressed file) | File: call `POST /v1/files/<uuid>/download_uri_refresh`. Recording or compressed file: request it again |
| GCS signed URL generation fails (`503` / reason `SIGNING_NOT_CONFIGURED`) | `GOOGLE_APPLICATION_CREDENTIALS` is not set, so the handler has no private key | Expected degraded mode — the service still runs. Set the env var to a valid service account key file with `storage.objects.get`/`storage.signUrl` and restart to restore signed URLs. See "Signing degradation" below. |
| GCS signed URL generation fails (untyped error, key is configured) | The configured key is present but rejected by the signer, or the service account lacks bucket permissions | Verify the key file content and the service account's IAM roles. Create still succeeds (with an empty download URI); read paths surface the underlying signing error. |
| `storage-manager`/`storage-control` exit non-zero at startup | `GOOGLE_APPLICATION_CREDENTIALS` is set but points to a missing/unparsable file | Fix or unset the variable. A set-but-broken path is misconfiguration and is intentionally fatal; unsetting it selects the degraded keyless mode instead. |
| Every GCS operation fails, `newStorageClient` logged a fallback warning | No credential at all: `GOOGLE_APPLICATION_CREDENTIALS` unset and no metadata server | The process intentionally starts with an unauthenticated client rather than crash-looping. Provide a key file. |
| File created with empty `uri_download` | Signing was unavailable when the file was created | Expected — `Create` never fails on a signing error (the object is already moved, so failing would orphan it). Call `POST /v1/files/<uuid>/download_uri_refresh` once a usable key is configured. |
| Cascading delete incomplete | Handling of the `customer_deleted` event failed; the event is acknowledged before it is handled, so it is not retried | Check the service log for the error, then delete the remaining files with `storage-control file delete` and the account with `storage-control account delete` |
| Redis cache stale | Crash between DB write and cache update | Delete the key in Redis or wait for its 24 hour expiry; a restart does not clear it. DB is the source of truth |
| Compressfile generation slow | Many large recordings with same `reference_id` | Expected; zip is built synchronously on first request |

## Schema Migration Failures

Migrations run at startup, before the service listens. A failure exits the process with a non-zero code.

| Symptom (log) | Meaning | Action |
|---|---|---|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. `storage-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so (`force -- -1` resets to unversioned), then start again. See the migration section of `CLAUDE.md` |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | Restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | Only for ALTER style migrations after the baseline (the baseline does not block on an existing table): a long transaction holds the table; the migration left the database dirty | Find the long transaction, then force `N-1` and restart |
| `CREATE command denied ... storage_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during rollback; no action |

A failed first migration shows as version 1 dirty; only a failed down of the first migration is shown as version 0 not dirty (the library hides the marker for an unversioned database), in which case `up` still refuses with `Dirty database version` and the table above applies. `storage-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table if missing).

## Order on a New Database

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The service account also needs permission to create tables (for the version table). A new database is created with `CHARACTER SET utf8 COLLATE utf8_general_ci` (like the install scripts do).

## Debugging Guide

```bash
# Service logs
docker compose -p bin-storage-manager logs --tail=100 storage-manager

# Check account quota for a customer
./bin/storage-control account list --customer-id <uuid>

# List files for a customer
./bin/storage-control file list --customer-id <uuid> --limit 50

# Schema migration status (database only, no Redis or RabbitMQ)
./bin/storage-control migrate status

# Check recording files
./bin/storage-control file list --customer-id <uuid> --reference-id <recording-id>

# Delete a specific file
./bin/storage-control file delete --id <uuid>

# Build
cd bin-storage-manager && go build -o ./bin/storage-manager ./cmd/storage-manager

# Run tests
go test ./...

# Coverage report
go test -coverprofile cp.out -v $(go list ./...)
go tool cover -html=cp.out -o cp.html
```

## Configuration

| Flag / Env | Description | Default |
|-----------|-------------|---------|
| `DATABASE_DSN` | MySQL connection string | required |
| `RABBITMQ_ADDRESS` | RabbitMQ server | required |
| `REDIS_ADDRESS` | Redis server | required |
| `REDIS_PASSWORD` | Redis auth | optional |
| `REDIS_DATABASE` | Redis DB index | optional |
| `GCP_PROJECT_ID` | Google Cloud project | required |
| `GCP_BUCKET_NAME_MEDIA` | Persistent media GCS bucket | required |
| `GCP_BUCKET_NAME_TMP` | Temporary zip GCS bucket | required |
| `GOOGLE_APPLICATION_CREDENTIALS` | SA JSON key file path (the Compose secret `gcp_sa_json`, mounted at `/run/secrets/google_service_account.json`). Required for signed download URLs; unset runs the service in the degraded keyless mode below | optional |
| `PROMETHEUS_ENDPOINT` | Metrics path | `/metrics` |
| `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | `:2112` |

## Signing degradation

A missing signing credential is non-fatal. `NewFileHandler` logs a warning and returns a
working handler with no private key, so the service keeps serving everything that does
not need a signed URL: file get/list/delete, account bookkeeping, and the
`customer_deleted` cascade.

`GOOGLE_APPLICATION_CREDENTIALS` is also the storage client's primary
application-default-credentials source. If it is unset and no other ADC source exists
(for example a cloud metadata server), `newStorageClient` logs a warning and falls
back to an unauthenticated client so the process still starts; GCS calls then fail per
request instead of at boot. That fallback is gated on the variable being unset: when a
credential file IS configured, a client-construction failure stays fatal so the container
crash-loops and self-heals instead of silently running unauthenticated forever.

Monitor with `storage_manager_signing_available` (0 = degraded) and
`storage_manager_download_uri_failure_total` (see Prometheus Metrics below).

| Path | Behavior without a usable signing key |
|------|--------------------------------------|
| `DownloadURIGet`, `DownloadURIRefresh`, `CompressfileCreate`, `RecordingGet` | Return a structured `*cerrors.VoipbinError` (status `UNAVAILABLE`, reason `SIGNING_NOT_CONFIGURED`) when no key is configured, which `listenhandler.errorResponse` turns into a typed HTTP 503 for API callers. A present-but-rejected key surfaces the underlying signing error instead. |
| `Create` (file upload) | Succeeds. Any download-URI failure — missing key or sign-time rejection — is logged, and the record is persisted with an empty `uri_download` and a NULL `tm_download_expire`. Failing here would break the primary write path and orphan the already-moved GCS object. |

Recovery: configure a valid `GOOGLE_APPLICATION_CREDENTIALS`, restart, then call
`POST /v1/files/<uuid>/download_uri_refresh` for any record left with an empty
`uri_download`.

## Prometheus Metrics

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `storage_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration |
| `storage_manager_receive_subscribe_event_process_time` | Histogram | `publisher`, `type` | Event processing duration |
| `storage_manager_signing_available` | Gauge | — | `1` when a GCS signing credential was loaded at startup, `0` when signed download URLs are unavailable |
| `storage_manager_download_uri_failure_total` | Counter | `reason` | File creations persisted without a download URI. `reason=not_configured` (no credential) or `reason=signer_error` (credential present but rejected) |

## Deployment (Komodo)

Komodo-managed (VOIP-1358, Tier 5 - first of the 4 GCP-credential-file
services). Deployed via `.circleci/scripts/render-image-tag.sh` +
`.circleci/scripts/komodo-api-deploy.sh` from `komodo/docker-compose.yml`,
same as every other migrated `bin-*-manager` service.

**GCP credential file (VOIP-1351 spike conclusion)**: distroless has no
shell, so the classic install/-style bind-mount-a-host-path trick has no
Komodo equivalent (no host-setup-script step). Solved with Docker Compose's
native environment-sourced `secrets:` block instead of an init container or
an app code change:

```yaml
secrets:
  gcp_sa_json:
    environment: "GCP_SA_JSON"
services:
  storage-manager:
    secrets:
      - source: gcp_sa_json
        target: google_service_account.json   # -> /run/secrets/google_service_account.json
    environment:
      - GOOGLE_APPLICATION_CREDENTIALS=/run/secrets/google_service_account.json
```

`GCP_SA_JSON`'s value comes from `komodo/environment.env`
(`GCP_SA_JSON=[[BIN_MANAGER__GOOGLE_APPLICATION_CREDENTIALS_JSON]]`), passed
as `komodo-api-deploy.sh`'s new optional 3rd argument. Komodo writes this
into the Stack's own `environment` config field (distinct from the compose
file's service-level `environment:` blocks), materializing it into a
`.env` file in the run directory before `docker compose up` - Compose then
resolves `GCP_SA_JSON` and creates `/run/secrets/google_service_account.json`
entirely on the Docker Engine side, no in-container tool needed. The
`GOOGLE_APPLICATION_CREDENTIALS_JSON` secret itself already existed in
`infra-secret`/Komodo (migrated wholesale from the old vault system) -
no new secret had to be added for this cutover.

No healthcheck block: same as every other distroless `bin-*-manager`
service (the fleet-standard `wget` healthcheck can never pass on
`gcr.io/distroless/static-debian12` - no `wget` binary - established by
the VOIP-1342 pilot). Deploy success is gated by CI/the cutover procedure,
not a Docker health check.
