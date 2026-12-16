// Package runtimemetrics exposes the Go runtime scheduler metrics (go_sched_*)
// on the default Prometheus registry.
package runtimemetrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	log "github.com/sirupsen/logrus"
)

// Register replaces the default Go collector of the default registry with one that
// also exports the scheduler metrics (/sched/.*): go_sched_latencies_seconds,
// go_sched_pauses_*_seconds, go_sched_goroutines_* and go_sched_threads_total_threads.
// The metrics of the default Go collector (go_goroutines, go_gc_duration_seconds,
// go_sched_gomaxprocs_threads, ...) keep their names and labels.
//
// Call it in the metrics initialization of a service, right before the metrics handler
// is registered and the listener is started. It may be called more than once, and it
// also works on a registry that was swapped by a test: every call removes the default
// collector and the collector it registered earlier, then registers it again.
//
// A failure is logged and the service keeps running with whatever the registry had,
// because losing a diagnostic metric must not stop a service from starting.
func Register() {
	register(prometheus.DefaultRegisterer)
}

func newSchedulerCollector() prometheus.Collector {
	return collectors.NewGoCollector(
		collectors.WithGoCollectorRuntimeMetrics(collectors.MetricsScheduler),
	)
}

func register(reg prometheus.Registerer) {
	log := log.WithField("func", "register")

	// Unregister matches by descriptor ids, so a fresh collector of the same
	// configuration removes the registered one. It returns false when nothing matches,
	// which is the normal case for the scheduler collector on the first call.
	reg.Unregister(collectors.NewGoCollector())
	reg.Unregister(newSchedulerCollector())

	if errReg := reg.Register(newSchedulerCollector()); errReg != nil {
		log.Errorf("Could not register the Go scheduler metrics. err: %v", errReg)
	}
}
