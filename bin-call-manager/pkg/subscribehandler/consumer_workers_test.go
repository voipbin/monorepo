package subscribehandler

import "testing"

// Test_ConsumerWorkers pins the intended number of subscribe consumer workers. The prefetch of the
// subscribe queue follows this value, and the database pool of cmd/call-manager is sized from it.
func Test_ConsumerWorkers(t *testing.T) {
	if ConsumerWorkers != 24 {
		t.Errorf("ConsumerWorkers. expect: 24, got: %d", ConsumerWorkers)
	}
}
