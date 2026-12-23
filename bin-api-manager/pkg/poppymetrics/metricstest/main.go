// Package metricstest reads the value of a metric for tests.
package metricstest

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// Value returns the value of the counter or gauge with exactly the labels in the default registry,
// or 0 when there is no such series.
func Value(t testing.TB, name string, labels map[string]string) float64 {
	t.Helper()

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("could not gather the metrics. err: %v", err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) != len(labels) {
				continue
			}
			match := true
			for _, l := range m.GetLabel() {
				if v, ok := labels[l.GetName()]; !ok || v != l.GetValue() {
					match = false
					break
				}
			}
			if match {
				return m.GetCounter().GetValue() + m.GetGauge().GetValue()
			}
		}
	}

	return 0
}

// Delta returns a function that tells how much the metric grew since the call of Delta.
func Delta(t testing.TB, name string, labels map[string]string) func() float64 {
	t.Helper()
	before := Value(t, name, labels)

	return func() float64 {
		t.Helper()
		return Value(t, name, labels) - before
	}
}
