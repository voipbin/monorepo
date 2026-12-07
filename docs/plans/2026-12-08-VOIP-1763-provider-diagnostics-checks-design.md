# VOIP-1763 Provider diagnostics: tech, latency, call history, media quality, health and IPv6 checks

Base: origin/main c2161f529 (2026-12-08). Services: bin-route-manager (main), bin-call-manager (one read-only
aggregate), bin-common-handler (one RPC method), bin-api-manager and bin-openapi-manager (contract), docs.

## 1. Issue analysis (adversarial review of the ticket claims)

Verdict: partly valid. Claims a, b, f and g hold. Claims c, d and e are wrong or incomplete and are corrected below. Each claim was checked against origin/main code; the facts that live outside this repository are listed separately as unverified.

| # | Ticket claim | Result | Evidence |
|---|---|---|---|
| a | A static step for tech fields is missing | True | `bin-route-manager/pkg/diagnosishandler/steps.go` `stepsStatic` runs only `static.fields` and `static.preview`; `ruleStaticFields(hostname, codecs)` takes no tech field. `static.preview` shows skipped headers only when a destination is given. |
| b | An OPTIONS answer that is OK but slow is not flagged | True | `rules.go` `ruleOptions`: a single class `ok` returns pass whatever `rtt_ms_max` is. |
| c | A call history scenario can be built from the call's dialroute data | Partly true | `call_calls` has `dialroute_id` (the route id in use at the end of the call) and `dialroutes` (JSON snapshot of the dial route list, each route with `provider_id`). `metadata.route_provider_ids` is set only for admin test overrides and provider diagnosis calls (`bin-route-manager/pkg/providercallhandler/providercall.go:79`, read at `bin-call-manager/pkg/callhandler/outgoing_call.go:607-634`), so it is not a per-call provider record for normal calls. For such override calls `routehandler/dialroute.go:48-58` builds synthetic routes whose `Route.ID` is the provider id, so their `dialroute_id` is a provider id, not a route id. On failover only `dialroute_id` is overwritten (`bin-call-manager/pkg/dbhandler/call.go:523-529`, called from `createFailoverChannel`); the `dialroutes` list is kept and the next route is chosen by position (`outgoing_call.go:762-776`). The snapshot is not used to infer earlier attempts (see the decision below); a `dialroute_id` match counts only the route a call ended on. Consequence: if provider A fails and the call fails over to provider B, the call is counted for B and A's failure is hidden. The metric can therefore only say "calls that ended on this provider". |
| d | call-manager can filter calls by provider | False | `CallList` filters are equality (and the `NotEq` wrapper) only: `ApplyFields` has no slice or range filter and refuses a slice with "unsupported filter type" (`bin-common-handler/pkg/databasehandler/main.go:106-160`). There is no `provider_id` column and `call_calls` has no index on `dialroute_id` (`bin-call-manager/migrations/000001_baseline.up.sql`, only baseline exists). `CallList` pages by `tm_create < token DESC` (`dbhandler/call.go:170-182`, index `idx_call_calls_create`), so a client can stop at a window edge, but the cost then grows with all calls of all customers in the window, and full call rows (with the `dialroutes` JSON) travel over RPC. A new filter type in `ApplyFields` would put every service that uses `bin-common-handler` in the verification scope. |
| e | Media quality is available for every answered real call | Partly true | `ruleRealMedia` receives `rtcp *RTCPStats` from the timeline (`steps_realcall.go` `callQuality`), best effort, nil when no BYE with `X-RTP-Stat` was captured. `ParseXRTPStat` ignores parse errors and leaves zero (`bin-timeline-manager/models/sipmessage/sipmessage.go:84-99`; `Jitter` is `Atoi`, a fractional value becomes 0), and a test pins this ("malformed numeric values default to zero"). So MOS 0 means "no value" (a MOS is 1 to 5), but loss 0 and jitter 0 are also real values, so a zero cannot be told from a missing value. A zero can never trigger a "too high" verdict, so the check needs a rule only for MOS (`MOS <= 0` is no value) and treats a zero loss or jitter as "not high". This costs false negatives only for zero values. Values that cannot be real (`ParseFloat` and `Atoi` return ±Inf or the maximum integer on overflow) are excluded by a range rule: MOS is judged only inside 1 to 5, loss inside 0 to 100 and jitter inside 0 to 10000, anything else is excluded and reported as out of range. A fractional jitter becomes 0 and is silently not judged, and the unit of the jitter value is unverified, so its threshold is an unverified proposal. The sipmessage model is not changed (its tests and the timeline sip-analysis response stay as they are). The real call is short (`hangupAfterAnswer` 60 s in `diagnosishandler/main.go`, echo 20 s in `steps_realcall.go`), so a value rests on few packets. The existing evidence values of `real_call.media` (zero values included) stay as they are. A value of NaN or Inf (`ParseFloat` accepts the words) would make `json.Marshal` of the stored report fail (`cachehandler/diagnosis.go:62`), because `ruleRealMedia` puts `rtcp.MOS` and `rtcp.PacketLossPct` into the evidence before any judgement (`rules.go:714-718`); the timeline response is JSON too, so such a value cannot cross that hop in practice, but the design still normalizes a non-finite value out of the evidence and every range test is written so that NaN fails it (`!(1 <= x && x <= 5)`). The second half of AC4, "the negotiated codec is not in the provider codec list", compares two free strings that are not proven to share a notation: `provider.Codecs` is a comma separated list typed by the operator (`providerhandler/validate.go` checks only length, CR/LF, parentheses and empty elements), and `rtpstat.Codec` is the `codec` string of the RTPEngine stream as is (`callhandler/rtpstats.go:138`). The comparison is therefore unverified for notation (case, clock rate suffix, aliases such as `ulaw`); the design normalizes both sides, only warns (never fails) and shows both names so an operator can see a false warning. |
| f | Health data is in the provider record | True | `bin-route-manager/models/provider/provider.go`: `health_status`, `result_code`, `health_checked_at`; written only by the health check (`healthcheckhandler`, interval flag default 30 s). The diagnosis runner already holds the provider (`run.p`), so no new read is needed. |
| g | An IPv6 only host gets a wrong verdict | True for `inbound.allowlist` | `steps.go` `allowlist` resolves with network `ip4` only (resolver `net.DefaultResolver`, `main.go`); an AAAA-only host returns an error or an empty list and the step returns `ruleAllowlistDNSFailure()` (fail, `dns_failure`) although the name resolves. Not changed and not verified: what `signal.dns` (Kamailio side, outside this repository) reports for such a host. A report can therefore show `signal.dns` fail and `inbound.allowlist` `ipv6_only`; the design accepts this and records it as a known inconsistency. `dns_failure` today does not tell NXDOMAIN from a timeout; the new hint is given only when the second lookup (`ip6`) succeeds with at least one IPv6 address. |
Claims that could not be disproved: a, b, f, g. Wrong or incomplete claims: c, d, e.

