# bin-webchat-manager: `poppies` resource (Poppy configuration, step L1)

Status: DRAFT
Date: 2026-12-22
Ticket: VOIP-1818

This is the first of several changes that let a customer publish an agent-facing conversation endpoint for the Personal Agent Protocol ("Poppy"). This change only adds the stored configuration resource and its internal RPC. Public HTTP routes, the admin API, document generation and domain verification, and conversation handling are separate changes.

## 1. Ticket review (analysis)

Premises re-verified on origin/main fce50d645 (after `git fetch`).

| Claim | Result |
|---|---|
| No `poppy`/`poppies` code exists in any service | Confirmed: `git grep -il poppy` on origin/main returns nothing; no open or merged PR matches `poppy` |
| `webchat_widgets` is the pattern to follow (model, service-owned migration, dbhandler, handler, listenhandler, requesthandler, mock) | Confirmed: `models/widget`, `migrations/000001` (the baseline, which holds the `webchat_widgets` definition; 000002 only adds a column), `pkg/dbhandler/widget.go`, `pkg/widgethandler`, `pkg/listenhandler/v1_widgets.go`, `bin-common-handler/pkg/requesthandler/webchat_widget.go` |
| Next migration number is 000003 | Confirmed: `000002_webchat_widgets_add_column_run_message_flow_after_session_flow` is the highest file |
| "Every RPC checks `customer_id`" | Partly wrong as a description of the pattern: the widget RPCs (`processV1WidgetsIDGet/Put/Delete`) do not check the customer; the check is done by api-manager. This change adds the check inside the new handler, so it is a deliberate difference from the widget pattern (see 3.3) |
| Existing widget behavior must stay unchanged | Holds. No widget, session or message file is edited except the wiring listed in 3.6 (one constructor call in `Test_NewListenHandler` has to gain an argument to compile) |
| `Slug` is unique "globally" and never reused | Needs a storage decision: see 2.2 (unique key over soft-deleted rows too) |
| Domain uniqueness across configurations is a design decision | Decided in 2.4 |

Not refuted: all other premises. Wrong or imprecise: the "all RPCs check customer_id" wording above.

Impact scope. Search: `git grep -l "WebchatV1Widget" -- '*.go'` on origin/main (whole monorepo, vendor excluded). Result: `bin-api-manager/pkg/servicehandler` (10 files), `bin-common-handler/pkg/requesthandler` (4 files: definition, interface, mock, test), `bin-conversation-manager/pkg/conversationhandler` (4 files: `execute_mode.go` calls `WebchatV1WidgetGet`; three test files use the mock). This change only adds new methods to the `RequestHandler` interface and regenerates the mock (`MockRequestHandler` gains methods); no existing signature changes, so the consumers above are unaffected. Verification includes compiling and testing `bin-api-manager` and `bin-conversation-manager` against the regenerated mock. Other same-kind identifiers searched: `webchat_widgets`, `session_flow_id`, `webchat-widget`; no other table or service is affected.

## 2. Design

### 2.1 Resource

`Poppy` is one Poppy configuration: one company, one issuer. Table `webchat_poppies`, owned by bin-webchat-manager (same service-owned migration mechanism as the widget tables).

| Field | Type | Meaning |
|---|---|---|
| id, customer_id | uuid | identity (embedded `commonidentity.Identity`) |
| name | string (1..255) | display name in the admin UI |
| slug | string (3..63) | fixed at creation, globally unique, never reused, not changeable |
| status | `active` / `inactive` | `inactive` hides the configuration from the public slug lookup |
| organization_name | string (0..255) | company name used in the generated discovery document (later change) |
| agent_description | string (0..1024) | `agent.protocols[].description` of the generated discovery document |
| domains | list of host names | customer domains that publish the discovery document |
| session_flow_id, message_flow_id | uuid | same meaning as the widget (see 2.3) |
| domain_status | `unverified` / `verified` / `failed` | result of the domain check (written by a later change) |
| tm_domain_check | time, nullable | time of the last domain check |
| blocked_client_ids | list of string | client ids the customer blocks (stored only in this change; at most 100 entries of 1..512 characters, no duplicates) |
| tm_create, tm_update, tm_delete | time | standard timestamps, soft delete |

