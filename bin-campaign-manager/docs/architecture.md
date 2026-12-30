# Architecture: bin-campaign-manager

## Component Overview

```mermaid
graph TD
    CMD["cmd/campaign-manager"] --> LH["pkg/listenhandler\n(RabbitMQ RPC server)"]
    CMD --> SH["pkg/subscribehandler\n(Event consumer)"]

    LH --> CH["pkg/campaignhandler\n(Campaign business logic)"]
    LH --> CCH["pkg/campaigncallhandler\n(Call attempt management)"]
    LH --> OH["pkg/outplanhandler\n(Outplan/dial config)"]

    CH --> DBH["pkg/dbhandler\n(MySQL)"]
    CH --> Cache["pkg/cachehandler\n(Redis)"]
    CCH --> DBH
    CCH --> Cache
    OH --> DBH
```

## Layer Responsibilities

| Package | Role | Key Types |
|---------|------|-----------|
| `pkg/campaignhandler` | Campaign lifecycle: create, execute, status transitions (stop/run/stopping), service level management, next campaign chaining | `campaign.Campaign`, `campaign.Status` |
| `pkg/campaigncallhandler` | Individual call attempt management: create calls, track outcomes, retry logic | `campaigncall.Campaigncall`, `campaigncall.Status` |
| `pkg/outplanhandler` | Outplan CRUD: dialing configuration (timeouts, retries, source) | `outplan.Outplan` |
| `pkg/listenhandler` | RabbitMQ RPC request router (regex pattern matching) | `sock.Request`, `sock.Response` |
| `pkg/subscribehandler` | Consumes events from call-manager and flow-manager to track call outcomes | queue event structs |
| `pkg/dbhandler` | MySQL CRUD operations | all model structs |
| `migrations` | Embedded golang-migrate SQL files (service-owned schema of the three campaign tables); applied by `cmd/campaign-manager` at startup through `bin-common-handler/pkg/migrationhandler`, after the database connection and before the cache connection | `migrations.FS`, `migrations.VersionTable` |
| `pkg/cachehandler` | Redis fast-path lookups for campaigns and campaigncalls | `campaign.Campaign`, `campaigncall.Campaigncall` |
| `models/campaign` | Campaign data model, status constants, event types | `campaign.Campaign`, `campaign.Status` |
| `models/campaigncall` | Campaigncall data model, status constants | `campaigncall.Campaigncall`, `campaigncall.Status` |
| `models/outplan` | Outplan (dial configuration) data model | `outplan.Outplan` |

## Events Consumed

Since VOIP-1406 the subscribe queue `bin-manager.campaign-manager.subscribe` receives its service events through pattern bindings on the global topic exchange `bin-manager.event` (declared idempotently at boot), one pattern per dispatch pair:

| Pattern | Dispatch |
|---------|----------|
| `call-manager.call.*.hangup` | campaigncall outcome tracking on call hangup |
| `flow-manager.activeflow.*.deleted` | flow campaigncall completion on activeflow deletion (path for a missed end) |
| `flow-manager.activeflow.*.updated` | flow campaigncall completion when a campaign activeflow ends; events with another status or reference type are dropped before any query |

The exact pattern set is pinned by `pkg/subscribehandler/binding_golden_test.go`. As of VOIP-1407, topic-pattern binding via `topicPatterns`/`QueueBind` is the sole intake mechanism — the fanout `QueueSubscribe` calls to `bin-manager.call-manager.event` and `bin-manager.flow-manager.event`, and the fanout-unbind rollback surface they fed, have been removed from `Run()` entirely. A `QueueCreate`, `TopicCreateWithKind`, or `QueueBind` failure now fails `Run()` immediately (`return err`); there is no fanout fallback left to degrade to.

## Event Publishing

Both `cmd/campaign-manager` and `cmd/campaign-control` construct their NotifyHandler with `notifyhandler.WithGlobalTopicPublish()`. As of VOIP-1407, this makes the instance topic-ONLY: every event is published exclusively to the global topic exchange `bin-manager.event` with the routing key `campaign-manager.<resource>.<campaign-id>.<action>` — the per-service fanout exchange `bin-manager.campaign-manager.event` is no longer declared or published to (its removal from the broker is a separate, post-deployment operational runbook, see `docs/reference/rabbitmq-queues-reference.md`). A topic publish failure is logged (`Could not publish the call event`); the caller gets no error, because `PublishEvent` returns nothing. There is no fanout publish left to fall back on. See [docs/domain.md](domain.md) for the per-event routing keys and the monorepo `docs/plans/2026-08-27-voip-1404-global-topic-exchange-design.md` for the schema.

## Request Routing

Requests arrive via RabbitMQ queue `bin-manager.campaign-manager.request`. The `listenhandler` matches each request's URI against regex patterns and dispatches to the appropriate handler function.

| Route Pattern | Method | Description |
|---------------|--------|-------------|
| `/v1/campaigns$` | POST | Create a new campaign |
| `/v1/campaigns\?` | GET | List campaigns with filters/pagination |
| `/v1/campaigns/{{UUID}}$` | GET/PUT/DELETE | Get, update, or delete a campaign |
| `/v1/campaigns/{{UUID}}/execute$` | POST | Run one dial cycle of a campaign in `run` status (called by campaign-manager itself) |
| `/v1/campaigns/{{UUID}}/status$` | PUT | Start or stop a campaign (`run`, `stop`); `stop` sets `stopping` while calls are in progress or the execution still runs |
| `/v1/campaigns/{{UUID}}/service_level$` | PUT | Update campaign service level throttle |
| `/v1/campaigns/{{UUID}}/actions$` | PUT | Update campaign actions (flow actions to run on connect) |
| `/v1/campaigns/{{UUID}}/resource_info$` | PUT | Update the outplan, outdial, queue and next campaign of a campaign |
| `/v1/campaigns/{{UUID}}/next_campaign_id$` | PUT | Set the next campaign, started after this one ends normally. A loop is refused with `CAMPAIGN_CHAIN_LOOP` |
| `/v1/campaigns/flows/reconcile$` | POST | (VOIP-1444) Internal-only: scan campaigns deleted within a recent window and delete any still-live backing flow. Dispatched by the `bin-schedule-manager` "campaign-flow-reconcile" schedule (or a manual `/v1/schedules/{id}/execute`) — never exposed through `bin-api-manager`. See [docs/operations.md](operations.md#orphaned-flow-reconciliation-voip-1444). |
| `/v1/campaigncalls/reconcile$` | POST | Internal-only: finish the campaigncalls whose end was lost and stop the campaigns left stopping. Fired by the `bin-schedule-manager` "campaigncall-reconcile" schedule, never exposed through `bin-api-manager`. See [docs/operations.md](operations.md#lost-campaigncall-reconciliation). |
| `/v1/campaigncalls\?` | GET | List campaigncalls with filters/pagination |
| `/v1/campaigncalls/{{UUID}}$` | GET/DELETE | Get or delete a campaigncall |
| `/v1/outplans$` | POST | Create a new outplan |
| `/v1/outplans\?` | GET | List outplans with filters/pagination |
| `/v1/outplans/{{UUID}}$` | GET/PUT/DELETE | Get, update, or delete an outplan |
| `/v1/outplans/{{UUID}}/dials$` | PUT | Update the dial settings (source, timeout, try interval, max try counts) of an outplan |
