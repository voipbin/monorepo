package cachehandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/redis/go-redis/v9"

	"monorepo/bin-flow-manager/models/verification"
)

// The session of a verification that an AI started, and the keys that a caller pressed for it. Every operation that
// must be atomic is one lua script, so keys of one call that are handled on any number of instances and in any order
// give one result.

const (
	// aiSessionTTL is longer than the life of a code, so no valid code is left without a session.
	aiSessionTTL = 15 * time.Minute

	aiDigitIdle = verification.AIDigitIdle

	// One input of a call is handled at a time. The wait key holds the pressed time of the key that started the
	// handling. It expires, so an instance that dies does not block the call.
	aiWaitSettleTTL = 3 * time.Second  // from the complete input to the claim
	aiWaitHandleTTL = 12 * time.Second // from the claim: a send or a check, longer than the request of the caller
)

// aiSessionSetScript writes the session, drops the pressed keys and moves the floor to the newest of them.
//
// KEYS: 1 session, 2 digits. ARGV: 1 method, 2 phase, 3 target, 4 destination, 5 code length, 6 issued ms, 7 ttl ms,
// 8 pending method, 9 keep the ttl (1 or 0), 10 invalid count.
var aiSessionSetScript = redis.NewScript(`
if ARGV[9] == '1' and redis.call('EXISTS', KEYS[1]) == 0 then return 0 end
local newest = redis.call('ZREVRANGE', KEYS[2], 0, 0, 'WITHSCORES')
local floor = tonumber(redis.call('HGET', KEYS[1], 'floor') or '0')
if newest[2] and tonumber(newest[2]) > floor then floor = tonumber(newest[2]) end
redis.call('DEL', KEYS[2])
redis.call('HSET', KEYS[1], 'method', ARGV[1], 'phase', ARGV[2], 'target', ARGV[3], 'destination', ARGV[4], 'code_length', ARGV[5], 'issued_ms', ARGV[6], 'floor', string.format('%.0f', floor), 'pending', ARGV[8], 'invalid', ARGV[10])
redis.call('HDEL', KEYS[1], 'last')
if ARGV[9] ~= '1' then redis.call('PEXPIRE', KEYS[1], ARGV[7]) end
return 1
`)

// aiDigitAddScript adds a pressed key. The score of a key is the time it was pressed, so a redelivered key is the same
// member and keys that are handled out of order are read in the pressed order.
//
// 'ready' also takes the wait key; while it is taken, a complete input is only added.
//
// KEYS: 1 session, 2 digits, 3 wait. ARGV: 1 pressed ms, 2 key, 3 now ms, 4 idle ms, 5 ttl ms, 6 wait ttl ms.
var aiDigitAddScript = redis.NewScript(`
local function ready()
  if redis.call('SET', KEYS[3], ARGV[1], 'NX', 'PX', ARGV[6]) then return 'ready' end
  return 'added'
end
local phase = redis.call('HGET', KEYS[1], 'phase')
if not phase then return 'none' end
local ts = tonumber(ARGV[1])
if ts <= tonumber(redis.call('HGET', KEYS[1], 'floor') or '0') then return 'stale' end
if phase == 'done' then return 'none' end
local last = tonumber(redis.call('HGET', KEYS[1], 'last') or '0')
if last > 0 and tonumber(ARGV[3]) - last > tonumber(ARGV[4]) then redis.call('DEL', KEYS[2]) end
redis.call('HSET', KEYS[1], 'last', ARGV[3])
if ARGV[2] == '*' then
  redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', ARGV[1])
  redis.call('HSET', KEYS[1], 'floor', ARGV[1])
  return 'added'
end
if phase == 'code' and ARGV[2] == '#' then return 'added' end
redis.call('ZADD', KEYS[2], ARGV[1], ARGV[1] .. ':' .. ARGV[2])
redis.call('PEXPIRE', KEYS[2], ARGV[5])
if phase == 'code' then
  if redis.call('ZCARD', KEYS[2]) >= tonumber(redis.call('HGET', KEYS[1], 'code_length')) then return ready() end
  return 'added'
end
if ARGV[2] == '#' then return ready() end
return 'added'
`)

// aiDigitClaimScript takes a complete input, once. For a code it is the first keys up to the code length; for a
// contact it is the keys up to the '#' that was pressed at ARGV[1].
//
// It takes nothing while another key holds the wait key. When it takes an input it keeps the wait key for the handling;
// else it frees it.
//
// KEYS: 1 session, 2 digits, 3 wait. ARGV: 1 pressed ms of the key that was ready, 2 handle ttl ms.
var aiDigitClaimScript = redis.NewScript(`
local holder = redis.call('GET', KEYS[3])
if holder and holder ~= ARGV[1] then return {} end
redis.call('DEL', KEYS[3])
local phase = redis.call('HGET', KEYS[1], 'phase')
local members
if phase == 'code' then
  local n = tonumber(redis.call('HGET', KEYS[1], 'code_length'))
  members = redis.call('ZRANGE', KEYS[2], 0, n - 1)
  if n <= 0 or #members < n then return {} end
  local top = redis.call('ZSCORE', KEYS[2], members[#members])
  redis.call('DEL', KEYS[2])
  redis.call('HSET', KEYS[1], 'floor', top)
elseif phase == 'contact' then
  if not redis.call('ZSCORE', KEYS[2], ARGV[1] .. ':#') then return {} end
  members = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', ARGV[1])
  redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', ARGV[1])
  redis.call('HSET', KEYS[1], 'floor', ARGV[1])
else
  return {}
end
redis.call('SET', KEYS[3], ARGV[1], 'PX', ARGV[2])
return members
`)

