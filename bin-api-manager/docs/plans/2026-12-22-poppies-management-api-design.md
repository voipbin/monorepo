# bin-api-manager: `/poppies` management API

Status: DRAFT
Date: 2026-12-22
Ticket: VOIP-1818

This change adds the customer-facing management API of the Poppy (Personal Agent Protocol) configuration resource: `GET/POST /poppies` and `GET/PUT/DELETE /poppies/{id}`. The stored resource and its internal RPC already exist in bin-webchat-manager and bin-common-handler `requesthandler` (`WebchatV1Poppy*`). Public routes (discovery, conversation endpoints), document generation, and domain verification are separate changes.

## 1. Ticket review (analysis)

Premises re-verified on origin/main d42fbceb0 (after `git fetch`).

| Claim | Result |
|---|---|
| The RPC this API calls is on main | Confirmed: `bin-common-handler/pkg/requesthandler/webchat_poppy.go` has `WebchatV1PoppyCreate/Get/GetBySlug/List/Update/Delete`; the mock is regenerated; `bin-webchat-manager/pkg/listenhandler/v1_poppies.go` serves them |
| No `/poppies` route, schema or servicehandler exists | Confirmed: `git grep -il poppy -- . ':!bin-webchat-manager'` returns only `bin-common-handler/pkg/requesthandler/{main.go,mock_main.go,webchat_poppy.go,webchat_poppy_test.go}` (the RPC client, its interface and mock) and `docs/workflows/service-owned-migrations.md`; nothing in `bin-api-manager` or `bin-openapi-manager`. The open PRs that mention poppy touch only `bin-flow-manager` and `bin-message-manager` |
| `webchat_widgets` is the pattern to follow | Confirmed for routes, permission (`PermissionCustomerAdmin\|PermissionCustomerManager`), direct-identity rejection (`ErrDirectAccessNotSupported`), `WebhookMessage` conversion, list pagination, flow ownership checks. Not followed for ownership resolution (see 2.4) |
| "PUT replaces the whole resource unless the resource says otherwise" | The widget PUT replaces everything except `run_message_flow_after_session_flow`. The poppy RPC PUT replaces the descriptive fields and keeps `status` and `blocked_client_ids` when omitted (pointer fields in `V1DataPoppiesIDPut`). The API follows the RPC; see 2.3 |
| The RPC checks ownership | Confirmed and different from the widget RPC: every id-based poppy RPC takes `customer_id` and reports another customer's or a deleted poppy as not found. The widget RPC does not check the customer, and the widget servicehandler resolves the owner first. See 2.4 |
| `Poppy` has an external response type | Wrong: `models/poppy` has no `WebhookMessage` (the design of the resource deferred it to this change). This change adds `bin-webchat-manager/models/poppy/webhook.go` |
| Enum values `poppy` can be added to `ConversationManagerConversationType` (`openapi.yaml:5014-5031`, values 5018-5024, `x-enum-varnames` 5025-5031) and `ConversationManagerMessageReferenceType` (`5182-5199`, values 5186-5192, varnames 5193-5199) | Confirmed: each enum has a values list and a matching `x-enum-varnames` list, and both lists get the new entry (`ConversationManagerConversationTypePoppy`, `ConversationManagerMessageReferenceTypePoppy`). Nothing emits the value yet: `conversation.Type` and `message.ReferenceType` in bin-conversation-manager have `TypeWebchat` and `ReferenceTypeWebchat` but no poppy constant (`conversation.go:81-87`, `message.go:128-134`); a later change adds them. This change only declares the value in the public contract, so no response of this API contains it. `webchat` is absent from both enums today (an existing gap); it is not added here because it is outside this change and the declared contract of a new value must not widen an unrelated one |
| Other consumers of the changed contract | The two enums are consumed only through generated Go constants; `git grep` for the generated constant names outside the `gens` directories returns no hit, so adding a value breaks no Go consumer. `/poppies` is a new path: no route table, scope list or rate-limit list in api-manager names `webchat_widgets` outside the generated server, the handler files and tests. The widget-related consumers are the direct-token ones (`lib/middleware/direct_resource_scope.go`, `pkg/servicehandler/boot.go:26,102-108`, `ResourceTypeWebchatWidget`): a direct token is bound to one resource type and id (an aicall or a webchat session), a poppy is not a direct resource type, and `/poppies` rejects direct identities in the servicehandler, so no entry is needed |

