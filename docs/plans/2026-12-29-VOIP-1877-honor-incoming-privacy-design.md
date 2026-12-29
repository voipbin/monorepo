# VOIP-1877: Honor the incoming Privacy request on outgoing PSTN calls

## 1. Problem

The documentation says that the `anonymous` option value `auto` (the default) inherits the SIP
Privacy request of the incoming call. `bin-call-manager` treats `auto` the same as `no`
(`pkg/callhandler/outgoing_call.go`, TODO). A user who turned on caller ID hiding still shows a
caller ID on the outgoing PSTN call.

## 2. Rules

- R1. The request is read from the value of the `Privacy` header, not from its presence. `id` or
  `user` asks to hide the caller ID. Empty, `none`, `header`, `session`, `critical` and `history`
  alone do not. `none` together with `id`/`user` hides (RFC 3323 forbids the mix; hiding is the
  safe side). Tokens are split on `;` and `_` (the dialplan replaces `,` with `_`), case and
  spaces are ignored.
- R2. No `Privacy` header: nothing is inherited, even if the `From` is anonymous.
- R3. The incoming call is looked up only when the destination is `tel` and the option is `auto`
  (or empty, or an unknown value). A call that does not exist means there is no incoming call.
  Any other lookup failure creates no `tel` call: falling back to a visible caller ID would be a
  privacy violation.
- R4. Only the incoming call that directly caused the outgoing call counts. If the causing call is
  an outgoing call, nothing is inherited.
- R5. Calls made by the queue for an agent and by a transfer keep showing the number: both pass
  `no`. Actions inside a queue waiting flow follow the `auto` rule of the action.
- R6. API calls, campaigns, provider calls and the AI `create_call` tool are independent calls and
  do not change. SIP trunk calls and the AI `connect_call` tool go through `connect` and inherit.

`yes`, `no`, and the caller ID shown to extension and SIP destinations do not change. Inheriting
hides the number on `tel` legs only: the incoming call notification of the agent app keeps showing
the source.

## 3. Design

### 3.1 Remember the request on the incoming call

`startCallTypeFlowWithOwner` is the only place that creates incoming calls. It evaluates
`stasis_data.sip_privacy` with R1 and, when hiding is requested, stores
`caller_id_privacy_requested=true` in the call's internal `data`. The key is separate from
`anonymous`, which is also stored on outgoing calls. `call.Call.IsCallerIDPrivacyRequested()`
returns true only for an incoming call with this key, so both readers share R4. `data` is not part
of `WebhookMessage`.

### 3.2 connect, chained call, groupcall legs

These already pass the incoming call as `master_call_id` down to every leg. When
`CreateCallOutgoing` builds a `tel` leg with option `auto` and a master call, it reads the master
call and applies 3.1. The result is stored in the existing `anonymous` data key, so the channel
variables and route failover behave as for `yes`. The lookup runs before the activeflow is
created, so a lookup failure leaves nothing to clean up.

The lookup is one call read (cache first) per `tel` leg with `auto` and a master call, also for
every next destination of a linear groupcall. A lookup failure inside a groupcall drops only that
leg; the `connect` that started the groupcall has already succeeded, as with any other leg failure.

### 3.3 call action that is not chained

A call action without `chained` passes no `master_call_id`, and setting one would change which
calls are hung up together. So `bin-flow-manager` decides before it requests the calls, only when
all of these hold:

- the action is **not** chained,
- the reference type is `call`,
- the option resolves to `auto`: any value other than `yes` and `no`, including the empty default,
- the destinations contain `tel` or `agent`.

It then reads the reference call once and passes `yes_tel` (3.4) or `no`. If
the read fails (not "not found"), the `tel` and `agent` destinations are dropped (the extension
legs of an agent included) and the directly listed extension and SIP destinations are still called.
If none remain, the action fails as when every destination fails today.

A chained call action passes the option unchanged and relies on 3.2.

### 3.4 The internal value `yes_tel`

The call action decides for all destinations at once, and an agent destination is expanded inside
`bin-call-manager`. `yes` must not be used for this: besides hiding the number on `tel` legs it also
shows "Anonymous" in the group ring notification of the agent app (`pushringhandler/groupring.go`).

`call.AnonymousOptionYesTel` (`yes_tel`) means "hide the caller ID on `tel` destinations only".

- `CreateCallOutgoing` keeps it as a valid value (it must not fall back to `auto`: without a master
  call that would show the number), and `resolveAnonymous` returns true for `tel` only.
- It is stored in `call_groupcalls.anonymous` (`varchar(10)`) and passed unchanged to every leg,
  nested groupcall, linear destination and agent app fan-out.
