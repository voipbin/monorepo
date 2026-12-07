# Self-hosted first PSTN call: typed errors, no-route fix, number register

## 1. Review of the premises (checked against origin/main)

- `CreateCallOutgoing` returns `(nil, nil)` when the dialroute list is empty: `errors.Wrap(nil, ...)` (github.com/pkg/errors) is nil. `CreateCallsOutgoing` then dereferences `c.ID` and panics. The direct RPC route `processV1CallsIDPost` (`POST /v1/calls/<id>`, v1_calls.go:169-213) marshals the nil call and answers `200 null`; `processV1CallsPost` (`POST /v1/calls`) goes through `CreateCallsOutgoing`. The only Go callers of `CreateCallOutgoing` are `CreateCallsOutgoing` and `processV1CallsIDPost`.
- RPC callers of `POST /v1/calls/<id>` (`CallV1CallCreateWithID`): groupcallhandler start.go and dial.go, and campaign-manager execute.go. The client parses `null` into an empty call and returns it as success, so today a route 0 leg looks created. After the fix these callers get an error: groupcall ends the whole groupcall through its existing error path (`HangupGroupcall`/`HangupCall`), campaign marks the attempt failed (`Done` fail). The groupcall branch keeps only `EXTENSION_NOT_REGISTERED` as typed, so other groupcall inner-leg errors are logged as before. `CallV1CallsCreate` callers (flow-manager, ai, queue, route-manager providercalls) receive the new 4xx/503 instead of 500.
- The route 0 panic is not limited to external customers: internal system customer ids skip the whitelist and reach `getDialroutes` too.
- Errors before the whitelist step that this change does not type (customer fetch failure, nil customer, wrong destination type) stay plain errors (500) by design: they are not caused by the caller's request.
- `ErrDestinationNotWhitelisted`, the source number rejection, the identity/status rejection, the balance rejection and the outbound config lookup failure are plain errors. They do not survive the RPC boundary, and `CreateCallsOutgoing` drops them, so the API answers `500 INTERNAL`.
- `bin-api-manager` `translateToVoipbinError` already passes a `*VoipbinError` through (`errors.As`). A typed error from call-manager reaches the client with its status and reason without a new mapping.
- Whitelist entries are validated after lowercasing but stored as given; the match is an exact lowercase comparison.
- `number-control` has no register command; `numberHandler.Register` exists.

## 2. Design

### 2.1 call-manager (domain `call-manager`, reasons in `models/call/reason.go`)

| Condition | Status | Reason |
|---|---|---|
| destination country not in whitelist, or no outbound config row / empty whitelist (`ValidateDestination` denies both), or country unknown | PermissionDenied (403) | `DESTINATION_NOT_WHITELISTED` (wraps `ErrDestinationNotWhitelisted`); the message is neutral: "The destination is not allowed for outbound calls of this customer. Check the destination number and the outbound configuration." (an unparsable destination country is also reported here, see limits) |
| identity not verified | PermissionDenied (403) | `IDENTITY_VERIFICATION_REQUIRED` |
| customer not active | PermissionDenied (403) | `CUSTOMER_NOT_ACTIVE` |
| balance not enough | PaymentRequired (402) | `INSUFFICIENT_BALANCE` |
| no dialroute for the destination | FailedPrecondition (409) | `NO_ROUTE_AVAILABLE` |
| caller source is not an active normal number of the customer and no default source is configured | PermissionDenied (403) | `SOURCE_NOT_OWNED` (same name and status as message-manager) |
| no source given and no default source configured | InvalidArgument (400) | `SOURCE_REQUIRED` (message-manager precedent) |
| default source number of the outbound config is not valid | FailedPrecondition (409) | `DEFAULT_SOURCE_INVALID` (message-manager precedent) |
| number-manager lookup failed during the source check | Internal (500) | `SOURCE_LOOKUP_FAILED` (message-manager precedent) |
| outbound config lookup failed (DB) | Unavailable (503) | `OUTBOUND_CONFIG_UNAVAILABLE` |
| balance lookup failed (billing down) | Unavailable (503) | `BILLING_UNAVAILABLE` |

