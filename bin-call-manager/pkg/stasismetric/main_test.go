package stasismetric

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func sampleCount(t *testing.T, level string, stage Stage) uint64 {
	t.Helper()

	var out dto.Metric
	if err := promStage.WithLabelValues(level, string(stage)).(prometheus.Metric).Write(&out); err != nil {
		t.Fatalf("Could not write the metric. err: %v", err)
	}

	return out.GetHistogram().GetSampleCount()
}

func Test_Timer_Done(t *testing.T) {
	for stage, level := range levels {
		before := sampleCount(t, level, stage)

		timer := Start(stage)
		timer.Done()

		if got := sampleCount(t, level, stage) - before; got != 1 {
			t.Errorf("Wrong match. stage: %s, delta: %d, expect: 1", stage, got)
		}
	}
}

func Test_Timer_Done_unknownStage(t *testing.T) {
	// an unknown stage is not observed, so the label cannot get a value outside the fixed set.
	Start(Stage("no_such_stage")).Done()

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "stage" && label.GetValue() == "no_such_stage" {
					t.Errorf("Wrong match. the unknown stage was observed")
				}
			}
		}
	}
}

// Test_levels pins the fixed set: 4 stages of level top and 12 of level sub.
func Test_levels(t *testing.T) {
	top, sub := 0, 0
	for _, level := range levels {
		switch level {
		case levelTop:
			top++
		case levelSub:
			sub++
		default:
			t.Errorf("Wrong match. unknown level: %s", level)
		}
	}

	if top != 4 || sub != 12 {
		t.Errorf("Wrong match. top: %d, sub: %d, expect: 4 and 12", top, sub)
	}
}
