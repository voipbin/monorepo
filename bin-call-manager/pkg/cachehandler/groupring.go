package cachehandler

import (
	"context"
	"encoding/json"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-call-manager/models/pushring"
)

// group ring keys.
//
//	call:groupring:<ring id>             hash   data (json), state, refused, claim_device_id, claim_call_id
//	call:groupring:gc:<groupcall id>     string ring id
//	call:groupring:agent:<agent id>      string ring id. It exists while the ring is not closed.
//	call:groupring:master:<call id>      set    ring ids
//	call:groupring:ticket:<ticket hash>  string json of the ring id and the device id
const (
	groupRingKeyPrefix = "call:groupring:"

	groupRingFieldData          = "data"
	groupRingFieldState         = "state"
	groupRingFieldRefused       = "refused"
	groupRingFieldClaimDeviceID = "claim_device_id"
	groupRingFieldClaimCallID   = "claim_call_id"
)

type groupRingTicket struct {
	RingID   uuid.UUID `json:"ring_id"`
	DeviceID uuid.UUID `json:"device_id"`
}

func groupRingKey(id uuid.UUID) string          { return groupRingKeyPrefix + id.String() }
func groupRingGroupcallKey(id uuid.UUID) string { return groupRingKeyPrefix + "gc:" + id.String() }
func groupRingAgentKey(id uuid.UUID) string     { return groupRingKeyPrefix + "agent:" + id.String() }
func groupRingMasterKey(id uuid.UUID) string    { return groupRingKeyPrefix + "master:" + id.String() }
func groupRingTicketKey(hash string) string     { return groupRingKeyPrefix + "ticket:" + hash }

// groupRingCreate creates the ring unless the agent has one. KEYS: ring, agent, groupcall. ARGV: ring id, data, ttl.
var groupRingCreate = redis.NewScript(`
if not redis.call('SET', KEYS[2], ARGV[1], 'NX', 'EX', tonumber(ARGV[3])) then return 0 end
redis.call('HSET', KEYS[1], 'data', ARGV[2], 'state', 'open', 'refused', '0', 'claim_device_id', '', 'claim_call_id', '')
redis.call('EXPIRE', KEYS[1], tonumber(ARGV[3]))
redis.call('SET', KEYS[3], ARGV[1], 'EX', tonumber(ARGV[3]))
return 1
`)

// groupRingClaim moves an open ring inside its window to claimed. KEYS: ring. ARGV: now, expires at, device, call id.
var groupRingClaim = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'state') ~= 'open' then return 0 end
if tonumber(ARGV[1]) >= tonumber(ARGV[2]) then return 0 end
redis.call('HSET', KEYS[1], 'state', 'claimed', 'claim_device_id', ARGV[3], 'claim_call_id', ARGV[4])
return 1
`)

// groupRingClose closes the ring once and returns it. KEYS: ring. ARGV: '1' to close a claimed ring too, agent key
// prefix.
var groupRingClose = redis.NewScript(`
local st = redis.call('HGET', KEYS[1], 'state')
if st ~= 'open' and not (st == 'claimed' and ARGV[1] == '1') then return {} end
redis.call('HSET', KEYS[1], 'state', 'closed')
return redis.call('HGETALL', KEYS[1])
`)

// groupRingRelease deletes the agent key if the ring still holds it. KEYS: agent. ARGV: ring id.
var groupRingRelease = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0
`)

// groupRingMarkRefused marks a ring which is not closed. KEYS: ring.
var groupRingMarkRefused = redis.NewScript(`
local st = redis.call('HGET', KEYS[1], 'state')
if st ~= 'open' and st ~= 'claimed' then return 0 end
redis.call('HSET', KEYS[1], 'refused', '1')
return 1
`)

// GroupRingCreate creates the ring. It returns false when the agent has a ring already.
func (h *handler) GroupRingCreate(ctx context.Context, r *pushring.GroupRing) (bool, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return false, errors.Wrap(err, "could not marshal the group ring")
	}

	res, err := groupRingCreate.Run(ctx, h.Cache,
		[]string{groupRingKey(r.ID), groupRingAgentKey(r.AgentID), groupRingGroupcallKey(r.GroupcallID)},
		r.ID.String(), data, int(pushring.KeyTTL.Seconds()),
	).Int()
	if err != nil {
		return false, errors.Wrap(err, "could not create the group ring")
	}
	if res == 0 {
		return false, nil
	}

	pipe := h.Cache.TxPipeline()
	if r.MasterCallID != uuid.Nil {
		pipe.SAdd(ctx, groupRingMasterKey(r.MasterCallID), r.ID.String())
		pipe.Expire(ctx, groupRingMasterKey(r.MasterCallID), pushring.KeyTTL)
	}
	for hash, deviceID := range r.Tickets {
		tmp, errMarshal := json.Marshal(&groupRingTicket{RingID: r.ID, DeviceID: deviceID})
		if errMarshal != nil {
			return false, errors.Wrap(errMarshal, "could not marshal the ticket")
		}
		pipe.Set(ctx, groupRingTicketKey(hash), tmp, pushring.KeyTTL)
	}
	if r.MasterCallID != uuid.Nil || len(r.Tickets) > 0 {
		if _, errExec := pipe.Exec(ctx); errExec != nil {
			return false, errors.Wrap(errExec, "could not index the group ring")
		}
	}

	return true, nil
}

// GroupRingGet returns the ring. A missing ring is pushring.ErrSessionNotFound.
func (h *handler) GroupRingGet(ctx context.Context, id uuid.UUID) (*pushring.GroupRing, error) {
	m, err := h.Cache.HGetAll(ctx, groupRingKey(id)).Result()
	if err != nil {
		return nil, err
	}

	return parseGroupRing(m)
}