Decision for the provider of a call (claim c), fixed here so the design does not reopen it:
- Definition: "a call that ended on the provider" = an outgoing call whose `dialroute_id` (the route in use at the end)
  equals a current (non-deleted) route id of the provider. No attempt is inferred from the `dialroutes` snapshot.
- Rejected alternative: reading the `provider_id` of the matching element of the `dialroutes` snapshot. It would survive
  a route that is moved to another provider or deleted, but it needs a JSON path built from the call's own
  `dialroute_id`, which is not portable between the two supported engines (MariaDB and MySQL 8.0) in SQL, and
  reading it in Go means shipping full call rows with the JSON for every call in the window.
- Known limits, written into the docs and the summary text: (1) a call that failed on provider A and failed over to B
  counts for B, so a failure of A that was absorbed by a failover is invisible; the metric shows terminal outcomes only.
  (2) A route that was moved to another provider, or deleted (soft delete, `RouteList` skips it), inside the window is
  attributed by its current state or not at all. (3) Only outgoing `tel` calls have a `dialroute_id`
  (`outgoing_call.go:255-271`); other calls have `uuid.Nil` and fall out of the match. `dialroute_id` is set to the
  first route at creation (`dialroutes[0].ID`), whether or not the call was dispatched, so a call that ended before it
  reached the provider is also counted. The sample is therefore "outgoing tel calls whose `dialroute_id` is a route of the provider" (after a failover that is the last route, without a failover it is the first route and the call may have ended before it reached the provider), not proof that the carrier saw the call. Definition of the numbers: `total` = calls with status
  `hangup` in the window, without `hangup_reason` `cancel` (an originator cancel says nothing about the provider);
  `answered` = `tm_progressing` is set; `failed` = `hangup_reason` `failed`; the other reasons are only reported as a distribution. (4) Calls created by a provider diagnosis or an admin route override carry a synthetic
  route whose id is the provider id, which is never a route id, so they are excluded; the real call also carries
  `metadata.provider_diagnosis` and is excluded explicitly as a second guard with `JSON_EXTRACT(metadata, '$.provider_diagnosis') = true` (the code treats only the boolean true as the mark, `models/call/metadata.go:73`), a constant path that both engines support (the snapshot lookup was rejected because its path depends on the row, not because JSON functions are unavailable). (5) A provider with more than 500 routes is not evaluated: the step is skipped with `check_unavailable` and the detail `too_many_routes`, because a truncated list would under-count. (6) A duplicate route id inside one
  snapshot makes `getNextDialroute` stop at the first match (`outgoing_call.go:765-776`); it does not change the
  `dialroute_id` match used here.

Facts that cannot be verified from the repository and are therefore marked unverified in the design:
the production distribution of OPTIONS RTT, the unit of the X-RTP-Stat jitter (the Kamailio template appends
`$avp(mos_avg_jitter)` as is; the sample value in `sipmessage.go` is `Jitter=7`), the real size of the call table,
and how many routes a provider has.

Impact and hidden assumptions:
- Report consumers: square-admin (`diagnosisCatalog.js`, frontend card) and the LLM helper (`HelperSteps`).
  Both match step ids, hint codes and evidence keys, so every change must be additive (new ids, new hints, new keys).
  The only deliberate change of an existing verdict is the IPv6 only host (AC6), as the ticket allows.
- Existing tests that assert the exact list of steps change because two steps are added to `static`:
  `runner_test.go` (about lines 69 and 125, and the case "only ipv6 is a dns failure" around lines 266-273 that AC6 changes on purpose; its `stubResolver.LookupIP` in `helpers_test.go` ignores the network argument and must become network aware) and `rules_test.go` (report test around line 623). `models/diagnosis/diagnosis_test.go` `Test_helperEvidenceKeys_noAdminOnlyKey` is extended for the new keys. The scenario list
  (`diagnosis.go`, `IsValid`, `normalizeScenarios`, `start_test.go` default scenario cases), the OpenAPI enum and the
  api-manager scenario check also change for the new `history` value.
