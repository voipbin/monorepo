package runtimemetrics

import (
	"errors"
	"sort"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

// addedNames is the set of metric names the scheduler rule (^/sched/.*) adds to the default Go collector
// of client_golang. A client_golang upgrade that changes the set must be noticed here.
var addedNames = []string{
	"go_sched_goroutines_created_goroutines_total",
	"go_sched_goroutines_goroutines",
	"go_sched_goroutines_not_in_go_goroutines",
	"go_sched_goroutines_runnable_goroutines",
	"go_sched_goroutines_running_goroutines",
	"go_sched_goroutines_waiting_goroutines",
	"go_sched_latencies_seconds",
	"go_sched_pauses_stopping_gc_seconds",
	"go_sched_pauses_stopping_other_seconds",
	"go_sched_pauses_total_gc_seconds",
	"go_sched_pauses_total_other_seconds",
	"go_sched_threads_total_threads",
}

type family struct {
	series int
	labels string // sorted label keys of the first series, joined
}

func gather(t *testing.T, g prometheus.Gatherer) map[string]family {
	t.Helper()

	mfs, err := g.Gather()
	if err != nil {
		t.Fatalf("could not gather. err: %v", err)
	}

	res := map[string]family{}
	for _, mf := range mfs {
		f := family{series: len(mf.GetMetric())}
		if len(mf.GetMetric()) > 0 {
			var keys []string
			for _, l := range mf.GetMetric()[0].GetLabel() {
				keys = append(keys, l.GetName())
			}
			sort.Strings(keys)
			for _, k := range keys {
				f.labels += k + ","
			}
		}
		res[mf.GetName()] = f
	}
	return res
}

func newRegistryWithDefaultCollector(t *testing.T) *prometheus.Registry {
	t.Helper()

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector())
	return reg
}

func totalSeries(m map[string]family) int {
	n := 0
	for _, f := range m {
		n += f.series
	}
	return n
}

func Test_register_namesAndLabels(t *testing.T) {
	reg := newRegistryWithDefaultCollector(t)
	before := gather(t, reg)

	register(reg)
	after := gather(t, reg)

	for name, f := range before {
		got, ok := after[name]
		if !ok {
			t.Errorf("metric lost: %s", name)
			continue
		}
		if got.labels != f.labels {
			t.Errorf("label keys of %s changed. expect: %q, got: %q", name, f.labels, got.labels)
		}
	}

	var added []string
	for name := range after {
		if _, ok := before[name]; !ok {
			added = append(added, name)
		}
	}
	sort.Strings(added)

	if len(added) != len(addedNames) {
		t.Fatalf("added names differ. expect: %v, got: %v", addedNames, added)
	}
	for i := range added {
		if added[i] != addedNames[i] {
			t.Fatalf("added names differ. expect: %v, got: %v", addedNames, added)
		}
	}

	for _, name := range []string{"go_goroutines", "go_gc_duration_seconds", "go_sched_gomaxprocs_threads", "go_sched_latencies_seconds"} {
		if _, ok := after[name]; !ok {
			t.Errorf("metric missing: %s", name)
		}
	}

	t.Logf("metric children before: %d, after: %d (a histogram counts as one)", totalSeries(before), totalSeries(after))
}

func Test_register_keepsOtherCollectors(t *testing.T) {
	reg := newRegistryWithDefaultCollector(t)
	other := prometheus.NewGauge(prometheus.GaugeOpts{Name: "test_other_collector", Help: "stand-in for another collector"})
	reg.MustRegister(other)

	register(reg)

	if _, ok := gather(t, reg)["test_other_collector"]; !ok {
		t.Errorf("another collector was removed")
	}
}

