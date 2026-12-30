# voip-kamailio-proxy — Subsystems

This service is registered as class **A+sub**, but the `sub` is a naming heuristic: it is a standalone Go service, deployed on its own and not co-located with any SIP daemon. See `CLAUDE.md`.

## Native Daemon Overview

There is no native daemon in this service's deployment. The section below explains
why the name suggests otherwise.

Despite the name, this service does not start, stop or configure the Kamailio
SIP daemon. Its only contact with it is the probe API described below. It used to be deployed
onto the same hosts, and that co-location is now gone.

Since VOIP-1746 the SIP OPTIONS health check and the diagnostic probes are sent
by Kamailio, which this service asks through a token protected HTTP API on
Kamailio's internal listener (contract:
`voip-kamailio-docker/docs/provider-probe-api.md`). This service still does not
start, stop or configure the daemon; it is a client of that one API, and without
it every health check is `unknown`.

The Kamailio daemon, its `kamailio.cfg`, its control interfaces, the PSTN
whitelist and TLS transport are owned by a separate repository
(`monorepo-voip`, `voip-kamailio-docker` and `voip-kamailio-ansible`) and are
documented there. Sections describing them used to live in this file, which
made this service look like it managed the daemon.

## Configuration

All configuration is environment variables, read in `cmd/kamailio-proxy/init.go`.
The values used in production, and which defaults are deliberately left unset,
are documented in [../komodo/README.md](../komodo/README.md); the full table with
failure modes is in [operations.md](operations.md).

## Deployment Notes

### Container model

The Dockerfile (`voip-kamailio-proxy/Dockerfile`) builds only the Go binary. The service runs as its own standalone container (a Komodo stack, 2 replicas, on the `production` Docker network); no Kamailio daemon is installed in the runtime image or co-located in the same container.

### Instance identity

On startup, the proxy reads the MAC address from `--interface_name` (default `eth0`) to derive a unique instance ID. This ID is used to name the volatile RabbitMQ queue `voip.kamailio.<mac>.request`, but the queue is declared and consumed without ever being addressed by any publisher; the queue that is actually addressed is the shared permanent queue `voip.kamailio.request`.

Unlike `voip-asterisk-proxy`, `voip-kamailio-proxy` does **not** register its address anywhere. Identity is purely through RabbitMQ queue naming.

### Egress

The container needs TCP access to Kamailio's internal listener (`KAMAILIO_PROBE_URL`) on the `production` bridge, and DNS resolution of provider names. It sends no SIP itself, so outbound UDP 5060 from this container is not needed; Kamailio's own egress decides whether a provider is reachable. If the listener is unreachable or the token differs, every health check is `unknown`.