- The default scenario assertions change only if `history` joins `DefaultScenarios`: the count (`len(d.Scenarios) != 3`) at `runner_test.go` lines 61-66, the default step list at `runner_test.go:69`, and the first element and copy check at `start_test.go:142`. The design decides this below.
- Time: the `budget*` values in `diagnosishandler/main.go` are the minimum remaining time needed to START a phase (`runner.go` `enough()`), not phase durations; the only real bound is the run `deadline` (420 s, lock TTL 480 s). A phase that does not fit becomes `skipped` with `budget_exceeded`. Adding a phase therefore changes when later phases are skipped, so the order matters: the history phase runs before the costly phases (invite probe, real call, observation) and gets a small start budget and its own RPC timeout, so it cannot starve them. The second AAAA lookup runs inside the `inbound` phase under its context.
- Schema: no migration. `call_calls` has no `dialroute_id` index; the history query is bounded by the `tm_create` index (window of at most 24 h), a route id list of at most 500 entries and a statement timeout. An index would make this a call-manager migration PR with the strengthened schema verification and a manual production apply, so it is a follow-up only if the measured cost needs it (trigger, not part of this change).
- Why the current route table and not the snapshot: the real dial path takes the provider from the `dialroutes` snapshot (`outgoing_call.go:422-430`), so the snapshot is the authoritative record of what a call used. It is rejected here only because SQL cannot read it portably and the Go alternative moves full call rows; the cost of that choice is the limit (2) above.
- A new step id is dropped from the helper unless it is registered in `helperEvidenceKeys` (`evidence.go`), so every new
  step, hint and evidence key needs an explicit helper decision.
- The mixed-class branch of `ruleOptions` is not touched: only the case "every attempt is ok" gains a slow warn.
- `bin-call-manager` is a SIP and media service: a change there is a mandatory VOIP-REVIEW target.
- The ticket asks for no cost: no new INVITE, no number purchase, no message. The history scenario only reads.

## 2. Design

### 2.1 Scope and rules

- Additive only: no existing step id, hint code meaning, evidence key, counter, approval gate or response field changes.
  The one deliberate change of an existing verdict is AC6 (an AAAA only host in `inbound.allowlist`).
- Two side effects on existing outputs are intended and documented: (1) the Prometheus label
  `route_manager_diagnosis_total{scenario="static"}` is the worst verdict of the scenario (`scenarioResult`), so a provider
  whose health is `unknown` now gives `skipped`, and an unhealthy or stale one gives `warn`, where it gave `pass` before;
  (2) the `static` scenario now has two more steps in every report; (3) AC6 turns the `inbound.allowlist` verdict of an AAAA only host from fail to warn, so the `scenario="inbound"` label changes for such hosts; (4) a new label value `scenario="history"` appears. The tests that need an all-pass `static` scenario
  use a provider that is freshly healthy.
- No cost: nothing new sends an INVITE, buys a number or sends a message. `history` reads. `static.tech` and
  `static.health` read the provider record already loaded by `Start`. The AAAA lookup is a DNS query.
- The diagnosis API stays ProjectSuperAdmin only. No new public endpoint; one new internal RPC (call-manager).
- No threshold is a customer policy: every value only decides a warning shown to a superadmin, so nothing needs
  a separate product decision. Every value is listed in 2.5 with its basis; a value without a measured basis is an
  "unverified proposal" and sits in one place in the code (named constants in `rules.go`) so it can be tuned.

### 2.2 Steps, hints and scenarios (the contract for the frontend)

| Step id | Scenario | Verdicts and hint codes | Runs when |
|---|---|---|---|
| `static.tech` (new) | `static` | fail `tech_header_control_chars`; warn `tech_dial_chars`; pass | always in `static`, no destination needed |
| `static.health` (new) | `static` | warn `provider_unhealthy`; warn `health_check_stale`; skipped `health_unknown`; pass | always in `static` |
| `signal.options` (existing) | `signal` | new warn `high_latency` when every attempt is ok and `rtt_ms_max` is over the threshold; all other verdicts unchanged | as before |
| `inbound.allowlist` (existing) | `inbound` | new warn `ipv6_only` (was fail `dns_failure`) when there is no A record and at least one AAAA record; a host with neither keeps fail `dns_failure` | as before |
| `history.calls` (new) | `history` (new scenario) | warn `history_high_failure`; skipped `history_insufficient_sample`; skipped `check_unavailable` (existing hint, RPC error or `too_many_routes`); skipped `probe_busy` (existing hint, call-manager refuses with 429); pass | only when `history` is requested |
| `real_call.media` (existing) | `real_call` | new warn `media_quality_poor`, new warn `codec_not_offered`; existing `no_inbound_rtp`, `no_outbound_rtp`, `media_stats_unavailable`, `call_not_answered` unchanged | as before |

- Scenario value: `history`. The order of phases in the runner is `static`, `signal`, `inbound`, `history`,
  `invite_probe`, `real_call`, observation, so the history phase (one RPC, short) is before the costly phases.
