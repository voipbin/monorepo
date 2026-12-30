package queuecallhandler

import (
	"context"
	"testing"
	"time"

	"monorepo/bin-queue-manager/models/queuecall"
	"monorepo/bin-queue-manager/pkg/cachehandler"
)

// failCache fails the named cache operations.
type failCache struct {
	cachehandler.CacheHandler
	fail map[string]bool
}

func (c *failCache) KeyGet(ctx context.Context, key string) (string, error) {
	if c.fail["get"] {
		return "", errWorld
	}
	return c.CacheHandler.KeyGet(ctx, key)
}

func (c *failCache) KeySet(ctx context.Context, key string, value string, ttl time.Duration) error {
	if c.fail["set"] {
		return errWorld
	}
	return c.CacheHandler.KeySet(ctx, key, value, ttl)
}

func (c *failCache) KeySetNX(ctx context.Context, key string, value string, ttl time.Duration) (bool, error) {
	if c.fail["setnx"] {
		return false, errWorld
	}
	return c.CacheHandler.KeySetNX(ctx, key, value, ttl)
}

func (c *failCache) KeyDelete(ctx context.Context, keys ...string) error {
	if c.fail["delete"] {
		return errWorld
	}
	return c.CacheHandler.KeyDelete(ctx, keys...)
}

func (c *failCache) HashSet(ctx context.Context, key string, field string, value string, ttl time.Duration) error {
	if c.fail["hashset"] {
		return errWorld
	}
	return c.CacheHandler.HashSet(ctx, key, field, value, ttl)
}

func (c *failCache) HashGetAll(ctx context.Context, key string) (map[string]string, error) {
	if c.fail["hashget"] {
		return nil, errWorld
	}
	return c.CacheHandler.HashGetAll(ctx, key)
}

func (c *failCache) SetAdd(ctx context.Context, key string, member string) error {
	if c.fail["sadd"] {
		return errWorld
	}
	return c.CacheHandler.SetAdd(ctx, key, member)
}

func (c *failCache) SetRemove(ctx context.Context, key string, member string) error {
	if c.fail["srem"] {
		return errWorld
	}
	return c.CacheHandler.SetRemove(ctx, key, member)
}

func (c *failCache) SetMembers(ctx context.Context, key string) ([]string, error) {
	if c.fail["smembers"] {
		return nil, errWorld
	}
	return c.CacheHandler.SetMembers(ctx, key)
}

func Test_reassign_cacheFailures(t *testing.T) {
	tests := []struct {
		fail string

		expectDials int
	}{
		// without the lock or the attempt record nothing can be judged later, so no agent is dialed.
		{"setnx", 0},
		{"set", 0},
		// the rest only loses bookkeeping.
		{"get", 1},
		{"delete", 1},
		{"hashset", 1},
		{"hashget", 1},
		{"sadd", 1},
		{"srem", 1},
		{"smembers", 1},
	}

	for _, tt := range tests {
		t.Run(tt.fail, func(t *testing.T) {
			ctx := context.Background()
			w := newWorld(t, 1)
			w.h.cache = &failCache{CacheHandler: w.h.cache, fail: map[string]bool{tt.fail: true}}

			w.start(ctx)
			if len(w.dialed) != tt.expectDials {
				t.Fatalf("Wrong match. dialed: %v", w.dialed)
			}

			// the queuecall can always be ended.
			w.errRelease = errWorld
			res, err := w.h.Kick(ctx, wid(widQC))
			if err != nil || res.Status != queuecall.StatusAbandoned {
				t.Fatalf("Wrong match. res: %v, err: %v", res, err)
			}
			w.errRelease = nil
			w.h.retryReleases(ctx)
			w.h.reconcileExits(ctx)
		})
	}
}

func Test_reassign_downstreamFailuresAreTolerated(t *testing.T) {
	tests := []struct {
		name string
		run  func(ctx context.Context, w *world)
	}{
		{"service and done updates fail after the conversation", func(ctx context.Context, w *world) {
			w.start(ctx)
			w.h.storeSet(ctx, keyEntered(wid(widQC)), "1", storeTTL)
			w.bridge().Status = "terminated"
			w.errService = errWorld
			w.h.evaluate(ctx, wid(widQC), false)
			w.errService = nil
			w.errDone = errWorld
			w.h.evaluate(ctx, wid(widQC), false)
		}},
		{"service update fails with both in the confbridge", func(ctx context.Context, w *world) {
			w.start(ctx)
			w.errService = errWorld
			inBridge(w.bridge(), wid(widCaller))
			w.agentAnswers(ctx, 1)
		}},
		{"end fails", func(ctx context.Context, w *world) {
			w.errAbandon = errWorld
			old := time.Now().Add(-time.Minute)
			w.get().TMCreate, w.get().TimeoutWait = &old, 10
			w.start(ctx)
			w.h.assignable(ctx, w.get())
			w.h.endLogged(ctx, w.get(), "test")
			w.get().TimeoutWait = 0
			w.bridge().Status = "terminated"
			w.start(ctx)
		}},
		{"hangup of a stranger fails", func(ctx context.Context, w *world) {
			w.errHangup = errWorld
			w.join(ctx, wid(5000))
			w.start(ctx)
			w.calls[wid(5000)] = w.caller()
			inBridge(w.bridge(), wid(5000))
			w.h.evaluate(ctx, wid(widQC), false)
		}},
		{"an assignment in progress is skipped for an available agent", func(ctx context.Context, w *world) {
			w.h.cache = &failCache{CacheHandler: w.h.cache, fail: map[string]bool{"setnx": true}}
			w.h.EventAMAgentAvailable(ctx, w.agents[0])
		}},
		{"a stale queuecall with a recent update waits for the backstop", func(ctx context.Context, w *world) {
			w.start(ctx)
			w.h.storeDelete(ctx, keyAttempt(wid(widQC)))
			w.h.Reconcile(ctx)
		}},
		{"an expired queuecall ends on assignable", func(ctx context.Context, w *world) {
			old := time.Now().Add(-time.Minute)
			w.get().TMCreate, w.get().TimeoutWait = &old, 10
			w.h.assignable(ctx, w.get())
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, 2)
			tt.run(context.Background(), w)
		})
	}
}

func Test_reassign_rungAgentsAreOrderedByTheOldestRing(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 3)
	for i, at := range []string{"300", "100", "200"} {
		if err := w.h.cache.HashSet(ctx, keyTried(wid(widQC)), w.agents[i].ID.String(), at, time.Minute); err != nil {
			t.Fatalf("Wrong match. err: %v", err)
		}
	}

	res := w.h.orderAgents(ctx, w.get(), w.agents)
	if len(res) != 3 || res[0] != w.agents[1].ID || res[1] != w.agents[2].ID || res[2] != w.agents[0].ID {
		t.Errorf("Wrong match. order: %v", res)
	}
}

func Test_reassign_kickForceServedMeanwhile(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t, 1)
	w.errAbandonServed = true

	res, err := w.h.kickForce(ctx, wid(widQC))
	if err != nil || res.Status != queuecall.StatusDone {
		t.Errorf("Wrong match. res: %v, err: %v", res, err)
	}
}
