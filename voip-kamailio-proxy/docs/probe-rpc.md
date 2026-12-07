# voip-kamailio-proxy: provider probe RPC contract (VOIP-1746, probe_id VOIP-1757)

The service answers four RabbitMQ RPCs on the shared queue `voip.kamailio.request`. It sends no SIP itself: every SIP request is sent by
Kamailio through its probe API (`voip-kamailio-docker/docs/provider-probe-api.md`), so it leaves from the socket real calls use. Design and
review history: `docs/plans/2026-12-03-voip-1746-probe-via-kamailio-design.md`.

All requests are `POST` with a JSON body. Answers: `200` with a JSON body; `400` with `{"detail": "<name>"}` for an input the caller can fix (`invalid_request` for a body that is not JSON, `invalid_hostname` for an empty hostname);
`503` when the probe is not configured or (pstn-allowed) cannot be used. A probe that could not run is not an error status but a `200` with
`check-failed` (so the caller can store the verdict), except as listed.

## Configuration

| Variable | Meaning |
|---|---|
| `KAMAILIO_PROBE_URL` | `http://host:port`, no path. Environment only |
| `KAMAILIO_PROBE_TOKEN` | the shared token, 16 to 128 characters of `[A-Za-z0-9._~-]`. Environment only, never logged |
| `SIP_TIMEOUT` | OPTIONS wait of the health check, clamped to 1s..5s (default 5s) |

Both probe variables must be valid. Otherwise the service logs one warning at start, `/v1/providers/health` answers `unknown`/`check-failed`, and
the other RPCs answer `503`. There is no direct fallback: a probe that did not leave from the real call socket would give a false result for
providers that filter by source address.

## Result codes and verdicts

`result_code` is the decimal SIP response code or one of three strings:

| `result_code` | meaning | `status` |
|---|---|---|
| `200`, `404`, ... | the provider answered | `healthy` for every code except the next row |
| `401`, `403`, `407`, `500`..`599` | the provider answered and refuses or fails | `unhealthy` |
| `no-response` | nothing answered within the timeout | `unhealthy` |
| `dns-failure` | the name does not resolve (NXDOMAIN with no SRV), or cannot be used as a host (characters outside `[A-Za-z0-9.-]`, a port, IPv6) | `unhealthy` |
| `check-failed` | the probe means failed, see `detail` | `unknown` |

`check-failed` details: `forbidden` (token rejected or probe API disabled), `too_many_probes` (Kamailio is at its 20 probes in flight),
`send_failed` (Kamailio could not resolve or send, for example a name with only AAAA records), `not_found`, `http_<status>`, `transport`,
`bad_response`, `request`, `deadline`, `dns_error` (the resolver of this container failed temporarily), `local_<code>`, `busy` (see below). A `check-failed`
says nothing about the provider; callers must store it as unknown.

`dns-failure` is the view of this container's resolver (A and SRV, no NAPTR). Kamailio resolves again when it sends, and the two can differ (for example a short name such as `sip` can resolve here through a search domain and not in Kamailio). A temporary resolver error (SERVFAIL, timeout) is `check-failed`/`dns_error`, not `dns-failure`: spec H calls an unresolvable name unhealthy, and a resolver that is down for every provider must not mark them all unhealthy. A name with only AAAA records resolves here, then Kamailio answers `send_failed` (`check-failed`): the supported case is an IPv4 provider host.

## POST /v1/providers/health

Request `{"hostname": "sip.example.com"}`. One OPTIONS `sip:healthcheck@<hostname>` (no port, so Kamailio also uses SRV). Answer
`{"status": "healthy|unhealthy|unknown", "result_code": "..."}`. Time cap in the proxy 9s: callers allow 10s. Empty hostname: `400`.

## POST /v1/providers/options-diagnose

Request `{"hostname": "...", "count": 1..3 (default 3), "timeout_ms": 1000..5000 (default 5000)}`. Out of range: `400`
(`invalid_count`, `invalid_timeout`); an empty hostname is `400 invalid_hostname`, while a hostname that is not a usable host (characters, port, IPv6) is a `200` whose `dns.result_code` is `dns-failure` and `dns.detail` is `invalid_hostname`. One DNS step, then `count` OPTIONS in sequence. Answer:

