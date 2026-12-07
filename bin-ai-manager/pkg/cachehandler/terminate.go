package cachehandler

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
)

// terminateClaimKey is the per-AIcall termination claim. It is the only place the key format exists.
func terminateClaimKey(aicallID uuid.UUID) string {
	return fmt.Sprintf("ai:terminate:claim:%s", aicallID)
}

// terminateClaimReleaseScript is a compare-and-delete: the key is removed only while it still holds
// the caller's token. One EVAL, so a lapsed lease that another owner took over is never deleted.
const terminateClaimReleaseScript = `if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("DEL",KEYS[1]) else return 0 end`

// terminateClaimExtendScript is a compare-and-expire: the lease is renewed only while the key still
// holds the caller's token (ARGV[2] is the new TTL in milliseconds).
const terminateClaimExtendScript = `if redis.call("GET",KEYS[1])==ARGV[1] then return redis.call("PEXPIRE",KEYS[1],ARGV[2]) else return 0 end`

// TerminateClaimAcquire takes the termination claim of an AIcall with a lease. It returns false, nil
// when another path already holds it (the normal outcome of a second termination trigger).
func (h *handler) TerminateClaimAcquire(ctx context.Context, aicallID uuid.UUID, token string, lease time.Duration) (bool, error) {
	return h.Cache.SetNX(ctx, terminateClaimKey(aicallID), token, lease).Result()
}

// TerminateClaimExtend renews the claim lease, but only for the token holder. A token mismatch is a
// no-op, not an error.
func (h *handler) TerminateClaimExtend(ctx context.Context, aicallID uuid.UUID, token string, ttl time.Duration) error {
	return h.Cache.Eval(ctx, terminateClaimExtendScript, []string{terminateClaimKey(aicallID)}, token, ttl.Milliseconds()).Err()
}

// TerminateClaimRelease drops the claim, but only for the token holder. A token mismatch is a no-op.
func (h *handler) TerminateClaimRelease(ctx context.Context, aicallID uuid.UUID, token string) error {
	return h.Cache.Eval(ctx, terminateClaimReleaseScript, []string{terminateClaimKey(aicallID)}, token).Err()
}
