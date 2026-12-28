package poppymetrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func Test_EmailSend_EmailLimit(t *testing.T) {
	send := testutil.ToFloat64(emailSendTotal.WithLabelValues(EmailRefusedDestination))
	limit := testutil.ToFloat64(emailLimitTotal.WithLabelValues(LimitEmailDay))

	EmailSend(EmailRefusedDestination)
	EmailLimit(LimitEmailDay)

	if testutil.ToFloat64(emailSendTotal.WithLabelValues(EmailRefusedDestination))-send != 1 ||
		testutil.ToFloat64(emailLimitTotal.WithLabelValues(LimitEmailDay))-limit != 1 {
		t.Errorf("Wrong match. the email counters did not move by one")
	}
}