// aiDigitReleaseScript frees the wait key, unless another key holds it by now.
//
// KEYS: 1 wait. ARGV: 1 pressed ms.
var aiDigitReleaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then redis.call('DEL', KEYS[1]) end
return 1
`)

func aiSessionKey(referenceType verification.ReferenceType, referenceID uuid.UUID) string {
	return fmt.Sprintf("%s:ai:%s:%s", verifyPrefix, referenceType, referenceID)
}

func aiDigitsKey(referenceType verification.ReferenceType, referenceID uuid.UUID) string {
	return fmt.Sprintf("%s:aidigits:%s:%s", verifyPrefix, referenceType, referenceID)
}

func aiWaitKey(referenceType verification.ReferenceType, referenceID uuid.UUID) string {
	return fmt.Sprintf("%s:aiwait:%s:%s", verifyPrefix, referenceType, referenceID)
}

func aiDigitKeys(referenceType verification.ReferenceType, referenceID uuid.UUID) []string {
	return append(aiKeys(referenceType, referenceID), aiWaitKey(referenceType, referenceID))
}

func aiKeys(referenceType verification.ReferenceType, referenceID uuid.UUID) []string {
	return []string{aiSessionKey(referenceType, referenceID), aiDigitsKey(referenceType, referenceID)}
}

// VerificationAISessionGet returns the session of the reference, or nil when there is none.
func (h *handler) VerificationAISessionGet(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID) (*verification.AISession, error) {
	vals, err := h.Cache.HGetAll(ctx, aiSessionKey(referenceType, referenceID)).Result()
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification session")
	}
	if len(vals) == 0 {
		return nil, nil
	}

	codeLength, errLength := strconv.Atoi(vals["code_length"])
	if errLength != nil {
		return nil, errors.Wrap(errLength, "could not parse the code length of the verification session")
	}
	issuedAt, errIssued := strconv.ParseInt(vals["issued_ms"], 10, 64)
	if errIssued != nil {
		return nil, errors.Wrap(errIssued, "could not parse the send time of the verification session")
	}

	// absent fields are 0.
	invalid, _ := strconv.Atoi(vals["invalid"])
	lastKey, _ := strconv.ParseInt(vals["last"], 10, 64)

	return &verification.AISession{
		InvalidCount: invalid,
		LastKeyAt:    lastKey,

		Method:      verification.Method(vals["method"]),
		Phase:       verification.AIPhase(vals["phase"]),
		Target:      vals["target"],
		Destination: vals["destination"],
		CodeLength:  codeLength,
		IssuedAt:    issuedAt,
		Pending:     verification.Method(vals["pending"]),
	}, nil
}

// VerificationAISessionSet writes the session of the reference. The pressed keys of the earlier step are dropped.
func (h *handler) VerificationAISessionSet(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, s *verification.AISession) error {
	keep := "0"
	if s.KeepTTL {
		keep = "1"
	}

	err := aiSessionSetScript.Run(
		ctx,
		h.Cache,
		aiKeys(referenceType, referenceID),
		string(s.Method),
		string(s.Phase),
		s.Target,
		s.Destination,
		s.CodeLength,
		s.IssuedAt,
		aiSessionTTL.Milliseconds(),
		string(s.Pending),
		keep,
		s.InvalidCount,
	).Err()
	if err != nil {
		return errors.Wrap(err, "could not set the verification session")
	}

	return nil
}

// VerificationAIDigitAdd adds a key that was pressed at pressedMS.
func (h *handler) VerificationAIDigitAdd(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64, digit string, now time.Time) (verification.DigitResult, error) {
	res, err := aiDigitAddScript.Run(
		ctx,
		h.Cache,
		aiDigitKeys(referenceType, referenceID),
		pressedMS,
		digit,
		now.UnixMilli(),
		aiDigitIdle.Milliseconds(),
		aiSessionTTL.Milliseconds(),
		aiWaitSettleTTL.Milliseconds(),
	).Text()
	if err != nil {
		return "", errors.Wrap(err, "could not add the key")
	}

	return verification.DigitResult(res), nil
}

// VerificationAIDigitClaim takes the complete input of the reference, in the pressed order. It returns an empty string
// when there is none, another instance took it or another input is being handled. After a non empty result the caller
// calls VerificationAIDigitRelease when the input is handled.
func (h *handler) VerificationAIDigitClaim(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64) (string, error) {
	members, err := aiDigitClaimScript.Run(ctx, h.Cache, aiDigitKeys(referenceType, referenceID), pressedMS, aiWaitHandleTTL.Milliseconds()).StringSlice()
	if err != nil {
		return "", errors.Wrap(err, "could not claim the keys")
	}

	res := strings.Builder{}
	for _, m := range members {
		res.WriteString(m[strings.LastIndex(m, ":")+1:])
	}

	return res.String(), nil
}

// VerificationAIDigitRelease ends the handling of the input that the key pressed at pressedMS started.
func (h *handler) VerificationAIDigitRelease(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64) error {
	if err := aiDigitReleaseScript.Run(ctx, h.Cache, []string{aiWaitKey(referenceType, referenceID)}, pressedMS).Err(); err != nil {
		return errors.Wrap(err, "could not release the input")
	}

	return nil
}
