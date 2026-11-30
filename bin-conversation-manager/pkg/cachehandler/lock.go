package cachehandler

import (
	"context"
	"time"
)

// lockReleaseScript is the compare-and-delete of the lock. It is one EVAL so that a lock which
// expired and was taken by another holder is never deleted by the previous owner.
const lockReleaseScript = `if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("DEL",KEYS[1]) else return 0 end`

// LockTry takes the lock of the key for the owner token. It returns false, nil when the lock is already held.
func (h *handler) LockTry(ctx context.Context, key string, token string, ttl time.Duration) (bool, error) {
	return h.Cache.SetNX(ctx, key, token, ttl).Result()
}

// LockRelease releases the lock of the key only when it is still held with the given owner token.
// A token mismatch (the lock expired and was taken by another holder) is a no-op, not an error.
func (h *handler) LockRelease(ctx context.Context, key string, token string) error {
	return h.Cache.Eval(ctx, lockReleaseScript, []string{key}, token).Err()
}
