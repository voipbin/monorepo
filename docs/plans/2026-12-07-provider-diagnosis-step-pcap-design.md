# Provider diagnosis: per-step pcap and SIP Call-ID evidence (VOIP-1757, backend part)

## 1. Issue review

- A diagnosis step has no SIP Call-ID. `signal.options` and `invite_probe.result` evidence carry codes and delays only
  (`bin-route-manager/pkg/diagnosishandler/rules.go`, `ruleOptions`, `ruleInviteProbe`). The Kamailio probe answer now
  has `probe_id` (voip-kamailio-proxy, same branch), but `requesthandler.KamailioOptionsAttempt` and
  `KamailioInviteProbeResult` drop it.
- `timeline-manager` already serves `POST /v1/sip/pcap` by SIP Call-ID and time window
  (`requesthandler.TimelineV1SIPPcapGet(ctx, callID, sipCallID, from, to)`). The `call_id` argument is not used by the
  listener. When Homer returns an empty body the listener answers 200 with empty data; when Homer answers a non-2xx
  status the requesthandler returns a generic error (see 2.3, the two cases cannot be told apart). Nothing new is
  needed to collect packets.
- Correction of the card text: `real_call.*` steps have no `call_id` evidence. Only `inbound.observe` has it
  (`ruleObserve`). The run knows the real call id (`steps_realcall.go`, `pc.CallIDs[0]`) but does not store it.
- `Step` has `tm_start` only, no end time. Call steps (`inbound.observe`, `real_call.*`) do not use `tm_start`. Probe steps last at most about 15 s (OPTIONS 3 x 5 s sequential, probe
  timeout 15 s), so a fixed 2 minute window from `tm_start` is enough.
- Homer export adds a 10 minute buffer on both ends of the window (`homerhandler.defaultTimeBuffer`).
- Not verifiable here: whether Homer stores probe packets and its retention. The API therefore answers "no packets"
  with a distinct error and never an empty file.

## 2. Design

### 2.1 requesthandler (bin-common-handler)

Add `ProbeID string json:"probe_id,omitempty"` to `KamailioOptionsAttempt` and `KamailioInviteProbeResult`.
Additive, the only consumer is route-manager.

### 2.2 route-manager evidence (additions only, no rule or scenario change)

| step | new key | value |
|---|---|---|
| `signal.options` | `sip_call_ids` | `[]string`, the `probe_id` of every attempt that has one, in attempt order |
| `invite_probe.result` | `sip_call_ids` | `[]string` with the probe id (zero or one element) |
| `real_call.connect` | `call_id` | the VoIPBin id of the real call |

- `call_id` is set in memory on the running `real_call.connect` step right after `providerCallHandler.Create` returns
  with at least one call id (also when the audit record failed but the call went out), and then saved with
  `context.WithoutCancel(ctx)`. `end` keeps the evidence of the running step and the final save of a stopped or
  timed out run uses the cleanup context, so the id is stored even if the run is stopped at that moment. A runner
  test covers a cancelled context.
- Where the code is: both save points are in `stepsRealCall`. The running step is begun with nil evidence, so the map is
  created first. The value is `uuid.String()`. Points: right after `Create` returns (when `pc != nil` and `pc.CallIDs`
  is not empty, before the error branch that ends the step as skipped) and nothing else, because the id is the same.
  The reader in api-manager parses the string as a UUID; a failed parse or a nil UUID is `PCAP_NO_SIP_CALL_ID`.
- When api-manager receives the report from route-manager (JSON over RPC) the values are `[]any` of `string` and `string`, not `[]string`.
  The reader in api-manager must accept that form, and the service tests build the report through a JSON round trip.
- The key is set whatever the step verdict is (pass, warn, fail and skipped with `check-failed`), because the packets may
  have been sent. It is omitted when there is no id.
- Keys are never added to `helperEvidenceKeys`; `HelperSteps()` therefore drops them. A test pins this for each new
  key, and a table test checks that no admin-only key is in any allowlist.
- No verdict aggregate (pass/warn/fail/skipped counts) is added: every step already has its status in the report and
  a screen can count them. Adding it would grow the report with a derived field.

### 2.3 API (bin-openapi-manager, bin-api-manager)

`GET /providers/{id}/diagnoses/{diagnosis_id}/steps/{step_id}/pcap`

- Auth: `checkDiagnosisAccess` (direct-access token refused, ProjectSuperAdmin only), provider must exist, the diagnosis
  must belong to the provider (else 404), the step id must be in the report (else 404).
