package interpret

// ReapCandidates are the sessions that the reaper has to look at, found by one scan.
// The scan does not skip soft deleted rows: the media of a deleted session still has to be
// cleaned up.
type ReapCandidates struct {
	Stuck      []*Interpret // starting or ending, and not touched since the stuck limit
	RotateDue  []*Interpret // progressing, and the transcribe rotation is due
	Initiating []*Interpret // initiating, and older than the pending limit
}

// IsEmpty returns true when the scan found nothing.
func (h *ReapCandidates) IsEmpty() bool {
	return len(h.Stuck) == 0 && len(h.RotateDue) == 0 && len(h.Initiating) == 0
}
