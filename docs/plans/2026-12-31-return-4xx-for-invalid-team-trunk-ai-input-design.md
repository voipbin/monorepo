# Return 4xx for invalid team, trunk and AI input (VOIP-1919)

## 1. Problem

`POST`/`PUT /teams`, `POST /trunks` and `POST`/`PUT /ais` answer `500 INTERNAL` for input the caller can fix.

- The business handlers return plain errors. `listenerror.Response` maps every plain error to 500.
- `bin-api-manager` `AICreate`/`AIUpdate` replace every RAG lookup error with `ErrInternal`, so a `rag_id` that does not exist is also a 500.

## 2. Goals and non-goals

Goals: every case in section 3 answers with the listed status, a reason and a message that names the cause.

Non-goals:

- The `listenerror` default of 500 stays. Internal failures (database, direct-manager, billing, RAG lookup) stay 5xx.
- Requests that succeed today, and errors that already are 4xx, keep their status and reason.
- The order of the existing checks does not change, so a request with several mistakes reports the same one as before.
- No new validation rules, no feature flags. Length limits, a malformed `rag_id`, and the same problem in other APIs are not part of this change.

## 3. Behavior

### 3.1 `POST /teams`, `PUT /teams/{id}` (400, `bin-ai-manager`)

| Cause | Reason | Message |
|---|---|---|
| `members` is empty | `INVALID_TEAM_MEMBERS` | `members must not be empty.` |
| `start_member_id` missing or malformed | `INVALID_START_MEMBER_ID` | `start_member_id is required and must be a valid UUID.` |
| `start_member_id` is no member's id | `INVALID_START_MEMBER_ID` | `start_member_id <id> does not match the id of any member.` |
| member `id` missing or malformed | `INVALID_TEAM_MEMBER_ID` | `members[<index>].id is required and must be a valid UUID.` |
| member `id` used twice | `DUPLICATE_TEAM_MEMBER_ID` | `duplicate member id: <id>` |
| member `name` empty | `INVALID_TEAM_MEMBER_NAME` | `member name must not be empty for member <id>.` |
| member `ai_id` missing or malformed | `INVALID_TEAM_MEMBER_AI_ID` | `ai_id of member <id> is required and must be a valid UUID.` |
| `function_name` empty, reserved, or used twice in one member | `INVALID_TRANSITION_FUNCTION_NAME` | names the function (if any), the member and the rule |
| `next_member_id` missing, malformed or no member's id | `INVALID_NEXT_MEMBER_ID` | `next_member_id of transition "<function_name>" of member <id> must be a valid UUID that matches the id of a member.` |
| member uses an Insight AI | `INSIGHT_AI_NOT_ALLOWED` | `member <id> references ai <ai_id> of type "insight", which cannot be used as a team member.` |

`<index>` is the zero-based position in `members`.

`INVALID_START_MEMBER_ID` is the reason `bin-api-manager` already returns for a malformed value on `PUT`.

`bin-api-manager` turns a malformed UUID in `start_member_id` (on `POST`), member `id`, `ai_id` and `next_member_id` into the nil UUID. The messages therefore say "required and must be a valid UUID" and do not claim the value was empty. A member AI that does not exist, or belongs to another customer, stays 404.

On `PUT`, the request is validated together with the stored team, as today.

### 3.2 `POST /trunks` (`bin-registrar-manager`)

| Cause | Status | Reason | Message |
|---|---|---|---|
| resource limit reached | 429 | `RESOURCE_LIMIT_EXCEEDED` | `trunk resource limit exceeded for this customer` |
| `domain_name` missing or invalid | 400 | `INVALID_DOMAIN_NAME` | `invalid domain name. it must be 2 to 31 characters, start with a letter, and contain only letters, digits, "-" and ".".` |
| `domain_name` already used | 409 | `DOMAIN_NAME_ALREADY_EXISTS` | `the domain name is already in use.` |

Domain names are unique across customers. The 409 message carries nothing about the owner of the existing trunk, not even the name.

### 3.3 `POST /ais`, `PUT /ais/{id}`

| Cause | Status | Reason | Message |
|---|---|---|---|
| invalid `type` | 400 | `INVALID_AI_TYPE` | `invalid type: <value>. valid values: ...` |
| invalid `tts_type` | 400 | `INVALID_TTS_TYPE` | `invalid tts_type: <value>. valid values: ...` |
| invalid `stt_type` | 400 | `INVALID_STT_TYPE` | `invalid stt_type: <value>. valid values: ...` |
| `rag_id` does not exist | 404 | `RAG_NOT_FOUND` (from rag-manager) | `The RAG was not found.` |

A `rag_id` of another customer stays 403. Any other RAG lookup failure stays 500.

## 4. Documentation and API specification