- Which steps: `signal.options`, `invite_probe.result`, `inbound.observe`, `real_call.connect`, `real_call.dtmf`,
  `real_call.media`. Any other step: 404 `PCAP_NOT_APPLICABLE`.
- The requested step still `running`: 409 `STEP_RUNNING`. For `real_call.dtmf` and `real_call.media` the `call_id`
  comes from `real_call.connect` whatever its status (the id is stored when the call is created); those two steps
  are only recorded after connect has ended. A step left over from a stopped run is settled by the runner (not running).
- SIP Call-ID source (always read from the stored report, never from the request):
  - `signal.options`, `invite_probe.result`: `sip_call_ids` (a JSON list of strings). Each id must be a string matching
    `^vprobe-[0-9a-f]{32}$`, at most 8 ids. A value of another type, a bad id or more than 8 ids makes the whole list
    unusable (`PCAP_NO_SIP_CALL_ID`, the log holds the count only). Nothing is cut to the first 8.
  - `inbound.observe`: evidence `call_id`. `real_call.*`: `call_id` of the `real_call.connect` step of the same report.
    The call is read with `CallV1CallGet`, its channel with `CallV1ChannelGet`, and `channel.SIPCallID` is used.
    The call is read with `CallV1CallGet` directly (not `callGet`, which turns a deleted call into a 409) and
    `TMDelete` is checked here. A read error that is a not found (`requesthandler.ErrNotFound` or a typed not found
    error) is a 404 `PCAP_NO_SIP_CALL_ID`, because a report (7 days) can outlive its call; any other read error of the
    call or the channel is a 503. A call that is deleted, has no channel id or whose channel has no SIP Call-ID is also
    a 404 `PCAP_NO_SIP_CALL_ID`.
    A failure to read the report keeps the behavior of the other diagnosis handlers (the error is passed on).
    This is the path of the existing `TimelineSIPPcapGet` without its customer permission check, which the
    ProjectSuperAdmin check replaces (the inbound call belongs to the number owner). The existing function is not changed.
  - No usable id (nothing was sent, the inbound call did not arrive, the call or channel has no SIP Call-ID):
    404 `PCAP_NO_SIP_CALL_ID`.
- Time window: probe steps use `[tm_start, tm_start + 2 min]` (OPTIONS: 3 attempts of 5 s, probe: 15 s). Call steps use
  the call create time to the hangup time (then update time, then now), like the existing endpoint. Homer adds its own
  buffer.
- Packets: one `TimelineV1SIPPcapGet` per id, in order. Any RPC error: 503, and the loop stops at the first error (fail closed, no partial file). The whole step has a deadline
  of 60 seconds (each RPC has its own 30 second timeout; 3 ids is the normal count, 8 the cap). The timeout of a
  proxy in front of api-manager was not found in this repository and is not verified; a normal export takes a few
  seconds. Ids that
  answer without packets are skipped, so a file with the packets of only some ids is a 200; the response does not say
  which ids are missing (accepted: attempts are independent evidence, and the evidence list of the report shows the ids). Each result
  is classified in this order: 0 bytes means no packets; 1 to 23 bytes, or 24 or more bytes with an unknown magic,
  is invalid (503); exactly 24 bytes with a known magic (a header only) means no packets; anything longer is a pcap. All ids without packets: 404 `PCAP_NO_PACKETS`
  (not collected yet, not stored or past retention). How Homer answers a query with no result (empty body, a header
  only, or a non-2xx status) cannot be checked from the code. A non-2xx status reaches api-manager as a generic RPC
  error and is a 503, so QA confirms after deploy which of the two a probe without packets produces.
- Merge of several ids (a pure function `pcapConcat([][]byte)`): the files are classic pcap (timeline-manager already reads this Homer output with
  `pcapgo.NewReader`, which reads classic pcap only). Reusing timeline-manager's `mergeMultiplePcaps` would need a new
  RPC field and a change of a second service, so the merge is done here. The byte order and the time resolution are given by the magic
  (`a1b2c3d4`, `d4c3b2a1`, `a1b23c4d`, `4d3cb2a1`). Every file must have a header of 24 bytes with one of these magics;
  all files must have the same magic and the same link type, otherwise 503. The first file is kept whole; for every
  next file the 24 byte global header is dropped. The snap length field of the output header is rewritten, in the byte
  order of the magic, to the largest snap length. The classification of a result above applies (invalid is a 503, a header only has no packets). Packet records are not walked: a truncated record is passed on as the
  existing endpoint does. Ids that answered without packets are left out before the merge, so the first file is the first one with packets. A deadline overrun is also a 503. Attempts run one after another, so the concatenation is already in time order and packets
  are not re-sorted. The single id case uses the same header check.
