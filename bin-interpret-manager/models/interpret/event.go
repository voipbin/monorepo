package interpret

// list of interpret event types
const (
	EventTypeInterpretCreated string = "interpret_created" // the session became progressing
	EventTypeInterpretEnded   string = "interpret_ended"   // the session ended (end_reason is set)
	EventTypeInterpretDeleted string = "interpret_deleted" // the session was deleted
)
