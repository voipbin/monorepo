# Domain: bin-campaign-manager

## Domain Entities

### Campaign

An outbound calling campaign that orchestrates mass dialing operations. A campaign references an outdial (target list), an outplan (dialing config), and optionally a queue (for service level throttling). It runs through a list of destinations and tracks success/failure rates.

Key fields: `customer_id`, `name`, `status`, `outdial_id` (target contact list), `outplan_id`, `queue_id` (optional — for service level), `actions` (flow actions to execute on connect), `service_level`, `next_campaign_id`.

Statuses: `stop`, `run`, `stopping`.

### Campaigncall

A single call attempt within a campaign. Each campaigncall has up to 5 destination addresses, independent retry counters per destination, and references either a Call (in call-manager) or an Activeflow (in flow-manager) for the actual call.

Key fields: `campaign_id`, `reference_id` (UUID of the Call or Activeflow), `reference_type`, `destination_0` through `destination_4` (phone numbers to try), `try_0` through `try_4` (attempt counts per destination), `status`.

Statuses: `dialing`, `progressing`, `done`.

### Outplan

Dialing configuration shared across one or more campaigns. Defines the dial timing and retry policy.

Key fields: `customer_id`, `name`, `source` (caller ID to use), `dial_timeout` (milliseconds to wait for answer, used by `call` campaigns: 0 is the default of 60000, otherwise 5000 to 120000; a stored value outside of this range is dialed with the default), `try_interval` (milliseconds between retries), `max_try_count_0` through `max_try_count_4` (max retries per destination slot), `dials` (list of phone numbers or patterns to dial).

### ReconcileResult (VOIP-1444)

The result of a single orphaned-flow reconciliation pass
(`pkg/campaignhandler.ReconcileOrphanedFlows`, `models/campaign/reconcile.go`).
This is a domain type that also serves directly as the wire shape for
`POST /v1/campaigns/flows/reconcile`'s response (style (A): the
`listenhandler` marshals it as-is, with no separate `response.*` DTO — see
the root CLAUDE.md's transport-DTO layering rule).