- OpenAPI: `step_id` is a plain string path parameter. The file name uses the step id of the stored report only (a
  fixed set of ids made of lowercase letters, dots and underscores), never the request value. The route is below
  `/diagnoses/{diagnosis_id}/`, so it does not collide with `/diagnoses/latest`.
- Response 200: `Content-Type: application/vnd.tcpdump.pcap`,
  `Content-Disposition: attachment; filename="diagnosis-<first 8 of diagnosis id>-<step id>.pcap"`.
- Errors use `cerrors` reasons: `PCAP_NOT_APPLICABLE`, `STEP_RUNNING`, `PCAP_NO_SIP_CALL_ID`, `PCAP_NO_PACKETS`.
- Logs hold ids and counts, never packet content.

### 2.3.1 Changed files and generation

- `bin-common-handler/pkg/requesthandler/kamailio_providers.go` (+ test): two struct fields; no interface change, no mock
  regeneration. Because bin-common-handler is shared, `go build ./...` and tests are run for bin-route-manager and
  bin-api-manager, the two consumers of these structs, besides the verification workflow of every changed service.
- `bin-route-manager/models/diagnosis/evidence.go` (`EvSIPCallIDs`, comment admin only, not in `helperEvidenceKeys`),
  `pkg/diagnosishandler/rules.go`, `steps.go`, `steps_realcall.go` (+ tests), `docs/domain.md`.
- `bin-openapi-manager/openapi/paths/provider_diagnoses/step_pcap.yaml`, `openapi.yaml`, regenerated `gens/models/gen.go`.
- `bin-api-manager`: regenerated `gens/openapi_server/gen.go`, `server/provider_diagnoses.go`, a new
  `pkg/servicehandler/provider_diagnosis_pcap.go` (+ pure merge function `pcapConcat`, so the name differs from the
  timeline-manager function), `ServiceHandler` interface in `main.go` and the regenerated `mock_main.go`,
  `docs/routing.md`, docsdev `provider_diagnosis_*.rst` and the rebuilt `docsdev/build` (clean rebuild, `git add -f`).
- This design document.

### 2.4 Unchanged

Verdict rules, scenarios, cost control, existing response fields and `GET /timelines/calls/{id}/pcap`.

### 2.5 Verify items

1. requesthandler decodes `probe_id` (test).
2. Rules: ids appear for pass, fail and check-failed results and are absent when the proxy sent none (test).
3. real call step stores `call_id` (runner test) and the helper view never shows the new keys (test).
4. servicehandler (reports built through a JSON round trip): direct token, non super admin, wrong provider, unknown
   step, not applicable, running, no id, invalid id format, more than 8 ids, wrong value type, call or channel read
   error (503), call or channel not found (404), deleted call, RPC error on the second of three ids (503, no partial file), no packets, only some ids with
   packets, single id, merge of three. `pcapConcat`: each magic, magic mismatch, link type mismatch, snap length rewrite,
   short and 24 byte input.
5. server handler: invalid uuid, success headers, error mapping (test).
6. Docs: route-manager `domain.md` (evidence keys), api-manager `docs/routing.md`, docsdev rst (API, the two new
   evidence keys, error reasons) and the built HTML, OpenAPI.

## 3. Risks

- The `call_id` values come from the report that route-manager writes from its own calls and the API is
  ProjectSuperAdmin only, so a customer call is shown to a platform operator only (the inbound call of `inbound.observe`
  belongs to the number owner). No extra check of the call is made.
- The voip-kamailio-proxy change (same branch, separate repository in the voip card) must be deployed first, otherwise
  old reports and new reports have no `sip_call_ids` and the answer is `PCAP_NO_SIP_CALL_ID`. This is intended.
- Probe packets may not be in Homer: the API answers `PCAP_NO_PACKETS`; QA checks it against a stored report after deploy.
- Each id costs one RPC that also looks for RTP files and SIP messages (best effort in timeline-manager, no effect on
  the result). Probe ids never have RTP, so this is only wasted work, at most 8 calls.
- timeline-manager drops packets whose both addresses are private. A provider on a private address can therefore give
  an empty result, which is reported as `PCAP_NO_PACKETS`.
- If QA finds that Homer answers a query without a result with a non-2xx status, every probe without packets would be a
  503 instead of `PCAP_NO_PACKETS`. The follow-up is to let timeline-manager tell the two cases apart (a typed not
  found from `homerhandler.GetPcap`); it is not part of this change because it cannot be confirmed from the code.
- Report retention (7 days) can differ from Homer retention; same error.