- The notification shows "Anonymous" only for `yes`, so nothing changes there.
- The value set by the platform is in no webhook message (the groupcall `WebhookMessage` has no
  `anonymous`; the call stores only `true`/`false` in `data`). A provider call echoes whatever
  string its own request carried, as before.
- It is not part of the public API. Flow actions reject it (`ValidateAnonymous`). The API, provider
  calls and the AI tool do not validate the string; there it hides the number on `tel` legs only,
  which is less than `yes`, so it is not filtered.

Splitting the destinations into two requests can not split an agent, and passing the master call
id would change hangup chaining, so both were rejected.

### 3.5 queue and transfer

`bin-queue-manager` and `bin-transfer-manager` pass `no` instead of an empty value.

### 3.6 Not used

- A new RPC argument: it would change the shared request handler and all of its callers.
- Filling `master_call_id` for the call action: changes hangup chaining.
- Changing `groupcallHandler.Start` arguments: not needed.
- No database change and no new configuration.

### 3.7 Documentation

- `call_overview.rst`: the value rule (R1), only the directly causing incoming call (R4), queue
  agent and transfer legs show the number (R5), which paths inherit (R6, including SIP trunk, AI
  `connect_call` against `create_call`), the limits of section 5.
- `call_tutorial.rst`: replace "if the Privacy header is present" by the value rule.
- `flow_struct_action.rst`: value rule and R4 for the `call` and `connect` options.
- `providercall_struct_providercall.rst`: a provider call has no incoming call, so it never
  inherits (remove the announcement that it will).
- `call_troubleshooting.rst`: `source.target` alone does not tell whether an inherited call was
  anonymous.
- `ai_struct_tool.rst`: `connect_call` inherits.
- `bin-openapi-manager` descriptions of `anonymous` (calls, call action, connect action, provider
  call): `POST /calls` has no incoming call, so `auto` equals `no` there. Regenerate
  `bin-openapi-manager` and `bin-api-manager` outputs and rebuild the RST HTML.
- `bin-call-manager/docs/domain.md`: the new `data` key and `yes_tel`.
- `call_overview.rst`, "How it works (SIP level)": the SIP caller ID of extension and SIP
  destinations is always shown; with `yes` the agent app notification can show "Anonymous"; an
  inherited request does not change it.
- `flow_struct_action.rst`, `anonymous` of `call` and `connect`: the same about the SIP caller ID
  and the notification with `yes`.

## 4. Deployment

The services can be deployed in any order without failed calls.

- A call that started before the deployment has no stored request and behaves as before.
- New `bin-flow-manager` with old `bin-call-manager`: it finds no request and passes `no`, which
  is today's behavior.
- While `bin-call-manager` is rolling out (or is rolled back), a call created by a new instance can
  have its outgoing call handled by an old one. The old one does not inherit: it reads `yes_tel` as
  `auto`, for a call action as for `connect` and chained calls, so the number is shown. The call
  does not fail.
- New `bin-call-manager` with old `bin-queue-manager` or `bin-transfer-manager`: for that short
  window, a queue or transfer leg of a call that asked for privacy can be anonymous.

## 5. Limits

- A phone that only changes `From` and sends no `Privacy` header is not hidden.
- Only the first `Privacy` header line is read.
- Flows started after the call ends (recording, transcribe and summary `on_end` flows) have no
  call reference and do not inherit. An `on_complete_flow_id` flow keeps the call reference of
  the flow that started it, so it still inherits.
- A `connect` run by an outgoing call does not inherit.
- Connects generated by the platform (for example a direct link or a registered phone dialing out)
  have no `anonymous` setting, so `no` cannot be chosen there.
- Whether an inherited call was hidden cannot be seen through the API.

Generated files (RST HTML, API docs) are regenerated, never merged by hand, when `main` moves.

## 6. Verification

- Unit tests: the R1 value table; `auto`/empty/`no`/`yes`; `tel`/`sip`; incoming/outgoing master;
  master not found (both error forms) and lookup failure; `yes_tel` for `tel`, `sip` and extension
  destinations; the notification shows the source for an inherited call action (flow-manager test
  with the real push ring handler) and for `yes_tel`, and "Anonymous" for `yes`; the call action
  with chained and not
  chained, call and non call reference, `tel`/`agent`/extension/SIP; queue and both transfer
  types; storing the request on an incoming call, including the direct connect path; a `tel` leg
  of a groupcall with a master call.
- A golden test that an inherited call has the same channel variables as a `yes` call. Existing
  golden expectations for extension and SIP destinations do not change.
- The request is not in the webhook message.
- The inheritance tests fail without the change.

## 7. Implementation

### bin-call-manager

- `models/call/call.go`: `DataTypeCallerIDPrivacyRequested = "caller_id_privacy_requested"` and
  `func (h *Call) IsCallerIDPrivacyRequested() bool` (`Direction == incoming` and the key is
  `"true"`; safe on a nil `Data`).