Not in this change: sending number, scope, daily limit, signing key (later change), any on/off feature flag.

### 2.2 Slug

Rules: `^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$` (3..63 chars, lowercase letters, digits and hyphen, no leading or trailing hyphen) and not in the reserved list. A later extension of the reserved list applies to new slugs only; an existing slug is never revoked. The reserved list covers words that would collide with sub-paths or well-known names of the public routes added later (`api`, `admin`, `www`, `support`, `voipbin`, `poppy`, `poppies`, `well-known`, `oauth`, `auth`, `authorize`, `token`, `device`, `jwks`, `conversations`, `messages`, `events`, `handoff`, `close`, `register`). The slug becomes part of the issuer identifier, so it cannot change; a different slug means a new configuration.

Storage: `UNIQUE KEY` on `slug` over all rows including soft-deleted ones. Consequence: a deleted configuration keeps its slug forever, so an issuer identifier is never handed to another customer. A duplicate maps to `AlreadyExists` (409), never a pre-check query (a pre-check would be racy and would reveal other customers' slugs).

### 2.3 Flows

The widget meaning is kept: `session_flow_id` is the flow that runs once per conversation (for a widget it is started when the session is created) and `message_flow_id` runs on every inbound message. The exact trigger point of the session flow for Poppy conversations is decided by the later conversation change; this change only stores the ids. A widget with `run_message_flow_after_session_flow` false (the default) behaves the same way, and widgets are not modified here. `run_message_flow_after_session_flow` is not added: it is not in the requested field list, and a later change can add it as one more column without changing this schema. Flow ids are stored as given and are not validated here (the widget does the same); the calling API layer checks that the flows belong to the customer.

### 2.4 Domains

Each entry is a lowercase host name only (no scheme, port, path, user info, or IP literal; because digits are valid label characters, the last label must contain at least one letter, which rejects dotted IPv4 literals), made of dot-separated labels (`[a-z0-9-]`, 1..63 chars, no leading or trailing hyphen), at least two labels, 253 characters in total, at most 10 entries, no duplicates inside one configuration. Uppercase input is lowercased (normalization) and the stored value is the lowercase form; any character outside `[a-z0-9.-]` is rejected, so an internationalized name is accepted only in punycode (`xn--`) form, and a trailing dot is rejected.

Cross-configuration uniqueness is not enforced in this change. Reason: a domain only counts after the later domain check proves that the customer controls it (the check reads the discovery document the customer publishes on that domain, which names one issuer), so a second configuration that claims a domain it does not control stays `unverified`. A JSON list column also cannot carry a unique index. Trigger to revisit: two verified configurations pointing at the same domain.

Editing `domains` (any change of the normalized list) resets `domain_status` to `unverified` and clears `tm_domain_check`, because an earlier verification does not apply to a new list.

### 2.5 Ownership and public lookup

All id-based operations take the caller's `customer_id`. A configuration of another customer, or a deleted one, is reported as not found (404), never as forbidden, so the existence of an id is not revealed. The only operation without a customer is the lookup by slug for the public routes: it returns only a configuration that is not deleted and has `status = active`; otherwise not found.

### 2.6 Non-goals

Public routes, admin API, OpenAPI, docs for API users, discovery document generation, domain check job and its writes, conversation handling, blocked-client enforcement, daily limit, signing key.

## 3. Detailed design

### 3.1 Migration

`migrations/000003_webchat_poppies_create_table.up.sql` (one `CREATE TABLE IF NOT EXISTS`, no table options, no string function in a CHECK or DEFAULT, so the collation check of `migrationcheck` and the default-collation run hold) and `.down.sql` (`-- DOWN-LOSSY:` marker, `DROP TABLE IF EXISTS webchat_poppies`).

```
id binary(16) NOT NULL, customer_id binary(16) NOT NULL,
name varchar(255) DEFAULT NULL, slug varchar(63) NOT NULL, status varchar(16) NOT NULL,
organization_name varchar(255) DEFAULT NULL, agent_description varchar(1024) DEFAULT NULL,
domains json DEFAULT NULL, session_flow_id binary(16) DEFAULT NULL, message_flow_id binary(16) DEFAULT NULL,
domain_status varchar(16) NOT NULL, tm_domain_check datetime(6) DEFAULT NULL, blocked_client_ids json DEFAULT NULL,
tm_create/tm_update/tm_delete datetime(6) DEFAULT NULL,
PRIMARY KEY (id), UNIQUE KEY idx_webchat_poppies_slug (slug),
KEY idx_webchat_poppies_customer_id_tm_create (customer_id, tm_create),
KEY idx_webchat_poppies_customer_id_tm_delete (customer_id, tm_delete)
```

Old code ignores the new table; new code needs the table, which the service creates at startup before listening (expand only, nothing is dropped or changed). The sqlite test schema `scripts/database_scripts_test/poppies.sql` is written by hand: the same columns (`json` for `domains` and `blocked_client_ids`), `create unique index idx_webchat_poppies_slug on webchat_poppies(slug)` and the two customer indexes. The duplicate-slug tests depend on that unique index. sqlite compares text case-sensitively while the MySQL default collation does not, so the page-token comparison and the protection against case-variant slugs is `ValidateSlug` (lowercase only) and is not proven by the sqlite tests. The sqlite driver stores times as space-separated text, so a text comparison with an ISO token is only meaningful across different dates: the two-page list test creates its rows on different dates, and the time comparison itself is proven on MySQL only.

### 3.2 Model (`models/poppy`)

`Poppy` with db tags (`,uuid` and `,json` conversions) and the json tags `id`, `customer_id` (from `Identity`), `name`, `slug`, `status`, `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id`, `domain_status`, `tm_domain_check`, `blocked_client_ids`, `tm_create`, `tm_update`, `tm_delete` (times as RFC 3339 through `time.Time` marshaling, nullable times omitted when nil; the lists are never null: the dbhandler normalizes a NULL column to an empty non-nil slice when it scans a row, so an RPC response always carries `[]`), `Field` constants, `FieldStruct` filters (`id`, `customer_id`, `name`, `status`, `deleted`), `Status`, `DomainStatus`. No `WebhookMessage` in this change: poppy publishes no events and nothing here exposes it externally, so the external response type and its RST struct documentation come with the admin API change (L4); the repository's pre-commit check requires RST updates together with any `webhook.go`. Validation functions `ValidateSlug` (format and reserved words, used by Create), `IsSlugFormatValid` (format only, used by the public lookup so that a later extension of the reserved list never hides an existing slug), `NormalizeDomains` live in the model package (pure functions, table-tested).

### 3.3 Handler (`pkg/poppyhandler`)

```
Create(ctx, customerID, name, slug, organizationName, agentDescription string, domains []string, sessionFlowID, messageFlowID uuid.UUID) (*Poppy, error)
Get(ctx, customerID, id) (*Poppy, error)
GetBySlug(ctx, slug) (*Poppy, error)                 // public: active and not deleted only
List(ctx, size uint64, token string, filters map[Field]any) ([]*Poppy, error)     // filters must carry a non-nil customer_id; deleted rows are always excluded
Update(ctx, customerID, id, name, organizationName, agentDescription string, domains []string, sessionFlowID, messageFlowID uuid.UUID, status *Status, blockedClientIDs *[]string) (*Poppy, error)
Delete(ctx, customerID, id) (*Poppy, error)
```

Errors (typed `cerrors`, service name webchat-manager): invalid input is `InvalidArgument` with a reason (`POPPY_NAME_INVALID`, `POPPY_SLUG_INVALID`, `POPPY_SLUG_RESERVED`, `POPPY_ORGANIZATION_NAME_INVALID`, `POPPY_AGENT_DESCRIPTION_INVALID`, `POPPY_DOMAINS_INVALID`, `POPPY_STATUS_INVALID`, `POPPY_BLOCKED_CLIENT_IDS_INVALID`, `POPPY_CUSTOMER_REQUIRED`); duplicate slug is `AlreadyExists` (`POPPY_SLUG_ALREADY_EXISTS`, without wrapping the driver error so the text does not match `IsErrDuplicate` again downstream); other customer's or deleted id is `dbhandler.ErrNotFound`.

Text fields: `name` is trimmed and must not be empty; `organization_name` and `agent_description` are trimmed. Lengths are counted in runes (`utf8.RuneCountInString`), not bytes. A rune above U+FFFF (a 4-byte character) is rejected in these fields and in every `blocked_client_ids` entry (a `json` column is stored as text in the same character set), because the databases created by the install scripts use the 3-byte `utf8` character set and the insert would otherwise fail with a driver error instead of a clean 400.

Initial values at Create: `status = active`, `domain_status = unverified`, `tm_domain_check = nil`, `blocked_client_ids = []`. Lists are always stored non-nil (`[]`), never as nil: the create path stores a nil slice as SQL NULL but the update-map path would store the JSON text `null`, so the handler normalizes `domains` and `blocked_client_ids` to empty non-nil slices on every write (the json tags of both lists carry no `omitempty`, so a cached copy and a database read serialize identically, which a test asserts); the dbhandler turns a NULL column into an empty slice when it scans a row (the single normalization point). The Update compares the old and the new `domains` as sets after normalization (order and nil versus empty do not count as a change); a change resets `domain_status` and `tm_domain_check` (set as an untyped `nil` in the update map).

Update semantics follow the widget PUT: name, organization_name, agent_description, domains, session_flow_id, message_flow_id are replaced as a whole. `status` and `blocked_client_ids` are pointers: omitted keeps the stored value, because clients that edit the descriptive fields do not send them. `slug` and `customer_id` can never be changed; the PUT body carries no slug, and a body that contains a `slug` key, whatever its value (including `null`), is rejected with 400: the listen handler matches the key case-insensitively (`strings.EqualFold`, because the Go decoder also binds `Slug` or `SLUG` to the field) and first decodes the body into `map[string]json.RawMessage` to see the key, then into the request struct. The DTO `V1DataPoppiesIDPut` has no `slug` field at all (the key check above is the only slug handling, so there is no pointer-versus-null ambiguity); its json tags equal the model tags of 3.2. `status` is `*Status` and `blocked_client_ids` is `*[]string` in the DTO, so omitted (nil) keeps the stored value and `[]` clears the list.

`GetBySlug` returns the whole `Poppy` (including `customer_id` and `blocked_client_ids`); a public route built on it must expose only the fields it needs. `GetBySlug` validates the slug with the same regular expression first and reports not found for a non-matching input (the database default collation is case and trailing-space insensitive, so the input must not reach the query unchecked); the RPC route regex allows only `[a-z0-9-]`.

Update race: `PoppyUpdate` has `AND tm_delete IS NULL` in its WHERE clause and the handler re-reads the row after the update; if the re-read row has `tm_delete` set (a delete won the race) the call reports not found. Delete: ownership check through the handler's own check (not the public `Get`, which hides deleted rows), soft delete, then `db.PoppyGet` to return the deleted row (with `tm_delete`). A later Get, Update or Delete of the same id is not found. Blocked client ids: each entry trimmed, 1..512 chars, no duplicates, at most 100 entries.

### 3.4 dbhandler and cache

Signatures (same shapes as the widget methods):

```
dbhandler:    PoppyCreate(ctx, p *poppy.Poppy) error
              PoppyGet(ctx, id uuid.UUID) (*poppy.Poppy, error)
              PoppyGetActiveBySlug(ctx, slug string) (*poppy.Poppy, error)
              PoppyList(ctx, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error)
              PoppyUpdate(ctx, id uuid.UUID, fields map[poppy.Field]any) error
              PoppyDelete(ctx, id uuid.UUID) error
cachehandler: PoppyGet(ctx, id uuid.UUID) (*poppy.Poppy, error)
              PoppySet(ctx, p *poppy.Poppy) error
```

`PoppyUpdate` and `PoppyDelete` do not inspect the affected row count (the count is unreliable when the written values do not change); a write that finds no live row is a silent no-op at this layer and the handler decides from its re-read: for Update a re-read row with `tm_delete` set is not found; for Delete a concurrent second delete is a no-op and the handler returns the re-read row, which carries the first deletion time. `PoppyList` returns an empty slice when nothing matches. `PoppyGetActiveBySlug` returns `ErrNotFound` when no row matches. Behavior: `PoppyCreate`, `PoppyGet` (cache, then DB; returns a deleted row, like the widget), `PoppyGetActiveBySlug` (DB only: `slug = ? AND tm_delete IS NULL AND status = 'active'`), `PoppyList`, `PoppyUpdate`, `PoppyDelete` (soft; its WHERE clause also has `tm_delete IS NULL` so a second concurrent delete cannot overwrite the first deletion time). Cache key `webchat:poppy:<id>`, TTL 24h like the widget, refreshed after every write. `CacheHandler` gains `PoppyGet` and `PoppySet` (key as above) with the matching mock. The slug lookup is not cached (indexed unique lookup; trigger to add a cache: public route load measured to matter).

### 3.5 RPC (listenhandler, queue `bin-manager.webchat-manager.request`)

| Method and URI | Body | Result |
|---|---|---|
| POST `/v1/poppies` | `V1DataPoppiesPost` (customer_id, name, slug, organization_name, agent_description, domains, session_flow_id, message_flow_id) | Poppy |
| GET `/v1/poppies?page_size=&page_token=` | filters JSON (must contain `customer_id`) | []Poppy |
| GET `/v1/poppies/<id>` | `V1DataPoppiesIDGet{customer_id}` | Poppy |
| PUT `/v1/poppies/<id>` | `V1DataPoppiesIDPut{customer_id, name, organization_name, agent_description, domains, session_flow_id, message_flow_id, status?, blocked_client_ids?}`; a `slug` key in the body means 400 (not a DTO field) | Poppy |
| DELETE `/v1/poppies/<id>` | `V1DataPoppiesIDDelete{customer_id}` | deleted Poppy |
| GET `/v1/poppies/slug/<slug>` | none | Poppy or 404 |

A missing, nil or malformed `customer_id`, a bad id, an empty body on a route that needs one, or a bad JSON body is 400. For the list route the `customer_id` filter must be present, of uuid type and not `uuid.Nil`, otherwise 400; a caller-supplied `deleted` filter is overwritten with `false` by the handler. Paging: `page_size` 0 or omitted means 100 and any larger value is clamped to 100 (in the handler, so the database never gets `LIMIT 0`); the order is `tm_create DESC` with the condition `tm_create < page_token`, an omitted token means the current time, the next page token is the `tm_create` of the last returned item (same as the widget list), formatted as `utilhandler.ISO8601Layout` (`2006-01-02T15:04:05.000000Z`); a non-empty token is parsed with `TimeParseWithError` and re-formatted with `ISO8601Layout` before it is used in the query; one that does not parse is `InvalidArgument` (`POPPY_PAGE_TOKEN_INVALID`, 400) instead of reaching the query, and deleted rows and other customers' rows are excluded. A filter value that is a map, an array or null is rejected by the listen handler with 400 before it reaches the database layer (otherwise `ApplyFields` would fail and the error would surface as a 500); an invalid uuid string already fails in `ConvertFilters` with 400. Unlike the widget client methods (which send no body on GET and DELETE), the poppy client methods for Get and Delete send `{customer_id}` as a JSON body (`ContentTypeJSON`); the slug route needs no body. Status mapping uses the existing `errorResponse` (`InvalidArgument` 400, `AlreadyExists` 409, `ErrNotFound` 404). `requesthandler` methods (all return `*wcpoppy.Poppy`, except List which returns `[]*wcpoppy.Poppy`):

```
WebchatV1PoppyCreate(ctx, customerID uuid.UUID, name, slug, organizationName, agentDescription string, domains []string, sessionFlowID, messageFlowID uuid.UUID)
WebchatV1PoppyGet(ctx, customerID, id uuid.UUID)
WebchatV1PoppyGetBySlug(ctx, slug string)
WebchatV1PoppyList(ctx, pageToken string, pageSize uint64, filters map[wcpoppy.Field]any)
WebchatV1PoppyUpdate(ctx, customerID, id uuid.UUID, name, organizationName, agentDescription string, domains []string, sessionFlowID, messageFlowID uuid.UUID, status *wcpoppy.Status, blockedClientIDs *[]string)
WebchatV1PoppyDelete(ctx, customerID, id uuid.UUID)
```

Errors reach the caller as the existing `requesthandler` does for the other webchat methods: a typed error (`InvalidArgument`, `AlreadyExists`) is returned by `parseResponse` as `*VoipbinError`, and a plain 404 is the status-code error of `sendRequest`. The mock is regenerated with `go generate`.

### 3.6 Wiring

`cmd/webchat-manager/main.go` builds the poppy handler and passes it to `NewListenHandler` as a fifth argument. `Test_NewListenHandler` is the only existing test that must change (one extra argument); every other existing test compiles and behaves unchanged.

### 3.7 Tests

Required tests mapped to layers: create and slug-rule rejection, duplicate slug, ownership rejection and delete-then-not-found are handler and dbhandler tests; rejection of a slug change is a listenhandler test (the handler has no slug argument to change); the ownership and public lookup rules are repeated at the listenhandler level for status mapping.

The sqlite test database is shared in memory across tests, so every test uses its own slug and ids. New route regexes are anchored with `^`.

Extra cases: malformed page token is 400; list with `page_size` 0 and above 100 (default and clamp), two-page read ordered by `tm_create` descending with the token of the last item (dbhandler test), filter value of map, array and null type is 400; 4-byte rune rejected in name, organization_name, agent_description and a blocked client id; dotted IPv4 and all-numeric last label rejected as a domain; a cached read and a database read of the same row marshal to the same JSON; rune-length boundaries (255 ok and 256 rejected for name, 1024 and 1025 for the description); a name that is empty after trim; recreate with the slug of a deleted configuration is rejected with the duplicate error; update losing the race to a delete (re-read has `tm_delete`) is not found; PUT body with `"slug": null`, `"Slug"` and `"SLUG"` keys is 400; domains compared as sets (reordered, nil versus empty, duplicates, uppercase, trailing dot); `GetBySlug` with a malformed slug is not found and does not reach the database; blocked client ids count and duplicate boundaries; list with `uuid.Nil` or non-uuid customer filter is 400 and `deleted=true` from the caller is overridden; empty body on GET/DELETE by id is 400; second concurrent delete keeps the first deletion time (dbhandler test).

Handler: create ok, invalid slug forms, reserved slug, duplicate slug (409), invalid domains, name required; get of another customer (not found), get of a missing id; update changes domains and resets verification, update keeps verification when the list is equal, update of another customer, status/blocked ids omitted keep values; delete of another customer, delete then get/update/delete (not found); list without customer id rejected and deleted rows excluded; slug lookup returns not found for inactive and deleted, and found for active. Model: slug and domain validation tables. dbhandler (sqlite): create/get round trip incl. JSON columns, unique slug violation, active slug lookup, list, update, soft delete. listenhandler: each route, 400 cases, `slug` in PUT body rejected, errors mapped. requesthandler: URI, method and body of each new method. Migration structure test already covers file naming and single statements.

### 3.7a Files

New: `migrations/000003_webchat_poppies_create_table.{up,down}.sql`, `models/poppy/*`, `pkg/poppyhandler/*` (+ generated mock), `pkg/dbhandler/poppy.go`, `pkg/cachehandler` additions, `pkg/listenhandler/v1_poppies.go` and `pkg/listenhandler/models/request/v1_poppies.go`, `scripts/database_scripts_test/poppies.sql`, `bin-common-handler/pkg/requesthandler/webchat_poppy.go`, `docs/domain.md` (entity, rules and the RPC routing table; the service has no `docs/architecture.md`, and creating it only for this resource is left out so the routing table lives in `domain.md`). Edited: `pkg/dbhandler/main.go` and `pkg/cachehandler/main.go` (interfaces) and their generated mocks, `pkg/listenhandler/main.go` (routes, constructor), `cmd/webchat-manager/main.go`, `bin-common-handler/pkg/requesthandler/main.go` and `mock_main.go`, `bin-webchat-manager/CLAUDE.md` (tables and package list), `docs/workflows/service-owned-migrations.md` (the two tables listing the service's tables), `Test_NewListenHandler`.

### 3.8 Verification plan

`go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run` in `bin-webchat-manager` and `bin-common-handler`, plus, in this order, `go generate ./... && go test ./...` in `bin-common-handler` first, then `go mod tidy && go mod vendor && go build ./... && go test ./...` in `bin-api-manager` and `bin-conversation-manager` (they compile against a vendored copy of `bin-common-handler`, so without the vendor step the regenerated mock would not be exercised); `scripts/verify-service-migrations.sh bin-webchat-manager` on scratch MariaDB and MySQL 8.0 (up, down, up and the default-collation database); `scripts/check-test-conventions.sh`, `scripts/check-service-migrations.sh bin-webchat-manager`, `scripts/check-structure-conventions.sh`; confirm the existing widget, session and message tests pass without edits other than 3.6.

### 3.9 Risks and known limits

- A deleted customer's active configurations stay reachable through the slug lookup, because webchat-manager has no subscription to customer deletion. The route that uses `GetBySlug` must check the customer state or a cleanup must be added; neither is part of this change.
- This service publishes no events for poppies (the widget does not either).
- Swapping a configuration's slug is impossible by design; a customer who mistypes the slug must delete and recreate, and the old slug stays reserved.
- `domain_status` and `tm_domain_check` are only stored here; their writer is a later change, so they stay `unverified` until then.
- Flow ids are not ownership-checked here; the API layer must do it.
- Rolling deploy: nothing calls the new RPC until the API layer ships; an old webchat-manager returns 404 for the new routes.
- The cache and the slug lookup read the database; a slug lookup on a high-volume public route may need a cache later (trigger above).

## Impact analysis (schema change)

Migration `000003_webchat_poppies_create_table` adds one new table. It is not destructive.

- **Destructive operations (a-1):** DROP of table, column, index, constraint, view, trigger or procedure: none in up (the down file drops the new table only, marked `-- DOWN-LOSSY`). TRUNCATE, UPDATE, DELETE, INSERT SELECT: none. Column type narrowing or change, default removal, rename, enum value removal: none (no existing column is touched). NOT NULL, UNIQUE, FK or CHECK added on existing data: none (the UNIQUE key is created together with the empty table). NOT NULL column without default added to an existing table: none. Not applicable to ClickHouse. `[DESTRUCTIVE]` is not set.
- **Rolling deploy compatibility (a-2, d):** `git grep` for `webchat_poppies` and `poppy` on main finds no other user of the table. Old code with the new schema: it does not know the table, so nothing changes. New code with the old schema: the migration runs at service start before the service listens, so the new code never sees the old schema.
- **Lock and duration (a-3):** the statement creates a new empty table. No existing table is locked, and it takes metadata time only.
- **Rollback (a-4):** the down file drops the table. Because the new table holds only new configuration, an older image keeps working with the table present (it ignores it), so rolling back the image alone is also safe.
- **Data loss (a-5):** none on up. Down discards the poppy configurations created after the up.
- **Evidence:** `scripts/verify-service-migrations.sh bin-webchat-manager` on MariaDB 12.3 and MySQL 8.0 scratch containers: up/down/up (3 to 2 to 3), concurrent up, dirty refusal, default-collation database, restricted account, all PASS (failures: 0).
