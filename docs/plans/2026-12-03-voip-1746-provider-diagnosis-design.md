# VOIP-1746 provider deep diagnosis: backend design (rev4)

Scope: bin-route-manager (runner, report, limits, health), bin-call-manager (shared dial-spec function, preview and RTP statistics RPCs),
bin-ai-manager (report interpretation), bin-common-handler (RPC client), bin-api-manager and bin-openapi-manager (API, docs). The
Kamailio probe RPCs are used as they are (`voip-kamailio-proxy/docs/probe-rpc.md`). Out of scope: square-admin.
rev2 changes: review round 1 (2 BLOCKER, 7 MAJOR) applied; two facts of rev1 were wrong and are corrected in section 1.
rev4 changes: review round 3 applied (step status `running` with the observation window, probe input pre-check, real call time cap, pstn-allowed call cap, result_code reset, golden scope, deviations list).
rev3 changes: review round 2 (3 MAJOR, 7 MINOR) applied: codec header is not sent by the probe, by-products of the real call listed, RTP tag mapping and rule, step budget table, shutdown cleanup, helper settings masked.

## 1. Ticket review (premises re-checked on origin/main)

Valid. `healthcheckhandler.checkProvider` returns on an RPC error without updating and stores only `result.Status`; `route_providers`
has no `result_code`; the dial string is built privately in `callhandler.getDialURITel` and `createChannelOutgoing`; `POST /providercalls`
creates a temporary flow and calls with `route_provider_ids` metadata; flow actions `talk`, `digits_receive`, `echo`, `hangup` exist;
`CallV1CallGetDigits` reads the digits of a call. Corrected after review:
- The SIP source IP of an inbound leg IS stored: Kamailio writes `source_ip` into its hash, call-manager keeps it in
  `channel.SIPData["source_ip"]` (`models/channel/sipdata.go`), readable with `CallV1ChannelGet(call.ChannelID)`. It can be empty: the
  report then says `source_unavailable`.
- Per-direction RTP counters exist while a call is up: `RTPEngineV1CommandsSend` with the NG `query` (already used by
  `rtpdebug.go`), response `tags -> <tag> -> medias[] -> streams[] -> stats.packets`. The key `stats` (packets, bytes, errors) is from the RTPEngine NG documentation; the response was NOT verified
  against a live rtpengine (no environment here); the parser is tolerant and the field is reported as `unverified_live` in the summary.

## 2. Decisions

1. Diagnoses are asynchronous: `POST` returns 202 with a `running` report that the runner goroutine of route-manager fills step by
   step. The report and the "latest" pointer live in Redis, 7 days (the spec asks for one latest report; fetching by id is kept because
   the 202 answer hands out an id and the screen polls it). The only schema change is `route_providers.result_code`.
2. INVITE probe: Kamailio `invite-probe` RPC. It creates no call record, flow, PCAP or billing event (AC6 for the probe).
3. Real call (scenario 4): providercall path, a real call of the requesting customer that is excluded from VoIPBin billing (design
   decision: the diagnosis is an operation test run with ProjectSuperAdmin permission, so it must not be billed; this
   replaces the first reading of the spec, "billed to that customer"). The carrier can still charge the call, so the report evidence
   of `real_call.connect` says `voipbin_billed=false` and `carrier_cost_possible=true` (the base of the UI warning). Its by-products, all of them:
   (a) the call: the call metadata gets the additive key `provider_diagnosis=true` (registered in `ValidMetadataKeys`;
   `providercallhandler.Create` gets one more argument for extra metadata). The key is the billing exclusion switch:
   call-manager `CreateCallOutgoing` skips the balance validation for it (an account with no balance can run the test), and
   billing-manager `EventCMCallProgressing` creates no billing record for it (the hangup event then finds no record and is ignored).
   Only the boolean `true` counts. Trust boundary: only the diagnosis runner sets the key. Every other creator of calls passes nil
   metadata to call-manager and `POST /providercalls` passes nil extra metadata (audit in the PR body); a later list filter can
   hide the calls by the same key, which is not part of this change; (b) the `route_providercalls` record and the
   `providercall_created` event (webhook-visible): unchanged, they are the audit of the call; (c) the forced `rtp_debug` PCAP: kept,
   the media step needs it; (d) the temporary flow: deleted by the runner after the call ended (a runner that dies leaks one `tmp` flow,
   the same limit the existing comment in `providercall.go` accepts). Reading AC6 as "no extra by-products beyond the call
   itself" is an interpretation of the spec and is reported to the owner in the card summary and the PR body; it is not a technical
   gap that a code change would close.
