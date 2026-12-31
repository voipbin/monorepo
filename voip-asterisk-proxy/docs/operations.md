# voip-asterisk-proxy — Operations

## Common Failure Modes

| Symptom | Likely cause | Resolution |
|---------|-------------|------------|
| ARI WebSocket connection errors in logs, events stop flowing | Asterisk not yet started, ARI service not enabled, or only the Asterisk container was restarted and the proxy is still in its old network namespace | Verify Asterisk is running; if it is, restart the proxy container; check `--ari_address`; ensure `http.conf` enables the HTTP server and `ari.conf` enables ARI with the user in `--ari_account` |
| AMI TCP connection failures: the log repeats `AMI error: ...` about every second. The proxy still starts and ARI events still flow, but AMI actions fail until the connection succeeds | Wrong AMI host/port/credentials; `manager.conf` not enabled | Check `--ami_host`, `--ami_port`, `--ami_username`, `--ami_password`; verify `manager.conf` in Asterisk |
| RabbitMQ consumer not receiving requests | Wrong queue name or RabbitMQ address | Verify `--rabbitmq_queue_listen` matches what upstream services publish to; check connectivity. As of the fail-fast change (VOIP-1279), a listen-handler queue-declare or consumer-startup failure now exits the process non-zero instead of silently leaving it up with zero consumers — the expected failure signature during a topology break (e.g. a missing broker plugin/exchange) is a **crash-looping** proxy, not a silently-idle one. Check `docker ps -a --filter name=asterisk` for a restart loop and inspect logs for the `Fatalf` message. After the underlying broker/config issue is fixed and the proxy recovers, check the permanent queue's depth (e.g. `asterisk.call.request`) for a backlog of stale, already-timed-out call requests that accumulated during the crash-loop window — its `QueueDeclare` can succeed even when later topology config fails, so the queue exists on the broker and keeps accepting publishes with zero consumers throughout the outage |
| Pod annotation patch failing — **process exits during startup, not a degraded state** | Not running in Kubernetes with the default `KUBERNETES_DISABLED=false`; service account lacks `patch` permission on pods | `setProxyInfoAnnotation`'s error return makes `main()` return before the event and listen handlers are constructed, so this is a **startup abort** (exit code 0 after the error log `Could not initiate proxy info annotation handler`) rather than the proxy merely running without the annotation set. Set `--kubernetes_disabled=true` for non-k8s environments; grant `patch` verb on pods to service account |
| Recording upload fails (proxy logs `Could not move the recording files` with the GCS cause, e.g. `googleapi: Error 403`, and returns a bodiless 500 to `/proxy/recording_file_move`; call-manager logs `Could not stopped the recording`, whose error chain carries only `Internal Server Error` as the cause, so look for the cause in the proxy log; no storage file record is created; the local file stays in the recording directory) | GCS bucket not configured, credentials not available or lacking permission, or GCS unreachable | Set `--recording_bucket_name`; provide credentials via `GOOGLE_APPLICATION_CREDENTIALS_JSON` (service-account key JSON) or ensure ADC/workload-identity grants `roles/storage.objectCreator` on the bucket. The kept local file is the only copy. Uploading it manually does not register the recording (no storage file record, `on_end_flow` was not run, no automatic retry); a separate registration step is needed (no such tool exists yet; follow-up candidate) |
| Error log `Uploaded the recording file but could not delete the local file` | Local filesystem error after a committed upload | The recording is stored and registered; storage-manager moves the object to `bin/<file id>`, so it is no longer at `destination_filepath`. Confirm the recording's storage file record exists, then delete the file at `source_filepath` |
| Redis write errors | Wrong `--redis_address` or Redis unavailable | Verify connectivity; service continues without Redis but conference joins, WebSocket media and the Asterisk ID lookup of `bin-sentinel-manager` (Docker backend), which read the address, will fail |
| Proxy responds with 404 to all RPC requests | URI pattern not matching — wrong prefix in request | Confirm request URI starts with `/ari/` or `/ami/`, or is `/proxy/recording_file_move` with method POST |

## Debugging Guide

### Check ARI connection health

```bash
docker logs --since 1h <asterisk-proxy-container> 2>&1 | grep "ARI"
```

ARI reconnects every 1 second on failure. Repeated reconnect messages indicate that Asterisk is not ready, or that the Asterisk container was restarted without the proxy. In the second case restart the proxy container.

### Verify AMI connection

```bash
docker logs --since 1h <asterisk-proxy-container> 2>&1 | grep "AMI error"
```

### Test ARI proxy manually

```bash
# Run on the Docker host. This tests Asterisk directly, not the proxy itself.
# Use the account in ARI_ACCOUNT.
curl -u asterisk:asterisk \
  "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <asterisk-container>):8088/ari/asterisk/info"
```

### Check Prometheus metrics

```bash
# The proxy shares the network of the Asterisk container, so use that container's address.
# The port is PROMETHEUS_LISTEN_ADDRESS (2113 in the compose stacks, 2112 by default).
curl -s "http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' <asterisk-container>):2113/metrics"
```

### Inspect Redis address registration

