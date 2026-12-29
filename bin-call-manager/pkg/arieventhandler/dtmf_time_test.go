package arieventhandler

import (
	"testing"
	"time"

	"monorepo/bin-call-manager/models/ari"
)

func Test_dtmfPressedAt(t *testing.T) {
	expect := time.Date(2026, 12, 29, 1, 2, 3, 456000000, time.UTC)
	for _, ts := range []ari.Timestamp{"2026-12-29T01:02:03.456+0000", "2026-12-29T01:02:03.456"} {
		if got := dtmfPressedAt(ts); got == nil || !got.Equal(expect) {
			t.Errorf("%s: %v", ts, got)
		}
	}
	if got := dtmfPressedAt(""); got != nil {
		t.Errorf("empty: %v", got)
	}
}
