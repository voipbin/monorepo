package verification

import (
	"testing"
	"time"
)

// The public documentation promises these numbers. A change of one of them is a change of the
// documented behavior, so it has to change this test and the documents together.
func Test_limits(t *testing.T) {
	if CodeTTL != 5*time.Minute || MaxAttempts != 3 || VerifiedTTL != 30*time.Minute || Cooldown != 30*time.Second {
		t.Errorf("Wrong match. code: %v, attempts: %d, verified: %v, cooldown: %v", CodeTTL, MaxAttempts, VerifiedTTL, Cooldown)
	}
	if ConversationMax != 5 || Number10mMax != 3 || Number24hMax != 10 || WidgetDailyMax != 300 {
		t.Errorf("Wrong match. conversation: %d, number 10m: %d, number 24h: %d, widget: %d", ConversationMax, Number10mMax, Number24hMax, WidgetDailyMax)
	}
}