Not refuted: all other premises. Open points are decided in section 2.

Impact scope. Search: `webchat_widgets|WebchatWidget|session_flow_id` and `poppy|poppies` over `bin-api-manager`, `bin-openapi-manager` and `bin-common-handler` on origin/main. Result: the change is new files in `bin-api-manager` (servicehandler, server, docsdev), `bin-openapi-manager` (paths) and one in `bin-webchat-manager/models/poppy` (with the matching `docs/domain.md` entry of that service, which its docs-sync rule requires), plus additive edits to existing files: `openapi.yaml` (schemas, two path entries, two enum values), the `ServiceHandler` interface and its mock, the docsdev index, and regenerated files (`gens`, built HTML). No existing signature or value changes.

The conversation type table of `docsdev/source/conversation_overview.rst` lists the values that responses can carry. It is not changed here: no response emits `poppy` until the conversation change adds the constant, and that change owns the table.

## 2. Design (public contract)

### 2.1 Routes and access

| Method and path | Meaning | Success |
|---|---|---|
| `GET /poppies` | list the caller's poppies (`page_size` max 100 default 100, `page_token`), newest first, deleted ones excluded | 200, `CommonPagination` envelope with `result` |
| `POST /poppies` | create | 200 with the resource (same status code as every other create in this API) |
| `GET /poppies/{id}` | get | 200 |
| `PUT /poppies/{id}` | update (2.3) | 200 with the updated resource |
| `DELETE /poppies/{id}` | soft delete | 200 with the deleted resource (carries `tm_delete`) |

