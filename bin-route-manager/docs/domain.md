# bin-route-manager — Domain

## Domain Entities

### Provider

A SIP gateway or PSTN carrier used for outbound call routing.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key |
| `name` | string | Human-readable label |
| `detail` | string | Description |
| `type` | enum | Currently only `sip` |
| `hostname` | string | SIP proxy/gateway hostname or IP |
| `tech_prefix` | string | Dial string prefix prepended to the dialed number |
| `tech_postfix` | string | Dial string suffix appended to the dialed number |
| `tech_headers` | map[string]string | Custom SIP headers injected for calls via this provider |
| `health_status` | string | `healthy`, `unhealthy` or `unknown`. Written only by the health check; the update API cannot change it |
| `health_checked_at` | timestamp | Time of the last health check that wrote a verdict |
| `result_code` | string | Last probe result: a SIP response code, `no-response`, `dns-failure` or `check-failed`. Written only by the health check |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |
| `tm_delete` | timestamp | Soft-delete time; NULL while active |

Table: `route_providers`

### Route

Maps a customer destination to a provider with priority ordering.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer (or `CustomerIDBasicRoute` for system defaults) |
| `name` | string | Human-readable label |
| `detail` | string | Description |
| `provider_id` | UUID | Target provider |
| `target` | string | Country code with `+` (e.g., `+1`, `+44`) or `all` for catch-all |
| `priority` | int | Lower number = tried first. A route without a stored priority (NULL) is tried last |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |
| `tm_delete` | timestamp | Soft-delete sentinel |

Table: `route_routes`

**System default routes** use a reserved customer ID: `CustomerIDBasicRoute = "00000000-0000-0000-0000-000000000001"`. These serve as the global fallback when a customer has no route for a given destination.

### Diagnosis

The report of one provider diagnosis. It is not stored in the database: it lives in Redis for 7 days (key `route:diagnosis:<id>`), with a per provider pointer to the latest report (`route:diagnosis:latest:<provider-id>`). The domain type `models/diagnosis.Diagnosis` is marshaled directly.

| Field | Type | Notes |
|-------|------|-------|
| `id`, `provider_id` | UUID | |
| `customer_id` | UUID | The requester; not exposed externally (`WebhookMessage`) |
| `status` | enum | `running`, `completed`, `failed` |
| `scenarios` | []enum | `static`, `signal`, `inbound`, `history`, `invite_probe`, `real_call`. `history` counts the calls of the last 24 hours through call-manager (`POST /v1/calls/dialroute-stats`) and runs only when asked. Default (empty request): `static`, `signal`, `inbound`. The default scenarios cost nothing |
| `destination`, `source`, `inbound_number_id`, `observe_inbound` | | Echo of the request. The numbers are shown to the operator who typed them and never go to the interpretation helper |
| `steps` | []Step | `id`, `scenario`, `status` (`running`, `pass`, `warn`, `fail`, `skipped`), `summary` (one fixed English line, no numbers), `evidence`, `hint_code`, `tm_start` |
| `tm_create`, `tm_update` | timestamp | `tm_update` moves at every step change |

Evidence keys that name the SIP packets of a step (admin only, never in `helperEvidenceKeys`, so never sent to the helper): `sip_call_ids` (list of strings: the Kamailio probe ids, which are the SIP Call-IDs `vprobe-<32 hex>`, of every OPTIONS of `signal.options` in attempt order, and the one INVITE probe of `invite_probe.result`; set whatever the verdict is, absent when the proxy returned no id) and `call_id` (the VoIPBin call id; on `inbound.observe` when the call arrived and on `real_call.connect` as soon as the real call is placed). bin-api-manager reads them to build the pcap of the step. The report does not carry a verdict count: a client counts the step statuses.

A step is appended as `running` when it starts and replaced when it ends. A report that is `running` and has no update for 8 minutes is shown as `failed` with a `runner` step (`runner_lost`) when read; the stored value is not changed. A run that panics ends `failed` with a `runner` step (`runner_panic`); a run that is stopped because the service stops ends `failed` (hint `shutdown`). Step verdicts come from the pure functions in `pkg/diagnosishandler/rules.go`: the same input gives the same result, with no clock or randomness. `Diagnosis.HelperSteps()` reduces the steps to the allowlisted evidence keys (codes, counts, milliseconds, booleans, header names) for the interpretation helper.

Steps and hint codes of the tech, health, history, latency, quality and IPv6 checks (all thresholds are named constants in `rules.go`, none has a measured basis yet):

| Step | Verdicts (hint code) | Evidence keys |
|------|----------------------|---------------|
| `static.tech` | fail `tech_header_control_chars`; warn `tech_dial_chars`; pass | `tech_prefix_bad_chars`, `tech_postfix_bad_chars`, `tech_header_count`, `tech_header_control_count` (no value, no header name) |
| `static.health` | warn `provider_unhealthy`, `health_check_stale`; skipped `health_unknown`; pass | `health_status`, `health_result_code`, `health_age_sec`, `health_stale`; admin only `health_checked_at` |
| `signal.options` | warn `high_latency` when every answer is ok and the slowest is over 400 ms | adds `rtt_ms_threshold` |
| `inbound.allowlist` | warn `ipv6_only` when the hostname has AAAA and no A record (was fail `dns_failure`) | adds `ipv6_count` |
| `history.calls` | warn `history_high_failure` (failed hangups 20 percent or more, from 20 calls); skipped `history_insufficient_sample`, `probe_busy`, `check_unavailable`; pass | `history_window_hours`, `history_routes`, `calls_total`, `calls_answered`, `calls_failed`, `calls_failed_pct`, `calls_answered_pct`; admin only `hangup_reasons` |
| `real_call.media` | warn `media_quality_poor` (MOS under 3.6, loss over 1 percent, jitter over 30; unit of jitter unverified), `codec_not_offered` | `mos_low`, `loss_high`, `jitter_high`, `quality_skipped`, `codec_not_offered`, `codec_skipped`, `provider_codecs` |

