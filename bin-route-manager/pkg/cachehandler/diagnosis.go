package cachehandler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	"monorepo/bin-route-manager/models/diagnosis"
)

// diagnosisTTL is how long a report and the latest pointer live.
const diagnosisTTL = 7 * 24 * time.Hour

// luaLockRelease deletes the key only when it still holds the token of the caller.
var luaLockRelease = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
	return redis.call('DEL', KEYS[1])
end
return 0
`)

// luaCounterTake increments the counter, sets the expiry on the first increment and gives the unit back
// when the limit is passed. It returns {taken, count}.
var luaCounterTake = redis.NewScript(`
local c = redis.call('INCR', KEYS[1])
if c == 1 then
	redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
if c > tonumber(ARGV[1]) then
	redis.call('DECR', KEYS[1])
	return {0, c - 1}
end
return {1, c}
`)

// luaCounterRefund decrements the counter when it is positive.
var luaCounterRefund = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if v and tonumber(v) > 0 then
	return redis.call('DECR', KEYS[1])
end
return 0
`)

func diagnosisKey(id uuid.UUID) string {
	return fmt.Sprintf("route:diagnosis:%s", id)
}

func diagnosisLatestKey(providerID uuid.UUID) string {
	return fmt.Sprintf("route:diagnosis:latest:%s", providerID)
}

// DiagnosisSet stores the report for 7 days.
func (h *handler) DiagnosisSet(ctx context.Context, d *diagnosis.Diagnosis) error {
	tmp, err := json.Marshal(d)
	if err != nil {
		return err
	}

	return h.Cache.Set(ctx, diagnosisKey(d.ID), tmp, diagnosisTTL).Err()
}

// DiagnosisGet returns the stored report. It returns ErrNotFound when there is none.
func (h *handler) DiagnosisGet(ctx context.Context, id uuid.UUID) (*diagnosis.Diagnosis, error) {
	tmp, err := h.Cache.Get(ctx, diagnosisKey(id)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	var res diagnosis.Diagnosis
	if errUnmarshal := json.Unmarshal([]byte(tmp), &res); errUnmarshal != nil {
		return nil, errUnmarshal
	}

	return &res, nil
}

// DiagnosisLatestSet points the latest report of the provider to the diagnosis.
func (h *handler) DiagnosisLatestSet(ctx context.Context, providerID uuid.UUID, diagnosisID uuid.UUID) error {
	return h.Cache.Set(ctx, diagnosisLatestKey(providerID), diagnosisID.String(), diagnosisTTL).Err()
}

// DiagnosisLatestGet returns the id of the latest report of the provider. It returns ErrNotFound when there is none.
func (h *handler) DiagnosisLatestGet(ctx context.Context, providerID uuid.UUID) (uuid.UUID, error) {
	tmp, err := h.Cache.Get(ctx, diagnosisLatestKey(providerID)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return uuid.Nil, ErrNotFound
		}
		return uuid.Nil, err
	}

	id, errParse := uuid.FromString(tmp)
	if errParse != nil {
		return uuid.Nil, errParse
	}

	return id, nil
}

// LockAcquire takes the lock with SET NX PX and a random token.
func (h *handler) LockAcquire(ctx context.Context, key string, ttl time.Duration) (string, bool, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", false, err
	}
	token := hex.EncodeToString(buf)

	ok, err := h.Cache.SetNX(ctx, key, token, ttl).Result()
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, nil
	}

	return token, true, nil
}

// LockRelease deletes the lock when the token is still the holder's.
func (h *handler) LockRelease(ctx context.Context, key string, token string) error {
	return luaLockRelease.Run(ctx, h.Cache, []string{key}, token).Err()
}

// CounterTake takes one unit of a fixed-window counter.
func (h *handler) CounterTake(ctx context.Context, key string, limit int, window time.Duration) (int64, bool, error) {
	res, err := luaCounterTake.Run(ctx, h.Cache, []string{key}, limit, window.Milliseconds()).Result()
	if err != nil {
		return 0, false, err
	}

	arr, ok := res.([]interface{})
	if !ok || len(arr) != 2 {
		return 0, false, fmt.Errorf("unexpected counter script result: %T", res)
	}
	taken, ok1 := arr[0].(int64)
	count, ok2 := arr[1].(int64)
	if !ok1 || !ok2 {
		return 0, false, fmt.Errorf("unexpected counter script result values")
	}

	return count, taken == 1, nil
}

// CounterRefund gives one unit back when the counter is positive.
func (h *handler) CounterRefund(ctx context.Context, key string) error {
	return luaCounterRefund.Run(ctx, h.Cache, []string{key}).Err()
}
