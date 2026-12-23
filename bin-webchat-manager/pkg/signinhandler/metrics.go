package signinhandler

import "github.com/prometheus/client_golang/prometheus"

// items of a sign-in that can be used once
const (
	reuseAuthorizationCode = "authorization_code"
	reuseDeviceCode        = "device_code"
	reuseRefreshToken      = "refresh_token"
)

var promTokenReuseTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Namespace: "webchat_manager",
		Name:      "poppy_token_reuse_total",
		Help:      "Used single use items of a Poppy sign-in that were presented again.",
	},
	[]string{"item"},
)

func init() {
	prometheus.MustRegister(promTokenReuseTotal)

	// the series exist from the start, so that an alert sees the first increase
	for _, item := range []string{reuseAuthorizationCode, reuseDeviceCode, reuseRefreshToken} {
		promTokenReuseTotal.WithLabelValues(item)
	}
}
