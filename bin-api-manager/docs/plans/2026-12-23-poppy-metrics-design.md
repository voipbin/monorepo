# Poppy metrics design

## 1. Goal

Operators can see how much Personal Agent Protocol (Poppy) is used and spot unusual behavior:
text message codes and their limits, sign-in results and reasons, tokens (issue, refresh, reuse),
conversations and messages, domain check failures and open event streams.

## 2. Decisions

1. Each service registers its own Prometheus counters with the client library it already uses and
   serves them on its existing `/metrics` endpoint. No new storage, API, RPC, schema or setting.
2. Label values come only from a fixed list. Configuration ids, slugs, client ids, user ids and phone
   numbers are never labels. An empty value is `none`. Two values come from a client and are mapped to
   the list: `grant_type` and the `author` of a user message (section 3).
3. An event is counted once, where it is decided: a request result where the answer leaves the
   service, a state change after the successful write, a reuse when it is detected.
4. Numbers per configuration or per agent come from logs and the database (section 5), not from labels.

## 3. Metrics

### bin-api-manager (`api_manager_`)

| Metric | Type | Labels | Counted |
|---|---|---|---|
| `poppy_sms_send_total` | counter | `result`: `sent`, `refused_number`, `failed`, `limit_unavailable` | once per attempt to send a sign-in code, from the answer of the message service, whatever happens to the flow afterwards. `sent` means the message service accepted it, not that it was delivered. `limit_unavailable`: the limits could not be counted and nothing was sent |
| `poppy_sms_limit_total` | counter | `limit`: `resend`, `phone_hour`, `phone_day`, `address_hour`, `address_day`, `config_day`, `flow` | a send that a limit refused. `flow` is a request for one code more than a sign-in flow may send |
| `poppy_sign_in_page_total` | counter | `mode`: `direct`, `device`; `screen`; `error`; `note` | each sign-in page served, reloads included. `screen="error"` is a request that got no page: it failed before or while the page was rendered (not the 404 of an unknown slug) |
| `poppy_sign_in_flow_total` | counter | `mode` | each sign-in flow that was started |
| `poppy_sign_in_total` | counter | `mode`; `result`: `approved`, `declined`, `failed` | `approved` and `declined`: once per flow, when the service learns that the storage holds the decision and the sign-in flow records it (for a Device decline, when the storage accepts it). `failed`: each approval or decline the storage did not answer or refused for no known reason; the user can submit it again |
| `poppy_token_total` | counter | `grant_type`: `authorization_code`, `device_code`, `refresh_token`, `other`; `result`: `issued`, an OAuth error code, `error` | each answer of the token endpoint that passed the limit per client address. A refresh is `grant_type="refresh_token"`. The device code grant type URN is `device_code`. A request refused before its form was read (the configuration could not be read, a malformed form) is `other` |
| `poppy_device_authorization_total` | counter | `result`: `issued`, `rate_limited`, an OAuth error code, `error` | each answer of the device authorization endpoint that passed the limit per client address. `rate_limited` is the limit per agent or per configuration |
| `poppy_request_auth_total` | counter | `result`: `ok`, a protocol error code, `busy`, `error` | the check of the agent of each conversation endpoint request |
| `poppy_event_streams_open` | gauge | none | event streams open in the process |
| `poppy_event_stream_rejected_total` | counter | `reason`: `limit`, `stopping` | requests for a stream that got no stream |

The 404 of a slug that is not served is not counted by any of these.

A request that the limit per client address refuses does not reach the endpoints. It is counted by
the existing `api_manager_rate_limit_rejected_total`, whose `tier` label covers a group of routes, not
a single endpoint. The same applies to the sign-in pages.

A Direct decline is recorded in the sign-in flow only and is counted when that write succeeds. A
Device decline is counted when the storage accepts it; if the storage records it without answering,
it is not counted.

`note="try_again"` marks a page after a step that got no answer: an approval, a decline or the resend
of a code. When the service has to look up an earlier approval and the lookup gets no answer, the page is
`screen="code"` with `note="try_again"` after the code was submitted again, and `screen="try_again"`
after a decline. `poppy_sign_in_total{result="failed"}` counts the approvals and declines among them.

A Device approval that the storage recorded without answering is counted `approved` only if the user
submits again and the service finds the recorded approval.

### bin-poppy-manager (`poppy_manager_`)

These two counters were in bin-webchat-manager (`webchat_manager_`) until Poppy moved to its own service.

| Metric | Type | Labels | Counted |
|---|---|---|---|
| `poppy_token_reuse_total` | counter | `item`: `authorization_code`, `device_code`, `refresh_token` | each time a used single use item is presented again and treated as reuse, counted when it is detected, also if the revocation then fails. A repeated rotation that is answered with the same successor (within the repeat window, successor stored and unused) is not a reuse. This is the number of detections, not of grants |
| `poppy_domain_check_total` | counter | `result`: `verified`, `failed`, `unverified`, `error` | each domain check that ran, also when a change of the configuration discards its result. Every replica runs the periodic check |

### bin-conversation-manager (`conversation_manager_`)

| Metric | Type | Labels | Counted |
|---|---|---|---|
| `poppy_conversation_total` | counter | `kind`: `main`, `direct` | a conversation that was created. A repeated request is not counted |
| `poppy_message_total` | counter | `role`: `user`, `company`; `author`: `agent`, `human` | a message event that was stored, also a message that runs no flow. A repeated request is not counted. For `role="user"` the author is what the personal agent says; no author is `agent` |

The series of `poppy_token_reuse_total`, `poppy_domain_check_total`, `poppy_sms_send_total` and
`poppy_sms_limit_total` exist with value 0 from the start, so that an alert sees the first increase.

## 4. Why these places

- Sign-in pages have many refusal and failure paths. All of them return a page to one function, which
  renders it, so counting there covers every path. The `note` label tells an approval or a decline
  that the storage did not answer apart from a normal page.
- The token endpoint refuses requests in the route (configuration without sign-in, malformed form) and
  in the service handler. The route sees every answer of the endpoint.
- A reused code or refresh token looks like any other `invalid_grant` outside bin-poppy-manager, so
  the reuse is counted there.

## 5. Per configuration and per agent

| Question | Source |
|---|---|
| approvals | table `poppy_grants` (`poppy_id`, `client_id`, `tm_create`); rows are removed one day after a grant ends |
| conversations and messages | tables `conversation_poppy_conversations` (`poppy_id`, `client_id`) and `conversation_poppy_events` (`type = 'message'`) |
| text messages and limits | a new bin-api-manager log of each send result and each refusal by a limit, with `poppy_id` and `client_id`; no phone number, no code |
| sign-in success rate | overall: `poppy_sign_in_total{result="approved"}` over `poppy_sign_in_flow_total`. Per configuration or agent: a new log "Started a sign-in flow." and the existing log "The sign-in was approved." (which gets `client_id`), both with `poppy_id` and `client_id`. It counts flows, not users: a reload of the authorization page starts a new flow |
| token refusals | the existing log of a refused token request (`slug`, error) |
| domain checks that fail | column `poppy_poppies.domain_status` |

The number of open event streams is only available per process.

## 6. Affected services

- bin-api-manager: metrics, logs, `docs/operations.md`.
- bin-poppy-manager: two counters, `docs/operations.md`.
- bin-conversation-manager: two counters, `docs/operations.md`.

No public HTTP contract, database schema, RPC or setting changes. The change needs no order of
deployment between the services.

## 7. Verification

Unit tests read each counter before and after the path that increases it, and check that the gauge of
open streams returns to its value after a stream ends. No test sends a text message: the message
service is a mock.