- `pkg/callhandler/privacy.go` (new):
  - `isSIPPrivacyHidingCallerID(value string) bool`: split on `;` and `_`, trim, lower case, true
    on `id` or `user`.
  - `(h *callHandler) resolveAnonymous(ctx, option call.AnonymousOption, masterCallID,
    destinationType) (bool, error)`: `yes` true; `yes_tel` true only for `tel`; `no` false; otherwise false unless the
    destination is `tel` and `masterCallID` is set; then `h.Get(master)`: `isNotFoundErr` false,
    other error returned, else `IsCallerIDPrivacyRequested()`.
- `models/call/call.go`: `AnonymousOptionYesTel AnonymousOption = "yes_tel"`; the comments of
  `AnonymousOption`, `models/groupcall` and the request DTO name it as internal.
- `pkg/callhandler/outgoing_call.go`: keep the option normalization (`yes_tel` is valid), replace the TODO by
  `resolveAnonymous`, and move both before the activeflow creation. On error, return it wrapped.
- `pkg/callhandler/start.go` `startCallTypeFlowWithOwner`: before `h.Create`, when
  `isSIPPrivacyHidingCallerID(cn.StasisData[channel.StasisDataTypeSIPPrivacy])`, set the data key
  (allocate the map when nil). Calls without the request keep the same data as today.

### bin-flow-manager

- `pkg/activeflowhandler/actionhandle_call_anonymous_push_test.go`: the push display test. It uses
  `bin-call-manager/pkg/pushringhandler` and its cache mock (test only; `go.mod` moves
  `bin-push-manager` to direct and adds `go-redis/redis/v8` as indirect). CircleCI does not run it
  for a `bin-call-manager` only change, so `bin-call-manager` has its own `yes`/`yes_tel` test.
- `pkg/activeflowhandler/actionhandle_call_anonymous.go` (new):
  `(h *activeflowHandler) resolveCallActionAnonymous(ctx, af, opt *action.OptionCall) (string,
  []commonaddress.Address, error)` implementing 3.3. It returns the option and destinations
  unchanged when 3.3 does not apply. It returns an error only when the read failed and no
  destination remains. Not found is `requesthandler.ErrNotFound` or a `VoipbinError` with status
  not found. The error text does not wrap the upstream typed error (same reason as the temporary
  flow error in the same function).
- `actionhandle.go` `actionHandleCall`: call it before the temporary flow is created (no orphan
  flow on failure) and pass the results to `CallV1CallsCreate`.

### bin-queue-manager, bin-transfer-manager

- `queuecallhandler/execute.go`, `transferhandler/attended.go`, `transferhandler/blind.go`: pass
  `string(cmcall.AnonymousOptionNo)`.

### Tests (written first where they reproduce the bug)

- Inheritance through `CreateCallOutgoing` (master call with the stored request, option empty):
  the created call has `data.anonymous="true"` and `source` is still the original number. The
  golden channel variable test continues from that data, not from a hand set value, so it fails
  without the change.
- The same with `groupcallID` and `masterCallID` (a `tel` leg of a groupcall).
- Lookup failure through `CreateCallOutgoing`: an error is returned and no activeflow, call or
  channel is created.
- Incoming call without a `Privacy` header and with an anonymous `From`: the key is not stored.

- `CreateCallOutgoing` with option `yes_tel`, a master call without the request and a `tel`
  destination:
  `data.anonymous="true"` and `source` is the original number (fails if the option normalization
  drops `yes_tel`; the resolve table alone does not catch that).
- `pkg/pushringhandler/groupring_test.go`: the notification shows the source for `yes_tel` and
  "Anonymous" for `yes`.
- flow-manager: the inherited cases of `actionhandle_call_anonymous_test.go` expect `yes_tel`, and
  the function comment of `resolveCallActionAnonymous` says so.

- call-manager: `privacy_test.go` (value table, resolve table), a `CreateCallOutgoing` inheritance
  test (fails before the change), a golden channel variable test next to
  `outgoing_call_golden_test.go`, an incoming call test through `startCallTypeFlowWithOwner` and
  the direct connect path, and a webhook test that the key is not exposed.
- flow-manager: table test of `actionHandleCall` for 3.3.
- queue, transfer: existing expectations change from `""` to `"no"` (queue `execute.go` needs the
  `cmcall` import).
- call-manager: the existing `Test_CreateCallOutgoing_TypeTel` case with a master call gets one
  more `CallGet(masterCallID)` expectation (the lookup and the chained call add both read it).
- flow-manager: the existing `actionHandleCall` cases do not reach 3.3, so the new table covers the
  dropped destinations, no destination left, and both not found forms.
