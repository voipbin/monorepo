# VOIP-1806 Apply the outbound destination whitelist to SMS/MMS sending

## 1. Ticket review

Valid. `bin-message-manager` has no whitelist or country logic. `Send` and `SendMMS` do not check the type or the E.164
format of the destinations, and the providers send the target as it is. `resolveSource` reads the outbound config only
when the source is not given.

## 2. Decisions

- The whitelist of the customer outbound config (`destination_whitelist`, ISO 3166 alpha-2 lowercase) applies to every
  destination of every SMS and MMS. No observe mode and no switch. Conversation and case
  replies go through `Send` and are covered.
- A request is judged as a whole before anything has a side effect: if one destination is refused, the request is refused.

## 3. Flow (`Send` and `SendMMS`)

1. identity gate, `DESTINATION_REQUIRED`, `prepareSource` (unchanged).
2. `prepareDestinations(destinations)` (new, no network): works on a copy. Empty type is read as tel, any other type is
   `InvalidArgument DESTINATION_TYPE_INVALID`; the raw text must match the same pattern as the source
   (`^\+[0-9 ().\-]+$`), is normalized and must pass `ValidateTarget(TypeTel)`, otherwise
   `InvalidArgument DESTINATION_INVALID`. The returned copy (type tel, normalized target) replaces
   `normalizeDestinations` (removed together with its test; its only users are `Send` and `SendMMS`).
3. `loadOutboundConfigs` (new): one `CallV1OutboundConfigList(customer, 1, "")` per request. It is skipped only when it
   is not needed: internal system customer and a given source. A failure is `Internal DESTINATION_LOOKUP_FAILED`
   (fail-closed).
4. `checkDestinations` (new): the same rules and order as call-manager `ValidateDestination`: internal system customer
   passes; country not determined is refused; no config or empty whitelist is refused; country not in the list is
   refused. The destinations are checked in order and the check stops at the first refusal, which is returned as
   `PermissionDenied DESTINATION_NOT_WHITELISTED`. The counter is increased once per refused request (first refusal).
5. `resolveSource(ctx, customer, preparedSource, cfgs)`: takes the configs of step 3 and no longer calls
   `CallV1OutboundConfigList` itself (one lookup per request).
6. text and media checks, balance check, create, dispatch (unchanged). Steps 2 to 4 are before the balance check and
   before the message is created.

## 4. Country

call-manager `getCountry` is `strings.ToLower(phonenumber.GetISO3166ByNumber(strings.TrimPrefix(n, "+"), true).Alpha2)`
(`github.com/dongri/phonenumber`). Only two services need it, so it does not go to `bin-common-handler` (admission rule:
3 or more services). message-manager gets the same call in `destination.go` (same library version) and a table test fixes
the expected countries, including the numbers that are not determined.

## 5. Metrics and logs

Counter `message_manager_destination_rejected_total{reason}`, reason one of `invalid_type`, `invalid_format`,
`undetermined`, `no_config`, `empty`, `mismatch` (policy refusals only; a failed lookup is an infrastructure error, logged and returned as Internal, not counted here). Logs hold the customer id, the reason, the index of
the destination and the country code, never the phone number.

Existing log fields that hold the raw source and destinations (`SendMMS` logs `source` and `destinations`) are replaced
by counts. Unlike call-manager, there is no country label and no rejected event: the label would be unbounded in
meaning for a new counter and no consumer of such an event exists for messages (not needed now).

## 6. Compatibility and risk

- `go.mod`/`go.sum` of bin-message-manager get `github.com/dongri/phonenumber` v0.1.12 (same as call-manager); run
  `go mod tidy` and `go mod vendor`.
- Callers: api-manager (message, case_message), flow-manager, ai-manager, conversation-manager smshandler (peer address),
  `message-control send` (type tel). A caller that sent a non-tel type or a non-E.164 target is now refused with
  `InvalidArgument`; the whitelist applies to all of them by decision.
- A failed config lookup for a request without a source changes from `SOURCE_LOOKUP_FAILED` to
  `DESTINATION_LOOKUP_FAILED` (both Internal, 500; the lookup moves ahead of the source checks). Documented in
  restful_api_errors.
- Existing tests: every Send/SendMMS test of an external customer now expects one `CallV1OutboundConfigList` call and a
  whitelist that allows the destination; `resolveSource` tests pass the configs as an argument; `Test_normalizeDestinations`
  is replaced by `Test_prepareDestinations`.

No schema change, no new config key. A customer with an empty whitelist can no longer send.
Callers get a typed error that api-manager passes through (`SOURCE_NOT_OWNED` uses the same path). Rolling deploy: old
and new replicas differ only in acceptance, there is no wire change.

## 7. Verify

Unit tests: every branch above, one of many destinations refused, internal bypass, source given and not given (one
lookup), the order (judgment before the balance check, no create, no billing call on refusal), config lookup error.
Docs: openapi.yaml lines 1598 and 1649, docsdev outbound_config_overview, restful_api_errors, message_overview,
message_tutorial; rebuild docsdev.

## 8. Additions after review round 2

- Intended difference from call-manager: a non-tel destination type is refused (`DESTINATION_TYPE_INVALID`), call-manager lets it pass.
- A customer without a config row and without a source now gets `DESTINATION_NOT_WHITELISTED` (403) instead of `SOURCE_REQUIRED` (400); a customer without a config row that gives a source is refused too.
- `lookupNumber` keeps `SOURCE_LOOKUP_FAILED`. Source tests that expect a config lookup failure are updated for the new place of the lookup.
- Service docs updated: `bin-message-manager/docs/domain.md`, `operations.md` (metric), `dependencies.md` (library).
