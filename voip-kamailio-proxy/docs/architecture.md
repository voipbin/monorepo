# voip-kamailio-proxy — Architecture

Service class: **A+sub** by the generated taxonomy, though the `sub` is a naming heuristic: this is a standalone Go RPC service with no embedded daemon. See `CLAUDE.md`.

## Component Overview

`voip-kamailio-proxy` is a RabbitMQ-to-carrier probe bridge. It exposes RPC endpoints that accept provider health check and diagnostic requests from the platform. It sends no SIP itself: it asks Kamailio, through the token protected probe API on Kamailio's internal listener (`voip-kamailio-docker/docs/provider-probe-api.md`), to send the SIP OPTIONS or INVITE from the socket real calls use. The Go service runs as its own standalone deployment (no Kamailio co-location) and registers its identity on the message bus using the MAC address of its primary network interface. The RPC contract is [probe-rpc.md](probe-rpc.md).

```
                    ┌──────────────────────────────────────┐
                    │         voip-kamailio-proxy           │
                    │                                       │
  RabbitMQ ────────►│  ListenHandler                        │
  (requests)        │  • permanent queue (voip.kamailio.request)│
                    │  • volatile queue (voip.kamailio.<mac>.request)│
                    │         │                             │
                    │         ▼                             │
                    │    processRequest()                   │
                    │    POST /v1/providers/...             │──► HTTP (tcp) to the
                    │         │                             │    Kamailio probe API
                    │         ▼                             │         │
                    │    Prober (siphandler pkg)            │         ▼ Kamailio sends
                    └──────────────────────────────────────┘    SIP from its call socket
                                                                    │
                                                                    ▼
                                                              SIP Provider (carrier)
```

The Go service resolves the provider name itself (to tell a DNS failure from a probe failure), asks Kamailio to start the probe and polls its result. There is no direct UDP fallback: without a valid `KAMAILIO_PROBE_URL` and `KAMAILIO_PROBE_TOKEN` health checks are `unknown` and the diagnostic RPCs answer 503.

## Layer Responsibilities

| Layer | Package / file | Responsibility |
|-------|---------------|----------------|
| Entry point | `cmd/kamailio-proxy/main.go` | Wire handlers, connect RabbitMQ, derive instance ID from MAC address |
| Configuration | `cmd/kamailio-proxy/init.go` | Bind all Viper flags + env vars; initialize Prometheus |
| Listen handler | `pkg/listenhandler/` | Consume RabbitMQ queues; route incoming RPC to health check handler |
| SIP handler | `pkg/siphandler/` | Client of Kamailio's probe API: DNS step, OPTIONS and INVITE probes, response classification (`Classify`), allow list lookup |

## Request Routing

The listen handler matches incoming RabbitMQ RPC requests by URI pattern:

| Pattern (regex) | Method | Handler | Action |
|-----------------|--------|---------|--------|
| `^/v1/providers/health$` | POST | `processV1ProvidersHealthPost` | One OPTIONS through Kamailio, return `healthy`/`unhealthy`/`unknown` + `result_code` |
| `^/v1/providers/options-diagnose$` | POST | `processV1ProvidersOptionsDiagnosePost` | DNS plus up to 3 OPTIONS with per-attempt code, round trip time and probe id (SIP Call-ID) |
| `^/v1/providers/invite-probe$` | POST | `processV1ProvidersInviteProbePost` | One INVITE probe (CANCEL on 180/183, BYE on 2xx), outcome classes |
| `^/v1/providers/pstn-allowed$` | POST | `processV1ProvidersPSTNAllowedPost` | Whether an IPv4 address is on the inbound PSTN allow list |

`options-diagnose` and `invite-probe` share 3 slots per replica (`diagnosticSlots`); a request beyond that is answered at once with `check-failed`/`busy`. Each RPC runs under a time cap (health 9 s, diagnose 35 s, invite 36 s). Unmatched URIs return status 404. Pattern matching runs in `processRequest()` in `pkg/listenhandler/main.go`.

### Queue naming convention

| Queue type | Name format | Purpose |
|------------|------------|---------|
| Permanent | `voip.kamailio.request` | Shared; any proxy instance can handle the request. This is the only queue actually addressed by RPC callers |
| Volatile | `voip.kamailio.<mac-address>.request` | Instance-specific; declared and consumed, but never addressed by any publisher |

Both queues are consumed concurrently. The volatile queue format uses the MAC address of `--interface_name` (default `eth0`).