- `history` is NOT in `DefaultScenarios`. Reason: its cost on the production call table is not measured and
  `call_calls` has no `dialroute_id` index (analysis, claim d). Trigger to add it to the defaults: a measured query time
  of the aggregate below one second on the production data, observed through the existing call-manager query metrics.
  No hourly counter is added. Cost controls: one run per provider (existing lock), a bounded query (2.4), and in call-manager a
  limit of two concurrent aggregate queries per pod (a process local semaphore; with two replicas the cap is four; a third request at one pod gets 429) (shown as skipped `probe_busy`) and a log line with the
  elapsed time of every query (call-manager has no query metrics, so the log is the observation for the trigger above).
- Report shape, step fields, request body and error codes do not change. `scenarios` accepts the new value.

### 2.3 Evidence keys and the helper decision (AC9 allowlist)

"Helper" means the key is added to `helperEvidenceKeys[step]` and so can reach the LLM helper. A phone number, an
address and a call id never reach it (counts and percentages are numbers that may). Every value is a bool, a count, a fixed word or a safe token.

| Step | Key | Type | Helper | Admin only display |
|---|---|---|---|---|
| `static.tech` | `tech_prefix_bad_chars`, `tech_postfix_bad_chars` | bool | yes | |
| `static.tech` | `tech_header_count`, `tech_header_control_count` | int | yes | |
| `static.health` | `health_status` | word (`healthy`, `unhealthy`, `unknown`) | yes | |
| `static.health` | `health_result_code` | a 3 digit SIP code or one of `no-response`, `dns-failure`, `check-failed`; any other stored value is written as `other` (the column accepts any string up to 32 characters) | yes | |
| `static.health` | `health_age_sec`, `health_stale` | int, bool | yes | |
| `static.health` | `health_checked_at` | RFC 3339 time | no | yes |
| `signal.options` | `rtt_ms_threshold` | int | yes | |
| `inbound.allowlist` | `ipv6_count` | int | yes | |
| `inbound.allowlist` | `ips` (existing, admin only) also lists the IPv6 addresses for `ipv6_only` | list | no (unchanged) | yes |
| `history.calls` | `history_window_hours`, `history_routes`, `calls_total`, `calls_answered`, `calls_failed` | int | yes | |
| `history.calls` | `calls_failed_pct`, `calls_answered_pct` | number, one decimal | yes | |
| `history.calls` | `hangup_reasons` | map word to count | no (a map never passes `safeEvidenceValue`) | yes |
| `real_call.media` | `mos_low`, `loss_high`, `jitter_high`, `codec_not_offered` | bool | yes | |
| `real_call.media` | `quality_skipped` | word (`no_rtcp`, `out_of_range`, `short_sample`) | yes | |
| `real_call.media` | `codec_skipped` | word (`no_codec_list`, `no_negotiated_codec`) | yes | |
| `real_call.media` | `provider_codecs` | list of normalized codec names | yes (names are safe tokens) | |

Hint codes are safe tokens and pass `HelperSteps` as they are. The step `summary` stays a fixed English line with
no number, address or header value. Tests: `Test_helperEvidenceKeys_noAdminOnlyKey` is extended with the new
admin only keys (`health_checked_at`, `hangup_reasons`), and a new property test feeds addresses and numbers as
values of every new key and asserts that none of them reaches `HelperSteps`.

### 2.4 Behavior of each check

- `static.tech` (AC1). Two different contracts are involved and the basis of each is stated.
  Prefix and postfix: the dial path builds `sip:<prefix><number><postfix>@host` without escaping (`BuildDialSpec`,
  `dialspec.go:20`), and a SIP user part may legally hold more characters than the safe set (for example `;`). The check
  uses the conservative set the Kamailio probe accepts for a user part, `[A-Za-z0-9+*#._~%-]` (`regProbeUser`), so a prefix
  or postfix outside it (space, `@`, `;`, `<`, `>`, quotes) gives warn `tech_dial_chars` with the summary "not in the safe
  set; the invite probe refuses it and a carrier may too". It is a warning, not a fail, because a carrier specific form such
  as a parameter in the postfix can work for real calls. Letters are inside the set (the spec's example of English letters is
  only an example).
  Header names and values: the real dial path drops a header whose value has CR or LF, or whose name has CR, LF, `(`, `)` or
  `,`, or is empty or reserved (`mergeTechHeadersNamed`, `tech_headers.go:62-83`); it passes other control characters on, and
  only the invite probe refuses them (`printableASCII`). The check gives fail `tech_header_control_chars` for any control
  character (every rune below 0x20 except the tab, and 0x7f) in a value or a name, because CR and LF mean the header is never
  sent and the others mean a header the probe and many carriers refuse. Names with `(`, `)` or `,` are not checked here
  (`static.preview` reports skipped headers when a destination is given). No tech value at all is pass. The fail wins over the
  warn. No value or name is put in the evidence.
- `static.health` (AC5). Reads `p.HealthStatus`, `p.ResultCode`, `p.HealthCheckedAt` of the provider loaded at `Start`.
  `unknown` or empty is skipped `health_unknown`. `unhealthy` is warn `provider_unhealthy`. A `healthy` result whose
  age is over the stale limit (the larger of 600 s and 20 times the configured health interval, which `NewDiagnosisHandler`
  receives from `cfg.HealthCheckInterval` as a new argument, so a longer interval does not make every provider stale), or whose time is missing, is warn `health_check_stale`; an `unhealthy` result that is
  also stale keeps `provider_unhealthy` and sets `health_stale` true. The step reflects the state at the start of the run.