4. One pure function builds the dial spec (AC3): `callhandler.BuildDialSpec(pr, target) *dialspec.DialSpec` (type in
   `bin-call-manager/models/dialspec`: `RequestURI`, `DialString`, `TechVariables` (channel variables, as used on the channel),
   `Headers` ([]{Name, Value}: tech headers and the codec header), `SkippedHeaders`, `Codecs`). `getDialURITel` and
   `createChannelOutgoing` use it (the tech variables are copied from the spec; call metadata codecs and provider codecs keep their
   order); the preview RPC returns the same struct. `BuildDialSpec` holds only what comes from the provider (dial string, request URI, tech variables, codec header, skipped keys); caller id, PAI (anonymous) and call metadata codecs stay in `createChannelOutgoing`, which copies the spec's tech variables in the same position as `mergeTechHeaders` had. A golden test calls `createChannelOutgoing` and pins the whole channel variable map and dial string to the former output.
5. Limits (default decisions): one running diagnosis per provider; scenarios 3 and 4 each 5 per provider per hour. Redis, fail closed
   (a Redis error refuses the request). Admission order: validate input, lock, then counters. Any refusal rolls back what was taken.
   Atomicity by Lua: lock = `SET NX PX` with a random token, released with compare-and-delete; counter = INCR plus EXPIRE only on the
   first increment, in one script. Counted at admission; refunded only when nothing was sent (probe `busy`, `dns-failure`, 400, real call
   creation failed). 429 carries the reason code (`rate_limit_invite_probe`, `rate_limit_real_call`) in the error detail; no report
   is stored for a refused request. This deviates from spec 3 ("the report holds the reason"): the 429 body holds it. Reported to the owner as a deviation. The window is fixed (a burst at its border can reach 10 per hour): documented in the operations notes.
6. Runner deadline 420s for the whole run, lock TTL 480s. Steps run in this order with these minimum budgets (a step starts only when
   the remaining budget is at least its minimum, otherwise it is `skipped` `budget_exceeded`): static 5s, signal 40s, inbound auto 45s,
   invite probe 40s, real call 100s, inbound observation 125s (last, because it waits for the operator). Worst case 355s.
   The runner context derives from the handler's base context, which is cancelled at service shutdown; the cleanup (hang up a live real
   call, delete the temporary flow, release the lock, mark the report `failed` `shutdown`) runs on a fresh 5s context. `defer recover` sets the report `failed` (`runner_panic`), hangs up a live real
   call with a fresh 5s context and releases the lock. A report `running` for more than 8 minutes (by `tm_update`, which every step refreshes) is shown as
   `failed` (`runner_lost`) when read. A lost runner keeps the provider locked for at most 8 minutes (409 `diagnosis_running`): documented.
7. Cost and abuse controls beyond the counters: `destination` must parse as E.164 (libphonenumber), national number of at least 6
   digits (no short or emergency codes), and not a small premium-rate prefix list (`+1900`, `+1976`, `+44909`, `+44908`, `+4990`);
   `source` of a real call must be E.164. Per-provider limits can be bypassed with many providers, and "the operator's own number" cannot
   be proven by the server: both are stated in the docs; a per-customer cap is added only if usage shows the need.
