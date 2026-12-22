# Implementation plan: delete the flow when campaign creation fails (VOIP-1824)

Design: [2026-12-22-delete-flow-on-campaign-create-failure-design.md](2026-12-22-delete-flow-on-campaign-create-failure-design.md)

## `pkg/campaignhandler/campaign.go`, `Create`

Only the `CampaignCreate` error branch changes:

```go
if errCreate := h.db.CampaignCreate(ctx, t); errCreate != nil {
	log.Errorf("Could not create the campaign. err: %v", errCreate)

	// no campaign row owns the flow. remove it so it does not count against the customer's flow cap.
	if _, errDelete := h.reqHandler.FlowV1FlowDelete(ctx, f.ID); errDelete != nil {
		log.WithField("flow_id", f.ID).Errorf("Could not delete the flow of the failed campaign. err: %v", errDelete)
	}
	return nil, errCreate
}
```

`log` already carries `func` and `customer_id`. No signature, mock or contract change.

## Tests (`pkg/campaignhandler/campaign_errors_test.go`, `Test_Create_errors`)

Written first and run against the unchanged code (expected: both cases below fail).

The save failure already logs one Error entry, so the cleanup log is identified as the Error entry that has a `flow_id` field. The test installs its own `logrustest` hook and restores the previous hooks after each case (as `captureLog` in `pkg/subscribehandler/failures_test.go` does) and compares the `flow_id` and `customer_id` values.

- `db create error`: expect `FlowV1FlowDelete(ctx, flowID)` once; the save error is returned; no cleanup log.
- New `db create error and flow delete error`: the delete returns an error; the save error (not the delete error) is returned; one cleanup Error entry with `flow_id` and `customer_id` whose message contains the delete error.

The other cases (flow create error, read back error, referenced resource update failure) and the success cases of `Test_Create` have no `FlowV1FlowDelete` expectation, so the strict gomock controller fails them if a delete is added there.

## Verification

`go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run -v --timeout 5m` in `bin-campaign-manager`. After the commit (the scripts compare committed lines), from the repository root: `bash scripts/check-test-conventions.sh` and `bash scripts/check-structure-conventions.sh`.
