# VOIP-1827: serve Poppy on its own address, by id

## 1. Analysis (origin/main e99488d2d)

- The issuer is `<base>/poppies/<slug>` (`bin-webchat-manager/models/poppy/document.go`, `poppyhandler/document.go`,
  `signinhandler/token.go`). `<base>` is `API_PUBLIC_BASE_URL`.
- `API_PUBLIC_BASE_URL` is also read by `bin-api-manager` for extension provisioning URLs, so it can not be moved.
  api-manager gets the issuer from webchat-manager over RPC (`PublicState`), so only webchat-manager needs a new setting.
- The public routes of api-manager check `IsSlugFormatValid`, `state.Poppy.Slug == slug` and the issuer suffix
  (`servicehandler/poppy_public.go`). The public document route already takes the lowercase canonical id
  (`server/poppy_public_documents.go`).
- `webchat_poppies.slug` is `NOT NULL` and `UNIQUE` (migration 000003).
- `GET /v1/poppies/slug/<slug>` (`WebchatV1PoppyGetBySlug`) has no caller.
- Grants, codes, refresh tokens, signing keys and conversation owners are bound to the poppy id, not to the issuer
  string or the slug.
- Sign-in pages use relative form actions, so a change of host does not break them.

### Consumers and preconditions

- Before this change is deployed, the new host must resolve, hold a certificate, forward `/poppies/*` and
  `/.well-known/*/poppies/*` to `bin-api-manager`, and pass the client address to it the same way the front of the API
  host does (rate limits and sign-in limits are per client address; api-manager is not changed here). The domain check
  compares only document contents, so a configuration could otherwise read `verified` while its issuer can not be
  reached.
- Consumers in other repositories, changed there:
  - Web admin: slug input and display. Until it is updated, its slug column is empty and its create form still sends a
    slug, which is ignored.
  - A test site that serves **static** copies of the two documents with the old slug address needs them replaced (by a proxy of the public document route) after this change is deployed; until then the next domain check
    marks that configuration `failed`.
  - The API validator scenarios send and read `slug` and call a configuration by slug. They fail from the
    deployment of this change until they use the id.

## 2. Design decisions

1. **Setting.** New `POPPY_PUBLIC_BASE_URL` in webchat-manager, default empty. `Config.PoppyIssuerBaseURL()` returns it
   when it is not empty, else `API_PUBLIC_BASE_URL`. Both the poppy handler and the sign-in handler use this one value.
   A non-empty value that `ParseIssuerBase` refuses is **not** replaced by the API address: no issuer is available
   (`issuer_unavailable`, as for an unusable API address today) and an error is logged at startup. The process does not
   stop, because the widgets of the same service do not depend on it. The Komodo stack sets `https://poppy.voipbin.net`.
   The startup log carries `poppy_public_base_url` as configured (a public address, logged like
   `api_public_base_url`) and `poppy_issuer_base`, the normalized address in effect (empty when unusable). The error log
   names the setting but does not repeat the value.
2. **Issuer.** `Issuer(base, id uuid.UUID)` = `<base>/poppies/<id>`. The conversation endpoint is unchanged
   (`<issuer>/conversations`).
3. **Lookup.** `ParsePublicID(raw)` accepts only the lowercase canonical form of a non-nil UUID. The api-manager gate and
   the document route use it. Everything else (a slug, an unknown, inactive, deleted or unverified id) keeps the one 404.
   The gate also requires `state.Poppy.ID == id` and the issuer suffix `/poppies/<id>`.
4. **RPC.** `GET /v1/poppies/<id>/public-state` replaces `/v1/poppies/slug/<slug>/public-state`; it reads the database
   without the cache (`PoppyGetActiveByID` instead of `PoppyGetActiveBySlug`). The unused by-slug lookup is removed from the RPC client, the listen handler, the
   poppy handler and the db handler.
5. **Sign-in and access.** The token `iss` is built from the id. The Redis flow, the page data, `poppySignInEnv` and
   `poppy.Access` lose their `Slug` member; a flow is bound to `PoppyID` (already compared), and the re-check of an open
   event stream (`poppyStillSignedIn`) reads the public state by `Access.PoppyID`. Request hashes are computed over the
   request path, which now holds the id.
6. **Route parameter, metric labels, log fields.** The gin parameter `:slug` is renamed `:poppy_id` in every Poppy
   route. The RPC client label becomes `webchat/poppies/<poppy-id>/public-state`, the listen handler request type
   `/v1/poppies/<poppy-id>/public-state`, and every `slug` log field becomes `poppy_id`.
7. **Management API.** Create takes no slug. A `slug` member sent on create or update is ignored like any unknown member
   (`SLUG_NOT_CHANGEABLE` and the `POPPY_SLUG_*` reasons are removed). `slug` leaves `WebhookMessage` and the OpenAPI
   schema. The internal model keeps the field and its JSON tag: the same serialization fills the cache and the RPC, so
   an instance of the earlier version (during the rollout or after a rollback) still reads the stored slug.
8. **Database.** No migration. A new row stores its id (36 characters, unique) in `slug`. Existing rows are not touched.