- `team_tutorial.rst`: replace the two `500 INTERNAL` troubleshooting entries with the 400 reasons.
- `team_struct_team.rst`: the partial update hint names 400, not 500.
- `ai_struct_ai.rst`: add the new rows to the error table, including `403 PERMISSION_DENIED` for a `rag_id` of another customer.
- `restful_api_errors.rst`: add the team, trunk and AI reasons; `INVALID_START_MEMBER_ID` also applies to `POST`; `RAG_NOT_FOUND` also applies to `/ais`; list the trunk limit under the trunk reasons.
- OpenAPI: add 403 and 404 to `POST /ais` and `POST /teams`, 409 and 429 to `POST /trunks`, and regenerate.
- Rebuild the HTML of the changed RST files from a clean build directory and commit it with the sources.

## 5. Compatibility and risk

Only the status code and error body of rejected requests change. No stored data, schema or event changes. Callers that retried on 500 stop retrying invalid requests. The only caller of these create/update RPCs is `bin-api-manager`.

## 6. Verification criteria

1. Each row of 3.1, 3.2 and the three type rows of 3.3 has a test that checks the status, the reason and the message on the `listenhandler` response of the owning service, and fails before the change.
2. The `rag_id` row is decided in `bin-api-manager`, so its tests are on `AICreate`/`AIUpdate`: a missing RAG is 404 `RAG_NOT_FOUND` (fails before the change), another customer's RAG stays 403, any other lookup failure stays 5xx.
3. Message checks cover what the caller needs to fix the request: the index, id or function name, the list of valid values, the domain name rule, the "must be a valid UUID" wording, and that the 409 message holds no name, id or owner of the existing trunk.
4. Tests show that database, direct-manager and billing failures stay 5xx.
5. Existing tests of successful and already-4xx requests pass unchanged.
6. The RST changes of section 4 are present in the sources and in the HTML built from a clean directory, and the OpenAPI files hold the added responses with the generated code up to date.

## 7. Implementation

### 7.1 Code

Each plain error at a point of section 3 is replaced in place by a `cerrors` constructor. No check is added, moved or removed.

| File | Change |
|---|---|
| `bin-ai-manager/pkg/teamhandler/validation.go` | every `fmt.Errorf` becomes `cerrors.InvalidArgument` through one local constructor `errInvalidTeam(reason, format, args...)`; the member id loop also takes the index |
| `bin-ai-manager/pkg/teamhandler/handler.go` | only the Insight branch of `validateNoInsightMembers` changes (`INSIGHT_AI_NOT_ALLOWED`). The `AIGet` error and the customer mismatch keep their current wrapping (404 or 500). `Create` and `Update` keep `errors.Wrap`, which preserves the typed error |
| `bin-ai-manager/pkg/aihandler/chatbot.go` | `errInvalidAIType`, `errInvalidTTSType`, `errInvalidSTTType` next to `errInvalidVADConfig`, used by `Create` and `Update` |
| `bin-registrar-manager/pkg/trunkhandler/trunk.go` | `ResourceExhausted`, `InvalidArgument`, `AlreadyExists` at the three points; the wrapped billing and lookup errors stay as they are |
| `bin-api-manager/pkg/servicehandler/ai.go` | `AICreate` and `AIUpdate` use one helper `ragLookupError(err)`: a typed error with `StatusNotFound` is returned as it is, anything else stays `ErrInternal` |
| `bin-openapi-manager/openapi/paths/{ais,teams,trunks}/main.yaml` | responses of section 4 |

The `ai-control` command line tool validates `tts_type` and `stt_type` itself and is not changed.

### 7.2 Tests

- `bin-ai-manager/pkg/listenhandler/v1_invalid_input_test.go`: real `teamHandler` and `aiHandler` with mocked database and RPC, one table row per case of 3.1 and 3.3 for `POST` and `PUT`; checks status, reason and message of the response. Rows for internal failures (direct hash creation, team insert, member AI read, AI read on update) expect 500.
- `bin-registrar-manager/pkg/listenhandler/v1_trunks_invalid_input_test.go`: the same for 3.2, with billing, domain lookup and insert failures expecting 500.
- `bin-api-manager/pkg/servicehandler/ai_rag_error_test.go`: the `rag_id` cases of section 6, item 2.
- Existing tests that match an old message are updated: the team messages in `bin-ai-manager/pkg/teamhandler`, and the `already exists` checks in `bin-registrar-manager/pkg/trunkhandler/trunk_error_test.go` and `trunk_lookup_test.go`, which now match `already in use`. The `invalid type`, `invalid tts_type`, `invalid stt_type`, `invalid domain name` and `resource limit exceeded` texts stay in the new messages.

### 7.3 Generated files and documents

- `go generate` in `bin-openapi-manager` and `bin-api-manager`; the public bundle and `api.html` are built with the redocly version pinned in the CI configuration.
- HTML is built with the Sphinx and theme versions that produced the committed pages; only the pages of the changed sources, their `_sources` and `searchindex.js` are committed.
