# voip-kamailio-proxy — Operations

## Common Failure Modes

### RabbitMQ connection refused

**Symptom:** Container keeps running, but logs repeat `Could not connect to rabbitmq. Will retry again after 1 sec` and no queue consumer is ever registered. The RabbitMQ handler retries the connection forever at 1s intervals (`connect()` in `bin-common-handler/pkg/rabbitmqhandler/main.go`); the service never exits over this.

**Cause:** RabbitMQ is not reachable at `RABBITMQ_ADDRESS`.

**Resolution:**
1. Verify `RABBITMQ_ADDRESS` in the container environment with `docker inspect <container>` (the output contains credentials).
2. Confirm RabbitMQ is running and the AMQP port (5672) is reachable from the container.
3. Check for credential mismatch (default: `amqp://guest:guest@localhost:5672`).

### Interface not found / no MAC address

**Symptom:** Service exits at startup with `Could not get kamailio ID from interface`.

**Cause:** The interface named by `--interface_name` does not exist or has no hardware address.

**Resolution:**
1. Check the interfaces a container gets on the same network: `docker run --rm --network production nicolaka/netshoot ip link show`
2. Confirm the container's primary interface is `eth0` (or set `INTERFACE_NAME` appropriately).
3. In test environments, virtual interfaces (e.g., `lo`) have no MAC address — use a real interface.

### SIP health check always returns unhealthy

**Symptom:** POST `/v1/providers/health` returns `{"status":"unhealthy","result_code":"no-response"}` for all hostnames (or `dns-failure`).

**Possible causes:**
- Kamailio's call socket cannot reach the provider (firewall, network policy). The probe leaves from Kamailio, not from this container.
- DNS resolution failure for the hostname in this container (`dns-failure`).
- SIP_TIMEOUT too short; the provider responds slowly.

**Resolution:**
1. Capture on the Kamailio host: `tcpdump -i any udp port 5060`. Probe traffic has Call-IDs starting with `vprobe-` and source `EXTERNAL_LB_ADDR:5060`. The service image is
   `gcr.io/distroless/static-debian12` (`Dockerfile:12`): no shell, no `nc`, no
   `nslookup`, so `docker exec` into it is not an option.
2. `SIP_TIMEOUT` is clamped to 1s..5s (a warning is logged). bin-route-manager gives the health RPC 10s (`requestTimeoutKamailio` in `bin-common-handler/pkg/requesthandler/main.go`), and the health check has a 9s cap, so a longer wait would turn a slow provider into an RPC timeout at the caller.
3. Verify DNS the same way:
   `docker run --rm --network production nicolaka/netshoot nslookup <hostname>`

### SIP health check always returns unknown

**Symptom:** `{"status":"unknown","result_code":"check-failed"}` for all hostnames, and the diagnostic RPCs answer `503`.

**Possible causes:**
- `KAMAILIO_PROBE_URL` or `KAMAILIO_PROBE_TOKEN` is not set or invalid. The start-up log has one warning (`The Kamailio probe is not usable` or `... are not set`).
- The token differs from the one in the Kamailio stack, or Kamailio started without `PROVIDER_PROBE_TOKEN` (every probe API request is a 403, shown as `detail: forbidden` in `options-diagnose`).
- Kamailio's internal listener is not reachable from this container (`detail: transport`).
- Kamailio already has 20 probes in flight (`detail: too_many_probes`), usually transient.

Repeated `/v1/providers/options-diagnose` answers with `detail` give the reason. The listener test is described in the Kamailio stack documentation (provider probe API).

**Resolution:**
1. Check the start-up log for the warning (`The Kamailio probe is not usable` or `... are not set`) and set `KAMAILIO_PROBE_URL` and `KAMAILIO_PROBE_TOKEN` to the values of the Kamailio stack.
2. Run `/v1/providers/options-diagnose` and read `detail`: `forbidden` means a token mismatch, `transport` means the listener is not reachable, `too_many_probes` is transient.
3. Restart the service after correcting the environment (the probe settings are read at start-up).

### Queue not being consumed

**Symptom:** Requests pile up in RabbitMQ; no responses returned.

**Cause:** `listenRun` goroutine exited after a queue declare error. The error is logged once and the container stays up.

**Resolution:**
1. Check logs for `could not declare permanent queue` or `could not declare volatile queue`.
2. Verify RabbitMQ permissions allow queue declare on the vhost.

## Debugging Guide

### View live logs

```bash
docker ps --filter name=kamailio-proxy
docker logs -f <container-name>
```

The service logs at DEBUG level by default (joonix/fluentd JSON format).

### Check which queues are active

```bash
docker exec <rabbitmq-container> rabbitmqctl list_queues name messages consumers \
  | grep kamailio
```

`rabbitmqctl` is not installed on the host; run it in the broker
container. Its name depends on the installation.

Look for:
- `voip.kamailio.request` — permanent queue
- `voip.kamailio.<mac>.request` — volatile queue (one per running instance)

### Simulate a health check via RabbitMQ

The other RPCs (`options-diagnose`, `invite-probe`, `pstn-allowed`) are described in [probe-rpc.md](probe-rpc.md). Do not publish an `invite-probe` by hand against a real number: it can be billed.

Using `rabbitmqadmin` or any AMQP client, publish to `voip.kamailio.request`:

```json
{
  "method": "POST",
  "uri": "/v1/providers/health",
  "data": {"hostname": "sip.example.com"}
}
```

### Check Prometheus metrics

```bash
curl http://<container-ip>:2112/metrics
```

Default endpoint: `:2112/metrics`.

## Configuration

All configuration is read from environment variables (or CLI flags of the same name).

| Env var | Flag | Default | Description |
|---------|------|---------|-------------|
| `RABBITMQ_ADDRESS` | `--rabbitmq_address` | `amqp://guest:guest@localhost:5672` | RabbitMQ connection URL |
| `RABBITMQ_QUEUE_LISTEN` | `--rabbitmq_queue_listen` | `voip.kamailio.request` | Permanent RabbitMQ queue name |
| `INTERFACE_NAME` | `--interface_name` | `eth0` | Network interface used to derive the instance MAC |
| `PROMETHEUS_ENDPOINT` | `--prometheus_endpoint` | `/metrics` | Prometheus scrape path |
| `PROMETHEUS_LISTEN_ADDRESS` | `--prometheus_listen_address` | `:2112` | Prometheus HTTP listener address |
| `SIP_TIMEOUT` | `--sip_timeout` | `5s` | OPTIONS wait of the health check, clamped to 1s..5s |
| `KAMAILIO_PROBE_URL` | none (environment only) | empty | `http://host:port` of the Kamailio probe API; empty means the probe is off |
| `KAMAILIO_PROBE_TOKEN` | none (environment only) | empty | Token of the probe API, 16 to 128 characters of `[A-Za-z0-9._~-]`. Never logged |

Configuration is loaded via Viper. Both env vars and flags are supported; env vars take precedence over flag defaults.

## Prometheus Metrics

The service exposes the default Go runtime metrics and the `rabbitmqhandler_*` metrics of `bin-common-handler` via `promhttp.Handler()` at `PROMETHEUS_LISTEN_ADDRESS/PROMETHEUS_ENDPOINT`.

No service-specific counters or histograms are defined. Available built-in metrics include:

| Metric | Description |
|--------|-------------|
| `go_goroutines` | Number of running goroutines |
| `go_memstats_*` | Go heap and GC statistics |
| `process_cpu_seconds_total` | Process CPU usage |
| `process_open_fds` | Open file descriptors |
