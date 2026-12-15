package listenhandler

import "testing"

// Test_ConsumerWorkers pins the number of RPC consumer workers. The prefetch of the request
// queue follows the same value, so a change here also changes how many requests one instance
// holds at a time.
func Test_ConsumerWorkers(t *testing.T) {
	if ConsumerWorkers != 20 {
		t.Errorf("ConsumerWorkers. expect: 20, got: %d", ConsumerWorkers)
	}
}