func Test_register_repeated(t *testing.T) {
	tests := []struct {
		name  string
		calls int
	}{
		{"twice", 2},
		{"three times", 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := newRegistryWithDefaultCollector(t)
			register(reg)
			first := gather(t, reg)

			for i := 1; i < tt.calls; i++ {
				stub := &errRegisterer{Registerer: reg}
				register(stub)
				if stub.errs != 0 {
					t.Errorf("repeated call returned an error from Register: %d", stub.errs)
				}
			}

			got := gather(t, reg)
			if len(got) != len(first) {
				t.Errorf("name set changed. expect: %d, got: %d", len(first), len(got))
			}
			if _, ok := got["go_sched_latencies_seconds"]; !ok {
				t.Errorf("go_sched_latencies_seconds missing")
			}
		})
	}
}

func Test_register_emptyRegistry(t *testing.T) {
	reg := prometheus.NewRegistry()

	register(reg)
	register(reg)

	got := gather(t, reg)
	for _, name := range addedNames {
		if _, ok := got[name]; !ok {
			t.Errorf("metric missing: %s", name)
		}
	}
}

func Test_register_concurrent(t *testing.T) {
	reg := newRegistryWithDefaultCollector(t)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			register(reg)
		}()
	}
	wg.Wait()

	// The calls are not atomic, so an error may be logged during the race. Only the final state is asserted.
	register(reg)
	got := gather(t, reg)
	for _, name := range append([]string{"go_goroutines", "go_gc_duration_seconds"}, addedNames...) {
		if _, ok := got[name]; !ok {
			t.Errorf("metric missing: %s", name)
		}
	}
}

// errRegisterer counts the errors returned by Register and can force one.
type errRegisterer struct {
	prometheus.Registerer
	force error
	errs  int
}

func (e *errRegisterer) Register(c prometheus.Collector) error {
	if e.force != nil {
		e.errs++
		return e.force
	}
	err := e.Registerer.Register(c)
	if err != nil {
		e.errs++
	}
	return err
}

func Test_register_registerError(t *testing.T) {
	reg := newRegistryWithDefaultCollector(t)
	stub := &errRegisterer{Registerer: reg, force: errors.New("forced error")}

	hook := logtest.NewGlobal()
	t.Cleanup(hook.Reset)

	register(stub) // must not panic

	if len(hook.AllEntries()) != 1 || hook.LastEntry().Level != logrus.ErrorLevel {
		t.Errorf("an error log is expected. entries: %d", len(hook.AllEntries()))
	}
	if stub.errs != 1 {
		t.Errorf("Register should be called once. got: %d", stub.errs)
	}
	// The default collector was removed in step 1, the new one was not added: the service keeps running.
	if _, ok := gather(t, reg)["go_sched_latencies_seconds"]; ok {
		t.Errorf("unexpected metric after a failed Register")
	}
}

func Test_register_unmatchedGoCollector(t *testing.T) {
	// A Go collector with other options cannot be matched by step 1. The call must not panic and must
	// leave the registered collector in place.
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsGC)))

	hook := logtest.NewGlobal()
	t.Cleanup(hook.Reset)

	register(reg)

	if len(hook.AllEntries()) != 1 || hook.LastEntry().Level != logrus.ErrorLevel {
		t.Errorf("an error log is expected. entries: %d", len(hook.AllEntries()))
	}
	got := gather(t, reg)
	if _, ok := got["go_goroutines"]; !ok {
		t.Errorf("registered collector removed")
	}
}

func Test_Register_defaultRegistry(t *testing.T) {
	origRegisterer := prometheus.DefaultRegisterer
	origGatherer := prometheus.DefaultGatherer
	t.Cleanup(func() {
		prometheus.DefaultRegisterer = origRegisterer
		prometheus.DefaultGatherer = origGatherer
	})

	reg := newRegistryWithDefaultCollector(t)
	prometheus.DefaultRegisterer = reg
	prometheus.DefaultGatherer = reg

	Register()
	Register()

	got := gather(t, prometheus.DefaultGatherer)
	for _, name := range []string{"go_goroutines", "go_gc_duration_seconds", "go_sched_gomaxprocs_threads", "go_sched_latencies_seconds"} {
		if _, ok := got[name]; !ok {
			t.Errorf("metric missing: %s", name)
		}
	}
}
