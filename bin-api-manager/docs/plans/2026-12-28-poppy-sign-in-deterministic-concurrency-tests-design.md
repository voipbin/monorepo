# Deterministic Poppy sign-in concurrency tests

## Problem

Twelve blocks (fourteen statements) of `pkg/servicehandler/poppy_signin.go` and
`poppy_signin_sms.go` run only in `Test_PoppySignIn_doubleSend` and
`Test_PoppySignIn_parallelApprove`. These tests start goroutines without fixing their order, so
the statement coverage of the module differs between runs of the same code.

| Path | Blocks (start line) |
|---|---|
| A request waits for the send of another request | signin 547, 565, 571, 575, 578, 678, 682 |
| An approval loses the swap to another approval | signin 812, 818 |
| A send loses the swap for the send lease | sms 130, 137, 177 |

## Approach

Only test files change. The test decides the order of two requests through the cache, which every
request reads and writes. `faultyCache` in `poppy_metrics_test.go` already wraps the real cache.
Its `swapErr` hook runs before each swap; a new `flowRead` hook runs after each flow read.

The existing two tests stay, because they check behavior under real parallelism.

## Tests

1. **Send overtaken before its lease.** `swapErr` disarms itself and runs a second send to the end,
   before the swap of the first one. Expect: both requests get the code page, one message is sent,
   and the `resend` limit refusal metric does not move. The metric is what tells apart a request
   that stopped at the lost lease from one that went on to the send limits.
2. **Approval overtaken before it starts.** The same, with two approvals. Expect: both get the done
   page with the same return URL, and one authorization code is created.
3. **Resend while another resend is in progress.** `swapErr` of the first request runs when its
   message is sent and the lease is still held (the release swap). It starts the second resend in a
   goroutine and returns only when `flowRead` saw the second flow read, which is the poll of the
   waiting request. Expect: the second request gets the code page with the "resent" note, and one
   message is added. Without the wait flag it would get the "wait before resending" note instead.
   The resend is used, not the first send, because the first send gives the same page either way.
   The clock moves past the resend interval first; otherwise the limit refuses the first resend and
   no message is sent.
4. **Approval while another approval is in progress.** The mock that creates the authorization code
   for the first request starts the second approval and returns only when the second request polled
   the flow. Expect: both get the done page with the same return URL, and one code is created. This
   runs the wait for an approval (a `case` without statements), which only `parallelApprove`
   reached.

In tests 3 and 4 the second request runs outside the test goroutine, so it calls the handler
directly and reports through a channel.

No test uses a fixed sleep to order requests, and a wrong order fails the test instead of hanging
it: tests 3 and 4 wait at most 5 seconds for the second request, and in tests 1 and 2, where the
second request runs inside the first one, the form timeout of the product code (30 seconds) is the
bound.

## Verification

- The package measured without the two older tests runs all fourteen statements, and adding the
  two tests adds no block.
- The new tests pass 20 times each with the default and with `GOMAXPROCS=1`, with the same set of
  executed blocks, and pass with `-race`.
- Mutations of the product code make the new tests fail: remove `waited = true`; return `true`
  instead of `false` when the apply function of the approval or of the send lease rejects the flow;
  remove the error return after each of the three updates.

## Implementation

`poppy_metrics_test.go`

- `faultyCache` gets `flowRead func()`. A `PoppyFlowGet` override reads the real cache first and
  then calls the hook when it is set.

`poppy_signin_test.go`, next to the two older tests

- `(f *siFixture) whileWaiting(c *faultyCache, page *poppy.Page, action string) <-chan *poppy.Page`:
  installs `flowRead` with a new `atomic.Int32` read counter (the hook stays installed, so both
  requests may reach it), starts the request in a goroutine, and returns when
  the second read happened (the first read loads the form's flow, the second one is the poll). It
  fails the test after 5 seconds. The goroutine calls `PoppyAuthorizeStep`, reports an error with
  `t.Errorf` and sends the page to a buffered channel. The hook closes its signal only at the
  second read.
- `(f *siFixture) result(<-chan *poppy.Page) *poppy.Page`: receives with a 5 second timeout.
- `Test_PoppySignIn_sendOvertaken`, `Test_PoppySignIn_approveOvertaken`: `swapErr` sets itself to
  nil, runs the second request, returns nil.
- `Test_PoppySignIn_resendWhileSending`: `toCode`, `advance(31 * time.Second)`; `swapErr` waits
  until two messages were sent (the release swap of the first resend), disarms itself and calls
  `whileWaiting`.
- `Test_PoppySignIn_approveWhileApproving`: the code creation mock calls `whileWaiting` and then
  returns the code.

All hooks are set or cleared before the `go` statement, so the second goroutine does not race with
the test goroutine.
