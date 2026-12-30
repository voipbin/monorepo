# Outdial target counts

## Problem

A list of campaigns wants to show progress per contact list (outdial). The API has no
count, so a client has to page through every target (100 per request) and count.

## Contract

`GET /v1.0/outdials` (each item) and `GET /v1.0/outdials/{id}` gain one optional field:

```json
"target_counts": { "total": 90, "idle": 48, "progressing": 2, "done": 40 }
```

- Only targets that are not deleted are counted. `total` is `idle + progressing + done`.
  A row with any other status is not counted anywhere.
- An outdial with no targets has four zeros.
- `idle`: not being dialed and not finished. It includes targets still waiting, targets that
  are not dialed again because their retries are used up, targets without a usable
  destination and the unfinished targets of a deleted outdial. `progressing`: being dialed. `done`: finished successfully (a call
  campaign: the call ended with a normal hangup; a flow campaign: the activeflow ended or was
  removed, which does not tell a finished flow from a failed one).
- The field is absent when the count could not be read. A client must treat "absent" as
  "unknown", never as zero.
- The field is absent from the create, update and delete responses and from webhook events.
- A deleted outdial keeps its targets, so reading it by id still returns their counts.

## Design

### A separate read in outdial-manager

New internal request `GET /v1/outdials/target_counts` with body `{"outdial_ids": [...]}`
(at most 100 ids, the largest public page size). The answer is a map from outdial id to
the four numbers, with one entry for every requested id. One SQL statement:

```sql
SELECT outdial_id, status, COUNT(*) FROM outdial_outdialtargets
WHERE outdial_id IN (?, ...) AND tm_delete IS NULL
GROUP BY outdial_id, status
```

The `Outdial` model, its cache and the existing get and list requests do not change. So a
count can never be cached, campaign-manager (which reads outdials while it runs campaigns)
pays nothing, and no webhook event or mutation response can carry a made up zero.

outdial-manager does not check ownership. As for every other read, api-manager does it:
it asks only for ids of outdials it has already authorized.

### The internal request

| Case | Answer |
|---|---|
| Success | 200, one entry for every requested id |
| Body not readable, no id, more than 100 ids or a nil id | 400 |
| Too many counts running, or not finished within 2 seconds | 503 |
| Database error | the error response of every other request of this service |

A row whose `status` is NULL or unknown is skipped; it does not fail the request.

### Protecting the dialing requests

The count shares the request queue and its 10 workers with the dialing requests (available
targets, set progressing, set status), and the database with them.

- At most 4 count statements run at the same time in one process. A further request is
  answered at once and does not wait.
- A request is answered after 2 seconds at the latest. The statement is not abandoned: it
  keeps its place among the 4 until it has really returned, so slow counts cannot pile up on
  the database. A 30 second limit frees the place if the connection hangs.

So a count never holds more than 4 workers, nor any of them longer than about 2 seconds.
The 30 second limit only closes the connection: a statement that outlives it can still run on
the database. The refusal and the deadline are logged with different reasons.

### api-manager

`OutdialGet` (after the permission check) and `OutdialGetsByCustomerID` ask for the counts
and set `target_counts` on the `WebhookMessage`. The field is a pointer with `omitempty`,
and `ConvertWebhookMessage` leaves it nil. An empty page sends no request.

Any failure of the count (an outdial-manager that does not have the request yet, a 503, a
transport error) is logged and the outdials are returned without the field. An id that is
missing from a successful answer also gets no field. Failing the whole request is rejected:
the list is used to pick a contact list and must keep working, and the two services deploy
independently.

One statement counts the whole page, so one outdial that is too large to count in time
removes the field from every item of that page.

The count is read after the outdials, so a public request takes longer by the count, at most
the 3 second RPC timeout.

The RPC circuit breaker of api-manager is shared by all outdial requests, and only a request
without an answer counts as a failure. The 2 second answer leaves 1 second of the RPC timeout
for queueing. The count is sent with a context that is not canceled when the HTTP client goes
away, so an abandoned page load is not recorded as a failure.

### Documents

OpenAPI (`target_counts`, optional) with the generated types, the docsdev outdial struct page
and HTML, the docsdev pages that describe `done` as including used up retries (outdial
overview, outdial target struct, campaign overview, outplan overview), and the outdial-manager `docs/`.

## Alternatives rejected

- A query flag on the existing get and list: touches the path campaign-manager uses and
  needs a field on the cached model.
- A field filled by outdial-manager on every get: the same, and every caller pays.
- A separate queue for counts: more queues and monitoring for no more protection than the
  limit gives at this size.
- A covering index `(outdial_id, tm_delete, status)`: needs a schema change and is not needed
  at the measured sizes (below). Add it if count deadlines show up in the logs.

## Measurements

Local containers with generated rows (10 percent deleted), default buffer pool, existing
index on `outdial_id` only.

| Data | MariaDB 12.3 | MySQL 8.0 |
|---|---|---|
| 2.1M rows; one outdial with 100k targets (cold / warm) | 0.70s / 0.13s, index ref | 0.43s / 0.21s, index ref |
| 2.1M rows; 100 outdials with 1000 targets each (cold / warm) | 0.59s / 0.12s, index range | 0.19s / 0.15s, index range |
| 1.1M rows; one of 11 outdials with 100k targets each | 1.1 to 1.6s, full scan | 0.2s, index ref |
| 1.1M rows; all 11 outdials (the whole table) | 2.1 to 2.6s, full scan | 1.4 to 1.7s, full scan |

With the covering index the last two cases took 0.05s and 0.5 to 0.7s. When the requested
outdials are a large part of the table the count can pass the deadline; the field is then
absent.