Gate order in `CreateCallOutgoing` (unchanged): customer status, identity, balance, outbound config fetch, whitelist, dialroute, activeflow, source. A customer who fails two gates sees the first.

Source outcome rule: when the caller-supplied source is not valid, the default source decides: none configured gives `SOURCE_NOT_OWNED` if a source was supplied (a non-E.164 text counts as supplied) and `SOURCE_REQUIRED` if not; a configured but invalid default gives `DEFAULT_SOURCE_INVALID`; a lookup error (of the supplied source or of the default source) gives `SOURCE_LOOKUP_FAILED` and wins over the other verdicts, because the verdict could not be established; a lookup error of the supplied source is ignored when the default source turns out valid, as today. An absent outbound config (internal system callers) counts as no default source configured. The non-tel, skip-metadata and nil-customer branches still return the source unchanged with a nil error.

Billing errors: any error of the balance lookup (transport failure, missing billing account) becomes `BILLING_UNAVAILABLE` (503) with the neutral message "The balance of the customer could not be checked." and the cause wrapped; a missing account is a rare setup problem, the message does not ask the caller to retry. Tests cover a timeout and a not found.

Messages are customer-safe and carry no internal detail. `CUSTOMER_NOT_ACTIVE` has no direct precedent (api-manager uses `ACCOUNT_FROZEN` 403 in its authentication middleware for frozen customers; call-manager sees any non-active customer status), so the reason is generic with the same 403 class. `BILLING_UNAVAILABLE` is 503 because the failure is a dependency outage the caller can retry; agent-manager's `BILLING_CHECK_FAILED` is 500, which is a different choice, taken here because the 4xx classes must not hide an outage.

- `CreateCallOutgoing`: route 0 with a nil error returns `NO_ROUTE_AVAILABLE`. A non-nil `getDialroutes` error keeps being wrapped as before (`errors.Wrap` with a non-nil error). The function never returns `(nil, nil)`.
- Balance: a private `checkCustomerBalance` returns `(valid, err)`; the public `ValidateCustomerBalance` keeps its signature and behavior (error means false) so the incoming path and mocks are unchanged. The outgoing path uses the private one so a billing outage is 503 and not "insufficient".
- `CreateCallsOutgoing`: a single `typedErr` variable keeps the first typed error in destination order, whatever the destination kinds (tel, sip, groupcall) are, and a test mixes the orders. For tel and sip destinations only a `*VoipbinError` of the domain call-manager whose reason is in the set of this change (`models/call/reason.go`, listed in a map) qualifies, so a typed error from deeper layers is not leaked by accident; the groupcall branch keeps its exact `EXTENSION_NOT_REGISTERED` condition (untouched). Returned only when no call and no groupcall was created. Mixed success still returns the created calls.
- `getValidatedSourceForOutgoingCall` changes to return `(*Address, error)` (two test references, one caller). A lookup error of the caller-supplied source is remembered and the default source is tried as today; if the result is still no source the lookup error wins (`SOURCE_LOOKUP_FAILED`). The source rejection happens after the activeflow is created; the existing orphan stop stays.
- Whitelist normalization: `Create` and `Update` of `outboundconfighandler` lowercase and trim the entries after validation, on a copy of the request (nil stays nil, empty stays empty). Existing stored rows are not rewritten and the comparison is not made case-insensitive (not requested; the docs tell the operator to PUT the list again to normalize rows saved before this change).

### 2.2 api-manager

No translator code change is needed: `translateToVoipbinError` step 1 (`errors.As`, error_translate.go) passes a typed error through, which satisfies the requirement to return the typed errors as 4xx with a reason. Added: a translator test that a call-manager typed error keeps its status and reason; docs.

### 2.3 number-manager

