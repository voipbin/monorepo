# VOIP-1829: hide app_secret in account outputs and merge provider_data on update

## Goal

- Account responses and account events return only the `provider_data` keys that are meant to be read. The WhatsApp `app_secret` is write-only.
- `PUT` with part of a WhatsApp `provider_data` keeps the other stored values, and a request that fails validation changes nothing.
- The account lookup log in api-manager and the drop warning in timeline-manager carry identifiers only.

## Decisions

### D1. Output allowlist per type

`Account.webhookProviderData()` returns only listed keys.

| type | returned keys |
|------|---------------|
| whatsapp | `phone_number_id` |
| kakaotalk | the field is omitted (unchanged) |
| any other | none |

- Nothing stored (empty) stays omitted. A stored JSON `null` stays `null`, so accounts without provider data render as before.
- A stored object is rebuilt from the listed keys; it can become `{}`. A stored value that is not an object is omitted.
- Keys match exactly. A new key is hidden until it is added to the list.
- The conversion is idempotent, so the second conversion in api-manager gives the same result.
- Exception to "no change for line and sms": if such an account holds an object in `provider_data`, the output becomes `{}`.

### D2. Merge only for WhatsApp updates that carry provider_data

In `accountHandler.Update`, only when the fields contain `provider_data`:

1. Read the stored account from the database, not from the cache. `DBHandler` gets one new method, `AccountGetFromDB` (the existing private read, exported; mock regenerated).
2. The effective type is the requested `type` if present (a `string` or `account.Type`), else the stored type. If it is not `whatsapp`, continue with the unchanged path.
3. Merge: an omitted key keeps the stored value, an empty string removes the key, a `null` value means omitted. A request `provider_data` of `null` changes nothing. A request value that is not an object is an error. A stored value that is not an object (including `null`) is treated as empty.
4. Run `setup` on a copy of the stored account with the requested fields applied that matter to setup (type, provider_data). On failure return the error before any write.
5. Put the merged value into the fields and write. On this path the read after the write also uses `AccountGetFromDB`, so validation, response and event use what was written.

`line`, `sms`, `kakaotalk` and updates without `provider_data` keep their current behaviour, including the order "save, then setup". LINE setup calls an external API, so its order does not change.

An empty `phone_number_id` removes the key and fails setup. An empty `app_secret` removes the key; inbound webhooks are then rejected, as before.

### D3. Logs carry identifiers only

- api-manager `conversationAccountGet`: drop the object field. The entry already has the account id.
- timeline-manager `processEventRun` drop warning: `event_type` and `publisher` only.

## Not changed

- Database schema, stored values, RPC shapes, `ProviderData` request type.
- Concurrency control of account updates: no lock or version check is added.

## Compatibility

- Readers of `provider_data.app_secret` in responses or webhooks no longer receive it.
- A WhatsApp `PUT` that omits a key to drop it must now send an empty string.
- No web or mobile client reads the response `provider_data`.

## Verification

- Unit tests: output allowlist per type (including `null`, non-object, unknown key), merge cases, the database read as merge base and after the write, a type change to `whatsapp` together with `provider_data`, no write on setup failure, unchanged paths, signature verification with the stored `app_secret` after a partial update, log output of both log lines.
- Documentation: OpenAPI schema (`writeOnly` moves from the object to `app_secret` and `sender_key`) and `PUT` description, developer docs RST and built HTML, conversation-manager `domain.md` and `architecture.md`.

## Implementation plan

Status codes do not change: a setup failure on `PUT` returns the same kind of error as today, and a missing account stays not found because `dbhandler.ErrNotFound` is wrapped.

| File | Change |
|------|--------|
| `bin-conversation-manager/models/account/webhook.go` | `webhookProviderData`: per type allowlist `map[Type][]string{TypeWhatsApp: {"phone_number_id"}}`; kakaotalk and empty return nil; unmarshal into `map[string]json.RawMessage`, error returns nil; nil map (JSON `null`) returns the stored bytes; else marshal the listed keys |
| `bin-conversation-manager/pkg/accounthandler/provider_data.go` (new) | `mergeWhatsAppProviderData(ctx, id, fields) (bool, error)`: D2 steps 1 to 5. It returns whether the effective type is `whatsapp`; `fields` is modified only then |
| `bin-conversation-manager/pkg/accounthandler/db.go` | `Update`: call it when `fields` has `provider_data`; choose `AccountGetFromDB` for the read after the write on the merged path |
| `bin-conversation-manager/pkg/dbhandler/{main.go,account.go,mock_main.go}` | add `AccountGetFromDB`, a wrapper of the private `accountGetFromDB` (kept as is) |
| `bin-api-manager/pkg/servicehandler/conversation_account.go` | remove the object field from the lookup log |
| `bin-timeline-manager/pkg/subscribehandler/main.go` | drop warning with `event_type`, `publisher` |
| `bin-openapi-manager/openapi/openapi.yaml`, regenerated `gens` in openapi-manager and api-manager | provider data description, `writeOnly` per property. `gens/openapi_redoc/openapi.json` is bundled with the version pinned in CI (`@redocly/cli` `REDOCLY_VERSION`) |
| `bin-api-manager/docsdev/source/conversation_{struct_account,overview}.rst`, built HTML | new behaviour |
| `bin-conversation-manager/docs/{domain,architecture}.md` | new behaviour |

A request `provider_data` of `null`: for an effective type `whatsapp` the key is removed from the fields and the update stays on the merged path (database read, setup of the stored data with the other requested changes, no write on failure; with no other field nothing is written). For other types it is handled as today.

Order: tests that fail on the current code, then the change, then the verification workflow (`go mod tidy`, `vendor`, `generate`, `test`, `golangci-lint`) in each changed Go module, then the clean documentation build.

Tests: table tests for the allowlist and the merge; `Update` with mocks for no write on failure, the database reads, type change, `null`, not found; signature check of `whatsapphandler.Hook` input with the merged stored value; log capture tests with `logtest` in api-manager and timeline-manager.
