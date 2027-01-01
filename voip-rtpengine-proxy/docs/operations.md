# voip-rtpengine-proxy — Operations

## Common Failure Modes

### RabbitMQ connection refused

**Symptom:** The container keeps running, but the logs repeat `Could not connect to rabbitmq. Will retry again after 1 sec` and no queue is consumed.

**Cause:** RabbitMQ not reachable at `RABBITMQ_ADDRESS`.

**Resolution:**
1. Verify `RABBITMQ_ADDRESS` is set correctly.
2. Check AMQP port 5672 is reachable from the host (the container uses host networking).
3. Confirm credentials in the connection URL.

### No IPv4 address on interface

**Symptom:** `Could not get proxy ID from interface eth0` at startup; service exits.

**Cause:** `INTERFACE_NAME` references an interface with no IPv4 address, or the interface does not exist.

**Resolution:**
1. List interfaces: `ip addr show`
2. Set `INTERFACE_NAME` to the correct interface (with host networking this is the interface name of the host, which is often not `eth0`).

### Redis registration fails

**Symptom:** `Could not register proxy in Redis` at startup; service exits.

**Cause:** Redis not reachable at `REDIS_ADDRESS`, wrong password, or wrong database index.

**Resolution:**
1. Verify `REDIS_ADDRESS`, `REDIS_PASSWORD`, and `REDIS_DATABASE`.
2. Test manually: `redis-cli -h <host> --askpass -n <db> ping` asks for the password. Leave out `--askpass` if `REDIS_PASSWORD` is empty.

### RTPEngine NG commands time out

**Symptom:** `ng` commands return 500 with `RTPEngine NG timeout after 5s`.

**Cause:** RTPEngine is not running, the NG port is wrong, or the daemon is overloaded.

**Resolution:**
1. Check RTPEngine status: `docker ps --filter name=rtpengine`.
2. Verify `RTPENGINE_NG_ADDRESS` points to the correct host and UDP port (default `127.0.0.1:22222`).
3. Check the proxy logs for `NG client read loop terminated`. After this line every NG command times out until the proxy is restarted, even if RTPEngine is running again.
4. Check RTPEngine logs for errors. Increasing `RTPENGINE_NG_TIMEOUT` does not help callers of `RTPEngineV1CommandsSend`, which wait only 3 seconds.

### `exec` returns "max concurrent captures reached"

**Symptom:** 500 response with `max concurrent captures reached (20)`.

**Cause:** 20 tcpdump processes are already running.

**Resolution:**
1. Issue `kill` commands for stale captures that were not properly terminated.
2. Or restart the proxy: on shutdown it stops the running captures one by one and uploads each pcap (without `GCP_BUCKET_NAME_MEDIA` the pcap is deleted). Docker kills the container after its stop timeout (10 seconds by default), so use `kill` first for captures you need. `CleanOrphans()` at startup only deletes leftover pcap files; it does not stop processes.
3. If 20 concurrent captures is a real bottleneck, the limit is hardcoded in `processmanager/manager.go` (`defaultMaxConcurrent = 20`).

### GCS upload fails silently

**Symptom:** Pcap files accumulate in `/tmp/` in the container; GCS bucket is empty.

**Cause:** `GCP_BUCKET_NAME_MEDIA` is set but the credentials lack permission or the bucket does not exist. With no credentials at all the proxy exits at startup with `Could not create GCS uploader for process manager`.

**Resolution:**
1. Verify the service account has `storage.objects.create` on the bucket.
2. Check logs for `GCS upload failed` and `GCS upload retry failed`.
3. Files remain at `/tmp/<id>.pcap` for manual recovery after both upload attempts fail. Copy them out before the proxy restarts: `CleanOrphans()` deletes them at startup.

## Debugging Guide

### View live logs

```bash
docker logs -f <rtpengine-proxy-container>
```

Logs are in joonix/fluentd JSON format at DEBUG level by default.

### Check RabbitMQ queues

```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers | grep rtpengine
```

Look for:
- `rtpengine.proxy.request` — permanent queue
- `rtpengine.<ip>.request` — volatile queue (one per running instance)

### Check Redis proxy registration

```bash
redis-cli -n 1 keys 'rtpengine.*'
# Expected: rtpengine.<ip>.address-internal
redis-cli -n 1 get 'rtpengine.<ip>.address-internal'
```

### Send a test NG command

Use a bencode UDP client to test the NG port directly (`rtpengine-ctl` uses the separate CLI port, not the NG port):

```bash
# Test RTPEngine is alive (on the host, with the address in RTPENGINE_NG_ADDRESS)
echo "abcd1234 d7:command4:pinge" | nc -u -w1 127.0.0.1 22222
```

### List active captures

The proxy does not expose an API to list captures. Check running processes in the container:

```bash
docker exec <rtpengine-proxy-container> ps aux | grep tcpdump
docker exec <rtpengine-proxy-container> sh -c 'ls /tmp/*.pcap'
```

### Check Prometheus metrics

```bash
curl http://<host-ip>:2112/metrics
```

## Configuration

All configuration is read from environment variables (or CLI flags of the same name).

| Env var | Flag | Default | Description |
|---------|------|---------|-------------|
| `INTERFACE_NAME` | `--interface_name` | `eth0` | Network interface for proxy IP / identity |
| `RTPENGINE_NG_ADDRESS` | `--rtpengine_ng_address` | `127.0.0.1:22222` | RTPEngine NG UDP endpoint |
| `RTPENGINE_NG_TIMEOUT` | `--rtpengine_ng_timeout` | `5s` | Timeout for NG protocol responses |
| `RABBITMQ_ADDRESS` | `--rabbitmq_address` | `amqp://guest:guest@localhost:5672` | RabbitMQ connection URL |
| `RABBITMQ_QUEUE_LISTEN` | `--rabbitmq_queue_listen` | `rtpengine.proxy.request` | Permanent RabbitMQ queue name |
| `REDIS_ADDRESS` | `--redis_address` | `localhost:6379` | Redis server address |
| `REDIS_PASSWORD` | `--redis_password` | (empty) | Redis password |
| `REDIS_DATABASE` | `--redis_database` | `1` | Redis database index |
| `PROMETHEUS_ENDPOINT` | `--prometheus_endpoint` | `/metrics` | Prometheus scrape path |
| `PROMETHEUS_LISTEN_ADDRESS` | `--prometheus_listen_address` | `:2112` | Prometheus HTTP listener |
| `RTPENGINE_RECORDING_DIR` | `--rtpengine_recording_dir` | (empty) | Directory for RTPEngine's own pcap recordings; enables pcap watcher when `GCP_BUCKET_NAME_MEDIA` is also set |
| `GCP_BUCKET_NAME_MEDIA` | `--gcp_bucket_name_media` | (empty) | GCS bucket for pcap uploads. When unset, nothing is uploaded and `kill` deletes the capture file |

## Prometheus Metrics

The service exposes the default Go runtime metrics and the `rabbitmqhandler_*` metrics of `bin-common-handler` via `promhttp.Handler()`.

No service-specific counters or histograms are defined. Available built-in metrics include:

| Metric | Description |
|--------|-------------|
| `go_goroutines` | Number of running goroutines |
| `go_memstats_*` | Go heap and GC statistics |
| `process_cpu_seconds_total` | Process CPU usage |
| `process_open_fds` | Open file descriptors |