Key fields: `cleaned` (orphaned flows successfully deleted this pass),
`skipped` (candidates needing no action: flow already deleted, a typed
not-found from `bin-flow-manager`, or the defensive nil-`TMDelete` guard),
`failed` (row-level failures — a non-not-found `FlowV1FlowGet` error or a
`FlowV1FlowDelete` error on a genuine orphan; both share one counter, see
[docs/operations.md](operations.md#orphaned-flow-reconciliation-voip-1444)),
`saturated` (this pass's batch reached the compiled `scanLimit`;
informational only), `recent_saturated` (the actionable rate-risk signal —
deletions within the caller-supplied `recent_interval_sec` alone already
fill `scanLimit`), `partial` (the pass's own self-imposed timeout cut the
RPC loop short before every candidate was examined).

`err` from `ReconcileOrphanedFlows` is non-nil only when the initial
`CampaignListDeletedSince` (`pkg/dbhandler/campaign.go`) query itself
fails; every other outcome is counted in `ReconcileResult`, never
propagated as an error.

### Campaigncall ReconcileResult

The response of `POST /v1/campaigncalls/reconcile` (`models/campaigncall/reconcile.go`), marshaled as is.

Key fields: `checked` (open campaigncalls examined), `finished` (finished by this pass), `skipped` (still in progress or finished by somebody else), `failed` (state unknown or a step failed, tried again by a later pass), `stopped` (stopping campaigns changed to stop), `partial` (the pass reached its row or time limit).

## Key Business Rules

1. **Campaign status controls dialing**: Only campaigns in `run` status make new call attempts. A campaign in `stop` state will not dial. The `stopping` state is a transitional state while in-progress calls are being wrapped up before the campaign fully stops.

2. **Service level throttles concurrency**: If a `queue_id` is set on the campaign, the `service_level` (percentage) controls how many concurrent calls are made relative to available queue agents. This prevents overwhelming the agent pool.

3. **Each campaigncall has multiple destination slots**: A single campaigncall can hold up to 5 phone numbers (destination_0 through destination_4). Each slot has its own retry counter (`try_0` through `try_4`). This enables failover dialing within a single contact record.

4. **Call outcomes drive retry logic**: This service subscribes to call-manager and flow-manager events. When a call ends with a non-answer result (busy, no answer, error), the campaigncall's retry counter is incremented and another attempt may be scheduled per outplan policy.

5. **Normal end**: A campaign ends by itself (`run` -> `stop`) when `end_handle` is `stop`, no campaigncall is ongoing, a second target lookup succeeds and returns nothing, and its outdial is set, can be read and is not deleted. Exhausted attempts and an empty outdial count. This applies to `call` and `flow` campaigns, so a `flow` campaign stays in `run` until its last activeflow ends. A user stop, an error, a missing or deleted outdial and `end_handle=continue` are not a normal end.

   **Next campaign chaining**: After a normal end, `next_campaign_id` is started once, if it exists, belongs to the same customer, is not deleted, is `stop` with a stopped execution, passes the resource validation of a manual start, and the chain does not loop. Otherwise it is skipped and logged; there is no retry. Saving a `next_campaign_id` (create, `resource_info`, `next_campaign_id`) requires an existing campaign of the same customer and refuses a loop, including the campaign itself, with `CAMPAIGN_CHAIN_LOOP`.

   **State writes**: `execute` marks a live execution loop. Starting, resuming, ending, stopping and deleting are conditional updates on `status` and `execute` (`campaignUpdateIf`), and they decide from the database, not from the cache.

6. **Events published on campaign state changes**: Campaign created, deleted, updated, and status change (run/stop/stopping) events are published to `bin-manager.campaign-manager.event` for downstream consumers. See [Published Events](#published-events) below.

7. **Actions define on-connect behavior**: The campaign's `actions` field specifies the flow actions to execute when a call is answered (e.g., play a message, transfer to queue). This is analogous to the flow actions in a call flow.

**Refused dials**: a dial error fails only its target, and the execution goes on, when it is a `call-manager` `DESTINATION_NOT_WHITELISTED` or `NO_ROUTE_AVAILABLE` error, or when the destination of a `call` campaign is not of type `sip` or `tel` (checked here, before asking call-manager). Every other error stops the execution. The refused attempt counts as a try.

**Finishing once**: a campaigncall is finished by claiming its empty `result` with a conditional update, then updating the outdial target, then marking it `done`. Among concurrent finishers only the one that claimed it updates the target, publishes and counts. A success that arrives after a recorded failure corrects the result and the target, and publishes and counts again when the campaigncall was done already. Campaign changes to `stopping` and `stop` are conditional updates too, so their webhooks are sent once.

**Dialing and end handling**: a destination slot without a `target` is never selected. A `call` campaign with `end_handle = stop` and no available outdial target keeps executing while a campaigncall is `dialing` or `progressing`, and stops when a second lookup also finds nothing. `campaigncallHandler.Done` updates the outdial target before it marks the campaigncall `done`, which that check relies on. A `call` campaign whose outplan has no source stops its execution without dialing.

## Published Events

Every event below is published to the per-service fanout exchange `bin-manager.campaign-manager.event`, and — since VOIP-1405 — also to the global topic exchange `bin-manager.event` with the routing key `campaign-manager.<resource>.<campaign-id>.<action>`. The third key segment is the *subscription address*: it is always the campaign-id, across both resource namespaces, so one campaign is followed with `campaign-manager.campaign.<id>.#` and `campaign-manager.campaigncall.<id>.#`.

| Event | Data | Topic routing key |
|---|---|---|
| `campaign_created` | `campaign.Campaign` | `campaign-manager.campaign.<campaign-id>.created` |
| `campaign_updated` | `campaign.Campaign` | `campaign-manager.campaign.<campaign-id>.updated` |
| `campaign_deleted` | `campaign.Campaign` | `campaign-manager.campaign.<campaign-id>.deleted` |
| `campaign_status_run` | `campaign.Campaign` | `campaign-manager.campaign.<campaign-id>.status_run` |
| `campaign_status_stopping` | `campaign.Campaign` | `campaign-manager.campaign.<campaign-id>.status_stopping` |
| `campaign_status_stop` | `campaign.Campaign` | `campaign-manager.campaign.<campaign-id>.status_stop` |
| `campaigncall_created` | `campaigncall.Campaigncall` | `campaign-manager.campaigncall.<campaign-id>.created` |
| `campaigncall_updated` | `campaigncall.Campaigncall` | `campaign-manager.campaigncall.<campaign-id>.updated` |
| `campaigncall_deleted` | `campaigncall.Campaigncall` | `campaign-manager.campaigncall.<campaign-id>.deleted` |

The event type splits on its FIRST underscore into `<resource>_<action>`, which is why the status trio keeps `status_` in the action segment.

`Campaigncall` implements `eventtopic.SubscriptionIdentifier` (pointer receiver) returning `CampaignID`: its own id is stable but is not a subscription axis — it first becomes known inside its own `campaigncall_created` event, and every real consumption pattern follows a campaign. `Campaign` needs no override — its own id already is the subscription address. The `outplan_created/updated/deleted` constants in `models/outplan` have no publish site and are therefore not part of either stream.

## State Machines

### Campaign Status Lifecycle

```mermaid
stateDiagram-v2
    [*] --> stop : campaign created
    stop --> run : execute or status=run request
    run --> stopping : status=stop request while calls in progress
    run --> stop : status=stop request (no active calls) OR all campaigncalls done
    stopping --> stop : all active calls completed
```

A campaigncall of reference type `call` is finished by the hangup of its call. A campaigncall of reference type `flow` is finished when its activeflow ends (`activeflow_updated` with `status=ended`) or is deleted. Its result is `success`, which means that the flow ended, not that every action succeeded. It is `fail` when the activeflow could not be created or its execution could not be requested; if the flow ran nevertheless, its end corrects the result to `success`. A flow with actions left, or waiting in a `block` action, keeps its campaigncall `progressing`.

### Campaigncall Lifecycle

```mermaid
stateDiagram-v2
    [*] --> dialing : call attempt started
    dialing --> progressing : call answered
    dialing --> dialing : call failed, retry available
    dialing --> done : all retry slots exhausted OR max_try_count reached
    progressing --> done : call ended
```

A campaigncall that is already `done` is not completed again by a later call hangup, so a late failed hangup does not repeat the `campaigncall_updated` webhook or the outdial target update. The one exception is a late successful hangup after a recorded failure: it corrects the result to success and sets the outdial target to `done`.
