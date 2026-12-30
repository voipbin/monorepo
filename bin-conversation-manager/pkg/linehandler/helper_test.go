package linehandler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/models/account"
)

// testLocker is an in-memory Locker. busy and tryErr force a failure of the lock.
type testLocker struct {
	mu       sync.Mutex
	held     map[string]string
	tries    int
	releases int
	released chan struct{}

	busy   bool
	tryErr error
	// hang makes a try wait until its context is over.
	hang       bool
	releaseErr error
	// releaseBlock makes a release wait until the channel is closed.
	releaseBlock chan struct{}
	// releaseCtxErr is the context error seen by the last release.
	releaseCtxErr error
	lastKey       string
	lastTTL       time.Duration
}

func newTestLocker() *testLocker {
	return &testLocker{held: map[string]string{}, released: make(chan struct{}, 100)}
}

func (l *testLocker) HookLockTry(ctx context.Context, key string, token string, ttl time.Duration) (bool, error) {
	l.mu.Lock()
	l.tries++
	l.lastKey, l.lastTTL = key, ttl
	hang, tryErr, busy := l.hang, l.tryErr, l.busy
	l.mu.Unlock()

	if hang {
		<-ctx.Done()
		return false, ctx.Err()
	}
	if tryErr != nil {
		return false, tryErr
	}
	if busy {
		return false, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.held[key]; ok {
		return false, nil
	}
	l.held[key] = token

	return true, nil
}

func (l *testLocker) HookLockRelease(ctx context.Context, key string, token string) error {
	if l.releaseBlock != nil {
		<-l.releaseBlock
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.releaseCtxErr = ctx.Err()
	l.releases++
	if l.held[key] == token {
		delete(l.held, key)
	}
	l.released <- struct{}{}

	return l.releaseErr
}

// heldCount returns the number of locks still held.
func (l *testLocker) heldCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.held)
}

// newTestHandler returns a handler with a free lock and short waits.
func newTestHandler(req requesthandler.RequestHandler, locker Locker) *lineHandler {
	h := NewLineHandler(req, locker, "").(*lineHandler)
	h.lockStep = time.Millisecond

	return h
}

func testBudget() *waitBudget {
	return &waitBudget{left: defaultBudget}
}

// testSign returns the X-Line-Signature of the body.
func testSign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)

	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// hookSigned calls Hook with the signature that LINE would send for the body.
func hookSigned(ctx context.Context, h LineHandler, ac *account.Account, data []byte) ([]*HookResult, error) {
	return h.Hook(ctx, ac, data, testSign(ac.Secret, data))
}
