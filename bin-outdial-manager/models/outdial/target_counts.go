package outdial

// TargetCounts is the number of targets of an outdial that are not deleted, by status.
// Total is Idle + Progressing + Done.
type TargetCounts struct {
	Total       int `json:"total"`
	Idle        int `json:"idle"`
	Progressing int `json:"progressing"`
	Done        int `json:"done"`
}
