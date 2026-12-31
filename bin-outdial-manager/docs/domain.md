# bin-outdial-manager — Domain

## Domain Entities

### Outdial

The top-level container for an outbound dialing campaign batch.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key |
| `customer_id` | UUID | Owning customer |
| `campaign_id` | UUID | Associated campaign (nullable) |
| `name` | string | Human-readable label |
| `detail` | string | Description |
| `data` | string | Custom data (free text, not parsed) |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |
| `tm_delete` | timestamp | Soft-delete; NULL while active |

An outdial is a batch of targets. It belongs to a customer and optionally to a campaign.

### OutdialTarget

An individual call target within an outdial. Supports up to 5 destination numbers.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key |
| `outdial_id` | UUID | Parent outdial |
| `name` | string | Label for target |
| `detail` | string | Description |
| `data` | string | Custom data (free text, not passed to the call) |
| `destination_0` – `destination_4` | JSON | Up to 5 destination addresses (`type`, `target`) |
| `try_count_0` – `try_count_4` | int | Attempt count per destination |
| `status` | enum | `idle` / `progressing` / `done` |
| `tm_create` | timestamp | |
| `tm_update` | timestamp | |
| `tm_delete` | timestamp | Soft-delete; NULL while active |

### OutdialTargetCall

A single call attempt record linked to an OutdialTarget. No handler of the daemon creates it at present.

| Field | Type | Notes |
|-------|------|-------|
| `id` | UUID | Primary key |
| `outdial_target_id` | UUID | Parent target |
| `reference_type`, `reference_id` | string, UUID | Associated call from bin-call-manager |
| `destination` | JSON | Actual dialed destination for this attempt |
| `try_count` | int | Try index used |
| `tm_create` | timestamp | |
| `tm_update`, `tm_delete` | timestamp | |

## Key Business Rules

1. **Multi-destination retry**: Each `OutdialTarget` carries up to 5 destination addresses (`destination_0`–`destination_4`) with independent attempt counts (`try_count_0`–`try_count_4`). The `available` endpoint accepts per-destination try-count thresholds so the campaign manager can request only targets eligible for a specific retry level.

2. **Target status machine**:
   - `idle`: target is not being dialed and not finished: not picked up yet, waiting for a retry after a failed attempt, or out of tries
   - `progressing`: target is currently being dialed (locked via `POST /progressing`)
   - `done`: finished successfully. A target whose retries are used up stays `idle`

3. **Available query**: `GET /v1/outdials/{id}/available?try_count_0=N&...&limit=N` returns targets whose per-destination try counts are below the given thresholds. Used exclusively by `bin-campaign-manager` to claim work.
   A candidate is an `idle`, not deleted target with at least one destination slot that has a non-empty `target` and tries left. The parent outdial must exist and not be deleted; deleting an outdial leaves its target rows unchanged. Slots without a `target` do not exist; new targets store them as SQL NULL. The parameters are read from the URL query.

   **Target counts**: `GET /v1/outdials/target_counts` (body `outdial_ids`, at most 100) returns `total`, `idle`, `progressing` and `done` of the not deleted targets of every given outdial, with one query. `total` is the sum of the three; a row with another status is not counted. The counts are not part of the `Outdial` model and are never cached. At most 4 counts run at a time in one process and a request is answered after 2 seconds at the latest, otherwise 503. The service does not check ownership; api-manager asks only for outdials it has authorized.

4. **Soft deletes**: `tm_delete` is NULL for active records. List and available-target queries filter on it.

5. **Custom data**: `Outdial.data` and `OutdialTarget.data` are free text. The service stores and returns them and does not check that they are JSON. `bin-campaign-manager` does not pass them to the calls.

6. **Campaign association**: An outdial may be linked to a campaign via `campaign_id`. This is updated separately via `PUT /v1/outdials/{id}/campaign_id` and does not affect target status.

7. **Event publishing**: The service publishes `outdial_created`, `outdial_updated`, and `outdial_deleted` events to the global topic exchange `bin-manager.event`. No events are published for individual targets.

8. **No event subscriptions**: This service has no `subscribehandler`. It does not listen to events from other services.
