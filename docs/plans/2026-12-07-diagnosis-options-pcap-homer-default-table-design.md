# Diagnosis OPTIONS pcap: look up the Homer default table

## Problem
`GET /providers/{id}/diagnoses/{diagnosis_id}/steps/signal.options/pcap` answers 404 `PCAP_NO_PACKETS` although the step stored its SIP Call-IDs.
`homerhandler.GetPcap` searches the export API only with the key `1_call`.
heplify-server stores a SIP message by its CSeq method. The decoder profile (used by the PostgreSQL writer) is `call` for INVITE, ACK, BYE, CANCEL, UPDATE, PRACK, REFER, INFO and NOTIFY, `registration` for REGISTER and `default` for every other method (OPTIONS). The MariaDB writer has its own switch without NOTIFY (NOTIFY goes to the rest table). The storage engine of the production Homer was not checked; OPTIONS goes to the default/rest table in both writers, which is what matters here.
homer-app turns the search key `<hepid>_<profile>` into the table `hep_proto_<hepid>_<profile>` and reads exactly one table per request (the last key of `param.search` wins, the map order is random).
An OPTIONS Call-ID is therefore only found with the key `1_default`.
The INVITE probe is an INVITE transaction and is already stored in the call table.

## Design
- `GetPcap` searches `1_call` first, as today. Only when that result holds no packets (empty body or the 24 byte pcap global header alone, which homer-app returns for an empty result) it searches `1_default` once and returns that result.
- A Call-ID that has INVITE-family packets gets the same bytes as before, so `GET /timelines/calls/{id}/pcap` is unchanged. The only new case is a Call-ID with no call-table packets, which was an empty result before.
- No new request field, RPC, config or flag. api-manager, requesthandler and the response format are untouched.
- `GetRTCPPcap` and `GetSIPMessages` are untouched.
- Unchanged means the same bytes and status for every Call-ID that was answered before; the cost is one more Homer request when the call table has no packets (a missing call, a purged call, or an OPTIONS id).
- A failure of the second search (for example homer-app refusing `1_default` because the mapping lacks it) is logged as a warning and the first (empty) result is returned. This keeps `GET /timelines/calls/{id}/pcap` and the diagnosis answer exactly as they were when the default table cannot be read (a 404 or `PCAP_NO_PACKETS`, never a new 5xx). A failure of the first search is an error, as today. If the context is cancelled or past its deadline (`ctx.Err() != nil`) the second search fails and the context error is returned, so a deadline is not reported as "no packets". The cost: any other Homer fault on the second search shows as "no packets", with a warning in the log.
- Caller flow: `siphandler.GetPcap` does not stop on a header-only result; it then reads RTCP, filters packets whose source and destination are both private (`filterInternalPackets`) and reads RTP files for the Call-ID. For an OPTIONS id these find nothing more; the OPTIONS packets from the signaling host to a carrier address are kept. If the capture host sees a private carrier address on both ends, the filter would drop them and the answer stays `PCAP_NO_PACKETS` (not expected; checked by QA after deploy).
- Time: a diagnosis step reads at most 8 ids (an OPTIONS step has 3); each id costs at most two SIP searches plus the RTCP search, each under the 30 s Homer client timeout, in the 60 s step deadline of api-manager. Normal answers are expected to be fast (not measured).
- api-manager `pcapIsEmpty` already treats a header-only answer as no packets, so it needs no change.
- `GetSIPMessages` (the SIP message list used for SDP rewriting in `siphandler.GetPcap`) keeps `1_call`; it only runs when RTP files exist, which an OPTIONS id never has.

## Alternatives considered
- Diagnosis only path (new request field and RPC through bin-common-handler, timeline-manager and api-manager): leaves the call pcap bytes untouched by construction, but changes three services and the RPC contract for a lookup that a fallback already solves. Rejected (C-31).
- Always search both tables and merge: would add non-INVITE packets (SUBSCRIBE, MESSAGE, OPTIONS) to existing call pcaps. Rejected.
- Choose the table from the Call-ID prefix `vprobe-`: couples timeline-manager to the probe naming. Rejected.
- One request with two keys: homer-app reads one table per request. Not possible.

## Implementation
Order in `GetPcap` (the argument checks stay first): 1. `getSIPPcap(ctx, "1_call", ...)`; an error is returned. 2. `len(data) > pcapGlobalHeaderLen` returns data. 3. `getSIPPcap(ctx, "1_default", ...)`; on error, if `ctx.Err() != nil` return the error, else log a warning and return the first data; on success return the second data (also when it is header only). There is no separate ctx check before the second request: a cancelled ctx makes that request fail, and the error branch returns the ctx error.
- `homerhandler/main.go`: the request code of `GetPcap` moves into `getSIPPcap(ctx, key, sipCallID, from, to)` (key `1_call` or `1_default`, `hepid` 1; argument checks stay in `GetPcap`). New const `pcapGlobalHeaderLen = 24` in the const block. The ctx errors are returned wrapped with `errors.Wrapf` (`errors.Is(err, context.Canceled)` works).
- Test harness (`main_test.go`): the existing `fakeHomer` has one fixed answer and records only the last request. A new `sequenceHomer` (same file) answers from a list of (status, body, optional hook), records every request body, and counts hits; the hook lets a test call `cancel()` while a given request is being answered. The existing fake stays for the other tests.
- Existing tests that change: `Test_homer_request` (GetPcap row) and `Test_GetPcap_returns_body_as_is` use bodies of 10 and 7 bytes, which now trigger the second search; their bodies become 25 bytes or more so they assert one hit with key `1_call` (`Test_GetPcap_returns_body_as_is` gets that assertion new). `Test_homer_status` (GetPcap 299 row) shares the `okBody` of `homerCalls()` with `Test_homer_request`, so it keeps one request through the same change. `Test_homer_pcap_204` (empty body, runs GetPcap and GetRTCPPcap) now sends two requests for GetPcap and one for GetRTCPPcap; it gets a new hit count assertion per row (2 and 1), the result stays empty and no error. The input validation, status, transport error, body read failure and cancelled-before-start tests end at the first request and are unchanged.
- New tests (`sequenceHomer`, asserting the key of each request body): call table has more than 24 bytes (one request, result returned); first result 0, 23 or 24 bytes and second result with packets (two requests with keys `1_call` then `1_default`, second result returned); 25 bytes (one request); both header only (second result returned, no error); second request fails with a status error (two requests, first result returned, no error); first request fails (error, one request); the first answer is a header only; the hook of the second request calls `cancel()` and then waits for `r.Context().Done()` before answering, so the failure is deterministic (error is `context.Canceled`, via `errors.Is`, two requests). The warning log is not asserted.
- Docs: `bin-timeline-manager/docs/domain.md` ("SIP Analysis via Homer") and `docs/dependencies.md` (Homer API row) describe the two table lookup. `scripts/check-service-docs.sh` does not watch `homerhandler`, so this is a manual item; the docs go in the same commit. No RST change (no user visible change in field, status or format).

## Verify
`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` in `bin-timeline-manager`, the root `scripts/check-*.sh`.
Not verifiable here: the production Homer (table content, mapping of `1_default`, versions, whether the correlation map of the `1_default` search pulls in other tables). After deploy, QA reads the OPTIONS pcap of a stored diagnosis report (read-only).

## Trigger to revisit
If a diagnosis step needs other profiles (for example `registration`), add the key then. Not needed now.
