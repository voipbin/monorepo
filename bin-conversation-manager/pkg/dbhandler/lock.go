package dbhandler

import (
	"context"
	"time"
)

// HookLockTry takes the short lock of the given key for the owner token.
// It returns false, nil when the lock is held by another owner.
func (h *handler) HookLockTry(ctx context.Context, key string, token string, ttl time.Duration) (bool, error) {
	return h.cache.LockTry(ctx, key, token, ttl)
}

// HookLockRelease releases the lock of the key only when it is still held with the given owner token.
func (h *handler) HookLockRelease(ctx context.Context, key string, token string) error {
	return h.cache.LockRelease(ctx, key, token)
}
