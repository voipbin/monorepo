package cachehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"monorepo/bin-call-manager/models/channel"
)

// VOIP-1794: tests of call_manager_cache_op_seconds. The tests read the delta of one series and do not run in parallel.

func cacheSampleCount(t *testing.T, op, result string) uint64 {
	t.Helper()

	var out dto.Metric
	if err := promCacheOp.WithLabelValues(op, result).(prometheus.Metric).Write(&out); err != nil {
		t.Fatalf("Could not write the metric. err: %v", err)
	}

	return out.GetHistogram().GetSampleCount()
}

func Test_metricsHook_commands(t *testing.T) {
	ctx := context.Background()
	h, mr := newCovHandler(t)

	tests := []struct {
		name string
		run  func() error

		expectOp     string
		expectResult string
		expectCount  uint64
	}{
		{
			name:         "set",
			run:          func() error { return h.ChannelSet(ctx, &channel.Channel{ID: "ch-metric-1"}) },
			expectOp:     "set",
			expectResult: resultOK,
			expectCount:  1,
		},
		{
			name:         "get hit",
			run:          func() error { _, err := h.ChannelGet(ctx, "ch-metric-1"); return err },
			expectOp:     "get",
			expectResult: resultOK,
			expectCount:  1,
		},
		{
			name: "get miss is ok",
			run: func() error {
				_, err := h.ChannelGet(ctx, "ch-metric-missing")
				if !errors.Is(err, redis.Nil) {
					return errors.New("expect redis.Nil")
				}
				return nil
			},
			expectOp:     "get",
			expectResult: resultOK,
			expectCount:  1,
		},
		{
			name:         "ping of Connect",
			run:          func() error { return h.Connect() },
			expectOp:     "ping",
			expectResult: resultOK,
			expectCount:  1,
		},
		{
			name:         "a command that is not in the list is other",
			run:          func() error { return h.Cache.Incr(ctx, "counter-metric").Err() },
			expectOp:     opOther,
			expectResult: resultOK,
			expectCount:  1,
		},
		{
			name: "pipeline is one observation",
			run: func() error {
				pipe := h.Cache.Pipeline()
				pipe.Set(ctx, "k-pipe-1", "v", 0)
				pipe.Get(ctx, "k-pipe-1")
				pipe.Get(ctx, "k-pipe-missing") // redis.Nil inside a pipeline is ok
				_, err := pipe.Exec(ctx)
				if err != nil && !errors.Is(err, redis.Nil) {
					return err
				}
				return nil
			},
			expectOp:     opPipeline,
			expectResult: resultOK,
			expectCount:  1,
		},
		{
			name: "transaction pipeline is its own op",
			run: func() error {
				pipe := h.Cache.TxPipeline()
				pipe.HSet(ctx, "k-tx-1", map[string]interface{}{"a": 1})
				pipe.Expire(ctx, "k-tx-1", time.Minute)
				_, err := pipe.Exec(ctx)
				return err
			},
			expectOp:     opTxPipeline,
			expectResult: resultOK,
			expectCount:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := cacheSampleCount(t, tt.expectOp, tt.expectResult)

			if err := tt.run(); err != nil {
				t.Fatalf("Wrong match. the operation failed. err: %v", err)
			}

			if got := cacheSampleCount(t, tt.expectOp, tt.expectResult) - before; got != tt.expectCount {
				t.Errorf("Wrong match. op: %s, result: %s, delta: %d, expect: %d", tt.expectOp, tt.expectResult, got, tt.expectCount)
			}
		})
	}

	t.Run("error answer is observed once as an error", func(t *testing.T) {
		beforeErr := cacheSampleCount(t, "get", resultError)
		beforeOK := cacheSampleCount(t, "get", resultOK)

		mr.SetError("ERR forced")
		defer mr.SetError("")

		if _, err := h.ChannelGet(ctx, "ch-metric-1"); err == nil {
			t.Fatal("Wrong match. expect an error, got none")
		}

		if got := cacheSampleCount(t, "get", resultError) - beforeErr; got != 1 {
			t.Errorf("Wrong match. error delta: %d, expect: 1", got)
		}
		if got := cacheSampleCount(t, "get", resultOK) - beforeOK; got != 0 {
			t.Errorf("Wrong match. ok delta: %d, expect: 0", got)
		}
	})

	t.Run("pipeline with an error answer is an error", func(t *testing.T) {
		beforeErr := cacheSampleCount(t, opPipeline, resultError)

		mr.SetError("ERR forced")
		defer mr.SetError("")

		pipe := h.Cache.Pipeline()
		pipe.Get(ctx, "k-pipe-1")
		if _, err := pipe.Exec(ctx); err == nil {
			t.Fatal("Wrong match. expect an error, got none")
		}

		if got := cacheSampleCount(t, opPipeline, resultError) - beforeErr; got != 1 {
			t.Errorf("Wrong match. error delta: %d, expect: 1", got)
		}
	})
}

