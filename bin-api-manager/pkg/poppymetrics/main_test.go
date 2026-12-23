package poppymetrics

import (
	"testing"

	"monorepo/bin-api-manager/pkg/poppymetrics/metricstest"

	"github.com/prometheus/client_golang/prometheus"
)

// seriesExists tells whether the series is registered, whatever its value is.
func seriesExists(t *testing.T, name string, label string, value string) bool {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("could not gather. err: %v", err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == label && l.GetValue() == value {
					return true
				}
			}
		}
	}

	return false
}

func Test_initialSeries(t *testing.T) {
	for _, v := range []string{"sent", "refused_number", "failed", "limit_unavailable"} {
		if !seriesExists(t, "api_manager_poppy_sms_send_total", "result", v) {
			t.Errorf("Wrong match. no series: %s", v)
		}
	}
	for _, v := range []string{"resend", "phone_hour", "phone_day", "address_hour", "address_day", "config_day", "flow"} {
		if !seriesExists(t, "api_manager_poppy_sms_limit_total", "limit", v) {
			t.Errorf("Wrong match. no series: %s", v)
		}
	}
}

func Test_SignInPage_emptyValuesAreNone(t *testing.T) {
	delta := metricstest.Delta(t, "api_manager_poppy_sign_in_page_total", map[string]string{"mode": "device", "screen": "phone", "error": "none", "note": "none"})
	SignInPage(true, "phone", "", "")
	if got := delta(); got != 1 {
		t.Errorf("Wrong match. got: %v", got)
	}
}
