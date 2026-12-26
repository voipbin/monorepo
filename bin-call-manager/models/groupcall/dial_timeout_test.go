package groupcall

import (
	"encoding/json"
	"testing"
)

// Test_Groupcall_DialTimeout_jsonRoundTrip: the groupcall is cached as JSON, and the next linear
// destination dials with the value read back from it.
func Test_Groupcall_DialTimeout_jsonRoundTrip(t *testing.T) {
	data, err := json.Marshal(&Groupcall{DialTimeout: 30500})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res := Groupcall{}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.DialTimeout != 30500 {
		t.Errorf("Wrong match. expect: 30500, got: %d", res.DialTimeout)
	}
}
