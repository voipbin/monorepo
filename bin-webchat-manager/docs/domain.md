# bin-webchat-manager Domain

## Domain Entities

### Widget
A customer's website chat widget configuration (`webchat_widgets`): name, status, direct hash, the two flows (`session_flow_id` once per session, `message_flow_id` on every inbound message), idle timeout and theme. See `models/widget`.

### Session
One visitor conversation on a widget (`webchat_sessions`), with page URL, referrer, peer and local address. See `models/session`.

### Message
One inbound or outbound message of a session (`webchat_messages`). See `models/message`.

### Poppy
One Personal Agent Protocol ("Poppy") configuration (`webchat_poppies`): one company and one issuer. Model `models/poppy`, handler `pkg/poppyhandler`.

| Field | Meaning |
|---|---|
| `id`, `customer_id` | identity |
| `name` | display name, required, at most 255 characters |
| `slug` | 3 to 63 characters of lowercase letters, digits and hyphen, no leading or trailing hyphen, not a reserved word. Fixed at creation, globally unique, never reused, never changed |
| `status` | `active` or `inactive`. `inactive` hides the configuration from the slug lookup |
| `organization_name`, `agent_description` | text for the discovery document, at most 255 and 1024 characters |
| `domains` | customer host names (lowercase, no scheme, port or path, no IP literal, at least two labels, at most 10, no duplicates) |
| `session_flow_id`, `message_flow_id` | same meaning as the widget flows. The ids are stored as given and are not validated here |
| `domain_status`, `tm_domain_check` | result and time of the last domain check: `unverified` (initial), `verified`, `failed`. Changing `domains` resets them |
| `blocked_client_ids` | client ids the customer blocks (stored only, at most 100 entries of 1 to 512 characters) |
| `tm_create`, `tm_update`, `tm_delete` | timestamps; soft delete |

Text fields are trimmed, counted in characters, and must not contain a character above U+FFFF. `domains` and `blocked_client_ids` are always lists in responses, never `null`.

The external response type of the management API is `poppy.WebhookMessage` (`models/poppy/webhook.go`): the same fields with the flow ids as strings, and empty lists instead of `null`.

## Key Business Rules

- **Slug.** A unique key covers deleted rows too, so a slug is never handed to another configuration. A duplicate is reported as `AlreadyExists` (`POPPY_SLUG_ALREADY_EXISTS`). The reserved list applies to new slugs only.
- **Ownership.** Every id-based operation carries the caller's `customer_id`. A configuration of another customer and a deleted one are both reported as not found. The only operation without a customer is the slug lookup, which returns only an active, not deleted configuration and never reaches the database with a malformed slug. It returns the whole record, so a public route built on it must expose only what it needs.
- **Update.** Name, organization name, agent description, domains and flows are replaced as a whole. `status` and `blocked_client_ids` keep their stored value when omitted (an empty list clears the blocked ids). The slug can not be changed: a body with a `slug` key (any case, any value) is rejected with 400.
- **Delete.** Soft delete; the deleted record is returned once, every later read, update or delete of that id is not found.
- **No events.** Poppy changes publish no events.

## RPC routes (queue `bin-manager.webchat-manager.request`)

| Method and URI | Body | Result |
|---|---|---|
| POST `/v1/poppies` | `customer_id`, `name`, `slug`, `organization_name`, `agent_description`, `domains`, `session_flow_id`, `message_flow_id` | Poppy |
| GET `/v1/poppies?page_size=&page_token=` | filters; `customer_id` is required, `deleted` is always forced to false | list of Poppy, newest first |
| GET `/v1/poppies/<id>` | `{customer_id}` | Poppy |
| PUT `/v1/poppies/<id>` | `customer_id`, descriptive fields, optional `status`, optional `blocked_client_ids` | Poppy |
| DELETE `/v1/poppies/<id>` | `{customer_id}` | deleted Poppy |
| GET `/v1/poppies/slug/<slug>` | none | Poppy or 404 |

`page_size` 0 or omitted means 100, and the maximum is 100. `page_token` is a time in `2006-01-02T15:04:05.000000Z` form (the `tm_create` of the last item of the previous page); a malformed token is 400. A malformed or missing `customer_id` is 400.
