package listenhandler

import "testing"

// Test_ConsumerWorkers pins the number of RPC consumer workers of one instance. A change of the
// value has to be a deliberate one: it changes how many requests, and so how many downstream RPCs
// and Redis commands, one instance handles at the same time.
func Test_ConsumerWorkers(t *testing.T) {
	tests := []struct {
		name string

		expectRes int
	}{
		{
			name: "normal",

			expectRes: 20,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if ConsumerWorkers != tt.expectRes {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectRes, ConsumerWorkers)
			}
		})
	}
}