8. Health: `health_status` keeps 3 values; `result_code` is `varchar(32) NOT NULL DEFAULT ''` (migration 000002, one DDL file, additive,
   a changed hostname also clears `result_code` together with `health_status`; the down file drops the column and starts with `-- DOWN-LOSSY: the stored last result codes are lost`; old pods keep working: they read and write by explicit field list and leave the column alone; during a rolling update `result_code`
   can be stale for a minute). A probe that could not run (`check-failed`, RPC error that is not the shutdown context) sets `unknown`
   with `check-failed`. The public update API does not accept `health_status` or `result_code` (verified in the update handler).
9. Helper (AC9): the allowlisted view is built by `diagnosis.HelperView(d, provider)` in route-manager models: per step id a fixed set
   of evidence keys (codes, counts, ms, booleans, `request_uri_shape` like `sip:<prefix><number>@<host>`), header names without values,
   no destination, source, numbers, tech header values or request URI. `tech_prefix` and `tech_postfix` are sent only as a shape (digits become `9`,
   letters `a`, other characters stay, length kept), because carriers sometimes put an account identifier there; the helper reasons on
   the shape, and the API fills `current_value` of a suggestion from the real provider. The helper input is built by api-manager's
   service handler (it holds the provider and the report); ai-manager never sees the real values. ai-manager checks every suggestion: `field` must be
   one of `hostname`, `tech_prefix`, `tech_postfix`, `codecs`, `tech_headers`; `current_value` is not taken from the model (api-manager fills it);
   `suggested_value` must pass a format check per field (hostname characters and length, codec names, no CR/LF, header names); carrier strings (`final_reason`) are not sent (only codes). `basis` is `rule` only when the suggestion
   names a `hint_code` present in the report, else `inference`. Daily limit and busy semaphore as the Builder.

## 3. API (public, ProjectSuperAdmin only, direct-access tokens refused)

- `POST /providers/{id}/diagnoses` body `{scenarios: ["static","signal","inbound","invite_probe","real_call"] (default first three),
  destination, source, inbound_number_id, observe_inbound}` -> 202 Diagnosis. 400, 404, 409 `diagnosis_running`, 429.
- `GET /providers/{id}/diagnoses/latest`, `GET /providers/{id}/diagnoses/{diagnosis_id}` (must match the provider).
- `POST /providers/{id}/diagnoses/{diagnosis_id}/interpret` -> `{available, message, suggestions[{field, current_value, suggested_value,
  reason, basis}]}`; `GET /provider_helper/status` -> `{available}`.
- Diagnosis: `{id, provider_id, status: running|completed|failed, scenarios, steps[], tm_create, tm_update}`; step `{id, scenario,
  status: running|pass|warn|fail|skipped, summary, evidence, hint_code, tm_start}`. A step is appended with status `running` when it starts and replaced when it ends; the observation step carries `evidence.observe_until` (RFC3339) while running so the screen can tell the operator when to call. A request with only `inbound` and `observe_inbound` starts the observation at once; combined with other scenarios it is the last step. Verdicts come from pure functions (`rules.go`), no clock or randomness.
- Provider resource gains `result_code`.

## 4. Components and layering

- route-manager: `models/diagnosis` (domain types, marshaled directly, style A), `pkg/diagnosishandler` (`Start(ctx, customerID,
  providerID, scenarios, destination, source, inboundNumberID, observe)` takes unwrapped arguments; runner; rules), listen routes
  `POST /v1/providers/<id>/diagnoses`, `GET /v1/providers/<id>/diagnoses/latest|<did>` (request DTO only in listenhandler),
  `cachehandler` gains the keys and Lua scripts. `healthcheckhandler` stores status and result code.
- call-manager: `callhandler/dialspec.go`, `models/dialspec`, listen routes `POST /v1/dial-previews {provider_id, destination}` (DTO in
  listenhandler, domain `DialSpec` returned) and `GET /v1/calls/<id>/rtp-stats` (per-direction packet counters, domain type).
