# Exclude deleted resources from lists (VOIP-1852)

## Problem
Some list APIs of bin-api-manager return soft-deleted resources (with `tm_delete` set). A client that treats such a resource
as not existing, as the campaign detail page of the admin console does, then lists a resource it cannot show.
The owning services apply only the filters they receive, and these seven list functions do not send `deleted: false`:
`CampaignGetsByCustomerID`, `CampaigncallList`, `CampaigncallGetsByCampaignID`, `OutplanGetsByCustomerID`,
`OutdialGetsByCustomerID`, `TagList`, `ServiceAgentTagList`.

## Decision
Add `FieldDeleted: false` to the filters of the seven functions, as `FlowList` and other lists already do.
The services turn it into `tm_delete IS NULL`. No change in other services, schema, or the OpenAPI spec.

Alternatives rejected:
- A fixed `tm_delete IS NULL` condition in the list queries of each owning service: needs changes in three services and
  would contradict an explicit `deleted: true` filter. Sending the filter from the caller is the existing pattern.
- A query option to include deleted resources: not requested.

## Behavior change
- The `GET` lists of campaigns, campaigncalls (all and per campaign), outplans, outdials, tags and service agent tags
  no longer contain deleted resources. Counts that clients derive from these lists go down accordingly.
- A deleted tag that is still attached to a resource stays attached, but its name can no longer be resolved from the tag list.
  Removing it in a UI may not be possible where the UI only offers the listed tags.
- Unchanged: single resource `GET`, delete responses, page tokens (based on `tm_create`), permission checks.

## Verification
One test per function that compares the exact filters; each fails before the change and passes after it.

## Out of scope
Message lists, talk message lists, cleanup of deleted tags on other resources, documentation of `tm_delete` sentinel values.
