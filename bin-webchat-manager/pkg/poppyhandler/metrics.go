package poppyhandler

import (
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-webchat-manager/models/poppy"
)

// domainCheckResultError is the result of a domain check that could not be made.
const domainCheckResultError = "error"

var promDomainCheckTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Namespace: "webchat_manager",
		Name:      "poppy_domain_check_total",
		Help:      "Domain checks of Poppy configurations by result.",
	},
	[]string{"result"},
)

func init() {
	prometheus.MustRegister(promDomainCheckTotal)

	// the series exist from the start, so that an alert sees the first increase
	for _, result := range []string{
		string(poppy.DomainStatusVerified),
		string(poppy.DomainStatusFailed),
		string(poppy.DomainStatusUnverified),
		domainCheckResultError,
	} {
		promDomainCheckTotal.WithLabelValues(result)
	}
}
