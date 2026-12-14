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

// promPublisherPublishAtRisk counts the publishes written shortly before a channel close with an
// error (VOIP-1783). An estimate of the publishes that the broker can have discarded.
var promPublisherPublishAtRisk = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Name: "rabbitmqhandler_publisher_publish_at_risk_total",
		Help: "Estimated count of publishes on the publisher channel written in the one to two seconds before a close of the channel with an error. They can have been discarded by the broker.",
	},
	nil,
)

// Prometheus metrics of the replier channel (VOIP-1783), the publish-only channel of the RPC
// responses. Same definitions as the publisher channel, own names.
var (
	promReplierPublishDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "rabbitmqhandler_replier_publish_duration_seconds",
			Help: "Time of one publish on the replier channel, including the lock wait and a channel open when one was needed.",
			Buckets: []float64{
				0.000025, 0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25, 1,
			},
		},
		[]string{"result"},
	)

	promReplierChannelOpenDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "rabbitmqhandler_replier_channel_open_duration_seconds",
			Help:    "Time of one channel open round trip of the replier channel.",
			Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25, 1, 5},
		},
		[]string{"reason"},
	)

	promReplierChannelOpened = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_replier_channel_opened_total",
			Help: "Count of replier channel opens by reason: initial, closed, connection_changed or publish_error.",
		},
		[]string{"reason"},
	)

	promReplierChannelError = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_replier_channel_error_total",
			Help: "Count of close notifications with an error of the replier channel by amqp error code. A ReplyTo that the broker rejects may close the channel.",
		},
		[]string{"code"},
	)

	promReplierPublishError = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_replier_publish_error_total",
			Help: "Count of failed publishes on the replier channel by stage: open or publish.",
		},
		[]string{"stage"},
	)

	promReplierPublishAtRisk = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_replier_publish_at_risk_total",
			Help: "Estimated count of responses on the replier channel written in the one to two seconds before a close of the channel with an error. They can have been discarded by the broker.",
		},
		nil,
	)
)

// Prometheus metrics of the RPC channel (VOIP-1783). All are vecs, so a process that never calls
// RequestPublishOnRPCChannel exports no series for them.
var (
	promRPCDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "rabbitmqhandler_rpc_duration_seconds",
			Help: "Time of one RPC on the RPC channel, from the request to the response or the error, by result: ok, timeout, canceled or error.",
			Buckets: []float64{
				0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 3, 15, 30, 60,
			},
		},
		[]string{"result"},
	)

	promRPCLockWait = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "rabbitmqhandler_rpc_publish_lock_wait_seconds",
			Help:    "Time an RPC waited for the RPC channel lock before the request was published.",
			Buckets: []float64{0.000005, 0.000025, 0.0001, 0.00025, 0.001, 0.005, 0.025, 0.1, 1},
		},
		nil,
	)

	promRPCChannelOpened = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_rpc_channel_opened_total",
			Help: "Count of RPC channel opens by reason: initial, closed, connection_changed or publish_error.",
		},
		[]string{"reason"},
	)

	promRPCChannelOpenDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "rabbitmqhandler_rpc_channel_open_duration_seconds",
			Help:    "Time of one RPC channel open and consume round trip.",
			Buckets: []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25, 1, 5},
		},
		[]string{"reason"},
	)

	promRPCUnmatchedReply = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_rpc_unmatched_reply_total",
			Help: "Count of responses that match no waiting RPC: late responses after a timeout (normal) and unknown correlation ids (abnormal).",
		},
		nil,
	)

	promRPCAborted = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_rpc_aborted_total",
			Help: "Count of waiting RPCs ended because the RPC channel closed.",
		},
		nil,
	)

	promRPCChannelError = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_rpc_channel_error_total",
			Help: "Count of close notifications with an error of the RPC channel by amqp error code. Includes the connection level closes of a reconnect.",
		},
		[]string{"code"},
	)

	promRPCError = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rabbitmqhandler_rpc_error_total",
			Help: "Count of failed RPC channel operations by stage: open or publish.",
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
		promPublisherPublishAtRisk,
		promReplierPublishDuration,
		promReplierChannelOpenDuration,
		promReplierChannelOpened,
		promReplierChannelError,
		promReplierPublishError,
		promReplierPublishAtRisk,
		promRPCDuration,
		promRPCLockWait,
		promRPCChannelOpened,
		promRPCChannelOpenDuration,
		promRPCUnmatchedReply,
		promRPCAborted,
		promRPCChannelError,
		promRPCError,
	)
}