// Test_metricsHook_script pins the handling of Script.Run: the evalsha that the server does not know (NOSCRIPT) is ok,
// and the eval that follows is its own observation.
func Test_metricsHook_script(t *testing.T) {
	ctx := context.Background()
	h, _ := newCovHandler(t)

	script := redis.NewScript("return 1")

	evalshaBeforeOK := cacheSampleCount(t, "evalsha", resultOK)
	evalshaBeforeErr := cacheSampleCount(t, "evalsha", resultError)
	evalBeforeOK := cacheSampleCount(t, "eval", resultOK)

	if err := script.Run(ctx, h.Cache, []string{"k-script"}).Err(); err != nil {
		t.Fatalf("Wrong match. the script failed. err: %v", err)
	}

	if got := cacheSampleCount(t, "evalsha", resultOK) - evalshaBeforeOK; got != 1 {
		t.Errorf("Wrong match. evalsha ok delta: %d, expect: 1", got)
	}
	if got := cacheSampleCount(t, "evalsha", resultError) - evalshaBeforeErr; got != 0 {
		t.Errorf("Wrong match. evalsha error delta: %d, expect: 0", got)
	}
	if got := cacheSampleCount(t, "eval", resultOK) - evalBeforeOK; got != 1 {
		t.Errorf("Wrong match. eval ok delta: %d, expect: 1", got)
	}
}

// Test_metricsHook_noStart pins that an After method that finds no start time observes nothing.
func Test_metricsHook_noStart(t *testing.T) {
	hook := metricsHook{}

	before := cacheSampleCount(t, "get", resultOK) + cacheSampleCount(t, opPipeline, resultOK)

	cmd := redis.NewStringCmd(context.Background(), "get", "k")
	if err := hook.AfterProcess(context.Background(), cmd); err != nil {
		t.Fatal(err)
	}
	if err := hook.AfterProcessPipeline(context.Background(), []redis.Cmder{cmd}); err != nil {
		t.Fatal(err)
	}

	if got := cacheSampleCount(t, "get", resultOK) + cacheSampleCount(t, opPipeline, resultOK); got != before {
		t.Errorf("Wrong match. observed without a start time. before: %d, got: %d", before, got)
	}
}

// Test_metricsHook_txPipelineWrapped pins the premise of the tx_pipeline op: a TxPipeline reaches the hook with multi as
// its first command.
func Test_metricsHook_txPipelineWrapped(t *testing.T) {
	ctx := context.Background()
	h, _ := newCovHandler(t)

	rec := &recordingHook{}
	h.Cache.AddHook(rec)

	pipe := h.Cache.TxPipeline()
	pipe.Set(ctx, "k-wrapped", "v", 0)
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}

	if len(rec.names) < 2 || rec.names[0] != "multi" || rec.names[len(rec.names)-1] != "exec" {
		t.Errorf("Wrong match. commands seen by the hook: %v, expect multi first and exec last", rec.names)
	}
}

type recordingHook struct {
	names []string
}

func (r *recordingHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (r *recordingHook) AfterProcess(ctx context.Context, cmd redis.Cmder) error { return nil }

func (r *recordingHook) BeforeProcessPipeline(ctx context.Context, cmds []redis.Cmder) (context.Context, error) {
	for _, cmd := range cmds {
		r.names = append(r.names, cmd.Name())
	}
	return ctx, nil
}

func (r *recordingHook) AfterProcessPipeline(ctx context.Context, cmds []redis.Cmder) error {
	return nil
}

func Benchmark_metricsHook_get(b *testing.B) {
	ctx := context.Background()
	hook := metricsHook{}
	cmd := redis.NewStringCmd(ctx, "get", "k")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctxStart, _ := hook.BeforeProcess(ctx, cmd)
		_ = hook.AfterProcess(ctxStart, cmd)
	}
}