```bash
redis-cli -h <redis-host> -n 1 get "asterisk.<mac-address>.address-internal"
```

Should return the Asterisk container's internal IPv4 address. If empty, check Redis connectivity and logs.

### Check Kubernetes annotation

The annotation `asterisk-id` exists only when Kubernetes integration is enabled. With `KUBERNETES_DISABLED=true` read the Asterisk ID from the Asterisk container:

```bash
docker inspect -f '{{range .NetworkSettings.Networks}}{{.MacAddress}}{{end}}' <asterisk-container>
```

Should return the MAC address of the configured network interface, which is the Asterisk ID.

## Configuration

All parameters can be set via command-line flags or environment variables. Flags take precedence.

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `--ari_address` | `ARI_ADDRESS` | `localhost:8088` | Asterisk ARI HTTP server address |
| `--ari_account` | `ARI_ACCOUNT` | `asterisk:asterisk` | ARI credentials (`user:password`) |
| `--ari_subscribe_all` | `ARI_SUBSCRIBE_ALL` | `true` | Subscribe to all ARI event types |
| `--ari_application` | `ARI_APPLICATION` | `voipbin` | ARI Stasis application name |
| `--ami_host` | `AMI_HOST` | `127.0.0.1` | Asterisk AMI host |
| `--ami_port` | `AMI_PORT` | `5038` | Asterisk AMI port |
| `--ami_username` | `AMI_USERNAME` | `asterisk` | AMI username |
| `--ami_password` | `AMI_PASSWORD` | `asterisk` | AMI password |
| `--ami_event_filter` | `AMI_EVENT_FILTER` | `` | Not used. The proxy does not publish AMI events |
| `--interface_name` | `INTERFACE_NAME` | `eth0` | Network interface for MAC-based identity. A missing/misconfigured interface now causes a fatal exit (`log.Fatalf`) at startup rather than a silent no-op, since the resolved MAC feeds the volatile queue name (`asterisk.<id>.request`) that the listen handler must declare |
| `--rabbitmq_address` | `RABBITMQ_ADDRESS` | `amqp://guest:guest@localhost:5672` | RabbitMQ server |
| `--rabbitmq_queue_listen` | `RABBITMQ_QUEUE_LISTEN` | `asterisk.call.request` | Permanent RabbitMQ listen queue |
| `--redis_address` | `REDIS_ADDRESS` | `localhost:6379` | Redis server |
| `--redis_password` | `REDIS_PASSWORD` | `` | Redis password |
| `--redis_database` | `REDIS_DATABASE` | `1` | Redis database index |
| `--prometheus_endpoint` | `PROMETHEUS_ENDPOINT` | `/metrics` | Prometheus metrics path |
| `--prometheus_listen_address` | `PROMETHEUS_LISTEN_ADDRESS` | `:2112` | Prometheus listen address |
| `--recording_bucket_name` | `RECORDING_BUCKET_NAME` | `` | GCS bucket for recordings |
| `--recording_asterisk_directory` | `RECORDING_ASTERISK_DIRECTORY` | `/var/spool/asterisk/recording` | Local Asterisk recording directory |
| `--recording_bucket_directory` | `RECORDING_BUCKET_DIRECTORY` | `/mnt/media/recording` | GCS object-name prefix for uploads, used verbatim as `<prefix>/<filename>` |
| `--google_application_credentials_json` | `GOOGLE_APPLICATION_CREDENTIALS_JSON` | `` | GCP service-account key JSON (content, not a path) used to authenticate GCS recording uploads. When empty, Application Default Credentials (ADC) are used. Required on bare-metal where no workload-identity ADC is available; if unset there, recording upload is skipped with a clear error instead of crashing the proxy |
| `--kubernetes_disabled` | `KUBERNETES_DISABLED` | `false` | Disable Kubernetes annotation patching. Must be `true` outside Kubernetes, otherwise the proxy exits at startup |

## Prometheus Metrics

Metrics are served at `<prometheus_listen_address><prometheus_endpoint>` (default: `:2112/metrics`).

The Prometheus listener is initialized in `cmd/asterisk-proxy/init.go` via `initProm()`. The default registry carries the `bin-common-handler` metrics plus the proxy's own counters below.

### ARI receive loop (`pkg/eventhandler/metrics.go`)

The ARI receive loop is one goroutine per Asterisk that reads a websocket message and publishes it synchronously. Two counters split its time:

| Metric | Meaning |
|--------|---------|
| `asterisk_proxy_ari_loop_busy_seconds_total` | Seconds from the return of `ReadMessage` to the return of `PublishEventRaw`, summed over events |
| `asterisk_proxy_ari_loop_read_wait_seconds_total` | Seconds from the completion of the previous publish to the return of the next `ReadMessage`, summed over events. The reconnect gap after a read error is not counted, and the first event of a connection adds nothing |

Loop busy ratio: `rate(busy) / (rate(busy) + rate(read_wait))`. A ratio close to 1 means the loop is saturated by publishing and events queue up inside Asterisk's websocket buffer.

### Event publish channel (`bin-common-handler`)

`PublishEventRaw` publishes on one long lived publisher-only AMQP channel instead of opening and closing a channel per event. The series appear after the first publish:

