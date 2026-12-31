# voip-asterisk-proxy — Subsystems

This service is class **A+sub**: the Go proxy manages and communicates with a co-located Asterisk PBX daemon that shares its network namespace.

## Native Daemon Overview

### Asterisk PBX

[Asterisk](https://www.asterisk.org/) is an open-source PBX that handles SIP signaling, RTP media, and call control. In VoIPbin, each Asterisk instance is dedicated to a subset of calls (e.g., all calls routed to one Asterisk container).

The Go proxy does not start or stop Asterisk — they are co-deployed and expected to run concurrently. The proxy connects to Asterisk through two interfaces:

| Interface | Protocol | Default address | Purpose |
|-----------|----------|----------------|---------|
| ARI (Asterisk REST Interface) | WebSocket (events), HTTP (commands) | `localhost:8088` | Receive real-time call events; send call control commands (originate, answer, hangup, bridge, playback, etc.) |
| AMI (Asterisk Manager Interface) | TCP plain text | `127.0.0.1:5038` | Send manager actions (e.g., `Redirect`). Manager events are not forwarded |

The proxy maintains persistent connections to both interfaces and auto-reconnects with a 1-second retry delay if either connection drops. In the Compose sidecar deployment, reconnection cannot succeed after a restart of the Asterisk container alone, because the proxy stays in the old network namespace. Restart the proxy container too.

### ARI Stasis application

Asterisk routes calls through a Stasis application named `voipbin` (configurable via `--ari_application`). Calls entering Stasis are paused until the Go proxy (acting on instructions from upstream managers) issues ARI commands to control them. If the proxy is disconnected, calls in Stasis will be stuck until reconnection.

## Configuration

### Asterisk ARI (`ari.conf` / `http.conf`)

ARI requires Asterisk's built-in HTTP server to be enabled:

```ini
; /etc/asterisk/http.conf
[general]
enabled=yes
bindaddr=0.0.0.0
bindport=8088
```

```ini
; /etc/asterisk/ari.conf
[general]
enabled=yes
pretty=yes

[asterisk]
type=user
read_only=no
password=asterisk
```

The proxy connects as user `asterisk` (configurable via `--ari_account asterisk:asterisk`).

### Asterisk AMI (`manager.conf`)

```ini
; /etc/asterisk/manager.conf
[general]
enabled=yes
port=5038
bindaddr=127.0.0.1

[asterisk]
secret=asterisk
deny=0.0.0.0/0.0.0.0
permit=127.0.0.1/255.255.255.255
read=all
write=all
```

The proxy connects from localhost, so `bindaddr=127.0.0.1` is safe and limits exposure.

### chan_pjsip (`pjsip.conf`)

SIP endpoints and trunks are configured via `chan_pjsip`. The proxy does not manage SIP config directly — `bin-registrar-manager` writes extension endpoints directly to the Asterisk realtime database and sends no AMI commands.

## Deployment Notes

### Container model

The Dockerfile (`voip-asterisk-proxy/Dockerfile`) builds only the Go binary. Asterisk is expected to be present in the runtime container separately — either:

1. **Sidecar pattern**: Asterisk runs as a separate container and the proxy joins its network namespace (`network_mode: "service:<asterisk-service>"` in Compose). The Komodo stacks use this pattern. Both containers see `localhost` for ARI/AMI.
2. **Single container**: Asterisk and the proxy binary are installed together in one image. VoIPBin does not build such an image. The proxy binary is placed under `/app/bin/` by the Dockerfile.

In either case, the Go proxy and Asterisk must share the same network namespace so that `localhost:8088` and `127.0.0.1:5038` resolve to Asterisk.

**Residual risk (VOIP-1279 fail-fast behavior):** the proxy now exits non-zero (`log.Fatalf`) when it cannot establish its RabbitMQ listen-queue topology at startup (e.g. queue declaration failure, consumer registration failure), relying on the container runtime's restart policy to recover. Under the **single-container model**, a proxy crash-loop restarts the co-located Asterisk process in the same container, dropping in-progress calls — a real, non-hypothetical consequence of this model, not just a slower recovery. Under the **sidecar model**, the proxy container restarts independently and Asterisk is unaffected, though in-progress calls still lose their ARI event relay (hangup/state-change notifications) until the proxy reconnects, since `Fatalf` also stops the event handler in the same process. Confirm which topology is actually deployed before relying on this fail-fast behavior, and treat single-container deployments as carrying materially higher blast radius per crash-loop event.

### Startup order

Asterisk must be fully started and ARI must be accepting connections before the proxy's event loop can attach. The proxy handles this via auto-reconnect: it will retry every 1 second until Asterisk becomes available. The AMI connection is made in the background and does not block startup. The event and listen handlers start without it, and AMI actions fail until AMI accepts the login. No explicit init ordering (e.g., `depends_on`) is required.

### Kubernetes pod identity

On startup, the proxy reads the MAC address from `--interface_name` (default `eth0`) and:

1. Writes the internal IPv4 address of that interface to Redis key `asterisk.<mac>.address-internal` with a 24-hour TTL, refreshed every 5 minutes.
2. Patches the Kubernetes pod annotation `asterisk-id` with the MAC address (requires `patch` verb on pods), unless Kubernetes integration is disabled.

Upstream services build the volatile RabbitMQ queue name from the MAC address (Asterisk ID). `bin-call-manager` uses the Redis key to find the Asterisk IP address for conference joins and WebSocket media. The Docker backend of `bin-sentinel-manager` uses it to find the Asterisk ID of a container from its IP address.

To disable Kubernetes annotation patching (required in non-k8s environments, where the proxy otherwise exits at startup):

```bash
--kubernetes_disabled=true
# or
KUBERNETES_DISABLED=true
```

### Recording file sharing

When recordings are uploaded via `/proxy/recording_file_move`, the proxy reads from `--recording_asterisk_directory` (default `/var/spool/asterisk/recording`). In a sidecar deployment, this directory must be shared between the Asterisk container and the proxy container using a named Docker volume. Files whose upload fails are kept in this directory for recovery, so it should outlive the container: a named volume survives container recreation but not volume deletion.

```yaml
services:
  asterisk:
    volumes:
      - asterisk-recordings:/var/spool/asterisk/recording
  asterisk-proxy:
    network_mode: "service:asterisk"
    volumes:
      - asterisk-recordings:/var/spool/asterisk/recording
volumes:
  asterisk-recordings:
```