- `purchase`: no usable provider returns FailedPrecondition `NO_PROVIDER_AVAILABLE` (domain number-manager). The messages state that no number provider is configured or usable; this is a configuration fact the operator needs, with no names, keys or hosts.
- `providerhandler.ForRelease` wraps a sentinel `ErrNoCredential` with `%w`; `ForSearch` converts it to FailedPrecondition `PROVIDER_CREDENTIAL_NOT_CONFIGURED`. The release path keeps its current error (not in scope).
- `number-control number register`: flags `--customer-id`, `--number` (required, E.164), `--call-flow-id`, `--message-flow-id`, `--name`, `--detail`. It calls `handler.Register` with type normal, provider name none, empty provider reference, status active, no T38, no emergency. It rejects the virtual prefix `+899` (those use `create --virtual-number`). No balance check, no provider call, no REST API. The command only writes the number row: it does not check that the customer exists (same as `create`), so a wrong customer id leaves an orphan row; a duplicate number is rejected with a plain error. Known limitation (billing): the `number_created` event is billed for any non-virtual number, and the monthly renewal checks the balance for every number and deletes the number when the balance is not enough. On the unlimited plan (what the install prepares) both pass. A BYO number on a metered plan is billed like a purchase; excluding BYO numbers in billing-manager is out of this change and is reported as a suggestion. The help text says so.

### 2.4 docs

