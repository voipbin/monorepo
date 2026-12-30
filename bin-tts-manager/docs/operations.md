# bin-tts-manager Operations

## Common Failure Modes

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| Service exits at startup ("Could not create the tts handler") | GCP ADC credentials not available — the daemon fails fast instead of nil-panicking on the first `/v1/speeches` request | Check `GOOGLE_APPLICATION_CREDENTIALS` points to a valid credential file (`/run/secrets/google_service_account.json`, materialized by the Komodo compose `secrets:` block); verify the `BIN_MANAGER__GOOGLE_APPLICATION_CREDENTIALS_JSON` Komodo Variable is synced |
| Batch TTS returns no audio URL | GCP request failing at runtime (quota, endpoint), or `/shared-data` not writable (volume missing from the compose stack) | Check `speech_fallback_total` metric (AWS Polly is the fallback provider); verify the `shared-data` volume is mounted in `komodo/docker-compose.yml` |
| Call connects but TTS audio is silent while `/v1/speeches` succeeds | Asterisk cannot fetch the media URL — `voipbin-tts-manager-http` sidecar down, or `POD_IP` missing/wrong so the URL host does not resolve | Check the `tts-manager-http` container is running on the `production` network; verify `POD_IP=tts-manager-http` in the compose stack |
| AWS Polly fallback failing | Missing AWS variables, only one of the two AWS variables set, or an unresolved placeholder | Check the start log (see [Provider keys](#provider-keys)): `AWS_ACCESS_KEY` and `AWS_SECRET_KEY` must both be set; check AWS Polly quotas |
| Streaming session RPC timeout | RPC routed to wrong replica (wrong per-pod queue) | Verify the session's `pod_id` matches `HOSTNAME` of the target container; check per-pod queue binding |
| Streaming session does not start (`Could not connect WebSocket to Asterisk` in the log) | The `MediaURI` that call-manager returned is not reachable from this container | Check that the Asterisk container is running and that both are on a common network |
| Audio file not served by sidecar | `/shared-data` volume not mounted or empty | Check that both containers mount the `shared-data` volume; verify Go service wrote the file before sidecar serves it |
| ElevenLabs WebSocket disconnect | Rate limit or API key invalid | Check `tts_manager_say_failure_total{vendor="elevenlabs"}`; verify the `ELEVENLABS_API_KEY` variable (the start log shows its state, never the value) |
| Say messages fail at a TTS provider (no audio, or audio stops) | Provider refuses or is unreachable: limit reached (`quota_exceeded`), credentials refused or missing (`auth_failed`), provider or local sidecar down (`unavailable`), anything else (`other`) | Check `tts_manager_say_failure_total` by `vendor` and `reason` (see [Say failure metric](#say-failure-metric)); read the log of the container (`Error from websocket ReadMessage`, `Handler initialization failed`, the SayAdd errors). `quota_exceeded`: check the limits in the provider console. `auth_failed`: check the key variable (never print its value). `unavailable` with `vendor="piper"`: check the local TTS container and its health check |
| Keep-alive failure | Network issue between the container and ElevenLabs | Check `tts_manager_say_failure_total{vendor="elevenlabs"}`; the vendor connection is closed and the next message opens a new one |
| `POD_IP` not set | Env dropped from the stack | Verify `POD_IP=tts-manager-http` in `komodo/docker-compose.yml` |

## Schema Migration Failures

Migrations run at startup, before the service connects the cache and the message broker. A failure exits the process with a non-zero code and the container is restarted.

| Symptom | Likely Cause | Resolution |
|---------|-------------|------------|
| `Dirty database version N. Fix and force version.` | A previous run stopped inside migration N (failure, kill) | Stop the crash-looping container. Check whether migration N's statement was applied. Run `tts-control migrate force <N-1>` if not (for N=1 use `force -- -1`), `force <N>` if so, then start again. The image has no shell, so run the command in a one-off container of the same image: `docker run --rm --entrypoint ./tts-control -e DATABASE_DSN=<dsn> <image> migrate force <N>` (the container must reach the database; quote a DSN that holds special characters) |
| `can't acquire lock` | Another instance is migrating for longer than 10 seconds | The restart policy retries; no action unless it persists |
| `Error 1205 ... Lock wait timeout` | A long transaction holds a metadata lock on the table (even `CREATE TABLE IF NOT EXISTS` takes it briefly) | Find the long transaction, then restart. If the database is marked dirty, follow the dirty row |
| `CREATE command denied ... tts_schema_migrations` | The database account cannot create tables | Grant CREATE to the service account |
| `db version N is ahead of this image (max M); skipping migrations` (warning) | An older image started after a newer one migrated | Expected during a rollback; no action |

`tts-control migrate status` shows the applied version, the image version and the dirty flag (it creates the version table when it is missing).

On a new database the service creates its tables at startup (the baseline is `CREATE TABLE IF NOT EXISTS`); no other schema tool runs first. The service account also needs permission to create tables (for the version table). The database must be created with `CHARACTER SET utf8 COLLATE utf8_general_ci`, like the install scripts do.

## Debugging Guide

**Check active streaming sessions (via metrics):**
```bash
# one replica; repeat for each container of `docker compose -p bin-tts-manager ps`
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-tts-manager-tts-manager-1):2112/metrics" | grep streaming_active
```

**Check batch TTS creation rate:**
```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-tts-manager-tts-manager-1):2112/metrics" | grep speech_request_total
```

**Check provider fallback rate:**
```bash
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' bin-tts-manager-tts-manager-1):2112/metrics" | grep speech_fallback_total
```

**Check audio file presence on shared volume:**
```bash
docker exec voipbin-tts-manager-http ls /shared-data/
```

**Check per-pod queue binding:**
```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages | grep tts-manager
```

**Service logs for streaming errors:**
```bash
docker compose -p bin-tts-manager logs --tail=200 tts-manager | grep -E "ERROR|streaming|elevenlabs"
```

## Deployment

bin-tts-manager deploys via Komodo (VOIP-1348 Tier 2 rollout, following
the VOIP-1342/bin-call-manager pilot and VOIP-1347/Tier 1 pattern)
instead of the older SSH + `versions.lock` (`ssh-deploy.sh`) path.

- **Stack definition:** `bin-tts-manager/komodo/docker-compose.yml` (git
  is the source of truth for structure; Komodo only executes it on
  request).
- **CI path:** `.circleci/scripts/render-image-tag.sh` substitutes
  the built image tag, then `.circleci/scripts/komodo-api-deploy.sh`
  pushes the file's content to Komodo and triggers a deploy, gated
  by the `bin-tts-manager-deploy` job's poll/running checks.
- **GCP credential file:** same Docker Compose environment-sourced
  `secrets:` block as bin-storage-manager/bin-transcribe-manager.
  `GCP_SA_JSON` comes from `komodo/environment.env`, passed as
  `komodo-api-deploy.sh`'s 3rd argument, and is materialized inside the
  container at `/run/secrets/google_service_account.json`
  (`GOOGLE_APPLICATION_CREDENTIALS` points there). tts-manager was missed
  in the original GCP-credential-file rollout — on GKE this worked
  implicitly via workload-identity ADC, so the gap only surfaced on
  <prod-host> (see NOJIRA-Fix-tts-manager-gcp-credentials).
- **Batch-TTS media delivery:** the stack runs two containers sharing a
  named `shared-data` volume — the Go service writes wav files to
  `/shared-data`, and the `tts-manager-http` sidecar
  (`voipbin-tts-manager-http`, `python3 -m http.server 80`) serves them.
  `POD_IP` is set to the
  sidecar's Compose service name so the media URL host resolves via Docker DNS
  on the `production` network (Asterisk fetches the wav from that URL).
  All three pieces (volume, sidecar, `POD_IP`) were dropped in the
  original Komodo migration, so batch TTS was silent on <prod-host> even
  with working credentials (same NOJIRA-Fix-tts-manager-gcp-credentials
  incident).
- **Full design and cutover procedure:**
  [docs/plans/2026-08-18-bin-manager-komodo-rollout-tier2-design.md](../../docs/plans/2026-08-18-bin-manager-komodo-rollout-tier2-design.md)
  (in the monorepo root, not this service's own `docs/`).

## Configuration

| Flag / Env Var | Description | Default |
|----------------|-------------|---------|
| `rabbitmq_address` / `RABBITMQ_ADDRESS` | RabbitMQ server URL | required |
| (no flag) / `AWS_ACCESS_KEY` | AWS access key id of Amazon Polly. Environment only, never a flag; read at the time of use. Not set, empty or an unresolved `[[...]]` placeholder means not configured; see [Provider keys](#provider-keys) | optional |
| (no flag) / `AWS_SECRET_KEY` | AWS secret access key of Amazon Polly. Same rules; the two AWS variables are used only together | optional |
| (no flag) / `ELEVENLABS_API_KEY` | ElevenLabs API key of the streaming handshake. Same rules; the same variable and value as in `bin-pipecat-manager` | optional |
| (no flag) / `LOCAL_TTS_ENDPOINT` | Base address of the local TTS sidecar (Piper, `scripts/localtts`), for example `http://localtts:8080`. Empty or not set: the `piper` provider is not available and a request for it is served by elevenlabs | optional |
| (no flag) / `TTS_CONFIG_ENCRYPTION_KEYS` | Not read by the code. The deployment definition still passes it; a later change removes the line |
| `gcp_tts_endpoint` / `GCP_TTS_ENDPOINT` | GCP TTS endpoint for batch TTS. Streaming always uses `eu-texttospeech.googleapis.com:443` | `texttospeech.googleapis.com:443` |
| `database_dsn` / `DATABASE_DSN` | MySQL connection string | required |
| `redis_address` / `REDIS_ADDRESS` | Redis server address | required |
| `redis_password` / `REDIS_PASSWORD` | Redis authentication | optional |
| `redis_db` / `REDIS_DB` | Redis DB index | optional |
| `POD_IP` | Media URL host for batch TTS: the media http sidecar's Compose service name (`tts-manager-http`). A hostname is used verbatim; an IP address is rewritten to `<ip-with-dashes>.bin-manager.pod.cluster.local` | required |
| `HOSTNAME` | Container hostname (set by Docker), used as the per-pod queue id (`pod_id`) | required |
| `prometheus_endpoint` / `PROMETHEUS_ENDPOINT` | Metrics HTTP path | none, metrics are off when empty (Komodo sets `/metrics`) |
| `prometheus_listen_address` / `PROMETHEUS_LISTEN_ADDRESS` | Metrics listen address | none, metrics are off when empty (Komodo sets `:2112`) |

GCP authentication uses Application Default Credentials via `GOOGLE_APPLICATION_CREDENTIALS`, pointing at `/run/secrets/google_service_account.json` — materialized by the Komodo compose `secrets:` block from the `BIN_MANAGER__GOOGLE_APPLICATION_CREDENTIALS_JSON` Komodo Variable (see the Deployment section above). If the credential file is missing or invalid, the daemon fails fast at startup instead of serving requests.

## Provider keys

The AWS Polly keys and the ElevenLabs key are read from environment variables, and only from there: `AWS_ACCESS_KEY`, `AWS_SECRET_KEY` and `ELEVENLABS_API_KEY`. Nothing is stored in the database and no admin API or command writes them.

| Variable | Used by |
|----------|---------|
| `AWS_ACCESS_KEY` | Amazon Polly (the batch fallback and the AWS streaming provider), together with the secret key |
| `AWS_SECRET_KEY` | same |
| `ELEVENLABS_API_KEY` | The ElevenLabs streaming handshake |

A variable that is not set, is empty or still holds an unresolved deployment placeholder (a value that starts with `[[`) means that the key is not configured: an empty key and no error, and the placeholder is never sent to a provider. At start the service logs one line per variable (name and state only, never a value): an info line for a variable that is not set (every provider key is optional), and a warning with the words "unresolved placeholder" for a placeholder. Nothing is logged per call.

The two AWS variables are one credential. While exactly one of the two is set, AWS requests fail with an error (`ErrAWSPairIncomplete` wrapped by `ErrKeyUnavailable`; the batch request falls back to the other provider, a streaming message fails) and the start logs one warning. Set both or neither.

The variables are read for each request that needs them (nothing is cached), but the environment of a container changes only with a new deployment, so a rotation takes effect when the replicas restart. A batch request for the AWS provider that fails on AWS is served by GCP with its default voice (watch `tts_manager_speech_fallback_total` after a key change); a default request is served by GCP first and reaches AWS only as its fallback, so with a half AWS pair that fallback fails too. `tts-control tts create` reads the variables the same way.

Shared variables, one value for one name:

- The AWS pair is also read by the transcription service (`AWS_ACCESS_KEY`, `AWS_SECRET_KEY`), so a rotation changes both services and the values must be equal in both. This is checked in the deployment variables, not in the code.
- `ELEVENLABS_API_KEY` is also read by the runner of `bin-pipecat-manager` from its own container. Rotate the deployment variable and redeploy both services.

Rotation:
1. Create the new key at the provider. Keep the old key valid.
2. Change the deployment variable (both AWS variables together) and redeploy this service and the other services that share the name. During a rolling deploy two replicas hold different values until the deploy ends.
3. Check the start log of each replica (the variables set, no placeholder warning) and place one test request.
4. Revoke the old key at the provider after the check. Keep it valid until the rollback window has ended: a rollback is the previous image together with the previous deployment definition.

Recovery: a placeholder or a half AWS pair shows up in the start log; fix the deployment variable and redeploy.

## Speaking sessions and call events

`bin-manager.tts-manager.subscribe` receives every `call_hangup` and `confbridge_terminated`. After a rollback to a version without this consumer the queue stays bound and collects events: delete the queue, or a later upgrade ends and bills the sessions of the calls that ended meanwhile (each up to its end time).

## Prometheus Metrics

Metrics exposed at `PROMETHEUS_LISTEN_ADDRESS` (`:2112/metrics` in the compose file):

| Metric | Type | Labels | Description |
|--------|------|--------|-------------|
| `tts_manager_receive_request_process_time` | Histogram | `type`, `method` | RPC request processing duration |
| `tts_manager_bucket_upload_process_time` | Histogram | — | Registered but never observed (always 0) |
| `tts_manager_bucket_url_process_time` | Histogram | — | Registered but never observed (always 0) |
| `tts_manager_gcp_synthesize_duration_seconds` | Histogram | — | GCP TTS synthesis duration |
| `tts_manager_hash_process_time` | Histogram | — | Text hash computation duration |
| `tts_manager_speech_create_duration_seconds` | Histogram | — | Total speech creation duration |
| `tts_manager_speech_fallback_total` | Counter | `from_provider` | Batch fallbacks to the other provider (GCP or AWS), by the provider that failed |
| `tts_manager_speech_language_total` | Counter | `language`, `provider` | Speech requests per language |
| `tts_manager_speech_request_total` | Counter | `result` (`cache_hit`, `created`, `error`) | Total speech synthesis requests |
| `tts_manager_streaming_active` | Gauge | `vendor` | Currently active streaming sessions |
| `tts_manager_streaming_created_total` | Counter | `vendor` | Total streaming sessions created |
| `tts_manager_streaming_duration_seconds` | Histogram | `vendor` | Streaming session lifetime |
| `tts_manager_streaming_ended_total` | Counter | `vendor` | Total streaming sessions ended |
| `tts_manager_streaming_error_total` | Counter | `vendor` | Failures to start the external media or to stop a session |
| `tts_manager_say_failure_total` | Counter | `vendor`, `reason` | Say messages that failed at the TTS provider; see [Say failure metric](#say-failure-metric) |
| `tts_manager_streaming_language_total` | Counter | `language`, `gender` | Streaming sessions per language |
| `tts_manager_streaming_message_total` | Counter | — | Total streaming messages sent |
| `tts_manager_provider_fallback_total` | Counter | `from`, `reason` | Requests for `piper` that were served by elevenlabs (`language`, `no_endpoint`) |

### Say failure metric

`tts_manager_say_failure_total{vendor,reason}` counts say messages that failed at the TTS provider. It is separate from `tts_manager_streaming_error_total`, whose meaning is unchanged.

- `vendor`: `elevenlabs`, `gcp`, `aws`, `piper`. The label is the vendor that serves the request (an empty or unknown provider is served by `elevenlabs`), never the string of the request.
- `reason`: `quota_exceeded` (the provider refuses for a limit: credits, rate or concurrency; it does not by itself mean that credits are used up), `auth_failed` (credentials refused or not configured), `unavailable` (the provider or the local sidecar cannot be reached or answers with a server error, including every non-200 answer of the local sidecar), `other` (anything else, including provider codes that are not mapped; do not alert on `other` alone). When the ElevenLabs handshake is refused, the error code in the body of the refusal wins over the HTTP status (a 401 can carry `quota_exceeded`). The provider text is never a label.
- A failed message counts once, however many signals it produced, as long as it has a message id. The speaking API sends every text with a nil message id, so each failed text chunk counts once and an outage inflates the count; read it as "any increase" or as a ratio to `tts_manager_streaming_message_total`, not as a number of messages.
- ElevenLabs keeps its WebSocket open between messages. A drop of that connection before any text was sent is not counted; after text was sent, a drop while the session is idle between messages is also counted as `unavailable` (the next message would fail on the lost session).
- Not counted: our own cancel (stop, hang-up, request deadline), normal close, Asterisk write errors, the calls that follow a failure on a torn-down session, and the idle end of a GCP stream.
- All 16 vendor x reason series exist with value 0 from start. A missing `auth_failed` increase is not proof that the credentials are fine: an empty ElevenLabs key is expected to show up as a refused handshake, which was not verified against the provider.
- The design with the reason mapping table and the known limits is in `docs/plans/2026-12-09-tts-say-failure-metric-design.md` of the monorepo.