The helper gets every key above except the two marked admin only. `history` is not in the default scenarios.

#### Limits

| Rule | Value |
|------|-------|
| Running diagnoses per provider | 1 (Redis lock, TTL 480 s, so a lost runner blocks the provider for at most 8 minutes: `409 diagnosis_running`) |
| `invite_probe` per provider | 5 per hour (fixed window, `429 rate_limit_invite_probe`) |
| `real_call` per provider | 5 per hour (fixed window, `429 rate_limit_real_call`) |
| Run deadline | 420 s |
| Step budgets (minimum remaining time to start a scenario) | static 5 s, signal 40 s, inbound 45 s, invite probe 40 s, real call 100 s, inbound observation 125 s; a scenario that does not fit is recorded as `skipped` (`budget_exceeded`) |

The limit numbers are initial defaults with no measured basis. The window is fixed, so a burst at the border of two windows can reach 10 in an hour. A counter is taken at admission and given back only when nothing was sent (the probe was busy, did not resolve, was refused with 400 or 503, or the input could not be sent). A real call counter is never given back: a create that failed may still have sent a call. A scenario that was skipped for lack of time budget or because the service stopped keeps its counter too. A Redis error refuses the request (fail closed). A refused request stores no report: the `429` and `409` errors carry the reason. The limits are per provider; many providers can be diagnosed in parallel, and the server cannot prove that a `source` or `destination` is the operator's own number.

Destination checks for the scenarios that can cost money: E.164, a national number of at least 6 digits, and not a small premium prefix (`+1900`, `+1976`, `+44909`, `+44908`, `+4990`). `source` of a real call must be E.164. The inbound number must belong to the requesting customer; a foreign number is refused as not found.

#### Health verdict

`health_status` keeps three values and `result_code` holds the last probe result (`varchar(32)`, migration `000002`). The health check stores the status and the code the probe returned. A status that is not `healthy`, `unhealthy` or `unknown`, or an empty code, is stored as `unknown` with `check-failed`; an RPC error (other than a cancelled service context) also stores `unknown` with `check-failed`, so a previous value never looks current. A cancelled service context stores nothing. A changed hostname resets `health_status`, `health_checked_at` and `result_code`.

### Dialroute

Not a stored entity — a computed result. The `GET /v1/dialroutes?customer_id=<uuid>&target=<target>` endpoint returns the **effective merged route list** for a (customer, destination) pair.

## Key Business Rules

1. **Dialroute merge (fallback chain)**:
   - `routehandler.DialrouteList` first retrieves customer-specific routes for the target destination.
   - It then retrieves default routes (`CustomerIDBasicRoute`) for the same target.
   - Results are merged: customer routes take precedence; default routes are appended for providers not already represented in customer routes.
   - This lets customers override specific providers while falling back to system defaults for others.

2. **Target matching**: Routes are matched by exact `target` value. A target of `all` acts as a catch-all. The dialroute lookup always returns the routes of the country code and of `all` together, in the order of rule 3.

3. **Priority ordering**: `routehandler.ListByTarget` returns the routes of the target and of `all` ordered by `priority` ascending (lower number is tried first; NULL is last). Routes with the same priority keep this order: target routes before `all` routes, newest first. The list API (`GET /v1/routes`) is not affected and keeps its `tm_create` ordering. Dialroutes are the customer routes in this order followed by the default routes in this order, so a default route never goes ahead of a customer route whatever its priority. A route without a stored priority is returned by `ListByTarget` (and so in dialroutes and `route-control` output) with `priority` 2147483647; the list API still returns it as 0. Synthetic routes (`route_provider_ids`) keep the given order.

4. **Provider type**: Currently all providers are type `sip`. The type field exists for future extensibility.

5. **Tech prefix/postfix**: These fields allow dial string manipulation per provider. For example, a provider requiring `+` prefix: `tech_prefix = "+"`. Applied by the call manager when constructing the SIP URI.

6. **Tech headers**: Custom SIP headers injected into outbound INVITE messages. Used for carrier authentication, routing hints, or trunk-specific requirements.

7. **Soft deletes**: Active rows of `route_providers` and `route_routes` have `tm_delete` NULL; a delete sets the time.

8. **No event subscriptions**: This service subscribes to no events. It publishes `route_*`, `provider_*` and `providercall_*` events.

9. **External SIP gateway FQDN**: The `external_sip_gateway_fqdn_for_pstn` config is the public SIP gateway FQDN and port that provider setup registers on the Telnyx connection. Setup fails when it is empty.