`number register` and the BYO billing note (a BYO number on a metered plan is billed like a purchase and deleted at renewal when the balance is short; the install prepares an unlimited plan) go into the number docs of this repository where number-control is described and into the CLI help; a billing-manager change to skip BYO numbers is a suggestion in the card summary. `outbound_config_overview.rst` (statuses, a note that lists saved before this change with uppercase entries must be saved again, new reason, auto-create scope, POST target is the caller's customer, lowercase storage), `restful_api_errors.rst` (new reasons, with the status per endpoint where a name is shared: `SOURCE_NOT_OWNED` is 403 on `POST /calls` and `POST /messages`, 400 on the contact case send, `IDENTITY_VERIFICATION_REQUIRED` also on `POST /calls`), `call_tutorial.rst` short list. Rebuild HTML as the repository rule says. OpenAPI error responses are generic and unchanged (checked in implementation).

## 3. Verification (tests)

1. route 0 (empty list, nil error; provider present but no route): typed `NO_ROUTE_AVAILABLE`, no panic; RED before the fix is recorded.
2. listenhandler `processV1CallsIDPost` (direct) and `processV1CallsPost` return the typed status, not `200 null`.
2a. `ForRelease` error text seen by `releaseByProvider` is unchanged (exact string compare).
3. `CreateCallsOutgoing`: each reason surfaces; groupcall `EXTENSION_NOT_REGISTERED` unchanged; partial success returns calls.
4. api-manager translator keeps status and reason for the new reasons.
5. number: purchase without provider and search without secret return the typed errors; `errors.As` reaches the typed error through the `GetAvailableNumbers` `%w` wrap.
6. source reasons each have a test (not owned, required, default invalid, lookup failed), plus a test where the source lookup fails and the default source works (the call proceeds).
6a. register: type normal, status active, empty provider name, `Delete` does not call the provider; the number passes the source number list filter used by call-manager.
7. whitelist `"US"` stored as `"us"` on Create and Update.
8. service tests and lint pass; customer-manager unchanged by diff.

## 3a. Known limits (documented, not fixed here)

- An unparsable destination (`getDialroutes` parse failure) stays a plain 500; an unknown destination country is reported as `DESTINATION_NOT_WHITELISTED`.
- Errors before the whitelist step that are not typed here stay plain 500.
- Groupcall inner legs: only `EXTENSION_NOT_REGISTERED` is preserved, other inner-leg rejections stay generic.
- Callers of `CallV1CallsCreate` (flow-manager, ai-manager, queue-manager, route-manager providercalls, api-manager) treat any error as a failure; none branches on a 500 status (grep of the status sentinels in these services is empty), so the new 4xx/503 statuses only change the text they log.

## 4. Risks and rollback

No schema change. `Register` rejects an existing number with a plain error (CLI prints it). Behavior change: a groupcall whose tel leg has no route used to look created (the empty call counted as success) and other legs kept ringing; now the leg's error ends the whole groupcall through the existing error path, even when other legs are fine (intended: a call that cannot be placed must not look placed). Also: calls that used to answer 500 now answer 4xx or 503 with a reason. Rollback is a revert of the change; clients that match only on 500 would see the new statuses.

## 5. Detailed plan (files and tests)

bin-call-manager
- `models/call/reason.go` (new): reason constants and `TypedReasons` set.
- `pkg/callhandler/errors.go` (new): constructors `errDestinationNotWhitelisted()`, `errNoRoute()`, `errIdentityVerificationRequired()`, `errCustomerNotActive()`, `errInsufficientBalance()`, `errBillingUnavailable(cause)`, `errOutboundConfigUnavailable(cause)`, source errors; each returns `*cerrors.VoipbinError` of domain call-manager. `isTypedCallError(err)` is the allow-list check used by `CreateCallsOutgoing`.
- `pkg/callhandler/outgoing_call.go`: use the constructors in `CreateCallOutgoing`; route 0 branch split into error and empty list; `getValidatedSourceForOutgoingCall` returns `(*Address, error)`; `CreateCallsOutgoing` single `typedErr`.
- `pkg/callhandler/validate.go`: `validateOutgoingCallPermission` returns typed errors; `checkCustomerBalance`; `ValidateCustomerBalance` calls it.
- `pkg/outboundconfighandler/outbound_config.go` and `validate.go`: `normalizeUpdateRequest` (copy, trim, lowercase) used by `Create` and `Update` after validation.
- Service docs sync: `bin-call-manager/docs/domain.md` (reasons), `bin-number-manager/docs/operations.md` and `bin-number-manager/CLAUDE.md` (number register, BYO billing note), `bin-number-manager/docs/domain.md` if it lists the errors.
- Tests: outgoing_call_test.go (route 0 with panic guard, route 0 for an internal system customer id (no outbound config, whitelist skipped), source rejection for an internal caller now typed with a changed status only, each reason, EXTENSION_NOT_REGISTERED regression, partial success, source rules, lookup error then default works), validate_test.go (balance error classes), v1_calls_test.go (processV1CallsIDPost and processV1CallsPost typed status), outboundconfighandler tests (Create and Update lowercase, nil and empty kept).

bin-number-manager
- `pkg/numberhandler/number.go`: typed `NO_PROVIDER_AVAILABLE` in `purchase`.
- `pkg/providerhandler/resolve.go`: a small error type `NoCredentialError` whose `Error()` text is exactly the current message (so no caller sees a changed string); `ForRelease` returns it, `ForSearch` detects it with `errors.As` and converts to typed `PROVIDER_CREDENTIAL_NOT_CONFIGURED`.
- `cmd/number-control/register.go` (new) and `main.go` registration: `runRegister` calls a small `registerNumber(handler, ...)` function that fixes the constants, so it is unit testable with the mock handler. Validation: `^\+[1-9][0-9]{6,14}$` (E.164, no leading zero after the plus sign), not the virtual prefix (`number.VirtualNumberPrefix`). The command prints a one-line warning to stderr about the metered-plan billing of a BYO number.
- Consumer tests: no new test. The consumers do not look at the error type, and their error branches are already pinned by existing tests: campaign execute (`execute_errors_test.go`, "call create error marks the campaigncall as fail") and groupcall dial and start (`dial_cov_test.go`, "chained call failure hangs up the call"). The change for them is on the callee side: a route 0 refusal is now an error reply, which the RPC client turns into an error, and that is pinned by the call-manager listenhandler test.
- Tests: purchase and search typed errors; register command flags, fixed arguments (type normal, status active, provider none, empty reference), validation errors; Delete of a register-created number does not call the provider; the number is returned by the same filter set that call-manager uses for the source check (sqlite db handler test; a comment ties the filter map to the one in call-manager).

bin-api-manager
- `server/error_translate_test.go`: typed passthrough keeps status and reason for each new reason.
- docs as in 2.4, then clean rebuild of `docsdev/build`.

Verification per service: `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m`; root `scripts/check-*.sh`; `git diff origin/main -- bin-customer-manager` is empty.