```json
{"outcome": "completed", "hostname": "sip.example.com",
 "dns": {"result_code": "ok", "ips": ["192.0.2.10"]},
 "attempts": [{"result_code": "200", "status": "healthy", "rtt_ms": 31, "probe_id": "vprobe-0123456789abcdef0123456789abcdef"},
              {"result_code": "no-response", "status": "unhealthy", "rtt_ms": 5002, "probe_id": "vprobe-fedcba9876543210fedcba9876543210"}]}
```

- `dns.result_code` is `ok`, `dns-failure` or `check-failed` (then `attempts` is `[]`). `ips` holds IPv4 addresses only (the allow list lookup is IPv4
  only) and is evidence of this container's own lookup: with SRV records pointing elsewhere, the destination Kamailio uses can differ, so a
  comparison against the allow list is advisory. A name found only by SRV gives an empty `ips` (Kamailio uses SRV only when `ruri` has no port; an INVITE `ruri` with a port and no A record ends as `check-failed`/`send_failed`).
- `probe_id` (string, optional) is the Kamailio probe id, which Kamailio uses as the SIP Call-ID of that OPTIONS (`vprobe-` and 32 lowercase hex,
  per its probe API contract). A caller can use it to find the packets of the attempt in the SIP capture. It depends on the step that ended the
  attempt, not on `detail`: it is present once Kamailio accepted the probe (answer `202` with a valid id), so also on a `check-failed` that comes
  later while reading the result (`transport`, `deadline`, `not_found`, `http_<status>`, `bad_response`, `local_<code>`, ...): the OPTIONS may
  have left. It is omitted when the start of the probe failed (`forbidden`, `too_many_probes`, `send_failed`, `not_found`, `http_<status>`, `transport`,
  `deadline`, `request` on the POST, or a `202` without a valid id, `bad_response`: whether anything was sent is not known then), when nothing was sent
  (`dns` is not `ok`, so `attempts` is `[]`) and for the `busy` answer. Adding it changed no other field and no verdict.
- `rtt_ms` is Kamailio's `final_ms`, measured from the POST to its API (a few ms above the SIP round trip).
- `outcome` is `check-failed` with `detail: busy` when this replica already runs 3 diagnostic requests (options-diagnose and invite-probe share
  the 3 slots). `busy` is not a provider state: retry later, do not store it.
- Time cap 35s: callers allow 40s.

## POST /v1/providers/invite-probe

Sends one INVITE probe through Kamailio. This can reach a real phone and be billed when the destination exists: callers decide whether to
allow it. Request:

```json
{"ruri": "sip:+15550100@sip.example.com", "from": "sip:probe@sip.example.net", "to": "sip:+15550100@sip.example.com",
 "headers": ["X-Name: value"], "sdp": "v=0\r\n...", "timeout_ms": 15000}
```

Only `ruri` is required. `ruri`, `from`, `to`: `sip:<user>@<host>[:<port>][;transport=udp]` (user `[A-Za-z0-9+*#._~%-]`). `headers`: at most 8 lines
`Name: value`, name 2 or more of `[A-Za-z0-9-]`, value 1 to 200 printable ASCII; Via, From, To, Call-ID, CSeq, Max-Forwards, Contact, Route,
Record-Route, Content-*, authentication and negotiation headers are refused by Kamailio (list in its contract). `sdp`: at most 1200 bytes,
starting `v=0`. `timeout_ms`: 1000..15000, default 15000, `0` is refused. An input the proxy or Kamailio refuses is `400` with
`detail` one of `invalid_ruri`, `invalid_uri`, `invalid_header`, `too_many_headers`, `invalid_body`, `invalid_timeout`. Answer:

```json
{"outcome": "ringing", "provisional": [100, 180], "final_code": 487, "final_reason": "Request Terminated",
 "first_response_ms": 120, "final_ms": 301, "remote_ip": "192.0.2.77", "cancel_sent": true, "answered": false, "bye_sent": false,
 "probe_id": "vprobe-0123456789abcdef0123456789abcdef"}
```

`provisional`, `cancel_sent`, `answered`, `bye_sent` are always present; `detail`, `final_code`, `final_reason`, `first_response_ms`, `final_ms`,
`remote_ip` only when known. `probe_id` (string) is the Kamailio probe id, the SIP Call-ID of the INVITE (`vprobe-` and 32 lowercase hex): it follows the same rule as
the attempts of options-diagnose. It is present once Kamailio accepted the probe, including a `check-failed` of the later read of the result
(`transport`, `deadline`, `bad_response`, `local_<code>`, ...) and a `late_read_failed`; it is omitted when the start of the probe failed, when nothing was
sent (`dns-failure`, `check-failed` with `dns_error`, input errors, which have no answer body) and for `busy`. `outcome`, in this precedence:

| `outcome` | when |
|---|---|
| `answered` | a 2xx arrived (also one that crossed our CANCEL). The call can be billable: show a warning. Kamailio acknowledged and hung up at once |
| `ringing` | a 180 or 183 arrived and the probe ended with 487 (our CANCEL) or the local timeout: the route works |
| `rejected` | any other final response of 300 or more from the provider, `final_code` tells which (403 auth or IP, 404/484 number format or tech prefix, 488 codec, ...) |
| `no-response` | nothing came back (no provisional response, so RFC 3261 allows no CANCEL) |
| `timeout` | only 100, 181 or 182 came and nothing more within the timeout (Kamailio sent CANCEL) |
| `dns-failure` | the host of `ruri` does not resolve; nothing was sent |
| `check-failed` | the probe means failed (`detail`), including `busy` |

A local timeout without `answered` is read once more after 10s, because a 2xx can arrive after the probe completed. This applies to a local 408 (`no-response`, `timeout`, `ringing`); a local code other than 408 is `check-failed` at once. If that second read fails, the outcome stays as it was and `detail` is `late_read_failed`: a late answer may have been missed. Likewise a `check-failed` with `transport` or `deadline` after the request was sent does not rule out that the probe ran in Kamailio and an answer was billed. `busy` is decided before the input is validated (a full replica answers `busy` even for a bad input). A second dialog of a forking
provider is not hung up and not visible (Kamailio contract). Time cap 36s (15s probe, 10s wait, polling and DNS): callers allow 40s.

## POST /v1/providers/pstn-allowed

Request `{"ip": "203.0.113.9"}`; answer `{"ip": "203.0.113.9", "allowed": true}`. Whether the address is on the inbound PSTN allow list of Kamailio
(`PSTN_WHITELIST_IPS`). `allowed: true` is necessary, not sufficient: an inbound call is accepted only for a `pstn.<domain>` Request domain. Only
dotted IPv4: anything else (including `999.1.1.1`, IPv6) is `400 {"detail": "invalid_ip"}`. When the probe API cannot be used (`403`, transport,
bad answer): `503`, so the caller records the check as skipped.

## Time budget for callers

| RPC | proxy cap | caller timeout |
|---|---|---|
| health | 9s | 10s (the existing `requestTimeoutKamailio`) |
| options-diagnose | 35s | 40s |
| invite-probe | 36s | 40s |
| pstn-allowed | 9s | 10s |

The proxy cannot see the caller's deadline (`sock.Request` has none): a caller that gives up earlier costs the cap, not more.

## Limits the caller must enforce

`invite-probe` has no destination policy: private addresses and on-premise providers are allowed, as for real calls (Kamailio contract). Any restriction belongs to the caller.

The proxy admits 3 diagnostic requests (options-diagnose and invite-probe together) per replica, and Kamailio 20 probes in flight for all
clients. Per-provider limits (one diagnosis at a time, hourly caps for INVITE probes and real calls) need state shared by both replicas and belong
to the caller (`bin-route-manager`).