- `signal.options` (AC2). Only when `distinct == {ok}` and `rttMax > rttWarnMs`: warn `high_latency`. A mixed or failing
  result is not touched. The unit of `RTTMs` is milliseconds (the evidence key is `rtt_ms_max`).
- `inbound.allowlist` (AC6). Only when the IPv4 lookup returns a `*net.DNSError` with `IsNotFound` true (the name has no A record), or an empty list without error, a second lookup with network `ip6` runs under the
  same context. At least one address: warn `ipv6_only` (evidence `ip_count` 0, `ipv6_count` n, `ips` the IPv6 addresses),
  summary says the allow list holds IPv4 addresses only so the check was not run. The ip6 lookup fails or is empty,
  or the IPv4 lookup failed for another reason (timeout, SERVFAIL): the existing behavior, so a transient DNS failure is never
  shown as a permanent IPv6 only configuration (a cancelled context stays `check_unavailable`). Grade is warn: skipped would hide the finding, fail would repeat the claim
  that the name does not resolve. Known inconsistency: `signal.dns` comes from Kamailio and may still fail for such a
  host; this is documented.
- `history.calls` (AC3). Steps: (1) `dbhandler.RouteList` with the provider id, limit 501; none means evidence
  `history_routes` 0 and skipped `history_insufficient_sample`; more than 500 means skipped `check_unavailable` with
  detail `too_many_routes`. (2) One RPC `CallV1CallDialrouteStats(route ids, now-24h, now)` with its own 10 s timeout.
  (3) `calls_total < 20` is skipped `history_insufficient_sample`; `failed*100/total >= 20` is warn
  `history_high_failure`; else pass. `total` excludes `cancel`; `failed` is `hangup_reason` `failed`. Limit: `calculateHangupReasonDirectionOutgoing` gives `failed` to every cause that is not a known
  normal, busy, no-answer or unknown cause while the call is dialing or ringing, so a number the carrier cannot route (a
  customer input error) is also `failed`; the rate follows customer dialing as well as provider health, which is why the hint
  is a warning to look at, the summary says "calls that ended with a failed hangup", and the percentage is an unverified proposal; `answered` is a
  set `tm_progressing`. The sample definition and its limits are in section 1. No call id or number leaves
  call-manager; the answer holds only counts, so no sample list is needed and none is built.
- `real_call.media` (AC4). Order of the judgement after the existing no-audio fails:
  1. RTCP: if `rtcp` is nil, `quality_skipped=no_rtcp`; if `rtcp.RTPPackets < 250`, `quality_skipped=short_sample`;
     otherwise each metric is judged only inside its valid range (MOS 1 to 5, loss 0 to 100, jitter 0 to 10000;
     NaN fails every range test), outside it `quality_skipped=out_of_range`; MOS under 3.6 sets `mos_low`, loss over
     1.0 sets `loss_high`, jitter over 30 sets `jitter_high`. A zero loss or jitter is "not high". A non finite
     value is left out of the evidence.
  2. Codec: both sides are normalized (text before `/`, upper case, `ULAW`->`PCMU`, `ALAW`->`PCMA`, `G.729`->`G729`).
     An empty provider list gives `codec_skipped=no_codec_list`; an empty negotiated codec gives
     `codec_skipped=no_negotiated_codec`; a negotiated codec outside the list sets `codec_not_offered`.
  3. Verdict: any of the quality flags gives warn `media_quality_poor`; else `codec_not_offered` gives warn
     `codec_not_offered`; both are visible through the evidence flags. Otherwise the existing pass.
- Existing evidence values of `real_call.media` are unchanged (additive keys only).

### 2.5 Thresholds and their basis

| Name | Value | Basis | Status |
|---|---|---|---|
| `rttWarnMs` | 400 ms | one-way delay target of ITU-T G.114 is 150 ms, so a round trip of 300 ms plus about 100 ms of server processing in the OPTIONS answer | industry guidance recalled from memory, source text not re-read in this change; the production OPTIONS RTT distribution is unmeasured: unverified proposal |
| `historyWindow` | 24 h | covers a business day and bounds the `tm_create` range scan | unverified proposal |
| `historyMinCalls` | 20 | below this a percentage moves by 5 points per call | unverified proposal |
| `historyFailedPct` | 20 | a `failed` hangup is a signal that did not reach the network, normally rare | unverified proposal |
| `historyMaxRoutes` | 500 | bounds the `IN` list | unverified proposal |
| `mediaMinPackets` | 250 | 5 s of audio at 50 packets per second, below it RTCP averages rest on too few reports; it is compared with `rtcp.RTPPackets` of the X-RTP-Stat header, and whether that count is one direction or both is not shown by the parser (`sipmessage.go` takes the first group of the `RTP:` part), so the 5 s reading is approximate | unverified proposal |
| MOS | under 3.6 | ITU-T G.107 E-model: the band under 3.6 is "many users dissatisfied" | industry guidance recalled from memory: unverified proposal |
| loss | over 1.0 % | commonly cited voice QoS target (at most 1 %) | unverified proposal |
| jitter | over 30 | commonly cited voice QoS target (at most 30 ms); the unit of the X-RTP-Stat jitter is unverified. Options: judge now (AC4 met, a false warning is possible if the unit is not ms, but the raw value is in the evidence for the superadmin) or show only (AC4 not met). Judge now is chosen; the first real `real_call` samples are the trigger to confirm the unit | unverified proposal |
| `healthStaleSec` | max(600 s, 20 x interval) | 20 cycles of the configured health interval (default 30 s, `config.go:48`); the check runs providers one after the other, so a cycle can be longer than the interval | unverified proposal |
| dial characters | `[A-Za-z0-9+*#._~%-]` | the set the existing probe pre-check accepts (`regProbeUser`) | code basis, verified |

