package callhandler

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// VOIP-1794: helpers to assert the stages of call_manager_stasis_start_stage_seconds that a start path observed.

const stageMetricName = "call_manager_stasis_start_stage_seconds"

// stageSnapshot returns the sample count of every stage series.
func stageSnapshot(t *testing.T) map[string]uint64 {
	t.Helper()

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("Could not gather the metrics. err: %v", err)
	}

	res := map[string]uint64{}
	for _, family := range families {
		if family.GetName() != stageMetricName {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "stage" {
					res[label.GetValue()] = metric.GetHistogram().GetSampleCount()
				}
			}
		}
	}

	return res
}

// assertStageDelta checks that exactly the expected stages were observed, each as many times as given, since the snapshot.
func assertStageDelta(t *testing.T, before map[string]uint64, expect map[string]uint64) {
	t.Helper()

	after := stageSnapshot(t)

	got := map[string]uint64{}
	for stage, count := range after {
		if delta := count - before[stage]; delta != 0 {
			got[stage] = delta
		}
	}

	if len(got) != len(expect) {
		t.Errorf("Wrong match.\nexpect: %v\ngot:    %v", expect, got)
		return
	}
	for stage, count := range expect {
		if got[stage] != count {
			t.Errorf("Wrong match.\nexpect: %v\ngot:    %v", expect, got)
			return
		}
	}
}
