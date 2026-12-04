package utterance

// list of utterance event types
const (
	EventTypeUtteranceCreated string = "interpret_utterance_created" // an utterance was translated and said
	EventTypeUtteranceFailed  string = "interpret_utterance_failed"  // an utterance failed at one stage (see Stage)
)
