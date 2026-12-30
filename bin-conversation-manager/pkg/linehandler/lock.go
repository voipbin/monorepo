package linehandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// waitBudget is the waiting time left to one webhook request. All its events share it.
type waitBudget struct {
	left time.Duration

	// lockDown is set once the lock store failed, so the rest of the request does not wait for it again.
	lockDown bool
}

// spend takes the time since start from the budget.
func (b *waitBudget) spend(start time.Time) {
	b.left -= time.Since(start)
}

// lock takes the lock of the key and returns the function releasing it. A busy lock is waited for
// while the budget lasts, and tried once even without budget. When the lock can not be taken the
// caller goes on without it: a processing error of a LINE webhook is answered 200 and the event is
// not sent again, so storing it wins over the protection against duplicates. The returned function is never nil.
func (h *lineHandler) lock(ctx context.Context, budget *waitBudget, key string) func() {
	log := logrus.WithFields(logrus.Fields{
		"func": "lock",
		"key":  key,
	})
	noop := func() {}

	if budget.lockDown {
		log.Warnf("The lock store is not answering. Going on without the lock.")
		return noop
	}

	token := uuid.Must(uuid.NewV4()).String()
	release := func() {
		// the request context may be over when this runs, so the release does not follow its cancellation.
		relCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := h.locker.HookLockRelease(relCtx, key, token); err != nil {
			log.Errorf("Could not release the lock. err: %v", err)
		}
	}

	start := time.Now()
	defer budget.spend(start)

	for {
		tryCtx, cancel := context.WithTimeout(ctx, h.lockTryTimeout)
		ok, err := h.locker.HookLockTry(tryCtx, key, token, h.lockTTL)
		cancel()
		if err != nil {
			// the store may have taken the lock while the answer was lost. Only the own token is removed.
			go release()
			budget.lockDown = true
			log.Warnf("Could not take the lock. Going on without the lock. err: %v", err)
			return noop
		}
		if ok {
			return release
		}

		if budget.left-time.Since(start) <= h.lockStep {
			log.Warnf("The lock is busy. Going on without the lock.")
			return noop
		}
		time.Sleep(h.lockStep)
	}
}
