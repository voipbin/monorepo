# Conversation hook ReceivedURI parse failure (VOIP-1743)

## 1. Ticket review (유효)
- hook-manager `servicehandler/conversation.go` builds `ReceivedURI = r.Host + r.URL.RequestURI()` (no scheme).
- conversation-manager `conversationhandler/hook.go` (`Hook`, `HookVerify`) and `listenhandler/v1_hooks.go` (`processV1HooksGet`, `uriPath`) run `url.Parse` on it and read only `Path` (`/v1.0/conversation/accounts/<id>`, index 4 after split) and the query (`hub.*`). The host is never used.
- Verified with Go net/url (scratch), two failure modes:
  - parse error (`could not parse the hook uri`, the ticket symptom): Host that is an IP with port (`10.0.0.5:8080`), IPv6 (`[::1]:80`) or digit-leading host with port (`1hook:443`) -> "first path segment in URL cannot contain colon".
  - silent mis-parse: hostname with port (`hook.voipbin.net:443`, also a bad port like `:abc`) parses with scheme=host and Opaque path, so Path is empty -> "Could not get customerID" (`no customer info found`).
  - Plain hostname works only by accident: Path becomes `hook.voipbin.net/v1.0/conversation/accounts/<id>`, so the host is the first split segment and index 4 happens to be the account id. The host is not otherwise used.
  - Under direction (c) the path is `/v1.0/...`, the first segment is "" and index 4 stays the account id (same count), so the accidental dependency is made explicit and kept.
- Any Host carrying a port breaks every conversation hook for all channels (KakaoTalk, LINE, WhatsApp share Hook()). The ticket symptom corresponds to the parse-error group (IP:port style Host), which is consistent with a proxy forwarding an upstream address; the real production Host value is unconfirmed (assumption).

## 2. Direction
Options: (a) prefix `https://`; (b) structured fields; (c) send only `r.URL.RequestURI()`.
Chosen (c): the host is unused downstream, so removing it makes the result independent of any Host value (port, IPv6, digit-leading, empty). (a) fixes host:port (`https://10.0.0.5:8080/...` parses) but still fails on a Host with an invalid port (`https://host:abc/...` -> invalid port error) or control characters, and the prefix hard-codes a scheme that nothing uses. (b) changes the RPC struct and both services' contract for no extra benefit.
Compatibility: conversation-manager already parses path-only strings (`url.Parse("/v1.0/...")` works), so either deploy order is safe. During the window where the old hook-manager still runs, behavior is unchanged from today.

## 3. Changes
- hook-manager `conversation.go`: `ReceivedURI: r.URL.RequestURI()`; update comment. Email, message, billing handlers are untouched (they use `r.Host + r.URL.Path`, and their consumers do not parse it with url.Parse; out of scope).
- Existing tests whose expected conversation URI changes to path-only: `servicehandler/conversation_test.go` (every `hook.voipbin.net/...` expectation: 5 places), `servicehandler/error_paths_test.go` (~line 184 `hook.example.com/v1.0/conversation/line?...`), `cmd/hook-control/main_send_test.go` conversation case (`hook.example.test/` -> `/`; hook-control builds `http://<uri>` with `r.Host=<uri>`, so this also removes the doubled host in its URI). `api/v1.0/conversation/conversation_test.go` has no URI literal (checked, no change). conversation-manager tests use `https://hook.voipbin.net/...` inputs and stay valid (no change needed).
- New tests (written first). hook-manager `Test_Conversation_ReceivedURI` table sets `r.Host` directly, with paths `/v1.0/conversation/accounts/<id>` and `/v1.0/conversation/customers/<id>/line` (both index 4) and a query. Each case asserts (1) the exact ReceivedURI the mock request handler receives (path+query) and (2) `url.Parse(ReceivedURI)`: no error, Path equals the request path, query kept. Regression scenarios: (S1) parse-error group: `10.0.0.5:8080`, `[::1]:80`, `1hook:443`; (S2) silent mis-parse group: `hook.voipbin.net:443`, `hook.voipbin.net:abc`; (S3) plain `hook.voipbin.net` plus query kept. S1, S2, S3 are RED on current code. Empty Host is a GREEN characterization case (already path-only today), listed separately.
- Proxy-path test (real chain, not the mock service handler): `api/v1.0/conversation` router built with the real `servicehandler.NewServiceHandler(mockReqHandler)`, httptest request with `req.Host = "10.0.0.5:8080"` (X-Forwarded-* headers are a no-op for r.Host and are not relied on) and a query; asserts the `ConversationV1Hook` argument ReceivedURI is path-only. RED on current code.
- conversation-manager tests are GREEN before and after (compat evidence, not RED): `Hook`, `HookVerify`, `uriPath` with path-only inputs (with and without query, `accounts` and `customers/<id>/line` shapes) and one legacy `10.0.0.5:8080/...` case expecting the parse error (documents that an old hook-manager keeps today's behavior during rollout).
- RED procedure: write the new hook-manager tests first, run only them on unmodified code, save the failing output to the card (expected failing: S1, S2, S3 and the router test; passing: empty Host), then apply the one-line change.
- Comment in conversationhandler `Hook` (`"https://hook.voipbin.net/v1.0/..."`) is updated to the path-only form. Log impact: only the host disappears from the Debug log of `req`; the query (token) logging in hook-manager is pre-existing and unchanged (separate issue).
- Known limit (out of scope): account id is read by split index 4, so a RequestURI starting with `//` would shift it; the router only matches `/v1.0/conversation/...`, so it is unreachable in practice.
- docs: none required (no routing/config change).

## 4. Verify
RED first: the new hook-manager cases fail on current code (URI parse fails for host:port). Then full verification workflow in both services.
