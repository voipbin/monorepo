package verification

import "testing"

func Test_IsReservedKey(t *testing.T) {
	for key, expect := range map[string]bool{"verify.state": true, " VERIFY.email ": true, "verification.note": false, "verify": false} {
		if got := IsReservedKey(key); got != expect {
			t.Errorf("%q: %v", key, got)
		}
	}
}