func parseGroupRing(m map[string]string) (*pushring.GroupRing, error) {
	if len(m) == 0 {
		return nil, pushring.ErrSessionNotFound
	}

	res := &pushring.GroupRing{}
	if err := json.Unmarshal([]byte(m[groupRingFieldData]), res); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal the group ring")
	}
	res.State = pushring.GroupState(m[groupRingFieldState])
	res.Refused = m[groupRingFieldRefused] == "1"
	res.ClaimDeviceID = uuid.FromStringOrNil(m[groupRingFieldClaimDeviceID])
	res.ClaimCallID = uuid.FromStringOrNil(m[groupRingFieldClaimCallID])

	return res, nil
}

// GroupRingGetByGroupcallID returns the ring of the groupcall.
func (h *handler) GroupRingGetByGroupcallID(ctx context.Context, groupcallID uuid.UUID) (*pushring.GroupRing, error) {
	tmp, err := h.Cache.Get(ctx, groupRingGroupcallKey(groupcallID)).Result()
	if err == redis.Nil {
		return nil, pushring.ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}

	return h.GroupRingGet(ctx, uuid.FromStringOrNil(tmp))
}

// GroupRingIDsByMasterCallID returns the ids of the rings of the master call.
func (h *handler) GroupRingIDsByMasterCallID(ctx context.Context, callID uuid.UUID) ([]uuid.UUID, error) {
	tmp, err := h.Cache.SMembers(ctx, groupRingMasterKey(callID)).Result()
	if err != nil {
		return nil, err
	}

	res := make([]uuid.UUID, 0, len(tmp))
	for _, v := range tmp {
		res = append(res, uuid.FromStringOrNil(v))
	}

	return res, nil
}

// GroupRingAgentBusy returns true when the agent has a ring which is not closed.
func (h *handler) GroupRingAgentBusy(ctx context.Context, agentID uuid.UUID) (bool, error) {
	n, err := h.Cache.Exists(ctx, groupRingAgentKey(agentID)).Result()
	if err != nil {
		return false, err
	}

	return n > 0, nil
}

// GroupRingClaim takes the ticket for the call. It returns pushring.ErrTicketNotFound when no such ticket exists and
// pushring.ErrTicketRefused when the ring does not take an answer any more.
func (h *handler) GroupRingClaim(ctx context.Context, ticketHash string, callID uuid.UUID, now time.Time) (*pushring.GroupRing, error) {
	tmp, err := h.Cache.Get(ctx, groupRingTicketKey(ticketHash)).Result()
	if err == redis.Nil {
		return nil, pushring.ErrTicketNotFound
	}
	if err != nil {
		return nil, err
	}

	ticket := groupRingTicket{}
	if errUnmarshal := json.Unmarshal([]byte(tmp), &ticket); errUnmarshal != nil {
		return nil, errors.Wrap(errUnmarshal, "could not unmarshal the ticket")
	}

	r, err := h.GroupRingGet(ctx, ticket.RingID)
	if err == pushring.ErrSessionNotFound {
		return nil, pushring.ErrTicketRefused
	}
	if err != nil {
		return nil, err
	}

	res, err := groupRingClaim.Run(ctx, h.Cache, []string{groupRingKey(r.ID)},
		unixMilli(now), unixMilli(r.ExpiresAt), ticket.DeviceID.String(), callID.String(),
	).Int()
	if err != nil {
		return nil, err
	}
	if res != 1 {
		return nil, pushring.ErrTicketRefused
	}

	r.State = pushring.GroupStateClaimed
	r.ClaimDeviceID = ticket.DeviceID
	r.ClaimCallID = callID

	return r, nil
}

// GroupRingClose closes the ring and deletes its tickets. A claimed ring is closed only with claimed true. It returns
// nil when the ring was not closed by this request, so the end of a ring is handled once.
func (h *handler) GroupRingClose(ctx context.Context, id uuid.UUID, claimed bool) (*pushring.GroupRing, error) {
	flag := "0"
	if claimed {
		flag = "1"
	}

	tmp, err := groupRingClose.Run(ctx, h.Cache, []string{groupRingKey(id)}, flag).Slice()
	if err != nil {
		return nil, err
	}
	if len(tmp) == 0 {
		return nil, nil
	}

	m := map[string]string{}
	for i := 0; i+1 < len(tmp); i += 2 {
		k, _ := tmp[i].(string)
		v, _ := tmp[i+1].(string)
		m[k] = v
	}
	res, err := parseGroupRing(m)
	if err != nil {
		return nil, err
	}

	if errRelease := groupRingRelease.Run(ctx, h.Cache, []string{groupRingAgentKey(res.AgentID)}, res.ID.String()).Err(); errRelease != nil {
		return res, errors.Wrap(errRelease, "could not release the agent")
	}
	keys := []string{}
	for hash := range res.Tickets {
		keys = append(keys, groupRingTicketKey(hash))
	}
	if len(keys) > 0 {
		if errDel := h.Cache.Del(ctx, keys...).Err(); errDel != nil {
			return res, errors.Wrap(errDel, "could not delete the tickets")
		}
	}

	return res, nil
}

// GroupRingMarkRefused records that a SIP contact of the ring refused the call.
func (h *handler) GroupRingMarkRefused(ctx context.Context, id uuid.UUID) error {
	return groupRingMarkRefused.Run(ctx, h.Cache, []string{groupRingKey(id)}).Err()
}
