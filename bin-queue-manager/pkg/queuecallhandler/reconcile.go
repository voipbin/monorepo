package queuecallhandler

import (
	"context"
	"os"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// List of default values for the matching backstop (VOIP-1539 §5.2).
const (
	// reconcileLockTTL bounds how long one replica's reconcile lease is
	// held -- comfortably above reconcileInterval so a slow pass never
	// races the next tick's SetNX, but short enough that a crashed
	// replica's lease expires and lets another replica pick up the next
	// tick.
	reconcileLockTTL = 35 * time.Second

	// connectingStaleAfter is the design's Tconn: how long a queuecall can
	// sit in the connecting status before the backstop treats it as
	// abandoned by the agent-dial path and rolls it back to waiting.
	// Must exceed call-manager's own agent-dial timeout with margin
	// (design §5.2: "Tconn > call-manager 최대 agent-dial 타임아웃 + 마진") --
	// call-manager's defaultDialTimeout is 60s
	// (bin-call-manager/pkg/callhandler/main.go), so 60s here would give
	// zero margin and risk the backstop racing a dial that is still
	// legitimately in flight. 150s (2.5x the dial timeout) leaves several
	// reconcile ticks (30s cadence) of margin after the dial timeout
	// fires and its own ARI/webhook teardown has had time to land, before
	// the backstop treats the queuecall as abandoned.
	connectingStaleAfter = 150 * time.Second

	// reconcileScanLimit bounds how many rows each recovery path examines
	// per tick, so one pass can never issue an unbounded number of RPCs.
	reconcileScanLimit = 100
)

// reconcileInstanceID identifies this replica in the reconcile lease value.
// Best-effort only -- the lease's correctness never depends on the value,
// only on SetNX's atomicity; this just makes the current holder visible for
// debugging via `redis-cli GET queue:reconcile:match`.
var reconcileInstanceID = func() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "unknown"
	}
	return host
}()

// Reconcile runs one pass of the matching backstop (VOIP-1539 §5.2): a
// low-frequency active sweep that recovers from missed/lost event-driven
// match() triggers (§3.5) -- e.g. a subscribehandler restart window, a lost
// RabbitMQ delivery, or a dial that crashed mid-flight without resolving its
// entry CAS. Callers are expected to invoke this on a fixed interval (e.g.
// every 30s) from every replica; the Redis lease below ensures only one
// replica's pass actually runs a given tick.
func (h *queuecallHandler) Reconcile(ctx context.Context) {
	log := logrus.WithField("func", "Reconcile")

	acquired, err := h.cache.ReconcileLockAcquire(ctx, reconcileInstanceID, reconcileLockTTL)
	if err != nil {
		log.Errorf("Could not acquire the reconcile lease. err: %v", err)
		return
	}
	if !acquired {
		// Another replica already holds this tick's lease -- skip silently
		// (design §5.2 step 1).
		return
	}
	defer func() {
		if errRelease := h.cache.ReconcileLockRelease(ctx); errRelease != nil {
			log.Debugf("Could not release the reconcile lease. err: %v", errRelease)
		}
	}()

	h.reconcileConnectingStale(ctx)
	h.reconcileWaiting(ctx)
	h.reconcileExits(ctx)
	h.retryReleases(ctx)
}

// reconcileConnectingStale is recovery A (design §5.2 step 2). Every connecting queuecall is evaluated
// against the real state, so a live ring of any length is left alone. A queuecall without an attempt record
// keeps the old rule: it is rolled back once it stayed connecting longer than connectingStaleAfter.
func (h *queuecallHandler) reconcileConnectingStale(ctx context.Context) {
	log := logrus.WithField("func", "reconcileConnectingStale")

	cutoff := *h.utilHandler.TimeNowAdd(-connectingStaleAfter)

	// every connecting queuecall, not only the stale ones.
	qcs, err := h.db.QueuecallListConnectingStale(ctx, time.Now(), reconcileScanLimit)
	if err != nil {
		log.Errorf("Could not list connecting-stale queuecalls. err: %v", err)
		return
	}

	for _, qc := range qcs {
		if h.evaluate(ctx, qc.ID, false) {
			continue
		}
		if qc.TMUpdate != nil && !qc.TMUpdate.Before(cutoff) {
			continue
		}
		if _, errRollback := h.UpdateStatusWaitingRollback(ctx, qc); errRollback != nil {
			log.Errorf("Could not roll back the stale connecting queuecall. queuecall_id: %s, err: %v", qc.ID, errRollback)
		}
	}
}

// reconcileExits retries the queue exit of the ended queuecalls.
func (h *queuecallHandler) reconcileExits(ctx context.Context) {
	log := logrus.WithField("func", "reconcileExits")

	for _, member := range h.storeSetMembers(ctx, keyExitSet) {
		qc, err := h.Get(ctx, uuid.FromStringOrNil(member))
		if err != nil {
			log.Errorf("Could not get the queuecall. queuecall_id: %s, err: %v", member, err)
			continue
		}
		h.tryExit(ctx, qc)
	}
}

// reconcileWaiting is recovery B (design §5.2 step 3): every waiting
// queuecall gets a fresh, idempotent match() attempt via
// matchWaitingQueuecall -- the exact same one-shot entry-point-A logic, just
// re-triggered on a timer instead of enqueue. A queuecall with no available
// agent is a no-op (matchWaitingQueuecall's own early return); a queuecall
// that another entry point already matched in the meantime loses the
// reservation/entry CAS inside Execute and is likewise a no-op.
func (h *queuecallHandler) reconcileWaiting(ctx context.Context) {
	log := logrus.WithField("func", "reconcileWaiting")

	qcs, err := h.db.QueuecallListWaitingOldest(ctx, reconcileScanLimit)
	if err != nil {
		log.Errorf("Could not list waiting queuecalls. err: %v", err)
		return
	}

	for _, qc := range qcs {
		h.matchWaitingQueuecall(ctx, qc)
	}
}
