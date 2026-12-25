package campaigncall

// ReconcileResult is the result of one pass over the open campaigncalls and the stopping campaigns. It is
// also the wire shape of the response of POST /v1/campaigncalls/reconcile.
type ReconcileResult struct {
	// Checked is the number of open campaigncalls looked at.
	Checked int `json:"checked"`

	// Finished is the number of campaigncalls the pass finished.
	Finished int `json:"finished"`

	// Skipped is the number of campaigncalls that needed nothing yet.
	Skipped int `json:"skipped"`

	// Failed is the number of campaigncalls and campaigns that could not be resolved.
	Failed int `json:"failed"`

	// Stopped is the number of stopping campaigns the pass stopped.
	Stopped int `json:"stopped"`

	// Partial is true when the pass ran out of its time or row budget.
	Partial bool `json:"partial"`
}
