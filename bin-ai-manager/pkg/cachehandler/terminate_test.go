package cachehandler

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
)

func Test_TerminateClaim(t *testing.T) {
	ctx := context.Background()
	h, mr := newCoverageTestHandler(t)
	aicallID := uuid.FromStringOrNil("66666666-7777-8888-9999-bbbbbbbbbbbb")
	key := terminateClaimKey(aicallID)

	got, err := h.TerminateClaimAcquire(ctx, aicallID, "token-a", time.Minute)
	if err != nil || !got {
		t.Fatalf("first acquire must succeed. got: %v, err: %v", got, err)
	}
	if ttl := mr.TTL(key); ttl != time.Minute {
		t.Errorf("lease mismatch. expected: %v, got: %v", time.Minute, ttl)
	}

	got, err = h.TerminateClaimAcquire(ctx, aicallID, "token-b", time.Minute)
	if err != nil || got {
		t.Errorf("second acquire must report not-acquired without an error. got: %v, err: %v", got, err)
	}

	// a foreign token neither extends nor releases.
	if errExt := h.TerminateClaimExtend(ctx, aicallID, "token-b", time.Hour); errExt != nil {
		t.Fatalf("foreign extend must be a no-op. err: %v", errExt)
	}
	if ttl := mr.TTL(key); ttl != time.Minute {
		t.Errorf("a foreign token changed the lease. got: %v", ttl)
	}
	if errRel := h.TerminateClaimRelease(ctx, aicallID, "token-b"); errRel != nil {
		t.Fatalf("foreign release must be a no-op. err: %v", errRel)
	}
	if !mr.Exists(key) {
		t.Fatalf("a foreign token released the claim")
	}

	// the holder extends and releases.
	if errExt := h.TerminateClaimExtend(ctx, aicallID, "token-a", time.Hour); errExt != nil {
		t.Fatalf("extend failed. err: %v", errExt)
	}
	if ttl := mr.TTL(key); ttl != time.Hour {
		t.Errorf("extend mismatch. expected: %v, got: %v", time.Hour, ttl)
	}
	if errRel := h.TerminateClaimRelease(ctx, aicallID, "token-a"); errRel != nil {
		t.Fatalf("release failed. err: %v", errRel)
	}
	if mr.Exists(key) {
		t.Errorf("the claim must be gone after its holder released it")
	}

	got, err = h.TerminateClaimAcquire(ctx, aicallID, "token-b", time.Minute)
	if err != nil || !got {
		t.Errorf("acquire after release must succeed. got: %v, err: %v", got, err)
	}
}