- common-handler `requesthandler`: Kamailio options-diagnose/invite-probe/pstn-allowed (timeouts 40s/40s/10s, new constants),
  `CallV1DialPreview`, `CallV1CallRTPStats`, `RouteV1ProviderDiagnosis{Create,Get,GetLatest}`, `AIV1ProviderHelper{Interpret,Status}`.
- ai-manager: `models/providerhelper`, `pkg/providerhelperhandler` (reuses `builderhandler.Sender`, `ClassifyLLMError`, the key check),
  routes `/v1/provider_helper/status|interpret`.
- api-manager: `server/provider_diagnoses.go`, `servicehandler/provider_diagnosis.go`, openapi, docsdev (clean rebuild).
- Service docs (architecture, domain, dependencies, operations) of route-manager, call-manager, ai-manager updated in the same commit.

## 5. Scenarios

0 static: hostname empty / with a port (warn) / characters outside `[A-Za-z0-9.-]`, header names skipped by the preview, codec names.
Preview (destination given): `CallV1DialPreview` (request URI, headers, codec header, skipped) and the route order for the
requesting customer and the country of the destination (this provider's position).
1 signal: `options-diagnose` (3). `dns` step; `options` step merges: all the same class -> that class; mixed -> warn `intermittent`
unless a 401/403/407/5xx exists -> fail. fail: no-response, 401, 403, 407, 5xx. pass: other codes (6xx included). `check-failed` ->
skipped `check_unavailable` with the proxy detail in evidence (`busy` -> `probe_busy`). Our signaling address is shown from the optional
route-manager setting `SIGNALING_PUBLIC_ADDRESS` when set (hint text only).
2 inbound: own A lookup, at most 4 IPv4 (the rest are listed in evidence), one after the other, each to `pstn-allowed` (503 -> skipped `allow_list_unreadable`; not allowed -> warn
`inbound_ip_not_allowed`, text names the `pstn.<domain>` rule). Number: `NumberV1NumberGet`; it must belong to the requesting customer
(otherwise 400, nothing about other customers is read); exists and call flow set. Observation (when asked): every 3s for 120s
`CallV1CallList` with `customer_id` = the number's customer and `direction=incoming`, page of 20, newest first; the runner keeps calls
whose destination target equals the number and `tm_create` at or after the start. Arrived -> pass with call id, source number, flow
started (`activeflow_id` set) and the SIP source IP from `CallV1ChannelGet`. None -> fail `no_inbound_seen` (Kamailio-side 403 is
reported as "no arrival"). Limits, documented: any incoming call to that number after the start counts as the operator's call; the poll is at most 40 list calls per observation.
3 invite probe: `CallV1DialPreview` -> request URI and header lines (tech headers only, by name, at most 8; the rest are listed in evidence
`headers_omitted`). The codec header `VBOUT-CODECS` is an internal Asterisk-to-Kamailio header that Kamailio turns into an rtpengine
codec filter and removes before the carrier; the probe does not send it. Codecs go only through the SDP, and the preview shows the
codec header as "internal, removed before the carrier". This difference to the real call is part of the AC3 text and of the hints. The SDP is a minimal audio offer from the provider codecs (PCMU/PCMA mapping, default both). The probe sends no From and To override on purpose (decision, the contract allows them): a carrier that checks the caller id can answer differently from a real call (the hint text says so). Result mapping:
answered -> warn `answered_billable`; ringing -> pass; rejected -> fail (403 `auth_or_ip`, 404/484 `number_or_tech_prefix`, 488
`codec_mismatch`, else `provider_rejected`); no-response -> fail `no_provisional_response`; timeout -> warn `no_progress`; dns-failure
-> fail; check-failed -> skipped; 400 -> skipped `probe_input_refused` (the proxy contract refused the input, no verdict on the provider). Before sending, the runner checks the contract (user part `[A-Za-z0-9+*#._~%-]`, header value printable ASCII 1..200, name 2+ chars) and uses the same skip for an input that cannot be sent. SDP: `o=- 0 0 IN IP4 192.0.2.1`, `c=IN IP4 192.0.2.1`, `m=audio 9 RTP/AVP <payloads>` (documentation address, no media is expected).
4 real call: providercall with actions `talk` (short fixed text), `digits_receive` (1 digit, 10s), `echo` (20s), `hangup`. The
watcher polls the call every 2s: `tm_progressing`, last non-empty digits, hangup reason, RTP statistics (during the call, from the
poll that follows answer by 8s and then every poll; the last good snapshot is kept). It hangs up at 60s after answer, and in any case 90s after creation (so a late answer at 74s is cut at 90s; AC7's 60s counts from the answer when the call is answered within 30s; the dial timeout of call-manager is 60s (`defaultDialTimeout`), so a late answer leaves a short window, and then `dtmf` and `media` are judged on that window and the report says so). Steps: `connect`, `dtmf` (warn when none; a key pressed after the prompt is also evidence that the provider-to-us and us-to-provider audio worked), `media` from `CallV1CallRTPStats`: for an outgoing call `from_tag` is the
internal (Asterisk) side (`rtpdebug.go`), so `stats.packets` summed over the streams of the other tag is `inbound_packets` (received
from the provider) and over the `from_tag` streams is `outbound_packets` (received from Asterisk, sent to the provider). The counters
are cumulative; the verdict uses the last good snapshot before hangup, taken by polls from 8s after answer. Rules: inbound 0 -> fail
`no_inbound_rtp` (the echo then also returns nothing, so the two hints are not independent: `no_outbound_rtp` (Asterisk sent packets; this does not prove the provider heard them, the hint text says so and points to `dtmf` and the operator hearing the echo) is only evaluated when
inbound is above 0, and the talk prompt is sent regardless of inbound); outbound 0 with inbound above 0 -> fail `no_outbound_rtp`;
both above 0 -> pass. Only streams that are RTP are summed (a stream marked RTCP is skipped; a provider that sends RTCP only must not count as audio); `negotiated_codec` is read from the stream `codec` field when present, else omitted. Tests use fixtures of the response shape and a no-`statistics` fixture that must give
`media_stats_unavailable`. X-RTP-Stat quality (loss, jitter, MOS) from
`TimelineV1SIPAnalysisGet` after the hangup when available. No statistics -> `media` skipped `media_stats_unavailable`.

## 6. Failure, security, ops

Admission checks run before anything is sent. Logs hold ids, never numbers or header values. The admin report shows evidence in full
(request URI, headers); only the helper view is reduced. Sizes: step evidence is bounded (strings cut at 200 chars). Metrics: counters
of diagnoses by scenario and result, refusals by reason. Docs: operations notes on lock behaviour and limits.

The QA-TEST regression card is a separate card of the chain, not part of this change. `latest` is per provider: another ProjectSuperAdmin of the project sees the same report (destination and source numbers included); documented. Deviations from the spec, to be reported: 429 body instead of a stored report; AC6 real call read as above (and not billed by VoIPBin); AC7 60s counted from answer within the 90s cap; per-direction packet counters unverified against a live rtpengine.

## 7. Verification

Unit tests with mocks for every step, rules tables, the limit scripts (miniredis if already vendored, else the script tested through
a fake cache), `BuildDialSpec` golden, health mapping, HelperView allowlist (property: no number, header value or URI in the output),
suggestion validation. AC1 test: gomock strict, the default scenarios never call invite-probe or call creation. Scenario 3 and 4 tests
use request handler mocks only. `go test -race`, lint, `scripts/verify-service-migrations.sh bin-route-manager` when the container tools
exist. No test makes an external call, number purchase or paid call.