Access: customer admin or customer manager (`PermissionCustomerAdmin|PermissionCustomerManager`), the same axis as `/webchat_widgets`. A direct (anonymous, hash-based) identity is refused with 403: on `/poppies/{id}` by the direct-scope middleware (`DIRECT_SCOPE_VIOLATION`, `lib/middleware/direct_resource_scope.go`, the path id can never equal the token's bound resource), on `GET/POST /poppies` (no path parameter, the middleware passes them on) by the servicehandler (`DIRECT_ACCESS_NOT_SUPPORTED`). The server tests exercise the servicehandler refusal; the middleware refusal needs no new entry because it keys on the route shape. No `/service_agents/poppies` route is added. Tag `Poppy` in OpenAPI (own tag, so the reference groups the resource apart from webchat).

### 2.2 Resource (external response, `WebhookMessage`)

```
id, customer_id            uuid strings
name                       string
slug                       string, fixed at creation, globally unique, never reused (becomes part of the issuer URL)
status                     active | inactive
organization_name          string
agent_description          string
domains                    []string, lowercase host names, never null
session_flow_id            uuid string, nil uuid = none
message_flow_id            uuid string, nil uuid = none
domain_status              unverified | verified | failed   (read only)
tm_domain_check            time (`omitempty` as in the stored model), omitted when never checked (read only)
blocked_client_ids         []string, never null
tm_create, tm_update, tm_delete
```

`domain_status` and `tm_domain_check` are written by a later change and cannot be set through this API. The response type is a new `WebhookMessage` in `bin-webchat-manager/models/poppy/webhook.go` built by `ConvertWebhookMessage()`, as for every other resource; nothing internal is hidden because the stored model holds no internal-only field, and the conversion is the single place that decides what is exposed.

### 2.3 Request bodies and PUT semantics

POST body: `name` (required), `slug` (required), `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id` (all optional).

PUT body: `name` (required), `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id`, `status`, `blocked_client_ids`.

Decision: PUT replaces the descriptive fields as a whole and keeps the two control fields when omitted. This is the semantics of the stored resource and of the RPC the API calls, and it is the widget rule applied to the fields that a settings screen edits. Concretely:

* `name`, `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id`: replaced. An omitted field is cleared (empty string, empty list, nil uuid); `name` is required and may not end up empty.
* `status` and `blocked_client_ids`: an omitted field keeps the stored value, so a client that edits the descriptive fields cannot reactivate, deactivate or unblock by accident. `blocked_client_ids: []` clears the list; `status` accepts `active` or `inactive`.
* Changing `domains` (as a set) resets `domain_status` to `unverified` and clears `tm_domain_check` (done in the stored resource, not here).
* `slug` is immutable. A PUT body that contains a `slug` key (any case, any value, including `null`) is rejected with 400, `SLUG_NOT_CHANGEABLE`, instead of being ignored silently. The generated body type has no slug field, so the API layer reads the raw body to see the key.
* `customer_id` is not a body field; the owner is always the caller's customer.
* Null and malformed values: a JSON `null` for `status` or `blocked_client_ids` is the same as omitting it (the stored value is kept); `domains: null` clears the list. A `session_flow_id` or `message_flow_id` that is not a valid UUID string, including the empty string, is rejected with 400 `INVALID_FLOW_ID` (POST and PUT). It is never turned into the nil UUID, because on PUT that would silently clear the stored flow. The nil UUID string is accepted and means "no flow". A JSON `null` for either flow id is the same as omitting it: on PUT it clears the stored flow, on POST it means no flow (the generated type cannot tell them apart, and the rule is the same as for every other omitted descriptive field).
* Read-only and unknown keys: `id`, `customer_id`, `domain_status`, `tm_domain_check`, `tm_*` and any unknown key in a body are ignored, as everywhere in this API; the response shows the stored values. `slug` is the one key that is rejected, because it is a writable field on POST and a caller can reasonably expect to rename with PUT.
* Order of checks on PUT: the body is read once (`c.GetRawData`), decoded into a `map[string]json.RawMessage`, its keys are checked for `slug` (case-insensitive), then the same bytes are decoded into the request type. `INVALID_JSON_BODY` is reported for an empty body, a body that is not a JSON object (`[]`, a string, a number) and for the body `null` (a nil map after decoding, treated as not an object). Tests cover `slug`, `Slug`, `SLUG`, `"slug": null`, `null`, `[]` and the empty body.
* A POST whose `slug` is the slug of a deleted poppy is `409 POPPY_SLUG_ALREADY_EXISTS` too: the uniqueness covers deleted rows, so a slug is never handed to another configuration.

### 2.4 Ownership and permission

Every id-based call passes the caller's `customer_id` to the RPC, which reports another customer's poppy, a deleted poppy and a missing poppy identically as 404. The API therefore never reveals that an id exists in another customer. The widget code resolves the owner first and then compares; that pattern lets a project super admin act across customers, but the poppy RPC is customer-scoped by design, so a super admin who wants to manage a customer's poppy acts with that customer's identity. The servicehandler still runs `hasPermission(a, a.CustomerID, admin|manager)` first, so a caller without the role gets 403 before any RPC.

Defense in depth: the servicehandler does not rely on the stored resource alone to isolate tenants. Update and Delete first read the poppy with the customer-scoped RPC (`WebchatV1PoppyGet(ctx, a.CustomerID, id)`) and check that it belongs to the caller's customer and is not deleted; otherwise `RESOURCE_NOT_FOUND` is returned and no changing RPC is sent. Get applies the same two checks to the record it returns (redundant with the RPC on purpose). No check is made on the result of a changing RPC: it would run after the change and could not prevent it (and the record returned by Delete carries `tm_delete` by design). The change RPCs are customer-scoped as well, so the pre-read is a second line, not the only one. The pre-read costs one extra RPC per change, the same as the widget handlers. Tests use an RPC double that returns another customer's poppy and a double that returns a deleted poppy, and assert that no changing RPC was called. A project super admin is covered too: the permission check passes, the RPC is still scoped to the caller's own customer, so another customer's poppy is `RESOURCE_NOT_FOUND`.

Order of checks (servicehandler): direct identity, role (`admin|manager` of the caller's customer), pre-read (Update and Delete), flow ownership (POST and PUT, `session_flow_id` first), then the changing RPC. So an unknown poppy with a foreign flow is 404, a caller without the role is 403 before anything is read, and a foreign flow never reaches the stored resource. The server layer runs before the servicehandler and, like the widget handlers, checks in this order: path id, then body, then calls the servicehandler: a nil path id (`INVALID_ID`; a path id that is not a UUID at all never reaches the handler, the generated wrapper rejects it with 400 `INVALID_REQUEST_PARAMETER`), a body that does not decode, including a field of the wrong JSON type such as `"domains": "a"` (`INVALID_JSON_BODY`), `SLUG_NOT_CHANGEABLE` and `INVALID_FLOW_ID` can therefore be returned to a caller who would also lack the role. These are syntax level errors that reveal nothing about stored data, and the order is the one the widget API already has.

Flow references: a non-nil `session_flow_id` or `message_flow_id` must belong to the caller's customer (checked per field, as for widgets), otherwise 403; an unknown flow is 404. Without this a customer could start another customer's flow through a poppy. Unlike the poppy ids, this lets a caller tell whether a flow id exists in another customer (403) or nowhere (404); that is the existing behavior of widgets and every other flow reference in this API, and it is kept on purpose so the same flow id answers the same way everywhere.

### 2.5 Errors

Typed errors of the stored resource pass through unchanged (the translation layer returns a typed error as is): invalid name, slug, reserved slug, organization name, agent description, domains, status, blocked client ids or page token are 400 with their `POPPY_*` reasons (`POPPY_NAME_INVALID`, `POPPY_SLUG_INVALID`, `POPPY_SLUG_RESERVED`, `POPPY_ORGANIZATION_NAME_INVALID`, `POPPY_AGENT_DESCRIPTION_INVALID`, `POPPY_DOMAINS_INVALID`, `POPPY_STATUS_INVALID`, `POPPY_BLOCKED_CLIENT_IDS_INVALID`, `POPPY_PAGE_TOKEN_INVALID`); a duplicate slug is 409 `POPPY_SLUG_ALREADY_EXISTS`. `POPPY_CUSTOMER_REQUIRED` cannot occur: the caller's customer id is always set by authentication. API layer errors: `INVALID_REQUEST_PARAMETER` (400, malformed path id or query parameter, produced by the generated wrapper), `INVALID_ID` (400, nil path id), `INVALID_FLOW_ID` (400), `INVALID_JSON_BODY` (400), `SLUG_NOT_CHANGEABLE` (400), `AUTHENTICATION_REQUIRED` (401), `PERMISSION_DENIED` (403), `DIRECT_ACCESS_NOT_SUPPORTED` (403), `RESOURCE_NOT_FOUND` (404). For a direct identity the order is different: the middleware refuses a `/poppies/{id}` request before the generated wrapper, so even a malformed id is 403 `DIRECT_SCOPE_VIOLATION` there. A `page_size` outside 1..100 is corrected to 100 without an error (same as the widget list). Validation of the body fields by the stored resource happens after the pre-read, so for PUT an unknown poppy is 404 even when the body is also invalid.

### 2.6 OpenAPI

* Files: schemas `WebchatManagerPoppy`, `WebchatManagerPoppyStatus`, `WebchatManagerPoppyDomainStatus` (prefix of the owning service, as for widgets); paths files `openapi/paths/poppies/main.yaml` and `id.yaml`; two path entries; the value `poppy` and its varname in the two conversation enums; a `Poppy` entry in the top-level `tags:` list (name, description, `externalDocs` link to the new docs page) in the form of the existing entries such as `Conversation` and `Team`. The widget tag `Webchat` has no entry in that list today; that is left as is.
* Response schema: the `WebhookMessage` field set of 2.2. Required: `id`, `customer_id`, `name`, `slug`, `status`, `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id`, `domain_status`, `blocked_client_ids` (always present in responses). The timestamps are not required (omitted when unset).
* Arrays: `domains` and `blocked_client_ids` are required and may be empty, so they carry no `minItems`. This is an explicit exception to the "minItems: 1 on required arrays" rule of the OpenAPI guide and is stated in their descriptions.
* Uuid fields use `format: uuid` with `x-go-type: string`, and timestamps (`tm_domain_check`, `tm_create`, `tm_update`, `tm_delete`) use `format: date-time` with `x-go-type: string`, as in the widget schema. The generated server does not validate the format, which is why the server code parses the flow ids (`INVALID_FLOW_ID`) and refuses the nil path id (`INVALID_ID`) itself; a path id that is not a UUID is rejected by the generated wrapper before the handler (400 `INVALID_REQUEST_PARAMETER`). Id descriptions name the source endpoint: `id` and the path parameter from `POST /poppies` or `GET /poppies`; `customer_id` from `GET /customers`; flow ids from `POST /flows` or `GET /flows`. Every leaf has a realistic example.
* Responses per operation, with the shared `components/responses` entries: `GET /poppies` 200, 400 (page token), 401, 403, 500. `POST /poppies` 200, 400, 401, 403 (permission, or a flow of another customer), 404 (unknown flow), 409, 500. `GET` and `DELETE /poppies/{id}` 200, 400, 401, 403, 404, 500. `PUT /poppies/{id}` 200, 400, 401, 403 (permission, or a flow of another customer), 404 (poppy or flow), 500 (no 409: the slug cannot change).
* Descriptions: the POST and PUT bodies name the required fields (`name`, and `slug` on POST only); the PUT description states the replace and keep rules and that `slug` is not accepted; the `null` rules of 2.3 are repeated in the field descriptions.

### 2.7 Documentation (docsdev)

New pages `poppy.rst` (landing, API reference link), `poppy_overview.rst` (what Poppy is, the domain model, a usage flow from creating a configuration to publishing, limits) and `poppy_struct_poppy.rst` (the resource and its status values), registered in the index under Messaging. The overview states that a project super admin acts on a customer's poppies only with that customer's own identity (another customer's poppy is reported as not found), that the customer publishes two documents on their own domain (the agent discovery document and the protected-resource metadata) and that a self-hosted deployment works only when its API host is reachable on public TLS port 443. Generation of those two documents, the download API and the public routes are described by the changes that add them. Built HTML is rebuilt from a clean state and committed with the sources.

### 2.8 Not in this change

Public routes, document generation and download, domain verification job, sending number, scopes, daily limit, signing key, conversation handling, any on/off flag, a `/service_agents` surface, square-admin screens.

### 2.9 Alternatives rejected

* PUT with full replacement of `status` and `blocked_client_ids` (widget-style): a settings screen that edits the descriptive fields would unblock clients and reactivate a deactivated configuration when it omits them; rejected.
* Resolve the owner first with a customer-less read, then compare (widget style): the poppy RPC takes the customer on every id-based call and returns 404 for a poppy of another customer, so a customer-less read does not exist and adding one is outside this change; the customer-scoped pre-read of 2.4 gives the same protection without it.
* Silently ignoring `slug` in PUT: the caller believes the slug changed; rejected in favor of an explicit 400.

## 3. Detailed design

### 3.1 Files

| Area | File | Change |
|---|---|---|
| bin-webchat-manager | `models/poppy/webhook.go`, `webhook_test.go` | new `WebhookMessage` and `ConvertWebhookMessage()` (2.2) |
| bin-webchat-manager | `docs/domain.md` | one sentence naming the external response type (service docs sync) |
| bin-openapi-manager | `openapi/openapi.yaml` | `Poppy` tag, three schemas, two path entries, two enum values and varnames |
| bin-openapi-manager | `openapi/paths/poppies/main.yaml`, `id.yaml` | new |
| bin-openapi-manager | `gens/models/gen.go` | regenerated |
| bin-api-manager | `pkg/servicehandler/webchat_poppy.go`, `webchat_poppy_test.go` | new |
| bin-api-manager | `pkg/servicehandler/main.go`, `mock_main.go` | five interface methods; mock regenerated |
| bin-api-manager | `server/poppies.go`, `poppies_test.go` | new handlers and tests |
| bin-api-manager | `gens/openapi_server/gen.go`, `gens/openapi_redoc/*` | regenerated |
| bin-api-manager | `docsdev/source/poppy.rst`, `poppy_overview.rst`, `poppy_struct_poppy.rst`, `index.rst`, `docsdev/build/` | new pages, index entry, rebuilt HTML |
| bin-api-manager | `docs/plans/2026-12-22-poppies-management-api-design.md` | this document |

`go mod tidy` may touch `go.mod` and `go.sum` of the services built (committed if it does). `docs/routing.md` of bin-api-manager is the hand-written route table; it has no webchat rows today, so no `/poppies` row is added here (adding both belongs to a documentation change of its own). No other file changes. No new environment variable, no new route group or middleware, no new RPC, no migration.

### 3.2 `models/poppy/webhook.go`

```go
type WebhookMessage struct {
    commonidentity.Identity
    Name, Slug string
    Status Status
    OrganizationName, AgentDescription string
    Domains []string            // non-nil
    SessionFlowID, MessageFlowID string
    DomainStatus DomainStatus
    TMDomainCheck *time.Time    // omitempty
    BlockedClientIDs []string   // non-nil
    TMCreate, TMUpdate, TMDelete *time.Time // omitempty
}
func (h *Poppy) ConvertWebhookMessage() *WebhookMessage
```

json tags equal the stored model's tags (2.2). `ConvertWebhookMessage` copies the lists and turns a nil list into an empty one, so the response never carries `null` even if a caller builds a `Poppy` by hand; the flow ids are `String()` of the uuid (nil uuid string for none), as in the widget. The test is table driven: a full record, a record with nil lists, the nil `TMDomainCheck`, and a JSON marshal check of field names.

### 3.3 servicehandler (`webchat_poppy.go`)

Interface (all with `a *auth.AuthIdentity`, results are `*wcpoppy.WebhookMessage`):

```go
WebchatPoppyGet(ctx, a, id uuid.UUID)
WebchatPoppyList(ctx, a, size uint64, token string) ([]*wcpoppy.WebhookMessage, error)
WebchatPoppyCreate(ctx, a, name, slug, organizationName, agentDescription string, domains []string, sessionFlowID, messageFlowID uuid.UUID)
WebchatPoppyUpdate(ctx, a, id uuid.UUID, name, organizationName, agentDescription string, domains []string, sessionFlowID, messageFlowID uuid.UUID, status *wcpoppy.Status, blockedClientIDs *[]string)
WebchatPoppyDelete(ctx, a, id uuid.UUID)
```

Private helpers:

* `poppyGet(ctx, customerID, id)`: `reqHandler.WebchatV1PoppyGet(ctx, customerID, id)`; a returned record whose `CustomerID != customerID` or with `TMDelete != nil` becomes `serviceerrors.ErrNotFound`; RPC errors are returned unchanged (404 sentinel, typed errors).
* `poppyCheckFlows(ctx, customerID, sessionFlowID, messageFlowID)`: for each non-nil id (session first) `flowGet`, then `f.CustomerID != customerID` is `ErrPermissionDenied`.

Flows of every method, in the order of 2.4:

* Get: direct refused; role check on `a.CustomerID`; `poppyGet`; convert.
* List: direct refused; role check; token defaults to the current time (`utilHandler.TimeGetCurTime`); filters `customer_id = a.CustomerID`, `deleted = false`; each item converted; the result is a non-nil slice.
* Create: direct refused; role check; `poppyCheckFlows(a.CustomerID, ...)`; `WebchatV1PoppyCreate(ctx, a.CustomerID, ...)`; convert.
* Update: direct refused; role check; `poppyGet`; `poppyCheckFlows(a.CustomerID, ...)`; `WebchatV1PoppyUpdate(ctx, a.CustomerID, id, ...)`; convert. The owner for the flow comparison is `a.CustomerID`, equal to the poppy's owner after the pre-read.
* Delete: direct refused; role check; `poppyGet`; `WebchatV1PoppyDelete(ctx, a.CustomerID, id)`; convert.

The role check is `hasPermission(ctx, a, a.CustomerID, PermissionCustomerAdmin|PermissionCustomerManager)`; failing it is `ErrPermissionDenied`.

### 3.4 server (`poppies.go`)

Handlers `GetPoppies`, `PostPoppies`, `GetPoppiesId`, `PutPoppiesId`, `DeletePoppiesId` (names fixed by the generator and checked after generation). Common steps as in the widget handlers: `getAuthIdentity` or 401, id parse (nil is `INVALID_ID`), page size clamp 1..100 default 100, `nextToken` from the last item's `TMCreate` in the layout `2006-01-02T15:04:05.000000Z`, list response through `GenerateListResponse`, create, get, update and delete answer 200 with the resource.

Two helpers in the same file:

* `decodeBody(c, dst, rejectSlug bool) *cerrors.VoipbinError`: `c.GetRawData()`; `json.Unmarshal` into `map[string]json.RawMessage` (an error, or a nil map after the body `null`, is `INVALID_JSON_BODY`); when `rejectSlug`, any key with `strings.EqualFold(k, "slug")` is `SLUG_NOT_CHANGEABLE`; then `json.Unmarshal` of the same bytes into `dst` (error is `INVALID_JSON_BODY`). POST uses it with `rejectSlug=false`, PUT with `true`.
* `parseFlowID(v *string) (uuid.UUID, *cerrors.VoipbinError)`: nil is `uuid.Nil`; otherwise `uuid.FromString`, an error (including the empty string) is `INVALID_FLOW_ID`.

The body types are the generated `PostPoppiesJSONBody` and `PutPoppiesIdJSONBody`. For PUT, `status` is converted with a type conversion to `wcpoppy.Status` and left to the stored resource to validate (`POPPY_STATUS_INVALID`); an omitted or null `status` is a nil pointer, an omitted or null `blocked_client_ids` is a nil pointer to the slice, and an empty array is a non-nil pointer to an empty slice. Because a decoded `[]string` cannot tell "omitted" from "null" apart from the pointer, the generated field is a `*[]string` (the schema property is not `nullable`; the generator makes optional array properties pointers). If the generated type differs, the design is updated before the code is.

### 3.5 Tests

servicehandler (`webchat_poppy_test.go`, gomock `mc`, table driven, names `Test_*`):

* every method: direct identity refused with no RPC; caller without the role refused with no RPC.
* Get: success (conversion, nil lists become empty), RPC 404, another customer's record from an RPC double, deleted record from an RPC double.
* List: filters and the default token, empty result is an empty slice, RPC error.
* Create: success, flow of another customer (403, no create RPC), unknown flow (404), nil flows skipped, typed error pass-through.
* Update: success with all arguments forwarded (including the nil status and blocked list), pre-read 404 and no update RPC, pre-read returns another customer's record, deleted record, foreign `session_flow_id` and foreign `message_flow_id` each refused, order test (unknown poppy plus foreign flow is 404 and the flow is not read), project super admin of another customer gets 404.
* Delete: success returns the record that carries `tm_delete`, pre-read failures, RPC error.

server (`poppies_test.go`, gin test router with the mock service handler, as in the widget server tests):

* a PUT body that also carries `id`, `customer_id`, `domain_status`, `tm_domain_check` and an unknown key is accepted and those keys are not forwarded; a service error on PUT (RPC failure) is passed on; the flow check order (`session_flow_id` before `message_flow_id`) is covered in the servicehandler tests.

* routes and status codes for the five operations; 401 without identity; list pagination (`next_page_token` from the last `tm_create`, clamp of `page_size`, empty list is `[]`).
* body errors: malformed JSON, empty body, `null`, `[]`, wrong field type, wrong flow id (`""`, `"x"`) on POST and PUT, `null` flow ids forwarded as nil UUID, `slug` in PUT in the variants `slug`, `Slug`, `SLUG` and `null` (400 and no service call), nil id.
* PUT forwards: omitted and `null` status and blocked ids as nil pointers (values kept); `[]` as a non-nil empty pointer; `domains: null` as an empty list; omitted and `null` flow ids as the nil UUID (flow cleared); the nil UUID string accepted as no flow, on POST and PUT.
* service errors map to HTTP: permission 403, not found 404, typed `POPPY_SLUG_ALREADY_EXISTS` 409, typed invalid argument 400, `ErrDirectAccessNotSupported` 403.
* an ownership case at the HTTP level: the service double answers `ErrNotFound` for an id of another customer and the response is 404 `RESOURCE_NOT_FOUND`.

webchat-manager `models/poppy`: the webhook test of 3.2.

Red-first: each test is written before its implementation and run to fail; the missing-guard cases (foreign record, deleted record, foreign flow, slug key, wrong flow id) are mutation checked by removing the guard in a scratch copy and seeing the test fail.

### 3.6 Documentation pages

* `poppy.rst`: title, one paragraph, API reference link (`#tag/Poppy`), toctree of the two pages below; added to `index.rst` under Messaging after `webchat`.
* `poppy_overview.rst`: AI-context note block (complexity, cost: none for configuration, async: none) as in the webchat page; what the resource is; the fields a customer sets; a usage flow with example `curl` calls (create, get, update with the replace and keep rules, delete) using fake ids and a documentation domain; slug rules; domain rules; the two documents the customer publishes on their own domain and that a self-hosted deployment needs its API host on public TLS port 443; the super admin note; the not-yet-available parts are not described.
* `poppy_struct_poppy.rst`: the resource JSON, the field list, and the status and domain status tables. The error reasons are listed in `poppy_overview.rst`.
* Rules for the text: no internal host or address, no mention of other products, "opensource" as one word, English, no dashes of the em or en kind.

### 3.7 Generation, verification and merge order

Order matters because the verification workflow runs `go generate ./...`, whose unpinned redoc lines rewrite `gens/openapi_redoc/*`. The steps are:

1. Add `models/poppy/webhook.go` and the `ServiceHandler` interface methods first (the mock is generated from the interface and the schemas refer to the response type), edit the OpenAPI sources, then `go generate ./...` in `bin-openapi-manager`, then in `bin-api-manager` (server types, the `mockgen` servicehandler mock, and the unpinned redoc lines). A generated file is never edited by hand.
2. Full verification workflow (`go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run`) in `bin-api-manager`, `bin-openapi-manager` and `bin-webchat-manager`; `go build ./...` of every service that imports `bin-openapi-manager` (the enum values add constants only). `go.mod` and `go.sum` changes are kept.
3. Final redoc step, always after the last `go generate` of step 2: `cd bin-api-manager/openapi/config_redoc && npx @redocly/cli@2.76.0 bundle --force ../../../bin-openapi-manager/openapi/openapi.yaml --output ../../gens/openapi_redoc/openapi.json`, where the bundle command of the CI job `bin-openapi-manager-validate` (`.circleci/config_work.yml`) writes to a scratch path first and is compared with `cmp` against the committed `gens/openapi_redoc/openapi.json`; the committed file is then replaced with that bundle. A comparison against a bundle written to the committed path itself would compare the file with itself and prove nothing; as a baseline, the same command run on an unchanged main must reproduce the committed file on this workstation. If a `go generate` runs again later, this step runs again. If `npx` is missing, the pinned package cannot be fetched or the comparison fails, the change is not ready (a silent skip would fail CI). `api.html` comes from the unpinned line, CI does not compare it, and it is a single-line file whose diff cannot be reviewed; the regenerated file is committed as generated.
4. Repository gates: `git add` the new files first (`scripts/check-structure-conventions.sh` reads `git ls-files`), `git fetch origin main` first (`scripts/check-test-conventions.sh` compares with `origin/main`), commit the new test files (`scripts/check-test-conventions.sh` reads `git diff` against the merge base, so uncommitted tests make it pass vacuously), then run every `scripts/check-*.sh` that the CI workflows run.
5. Documentation: `rm -rf build` then `sphinx-build -M html source build` in `bin-api-manager/docsdev` with Sphinx 9.1.x on Python 3.12 or newer (the version of `docsdev/requirements.txt` that produced the committed HTML; `sphinx-build --version` is recorded before the build, because the default `python3` of the workstation has no Sphinx, and a different version would add noise to the roughly 850 committed files), then `git add -f docsdev/build/`.
6. Before the PR and again before handing over: `git fetch origin main`, conflict check, and a rebase when main moved. Parallel changes may edit `bin-common-handler` `requesthandler`, `mock_main.go`, `openapi.yaml` and `gens`: on a conflict in a generated file regenerate it instead of merging text, and run steps 1 to 5 again.
7. Deployment: `bin-api-manager` and `bin-webchat-manager` deploy on merge. This change adds a file to webchat-manager (no behavior) and new routes to api-manager; nothing depends on a deployment order because the RPC it calls is already deployed.

### 3.8 Risks and triggers

* The new routes are reachable only with a customer admin or manager identity; a bug in the pre-read would at worst return 404 for a valid poppy, never expose another customer's data, because the RPC is customer-scoped as well.
* `PUT` replaces `domains` when omitted, which resets verification; clients that edit other fields must send the current `domains`. This is documented in the overview and in the schema.
* No rate limit is added: the routes are authenticated like every other management route. Trigger to revisit: abuse of the list or create route observed in the metrics of the route group.
