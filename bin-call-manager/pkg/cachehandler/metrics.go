package cachehandler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-call-manager/models/common"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// Metric of the Redis access (VOIP-1794). A go-redis hook observes every command of the client of the handler once.
//
// The time of a command is the whole processing of the client: the wait for a pool connection, the round trip and
// the retries of the client. A pipeline is one observation. The ping of Connect() is observed too.
var (
	metricsNamespace = commonoutline.GetMetricNameSpace(common.Servicename)

	promCacheOp = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "cache_op_seconds",
			Help:      "Time of one Redis command of the call manager by op (the command name, pipeline, tx_pipeline or other) and result (ok or error; a missing key is ok).",
			Buckets: []float64{
				0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.5,
			},
		},
		[]string{"op", "result"},
	)
)

func init() {
	prometheus.MustRegister(promCacheOp)
}

// Values of the op label that are not a command name.
const (
	opPipeline   = "pipeline"
	opTxPipeline = "tx_pipeline"
	opOther      = "other"
)

// Values of the result label.
const (
	resultOK    = "ok"
	resultError = "error"
)

// opCommands are the commands that the handler sends. The op label of any other command is "other", so the label has a
// fixed set of values.
var opCommands = map[string]struct{}{
	"get":     {},
	"set":     {},
	"setnx":   {},
	"del":     {},
	"hget":    {},
	"hgetall": {},
	"hmget":   {},
	"mget":    {},
	"ping":    {},
	"hset":    {},
	"expire":  {},
	"eval":    {},
	"evalsha": {},
}

// startKey is the context key of the start time of a command.
type startKey struct{}

// metricsHook is the go-redis hook of the metrics. It holds no state: the start time travels in the context.
type metricsHook struct{}

var _ redis.Hook = metricsHook{}

func (metricsHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	return context.WithValue(ctx, startKey{}, time.Now()), nil
}

func (metricsHook) AfterProcess(ctx context.Context, cmd redis.Cmder) error {
	start, ok := ctx.Value(startKey{}).(time.Time)
	if !ok {
		return nil
	}

	op := opOther
	if _, known := opCommands[cmd.Name()]; known {
		op = cmd.Name()
	}
	observeCache(op, start, cmd.Err())

	return nil
}

func (metricsHook) BeforeProcessPipeline(ctx context.Context, cmds []redis.Cmder) (context.Context, error) {
	return context.WithValue(ctx, startKey{}, time.Now()), nil
}

func (metricsHook) AfterProcessPipeline(ctx context.Context, cmds []redis.Cmder) error {
	start, ok := ctx.Value(startKey{}).(time.Time)
	if !ok {
		return nil
	}

	// a transaction pipeline reaches the hook wrapped in multi and exec.
	op := opPipeline
	if len(cmds) > 0 && cmds[0].Name() == "multi" {
		op = opTxPipeline
	}

	var err error
	for _, cmd := range cmds {
		if errCmd := cmd.Err(); errCmd != nil && !errors.Is(errCmd, redis.Nil) {
			err = errCmd
			break
		}
	}
	observeCache(op, start, err)

	return nil
}

// observeCache observes one command. A missing key (redis.Nil) is a normal answer, and so is the NOSCRIPT answer of
// evalsha, which the client answers by sending the script with eval (that command is observed as its own).
func observeCache(op string, start time.Time, err error) {
	result := resultOK
	if err != nil && !errors.Is(err, redis.Nil) && !strings.HasPrefix(err.Error(), "NOSCRIPT") {
		result = resultError
	}

	promCacheOp.WithLabelValues(op, result).Observe(time.Since(start).Seconds())
}