### 2.6 Other services and docs

- bin-call-manager: new internal RPC `POST /v1/calls/dialroute-stats` (read only; POST because 500 ids do not fit a query string, the same shape as the read-only `POST /v1/dial-previews`). Limits enforced there: at most 500
  ids, window at most 25 h, `tm_start` before `tm_end`, a 10 s statement context. The query reads `call_calls` by the
  `tm_create` range and the `dialroute_id` list: outgoing, status `hangup`, not `cancel`, not marked with
  `provider_diagnosis`. The mark is excluded with `COALESCE(JSON_EXTRACT(metadata,'$.provider_diagnosis') = true, 0) = 0`
  so a row without the key or with a NULL metadata stays in the count (a plain `NOT (... = true)` drops them). If a run shows that one engine does not match the JSON boolean with `= true`, the fallback is `JSON_CONTAINS(metadata, 'true', '$.provider_diagnosis')`, which both engines document for JSON values. The behavior of `= true` on the two engines is proven by a run on scratch MariaDB and MySQL 8.0 containers in the test plan, not by a mock. The answer is a domain model `dialroutestat.Stats{Total, Answered,
  HangupReasons}` marshaled directly (layering style A). No migration, no index (analysis).
- `NewDiagnosisHandler` gets one more argument, the health interval: the call at `cmd/route-manager/main.go:165` passes `cfg.HealthCheckInterval`, the test helper `runner_test.go:969` and its callers are updated, and `docs/operations.md` states how the stale limit follows `health_check_interval`.
- Runner: `staticIDs` gets `static.tech` and `static.health` (so a budget skip records them), the history phase gets `budgetHistory` 15 s and runs its network part as a running step (`r.do`) so `markLost` sees movement, and `ruleRealMedia` gets the provider codecs as an argument (tests at `rules_test.go:558`, `:638`, `runner_test.go:549` are updated).
- bin-common-handler: `CallV1CallDialrouteStats` and its mock. bin-route-manager: new `ScenarioHistory`, the steps above.
- bin-api-manager: scenario validation text; bin-openapi-manager: the `history` enum value and step descriptions.
- Docs in the same PR: `bin-route-manager/docs/{domain,operations}.md` and `CLAUDE.md`, `bin-call-manager/docs/architecture.md`
  (routing table) and `docs/domain.md` (the new `dialroutestat` model), `bin-api-manager/docs/routing.md`, the three `provider_diagnosis_*.rst` files with a clean Sphinx rebuild.

## 3. Detailed design

### 3.1 bin-call-manager (read only aggregate)

- `models/dialroutestat/dialroutestat.go`: `type Stats struct { Total int json:"total"; Answered int json:"answered"; HangupReasons map[string]int json:"hangup_reasons" }`. A domain type with json tags, marshaled directly by the
  listenhandler (layering style A). `Total` excludes `cancel`; a NULL or empty `hangup_reason` is counted under the key `none`.
- `pkg/dbhandler`: `CallDialrouteStats(ctx, ids []uuid.UUID, start, end time.Time) (*dialroutestat.Stats, error)`.
  Builder `dialrouteStatsBuilder(ids, start, end)` returns the `squirrel.SelectBuilder` so its `ToSql()` is pinned by a golden
  test (like `json_expr_golden_test.go`):
  `SELECT COALESCE(hangup_reason,''), COUNT(*), SUM(CASE WHEN tm_progressing IS NOT NULL THEN 1 ELSE 0 END) FROM call_calls WHERE direction = ? AND status = ? AND tm_create >= ? AND tm_create < ? AND dialroute_id IN (?,...) AND COALESCE(hangup_reason,'') <> ? AND COALESCE(JSON_EXTRACT(metadata,'$.provider_diagnosis') = true, 0) = 0 GROUP BY 1`.
  `dialroute_id` values are `uuid.Bytes()` as `[]any`; `tm_create` bounds are the `ISO8601Layout` strings the other queries use.
  The `squirrel.Expr` carries a `WHY` comment (MySQL JSON function, no builder form). The scan sums rows into `Stats`.