| Metric | Labels | Meaning |
|--------|--------|---------|
| `rabbitmqhandler_publisher_publish_duration_seconds` | `result` (`ok`, `error`) | Seconds per publish including lock wait, channel acquisition and the write. Buckets start at 25 us. The distribution of steady state is read over a window where `channel_opened_total` does not increase |
| `rabbitmqhandler_publisher_channel_open_duration_seconds` | `reason` | Seconds of one channel open round trip |
| `rabbitmqhandler_publisher_channel_opened_total` | `reason` (`initial`, `closed`, `connection_changed`, `publish_error`) | Channel opens. Expected to stay flat in steady state |
| `rabbitmqhandler_publisher_channel_error_total` | `code` | Channel close notifications that carry an AMQP error. Includes connection closes (for example 320) |
| `rabbitmqhandler_publisher_publish_error_total` | `stage` (`open`, `publish`) | Failed publishes. The event is logged and dropped, with no retry |

The existing `asterisk_proxy_notify_process_time` histogram truncates to milliseconds, so after the channel reuse most observations fall into its lowest bucket. Use `rabbitmqhandler_publisher_publish_duration_seconds` for the publish latency.

A non-zero `channel_error_total` or `publish_error_total` is not expected in steady state. A server side channel error (for example a missing exchange) closes the channel. Events published between the server close and the client noticing it can be dropped silently, and the next publish opens a new channel.

Scrape configuration (Docker labels on the Asterisk service, because the proxy container has no network of its own):

```yaml
labels:
  com.voipbin.prometheus.job: "asterisk-proxy"
  com.voipbin.prometheus.port: "2113"
```

### Publish timestamp header (`x-published-at-ns`)

Every ARI event the proxy publishes carries the AMQP message header `x-published-at-ns`: the publish time as an int64 of unix nanoseconds, taken from the proxy host clock. On the publisher channel path (`EventPublishOnPublisherChannel`) the time is taken after the JSON marshal and before the channel lock and open, so it contains the lock wait and a channel open. On the fallback path (`EventPublish`) it is taken at entry, before the marshal. The AMQP timestamp property is not used, because its resolution is one second. The header is added by `bin-common-handler` (`EventPublishOnPublisherChannel`, and `EventPublish` on the fallback path), so the proxy source has no code for it. An image carries the header only if it was built after VOIP-1794, and `bin-common-handler` changes alone do not trigger a proxy build (see [Rebuilding the image](#rebuilding-the-image)).

Consumers use it to measure how long an event waited between the publish and the moment a worker took it (the broker, the network and the wait in the client delivery buffer). Metrics of the consuming service (for example the call-manager subscribe queue, `queue="bin-manager.call-manager.subscribe"`):

| Metric | Labels | Meaning |
|--------|--------|---------|
| `rabbitmqhandler_consume_queue_sojourn_seconds` | `queue` | Seconds from the publish time in the header to the moment a worker took the delivery |
| `rabbitmqhandler_consume_sojourn_skipped_total` | `queue`, `reason` | Deliveries not observed: `missing` (no header), `invalid` (the header is not an int64), `future` (the publish time is later than the consumer clock) or `redelivered` |

Reading the values:

- The value is the difference of two wall clocks, exact only if the Asterisk host and the consumer host are time synchronized. A publisher clock ahead of the consumer gives a negative value, which is counted as `future` and left out, so the lower part of the distribution is cut. Read the distribution only when the `future` share is low. A publisher clock behind the consumer inflates the values.
- `missing` stays above zero by design: messages published with a delay and the delayed retry copy of a failed message carry no header (they wait on purpose). A proxy whose image was built before the header existed makes every ARI event `missing`.
- The proxy also consumes its own request queues through `ConsumeRPC`, so its `/metrics` shows the same two series for its request queues (`queue` is the request queue name). The value is observed only for requests whose caller sends the header.

Publisher side health after the header (`bin-common-handler`):

| Metric | Labels | Meaning |
|--------|--------|---------|
| `rabbitmqhandler_publisher_publish_at_risk_total` | none | Estimated publishes written in the one to two seconds before a close of the publisher channel with an error. They may have been discarded by the broker. Expected to stay flat |

Together with `rabbitmqhandler_publisher_publish_error_total` and `rabbitmqhandler_publisher_channel_error_total`, a rise of this counter is the signal to look at the broker connection first.

## Rebuilding the image

`.circleci/config.yml` maps a path to the workflow it enables. `voip-asterisk-proxy/.*` enables the `voip-asterisk-proxy` workflow, and `bin-common-handler/.*` does not, although the proxy binary compiles `bin-common-handler`. A shared-library change therefore reaches the proxy image only after a change under `voip-asterisk-proxy/` (a documentation change is enough) and the approval of its `build-approval` job. The image is pushed with the commit SHA tag, and `latest` is pushed on main only. The production compose files pin the image by digest, so a new build reaches production only through a digest change in `monorepo-voip`. To find what a rebuild brings in, list the closure with `go list -deps ./cmd/...` in this directory and diff the monorepo packages in it between the commit of the running image and the commit to build.
