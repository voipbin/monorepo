package rabbitmqhandler

import "github.com/prometheus/client_golang/prometheus"

// Prometheus metrics for the ack-after-process retry mechanism (VOIP-1233).
// Registered via a real Go func init() below (not an explicit call from
// NewRabbit()) so registration safety does not depend on how many times
// NewRabbit() is invoked per process -- package-level init() is guaranteed
// by the Go runtime to run exactly once regardless of caller behavior.
var (
	promEventRetried = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_event_retried_total",
			Help: "Count of event messages that failed processing and were scheduled for a delayed retry.",
		},
		[]string{"queue", "retry_count"},
	)

	promEventDropped = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_event_dropped_total",
			Help: "Count of event messages dropped after exhausting all retries.",
		},
		[]string{"queue"},
	)
)

// Prometheus metrics of the publisher channel (VOIP-1782). All are vecs, so a process that never
// publishes through the publisher channel exports no series for them.
var (
	promPublisherPublishDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "rabbitmqhandler_publisher_publish_duration_seconds",
			Help: "Time of one publish on the publisher channel, including the lock wait and a channel open when one was needed.",
			Buckets: []float64{
				0.000025, 0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25, 1,
			},
		},
		[]string{"result"},
	)

	promPublisherChannelOpenDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "rabbitmqhandler_publisher_channel_open_duration_seconds",
			Help:    "Time of one channel open round trip of the publisher channel.",
			Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25, 1, 5},
		},
		[]string{"reason"},
	)

	promPublisherChannelOpened = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_publisher_channel_opened_total",
			Help: "Count of publisher channel opens by reason: initial, closed, connection_changed or publish_error.",
		},
		[]string{"reason"},
	)

	promPublisherChannelError = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_publisher_channel_error_total",
			Help: "Count of close notifications with an error of the publisher channel by amqp error code. Includes the connection level closes of a reconnect.",
		},
		[]string{"code"},
	)

	promPublisherPublishError = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_publisher_publish_error_total",
			Help: "Count of failed publishes on the publisher channel by stage: open or publish.",
		},
		[]string{"stage"},
	)
)

func init() {
	prometheus.MustRegister(
		promEventRetried,
		promEventDropped,
		promPublisherPublishDuration,
		promPublisherChannelOpenDuration,
		promPublisherChannelOpened,
		promPublisherChannelError,
		promPublisherPublishError,
	)
}