- `pkg/callhandler`: `DialrouteStats(ctx, ids []uuid.UUID, start, end time.Time) (*dialroutestat.Stats, error)` in the `CallHandler`
  interface (mocks regenerated: `callhandler`, `dbhandler` in call-manager and `requesthandler` in bin-common-handler). Validation (400 `cerrors.InvalidArgument`): 1 to 500 ids, no `uuid.Nil`, `start < end`, `end - start <= 25 h`,
  `end` not more than 5 minutes in the future. A process local semaphore (`chan struct{}` of 2, non blocking acquire, created in `NewCallHandler`; a nil channel, which is what a `&callHandler{...}` literal in a test has, means no limit, so no existing test needs a change) returns
  `cerrors.ResourceExhausted` (429) when full. The listenhandler of this route does not attach the request to the logger fields (500 ids would be on every line). The query runs under `context.WithTimeout(ctx, 10 s)` and `QueryContext`. This is a client side bound: cancelling the context closes the driver connection, but the server is not promised to stop a running `GROUP BY` at once, and the two engines have different server side limits (`MAX_EXECUTION_TIME` hint on MySQL, `max_statement_time` on MariaDB), so none is added. The defence is therefore the `tm_create` window, the id cap, two concurrent queries per pod, one run per provider, and that `history` is not a default scenario; the limit is stated in `docs/operations.md`. the elapsed time and the number of ids are logged at Info
  (no id list, no call data).
- `pkg/listenhandler`: `regV1CallsDialrouteStats = /v1/calls/dialroute-stats$`, `POST`; its case is placed before the generic `/v1/calls`
  cases (no conflict: the other call patterns need a UUID or `?`, `/v1/calls$` does not match a longer path; a router test pins the 4
  neighbouring URIs). Request DTO `request.V1DataCallsDialrouteStatsPost{ DialrouteIDs []uuid.UUID; TMStart, TMEnd string }` stays in the
  listenhandler; the times are parsed with `utilhandler.TimeParseWithError`.
- Docs: `docs/architecture.md` routing table row, `docs/domain.md` new model and the limits, `docs/operations.md` the log line and the cap.

### 3.2 bin-common-handler

`requesthandler`: `CallV1CallDialrouteStats(ctx, dialrouteIDs []uuid.UUID, start, end time.Time) (*cmdialroutestat.Stats, error)`, `POST /v1/calls/dialroute-stats`,
queue and metric label like `CallV1CallRTPStats`, timeout 15000 ms; times are sent as `ISO8601Layout` strings; the mock is regenerated.
call-manager answers refusals with typed errors (`cerrors.InvalidArgument`, `cerrors.ResourceExhausted`), which `parseResponse` returns as `*VoipbinError` before the status sentinels, so the caller tests `errors.As(err, &ve) && ve.Status == cerrors.StatusResourceExhausted` (the way `start.go` tests `StatusNotFound`); a 404 of an older call-manager reaches the caller as `ErrNotFound`. Both end as skipped steps.

### 3.3 bin-route-manager

- `models/diagnosis/diagnosis.go`: `ScenarioHistory Scenario = "history"` (comment "5: ..."), added to `IsValid`; `StepStaticTech = "static.tech"`,
  `StepStaticHealth = "static.health"`, `StepHistoryCalls = "history.calls"`. `DefaultScenarios` is unchanged.
- `models/diagnosis/evidence.go`: the new `Ev*` constants of 2.3 and the new `helperEvidenceKeys` rows (admin only keys are not listed).
- `pkg/diagnosishandler/rules.go`, new hint constants and pure rule functions (all take values, none reads the network):
  `ruleStaticTech(p *provider.Provider) stepResult`; `ruleStaticHealth(p *provider.Provider, now time.Time, staleAfter time.Duration) stepResult`;
  `ruleOptions` gets the `high_latency` branch inside `case class == "ok"`; `ruleAllowlistIPv6Only(ips []string) stepResult`;
  `ruleHistory(st *cmdialroutestat.Stats, routes int) stepResult`; `ruleRealMedia(answered, stats, rtcp, providerCodecs string)` gets the quality and codec part. The short sample test uses `rtcp.RTPPackets` (the packet count of the same X-RTP-Stat header that carries the MOS, loss and jitter), not the polled `stats.InboundPackets`; in 2.4 read `InboundPackets` of the quality rule as `rtcp.RTPPackets`.
  Constants block `// unverified proposals` holds `rttWarnMs`, `historyWindow`, `historyMinCalls`, `historyFailedPct`, `historyMaxRoutes`, `mediaMinPackets`,
  `mosWarn`, `lossWarnPct`, `jitterWarn`, `healthStaleMin`, `healthStaleCycles`. Range tests are written as `!(lo <= x && x <= hi)` so NaN fails them.
  `normalizeCodec(s)` implements 2.4 (before `/`, upper case, alias map). The summaries are fixed lines without numbers.
- `pkg/diagnosishandler/steps.go`: `stepsStatic` runs `static.fields`, `static.tech`, `static.health` (each via `r.do`), then the preview as before;
  `allowlist` branch for `IsNotFound` (a helper `lookupIPv6(ctx)`); `stepsHistory` (new): `r.do(ctx, StepHistoryCalls, ScenarioHistory, ...)` reading routes through
  `r.h.db.RouteList(ctx, "", historyMaxRoutes+1, map[route.Field]any{route.FieldProviderID: r.p.ID})`, then
  `reqHandler.CallV1CallDialrouteStats` under a 10 s `context.WithTimeout`; an error maps to `probe_busy` when it is a `*VoipbinError` with `StatusResourceExhausted`, else `check_unavailable` (the unit tests return `*VoipbinError` from the mock, not `ErrTooManyRequests`). The new skipped hints `health_unknown` and `history_insufficient_sample` are built with `skipped(hint, summary, ev)` directly, because `skippedBy` turns an unknown hint into `check_unavailable`; tests assert the hint value.
