package queuecallhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queuecall"
)

// This file keeps the short lived state of the agent assignment in the cache.

const (
	// storeTTL bounds the records of one queuecall.
	storeTTL = 24 * time.Hour

	assignLockTTL   = 15 * time.Second // one assignment of a queuecall at a time
	agentCooldown   = 30 * time.Second // an agent who did not answer is not rung again for this long
	forwardThrottle = 3 * time.Second  // minimum interval between two requests moving the caller
	desyncTTL       = 30 * time.Second // lifetime of an observed difference between the call and the flow

	keyExitSet    = "queue:queuecall:exit" // ended queuecalls whose caller has not left the queue yet
	keyReleaseSet = "queue:agent:release"  // agent reservations whose release failed

	// values of keyAssign: why the assignment lock is held.
	assignLockDial    = "dial"    // a dial is being made. its CAS judges what happens meanwhile.
	assignLockRelease = "release" // a reservation is being released. nothing judges afterwards.
)

func keyAttempt(id uuid.UUID) string { return fmt.Sprintf("queue:queuecall:attempt:%s", id) }
func keyAssign(id uuid.UUID) string  { return fmt.Sprintf("queue:queuecall:assign:%s", id) }
func keyForward(id uuid.UUID) string { return fmt.Sprintf("queue:queuecall:forward:%s", id) }
func keyEntered(id uuid.UUID) string { return fmt.Sprintf("queue:queuecall:entered:%s", id) }
func keyTried(id uuid.UUID) string   { return fmt.Sprintf("queue:queuecall:tried:%s", id) }
func keyDesync(id uuid.UUID) string  { return fmt.Sprintf("queue:queuecall:desync:%s", id) }

func keyForwarded(id uuid.UUID, groupcallID uuid.UUID) string {
	return fmt.Sprintf("queue:queuecall:forwarded:%s:%s", id, groupcallID)
}

func keyCooldown(agentID uuid.UUID) string { return fmt.Sprintf("queue:agent:cooldown:%s", agentID) }
func keyGroupcall(id uuid.UUID) string     { return fmt.Sprintf("queue:groupcall:%s", id) }

// attempt is the record of one dial to an agent.
type attempt struct {
	AgentID   uuid.UUID `json:"agent_id"`
	FlowID    uuid.UUID `json:"flow_id"` // the temporary flow of this dial only
	StartedAt time.Time `json:"started_at"`
}

// storeGet returns the value of the key. A missing key or an unavailable cache is an empty string.
func (h *queuecallHandler) storeGet(ctx context.Context, key string) string {
	res, err := h.cache.KeyGet(ctx, key)
	if err != nil {
		logrus.WithField("func", "storeGet").Errorf("Could not get the key. key: %s, err: %v", key, err)
		return ""
	}

	return res
}

func (h *queuecallHandler) storeSet(ctx context.Context, key string, value string, ttl time.Duration) {
	if err := h.cache.KeySet(ctx, key, value, ttl); err != nil {
		logrus.WithField("func", "storeSet").Errorf("Could not set the key. key: %s, err: %v", key, err)
	}
}

// storeSetNX returns true if the key was set by this call.
func (h *queuecallHandler) storeSetNX(ctx context.Context, key string, value string, ttl time.Duration) bool {
	res, err := h.cache.KeySetNX(ctx, key, value, ttl)
	if err != nil {
		logrus.WithField("func", "storeSetNX").Errorf("Could not set the key. key: %s, err: %v", key, err)
		return false
	}

	return res
}

func (h *queuecallHandler) storeDelete(ctx context.Context, keys ...string) {
	if err := h.cache.KeyDelete(ctx, keys...); err != nil {
		logrus.WithField("func", "storeDelete").Errorf("Could not delete the keys. keys: %v, err: %v", keys, err)
	}
}

func (h *queuecallHandler) storeSetAdd(ctx context.Context, key string, member string) {
	if err := h.cache.SetAdd(ctx, key, member); err != nil {
		logrus.WithField("func", "storeSetAdd").Errorf("Could not add the member. key: %s, err: %v", key, err)
	}
}

func (h *queuecallHandler) storeSetRemove(ctx context.Context, key string, member string) {
	if err := h.cache.SetRemove(ctx, key, member); err != nil {
		logrus.WithField("func", "storeSetRemove").Errorf("Could not remove the member. key: %s, err: %v", key, err)
	}
}

