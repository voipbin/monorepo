# bin-timeline-manager Domain

## Domain Entities

### Event

A timeline record representing something that happened to a resource in the platform. Stored in ClickHouse `events` table.

| Field | Type | Description |
|-------|------|-------------|
| `timestamp` | `DateTime64(3)` | When this service received the event |
| `publisher` | `LowCardinality(String)` | Service that emitted the event (e.g., `call-manager`, `flow-manager`) |
| `event_type` | `LowCardinality(String)` | Event type identifier (e.g., `call_hangup`, `activeflow_created`) |
| `data_type` | `LowCardinality(String)` | Content type of `data` |
| `data` | `String` | JSON payload with event details |
| `resource_id` | `String` (MATERIALIZED) | `id` of `data`: the affected resource |
| `activeflow_id` | `String` (MATERIALIZED) | Activeflow of the event, from `data` |

ClickHouse schema uses `MergeTree()` engine ordered by `(event_type, timestamp)`, with bloom filter indexes on `resource_id` and `activeflow_id` for per-resource queries.

**Go domain model** (`models/event/event.go`) (`pkg/dbhandler` scans `publisher` into a `string` and converts it):
- `Publisher commonoutline.ServiceName`
- `EventType string`
- `Data json.RawMessage`

### Event Query Request

API DTO for listing events (richer types used here, converted before DB call):

| Field | Type | Description |
|-------|------|-------------|
| `Publisher` | `ServiceName` | Required — filter by publishing service |
| `ResourceID` | `uuid.UUID` | Required — filter by resource ID |
| `Events` | `[]string` | Required — event-type patterns (supports wildcards like `activeflow_*`) |
| `PageSize` | `int` | Optional — results per page (default: 100, max: 1000) |
| `PageToken` | `string` | Optional — opaque cursor for next page |

### Resource Correlation

A correlation graph links every resource that shares the same `activeflow_id`.
`activeflow_id` is the universal correlation key across most VoIPBin resources
(call, recording, confbridge, aicall, ai message, summary, transcribe,
conferencecall, queuecall). Given any one resource id, the service reverse-looks
up its `activeflow_id` (from the MATERIALIZED column) and returns all sibling
resources grouped by publisher.

| Field | Type | Description |
|-------|------|-------------|
| `ResourceID` | `uuid.UUID` | The queried resource id |
| `ResourceFound` | `bool` | Whether any event exists for the id (distinguishes "never seen" from "seen but no activeflow") |
| `ActiveflowID` | `uuid.UUID` | The resolved activeflow; `uuid.Nil` when none |
| `Truncated` | `bool` | `true` when the graph exceeded the 100-resource cap |
| `Resources` | `[]PublisherGroup` | Deduplicated resources grouped by publisher, each with `event_types`, `first_seen`, `last_seen` |

Known gap: `message-manager` (SMS) and `transfer-manager` resources do not carry
`activeflow_id` in their event payloads, so they are not captured. If they later
emit `activeflow_id`, they are picked up automatically (MATERIALIZED extraction).

## Key Business Rules

### Read-Only Query API

This service does **not** write events via its RPC API. Events enter ClickHouse through a separate subscription path (the subscribe handler). The RPC listen path only reads them.

### Event-Type Wildcard Matching

Event type filters support suffix wildcards (e.g., `activeflow_*` matches `activeflow_created`, `activeflow_updated`, `activeflow_ended`). Pattern matching is applied at the ClickHouse query layer.

### Batch Insert on Subscribe

The subscribe handler processes incoming events in batches before inserting into ClickHouse. Metrics track both batch insert time and batch size to monitor ingestion performance.

### SIP Analysis via Homer

The `/v1/sip/analysis` and `/v1/sip/pcap` endpoints proxy requests to a Homer API instance (configured via `homer_api_address` and `homer_auth_token`). Homer stores SIP signalling capture data separately from the event timeline.

Homer keeps INVITE-family messages (INVITE, ACK, BYE, CANCEL, UPDATE, PRACK, REFER, INFO, NOTIFY) in its call table and other methods such as OPTIONS in its default table. The SIP PCAP export (`homerhandler.GetPcap`) searches the call table (search key `1_call`) first. When that answer holds no packet (empty, or only the 24 byte pcap global header) it searches the default table (`1_default`) once and returns that answer, which is how the OPTIONS packets of a provider diagnosis are found. A failure of the second search is logged and the call table answer is returned, except when the context is cancelled. The SIP message list (`GetSIPMessages`) and the RTCP export (`5_default`) are unchanged.

### Event Sources Subscribed

One queue, `bin-manager.timeline-manager.subscribe`, receives the events of every service, of webhook-manager and of Asterisk. See [dependencies.md](dependencies.md) for its exchanges.

These events are stored verbatim in ClickHouse.
