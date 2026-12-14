package eventhandler

import "github.com/prometheus/client_golang/prometheus"

// metrics of the ARI receive loop. The loop is a single goroutine per
// Asterisk that reads a websocket message and then publishes it
// synchronously, so the share of the time spent publishing shows whether the
// publish side is the bottleneck of the event path.
//
//	busy ratio = busy / (busy + read_wait)
var (
	// promLoopBusySeconds is the time from the return of ReadMessage to the
	// return of PublishEventRaw, summed over the events.
	promLoopBusySeconds = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "asterisk_proxy_ari_loop_busy_seconds_total",
			Help: "Seconds the ARI receive loop spent publishing the received events, from the return of ReadMessage to the return of PublishEventRaw.",
		},
	)

	// promLoopReadWaitSeconds is the time from the completion of the previous
	// publish to the return of the next ReadMessage, summed over the events.
	// The reconnect gap after a read error is not counted.
	promLoopReadWaitSeconds = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "asterisk_proxy_ari_loop_read_wait_seconds_total",
			Help: "Seconds the ARI receive loop waited for the next message, from the completion of the previous publish to the return of ReadMessage.",
		},
	)
)

func init() {
	prometheus.MustRegister(
		promLoopBusySeconds,
		promLoopReadWaitSeconds,
	)
}
