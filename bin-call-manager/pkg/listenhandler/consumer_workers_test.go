package listenhandler

import "testing"

// Test_ConsumerWorkers pins the number of RPC consumer workers. The database pool of
// cmd/call-manager is sized from it (each worker can hold a transaction).
func Test_ConsumerWorkers(t *testing.T) {
	if ConsumerWorkers != 10 {
		t.Errorf("ConsumerWorkers. expect: 10, got: %d", ConsumerWorkers)
	}
}