## 3. Rollout

- webchat-manager and api-manager deploy independently. Until all instances are new, public routes can answer 404
  (also intermittently, depending on the instance that takes the RPC), create can answer 400 (new api-manager, old
  webchat-manager), and instances of both versions build different issuers, so a domain check can store a result that
  the next check (about one hour) corrects.
- The issuer changes without a change of the stored domain status. The next periodic check compares the published
  documents with the new issuer. A copied document that was not published again makes the configuration `failed`, and
  every gated public route answers 404 until it is published again and checked.
- Agents: every Session (signed in or not), access token and client assertion made for the old issuer is refused, open sign-in flows and
  verification addresses end, and agents have to discover the new issuer. Grants and refresh tokens are bound to the
  poppy id and stay usable at the new token endpoint. A conversation request repeated across the upgrade with the same
  request id is on another path, so it has another request hash and is refused as a conflict.
- Old `/poppies/<slug>` addresses answer 404. Self-hosted installs without the new variable keep their host; only the
  path changes, so copied documents have to be published again after the image upgrade.
- Rollback is a revert. It changes the issuer back, with the same effects (publish copies again, sign in again). A row
  created by the new code has its id as slug, which the old code accepts.

## 4. Implementation plan

Order: webchat-manager models and handlers, RPC client, OpenAPI, api-manager, docs.

| File(s) | Change |
|---|---|
| `bin-webchat-manager/internal/config/config.go` | `PoppyPublicBaseURL` (flag `poppy_public_base_url`, env `POPPY_PUBLIC_BASE_URL`, in `Bootstrap` and `LoadGlobalConfig`), `PoppyIssuerBaseURL()` |
| `cmd/webchat-manager/main.go`, `komodo/docker-compose.yml` | both handlers get `PoppyIssuerBaseURL()`; startup log fields and error log; the stack value |
| `models/poppy/{document,validate,field,webhook,poppy,check}.go` | `Issuer(base, id)`; `ParsePublicID`; `ValidateSlug`, `IsSlugFormatValid`, reserved words and slug errors removed; `FieldSlug` removed; no `Slug` in `WebhookMessage`; comments |
| `pkg/poppyhandler` | `Create` without slug (column = id), duplicate-slug branch and slug reasons removed; `PublicState(id)`; `GetBySlug` removed; issuer by id; message of `POPPY_ISSUER_UNAVAILABLE` names the public address of Poppy; mocks |
| `pkg/signinhandler/token.go` | `iss` by id |
| `pkg/listenhandler` | create request without `Slug`; slug rejection on update removed; public-state route by id; by-slug route removed |
| `pkg/dbhandler` | `PoppyGetActiveBySlug` removed; mocks |
| `bin-common-handler/pkg/requesthandler` | `WebchatV1PoppyCreate` without slug; `WebchatV1PoppyPublicState(id uuid.UUID)`; `WebchatV1PoppyGetBySlug` removed; mocks |
| `bin-openapi-manager/openapi` | schema and `required`, create body, create and update descriptions, key rotation description; regenerate |
| `bin-api-manager/pkg/servicehandler` | gate by id; sign-in env, flow, page, access and re-check by id; `WebchatPoppyCreate` without slug; parameter names; mock |
| `bin-api-manager/server` | `:poppy_id` routes; `ParsePublicID` in the document route; request hash path; `decodePoppyBody` without the slug refusal; log fields |
| `bin-api-manager/gens/openapi_server/gen.go`, `gens/openapi_redoc/{openapi.json,api.html}` | regenerated. The redoc step is skipped silently without `npx`, so check that the Poppy schema lost `slug` |
| `bin-api-manager/models/poppy` | `Page.Slug` (unused), `Flow.Slug` and `Access.Slug` removed |
| `bin-api-manager/internal/config` comments, `docs/`, `docsdev/source` + `build`; `bin-webchat-manager/docs`, `CLAUDE.md` | new address and id; proxy examples use the Poppy host |

Verification: the standard workflow (`go mod tidy`, `vendor`, `generate`, `test`, `golangci-lint`) in
`bin-webchat-manager`, `bin-api-manager`, `bin-common-handler`, `bin-openapi-manager`; `go build ./...` and
`go test ./...` in `bin-conversation-manager`, the other importer of the webchat poppy models. Other services do not
reference a changed symbol (checked by search; CI builds them from their own module). `scripts/check-*.sh`.

Tests: config precedence including an invalid new value (no fallback) and the compose value being a usable base;
startup log; `Issuer` and `ParsePublicID` (upper case, braces, urn form, no hyphens, nil, slug); gate 404 for
non-canonical ids and for a state whose id or issuer differs; document route unchanged in behavior; create stores the id
in `slug`; create and update ignore a `slug` member at both layers; `WebhookMessage` JSON has no `slug`;
`bin-api-manager/pkg/poppyintegration` runs sign-in end to end on an id issuer and asserts the token `iss`; one test
registers the four Poppy route groups on one engine (gin panics at startup on two names for one position) and checks
that each group passes the id of the path to its handler.
