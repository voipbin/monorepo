package cachehandler

import (
	"context"
	"testing"
	"time"
)

func Test_Lock(t *testing.T) {
	h, mr := newTestCache(t)
	ctx := context.Background()
	key := "conversation:kakaotalk:test-lock"

	got, err := h.LockTry(ctx, key, "owner-a", time.Minute)
	if err != nil || !got {
		t.Fatalf("first claim must succeed. got: %v, err: %v", got, err)
	}

	got, err = h.LockTry(ctx, key, "owner-b", time.Minute)
	if err != nil || got {
		t.Fatalf("second claim must fail while held. got: %v, err: %v", got, err)
	}

	// another owner cannot release it
	if errRelease := h.LockRelease(ctx, key, "owner-b"); errRelease != nil {
		t.Fatalf("release with another token must be a no-op. err: %v", errRelease)
	}
	if !mr.Exists(key) {
		t.Fatalf("the lock must still be held after a release with another token")
	}

	// the owner releases it and the key can be claimed again
	if errRelease := h.LockRelease(ctx, key, "owner-a"); errRelease != nil {
		t.Fatalf("release by the owner failed. err: %v", errRelease)
	}
	if mr.Exists(key) {
		t.Fatalf("the lock must be gone after the owner released it")
	}
	got, err = h.LockTry(ctx, key, "owner-b", time.Minute)
	if err != nil || !got {
		t.Fatalf("claim after release must succeed. got: %v, err: %v", got, err)
	}
}

func Test_Lock_expire(t *testing.T) {
	h, mr := newTestCache(t)
	ctx := context.Background()
	key := "conversation:kakaotalk:test-expire"

	if got, err := h.LockTry(ctx, key, "owner-a", time.Second); err != nil || !got {
		t.Fatalf("claim failed. got: %v, err: %v", got, err)
	}

	mr.FastForward(2 * time.Second)

	if got, err := h.LockTry(ctx, key, "owner-b", time.Minute); err != nil || !got {
		t.Fatalf("claim after the ttl passed must succeed. got: %v, err: %v", got, err)
	}

	// the previous owner must not delete the new holder's lock
	if err := h.LockRelease(ctx, key, "owner-a"); err != nil {
		t.Fatalf("release failed. err: %v", err)
	}
	if !mr.Exists(key) {
		t.Fatalf("the new holder's lock must survive the release of the previous owner")
	}
}