- `pkg/diagnosishandler/runner.go`: `staticIDs` gets the two ids; a `ScenarioHistory` phase between inbound and invite probe with `budgetHistory` 15 s and ids
  `[history.calls]`. `main.go`: `timing.budgetHistory`, `healthInterval` field, `NewDiagnosisHandler(..., signalingAddress, healthInterval)`;
  `cmd/route-manager/main.go` passes `cfg.HealthCheckInterval`.
- `pkg/diagnosishandler/start.go`: nothing else; `validateRequest` already accepts any valid scenario. The `history` scenario needs no destination; a given
  destination is validated as before.
- Docs: `docs/domain.md` (scenarios, steps, hint and evidence tables, thresholds), `docs/operations.md` (cost, metric label notes, stale limit), `CLAUDE.md` one line.

### 3.4 bin-api-manager and bin-openapi-manager

- `servicehandler/provider_diagnosis.go`: the error text lists `history` (the `IsValid` check is shared, so `history` is accepted). `server/provider_diagnoses_test.go` gets a case.
- `openapi.yaml`: the scenario enum gets `history` with a description line; the step id description and the evidence description mention the new ids and keys;
  `paths/provider_diagnoses/main.yaml` text. `go generate` in `bin-openapi-manager` first, then in `bin-api-manager`; generated files are committed.
- `docsdev/source/provider_diagnosis_{overview,struct,tutorial}.rst`: scenario table, hint code table, step ids, evidence notes, one `history` example;
  clean Sphinx rebuild (`rm -rf build`), `git add -f bin-api-manager/docsdev/build/`. `docs/routing.md` line text.

### 3.5 Test plan (verify items; tests are written when coding starts)

| Area | Tests |
|---|---|
| rules | table tests for every new rule and hint: boundary (equal to the threshold is not warn for `>` rules, is warn for `>=`), zero and missing values, NaN and Inf (`math.NaN()`), out of range, short sample, pass paths; `ruleOptions` mixed classes unchanged; `ruleRealMedia` old cases unchanged with the new argument `""` |
| helper | `HelperSteps` property test: addresses, numbers, header values as the value of every new key never reach the output; `health_result_code` outside the allowed set is `other`; `Test_helperEvidenceKeys_noAdminOnlyKey` extended |
| steps and runner | fake db and request handler: history happy path, zero routes, 501 routes, RPC error, RPC 429, context timeout; static has 3 steps without destination and 4 with; budget skip records `static.tech` and `static.health`; AAAA only (`IsNotFound` error type with the network aware stub), IPv4 SERVFAIL stays `dns_failure`, cancelled context stays `check_unavailable`; existing tests updated for the added static steps and the `NewDiagnosisHandler` argument |
| call-manager | golden `ToSql()`; sqlite round trip of the part sqlite can run (the `JSON_EXTRACT` term is replaced by a test seam or tested only in the engine run below); callhandler validation table and semaphore full case; listenhandler routing and 400/429/200 cases; router collision test |
| engines | an opt-in Go test (`//go:build dbengine`, the tag and file naming of `bin-message-manager/pkg/dbhandler/message_engine_test.go`, DSN from `CALL_ENGINE_DSN`) in `bin-call-manager/pkg/dbhandler` that creates `call_calls` from the baseline migration, inserts rows for each exclusion (diagnosis mark true, key missing, metadata NULL, cancel, other direction, other route, outside the window) and runs the real `CallDialrouteStats`, so the `[]byte` binding and the time strings are exercised. It runs against scratch MariaDB 12.3 and MySQL 8.0 containers with fake data that publish their port on 127.0.0.1 only and are removed afterwards (a container with no network cannot be reached by the host test). The two run outputs are kept with the review record; the test stays in the repository so QA can repeat it. Because CI does not compile the tag, the check list includes `go vet -tags dbengine ./pkg/dbhandler/`. If a run shows that the JSON expression behaves differently on one engine, the expression is changed to the `JSON_CONTAINS` fallback of 2.6 before the golden SQL test is fixed, so the golden string is final only after the two runs |
| more branches | history budget skip records `history.calls`; phase order (history after inbound, before invite probe) asserted on a fake run; an older call-manager 404 gives `check_unavailable`; `DefaultScenarios` pinned unchanged; `newTestEnv` timing gets `budgetHistory`; `scenarioResult` of `static` for unknown, unhealthy and healthy providers pinned |
| api and docs | `server` test for `scenarios: ["history"]`; OpenAPI generation clean; Sphinx build without warnings of the touched files |
| gate scripts | root `scripts/check-*.sh` and the full verification workflow in each touched service |

### 3.6 Risks and rollback

- Rollback is a revert of the PR: nothing is persisted (reports live in Redis for 7 days; a stored report with a new step id is read by the old code as an unknown step, which the report shape allows).
- Deploy order is call-manager, then route-manager, then api-manager. A route-manager before the call-manager update gets a 404 and shows `check_unavailable` for `history`; an api-manager before the route-manager update passes `history` (its vendored `IsValid`) and the old route-manager answers 400 `INVALID_SCENARIO`, which the caller sees as an error. Rollback goes the other way (api-manager, route-manager, call-manager).
- Public repository hygiene: no host, address, customer or approval text in code, docs or the PR text; examples use `203.0.113.x`, `example.com` and `+15550100`.
