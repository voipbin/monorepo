package cachehandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/go-redis/redis/v8"
)

// Key prefixes of the Poppy sign-in. The callers pass hashes, never a phone number or an address.
const (
	poppyFlowKeyPrefix      = "api-manager.poppy_flow."
	poppyLimitKeyPrefix     = "api-manager.poppy_limit."
	poppyClientDocKeyPrefix = "api-manager.poppy_client."
)

// poppyFlowSwap replaces the record only when its version is still the expected one. It never
// creates a record and keeps the time to live.
var poppyFlowSwap = redis.NewScript(`
local current = redis.call("GET", KEYS[1])
if not current then return 0 end
if cjson.decode(current)["version"] ~= tonumber(ARGV[1]) then return 0 end
redis.call("SET", KEYS[1], ARGV[2], "KEEPTTL")
return 1
`)

// poppyLimitReserve counts one operation against every limit, or against none. It answers 0, or the
// position of the first limit that is used up and the milliseconds until its window ends.
// ARGV: for each key the maximum and the window in milliseconds.
var poppyLimitReserve = redis.NewScript(`
for i, key in ipairs(KEYS) do
  local count = tonumber(redis.call("GET", key) or "0")
  if count >= tonumber(ARGV[i*2-1]) then return {i, redis.call("PTTL", key)} end
end
for i, key in ipairs(KEYS) do
  if redis.call("INCR", key) == 1 then redis.call("PEXPIRE", key, ARGV[i*2]) end
end
return {0, 0}
`)

// poppyLimitRelease takes a reservation back. A window that ended is left alone.
var poppyLimitRelease = redis.NewScript(`
for _, key in ipairs(KEYS) do
  if tonumber(redis.call("GET", key) or "0") > 0 then redis.call("DECR", key) end
end
return 1
`)

// PoppyFlowCreate stores a new sign-in flow for the ttl.
func (h *handler) PoppyFlowCreate(ctx context.Context, key string, flow *poppy.Flow, ttl time.Duration) error {
	val, err := json.Marshal(flow)
	if err != nil {
		return fmt.Errorf("could not marshal the poppy flow: %w", err)
	}

	created, err := h.Cache.SetNX(ctx, poppyFlowKeyPrefix+key, val, ttl).Result()
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf("the poppy flow exists already")
	}

	return nil
}

// PoppyFlowGet returns the sign-in flow. A missing flow is a nil flow and a nil error.
func (h *handler) PoppyFlowGet(ctx context.Context, key string) (*poppy.Flow, error) {
	val, err := h.Cache.Get(ctx, poppyFlowKeyPrefix+key).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}

	var res poppy.Flow
	if errUnmarshal := json.Unmarshal(val, &res); errUnmarshal != nil {
		return nil, fmt.Errorf("could not parse the poppy flow: %w", errUnmarshal)
	}

	return &res, nil
}

// PoppyFlowSwap stores the changed flow when nobody changed it since it was read. The version of
// the given flow is the one that was read; on success it is advanced.
func (h *handler) PoppyFlowSwap(ctx context.Context, key string, flow *poppy.Flow) (bool, error) {
	next := *flow
	next.Version = flow.Version + 1
	val, err := json.Marshal(&next)
	if err != nil {
		return false, fmt.Errorf("could not marshal the poppy flow: %w", err)
	}

	res, err := poppyFlowSwap.Run(ctx, h.Cache, []string{poppyFlowKeyPrefix + key}, flow.Version, val).Int()
	if err != nil {
		return false, err
	}
	if res != 1 {
		return false, nil
	}
	flow.Version = next.Version

	return true, nil
}

// PoppyLimitReserve counts one operation against all the limits, or against none. When a limit is
// used up it returns its position (from 0) and the time until its window ends; otherwise -1.
func (h *handler) PoppyLimitReserve(ctx context.Context, limits []poppy.Limit) (int, time.Duration, error) {
	keys := make([]string, 0, len(limits))
	args := make([]any, 0, 2*len(limits))
	for _, l := range limits {
		keys = append(keys, poppyLimitKeyPrefix+l.Key)
		args = append(args, l.Max, l.Window.Milliseconds())
	}

	res, err := poppyLimitReserve.Run(ctx, h.Cache, keys, args...).Int64Slice()
	if err != nil {
		return -1, 0, err
	}
	if len(res) != 2 {
		return -1, 0, fmt.Errorf("unexpected answer of the limit script")
	}
	if res[0] == 0 {
		return -1, 0, nil
	}

	return int(res[0]) - 1, time.Duration(res[1]) * time.Millisecond, nil
}

// PoppyLimitRelease takes back one reservation of the limits.
func (h *handler) PoppyLimitRelease(ctx context.Context, limits []poppy.Limit) error {
	keys := make([]string, 0, len(limits))
	for _, l := range limits {
		keys = append(keys, poppyLimitKeyPrefix+l.Key)
	}

	return poppyLimitRelease.Run(ctx, h.Cache, keys).Err()
}

// PoppyClientDocGet returns the cached client metadata of an agent, or nil on a miss.
func (h *handler) PoppyClientDocGet(ctx context.Context, key string) (*poppy.ClientDocument, error) {
	val, err := h.Cache.Get(ctx, poppyClientDocKeyPrefix+key).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}

	var res poppy.ClientDocument
	if errUnmarshal := json.Unmarshal(val, &res); errUnmarshal != nil {
		return nil, fmt.Errorf("could not parse the poppy client document: %w", errUnmarshal)
	}

	return &res, nil
}

// PoppyClientDocSet stores the client metadata of an agent for the ttl.
func (h *handler) PoppyClientDocSet(ctx context.Context, key string, doc *poppy.ClientDocument, ttl time.Duration) error {
	val, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("could not marshal the poppy client document: %w", err)
	}

	return h.Cache.Set(ctx, poppyClientDocKeyPrefix+key, val, ttl).Err()
}
