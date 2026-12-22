# Delete the flow when campaign creation fails (VOIP-1824)

## Problem

`campaignHandler.Create` creates a persistent campaign flow and then saves the campaign. When the save fails, nothing owns the flow, and it stays counted against the per-customer flow cap. `ReconcileOrphanedFlows` cannot find it because it starts from deleted campaign rows.

## Design

- When `db.CampaignCreate` returns an error, call `FlowV1FlowDelete` once with the id of the flow just created, then return the original save error unchanged.
- If the delete also returns an error, log it at Error level with `flow_id` and `customer_id`, and still return the save error. The log does not prove that the flow is left behind (for example, on an RPC timeout the delete may still be applied), so an operator checks the flow by id.
- No other path deletes the flow. A `Get` or `updateReferencedResources` failure happens after the campaign row exists and references the flow.

## Decisions

- Ambiguous commit (the insert is applied but the connection reports an error) is not detected, the same as the cleanup in the other create handlers.
- No metric. `campaign_flow_delete_failed_total` is defined for failures during campaign delete.
- The request context is passed through: both callers (listen handler and `campaign-control`) use a background context.

## Side effects

A failed save now costs one more flow-manager RPC and one `flow_deleted` event. If flow-manager is slow, the API caller can get a timeout instead of the save error.
