package call

import "testing"

func Test_IsCallerIDPrivacyRequested(t *testing.T) {
	requested := map[DataType]string{DataTypeCallerIDPrivacyRequested: "true"}

	tests := []struct {
		name string

		call   *Call
		expect bool
	}{
		{"incoming with the request", &Call{Direction: DirectionIncoming, Data: requested}, true},
		{"outgoing with the request", &Call{Direction: DirectionOutgoing, Data: requested}, false},
		{"incoming with the anonymous flag only", &Call{Direction: DirectionIncoming, Data: map[DataType]string{DataTypeAnonymous: "true"}}, false},
		{"incoming without data", &Call{Direction: DirectionIncoming}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.call.IsCallerIDPrivacyRequested(); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}