func (h *queuecallHandler) storeSetMembers(ctx context.Context, key string) []string {
	res, err := h.cache.SetMembers(ctx, key)
	if err != nil {
		logrus.WithField("func", "storeSetMembers").Errorf("Could not get the members. key: %s, err: %v", key, err)
		return nil
	}

	return res
}

func (h *queuecallHandler) isExitPending(ctx context.Context, id uuid.UUID) bool {
	return slices.Contains(h.storeSetMembers(ctx, keyExitSet), id.String())
}

// attemptGet returns the record of the queuecall's latest dial, or nil.
func (h *queuecallHandler) attemptGet(ctx context.Context, id uuid.UUID) *attempt {
	tmp := h.storeGet(ctx, keyAttempt(id))
	if tmp == "" {
		return nil
	}

	res := &attempt{}
	if err := json.Unmarshal([]byte(tmp), res); err != nil {
		logrus.WithField("func", "attemptGet").Errorf("Could not unmarshal the attempt. queuecall_id: %s, err: %v", id, err)
		return nil
	}

	return res
}

func (h *queuecallHandler) attemptSet(ctx context.Context, id uuid.UUID, a *attempt) error {
	tmp, err := json.Marshal(a)
	if err != nil {
		return err
	}

	return h.cache.KeySet(ctx, keyAttempt(id), string(tmp), storeTTL)
}

// releaseAgent releases the agent reservation of the queuecall. A failed release is retried by the reconcile.
func (h *queuecallHandler) releaseAgent(ctx context.Context, agentID uuid.UUID, queuecallID uuid.UUID) {
	if agentID == uuid.Nil {
		return
	}

	if err := h.reqHandler.AgentV1AgentReserveRelease(ctx, agentID, queuecallID); err != nil {
		logrus.WithField("func", "releaseAgent").Errorf("Could not release the agent reservation. agent_id: %s, queuecall_id: %s, err: %v", agentID, queuecallID, err)
		h.storeSetAdd(ctx, keyReleaseSet, agentID.String()+":"+queuecallID.String())
	}
}

// retryReleases retries the failed reservation releases.
func (h *queuecallHandler) retryReleases(ctx context.Context) {
	for _, member := range h.storeSetMembers(ctx, keyReleaseSet) {
		h.retryRelease(ctx, member)
	}
}

// retryRelease retries one failed release, which is recorded as "<agent id>:<queuecall id>".
func (h *queuecallHandler) retryRelease(ctx context.Context, member string) {
	agent, qc, _ := strings.Cut(member, ":")
	agentID, queuecallID := uuid.FromStringOrNil(agent), uuid.FromStringOrNil(qc)

	// no dial can start during the release. it could reserve the same agent again.
	if !h.storeSetNX(ctx, keyAssign(queuecallID), assignLockRelease, assignLockTTL) {
		return
	}
	defer h.storeDelete(ctx, keyAssign(queuecallID))

	// the queuecall may have reserved the same agent again meanwhile. that reservation is in use.
	if cur, errGet := h.Get(ctx, queuecallID); errGet == nil && cur.Status == queuecall.StatusConnecting && cur.ServiceAgentID == agentID {
		h.storeSetRemove(ctx, keyReleaseSet, member)
		return
	}

	if err := h.reqHandler.AgentV1AgentReserveRelease(ctx, agentID, queuecallID); err != nil {
		logrus.WithField("func", "retryRelease").Errorf("Could not release the agent reservation. member: %s, err: %v", member, err)
		return
	}
	h.storeSetRemove(ctx, keyReleaseSet, member)
}

// triedAgents returns when each agent was rung for the queuecall.
func (h *queuecallHandler) triedAgents(ctx context.Context, id uuid.UUID) map[string]int64 {
	res := map[string]int64{}

	tmp, err := h.cache.HashGetAll(ctx, keyTried(id))
	if err != nil {
		logrus.WithField("func", "triedAgents").Errorf("Could not get the ring records. queuecall_id: %s, err: %v", id, err)
		return res
	}

	for k, v := range tmp {
		res[k], _ = strconv.ParseInt(v, 10, 64)
	}

	return res
}
