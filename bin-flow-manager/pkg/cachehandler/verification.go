package cachehandler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/verification"
)

// The state of the webchat SMS verification lives in redis. Every operation that must be atomic
// (reserve, cancel, verify) is one lua script, which redis runs one at a time on a node, so
// concurrent messages of a conversation, on any number of flow-manager instances, cannot both
// pass a check.
// See docs/plans/VOIP-1807-webchat-sms-verification-design.md (3.2, 3.3).

// reserveScript checks every limit first and writes only when all of them pass.
//
// KEYS: 1 state, 2 cooldown, 3 conversation counter, 4 number 10m counter, 5 number 24h counter,
// 6 widget daily counter, 7 widget cap notice, 8 failure flag of the conversation (written by the fail script of
// sms_verification; it is never written by the atomic actions, so for them the key is always absent).
// ARGV: 1 issue_id, 2 phone, 3 code, 4 cooldown_ms, 5 conversation_max, 6 number10m_max,
// 7 number24h_max, 8 widget_max, 9 widgetcap_ttl_s, 10 conv_ttl_s, 11 num10m_ttl_s,
// 12 num24h_ttl_s, 13 widget_ttl_s, 14 attempts, 15 issued_ms, 16 expire_ms, 17 state_pexpire_ms,
// 18 origin (email verification only: 'visitor' or 'flow').
// The email verification uses the same scripts on its own keys; the field 'phone' holds the email address there.
var reserveScript = redis.NewScript(`
local failed = redis.call('GET', KEYS[8])
if failed then return {'failed', failed} end
local st = redis.call('HGET', KEYS[1], 'state')
if st == 'verified' then return {'already_verified'} end
if redis.call('EXISTS', KEYS[2]) == 1 then return {'rate_limited', 'cooldown'} end
if tonumber(redis.call('GET', KEYS[3]) or '0') >= tonumber(ARGV[5]) then return {'rate_limited', 'conversation'} end
if tonumber(redis.call('GET', KEYS[4]) or '0') >= tonumber(ARGV[6]) then return {'rate_limited', 'number_10m'} end
if tonumber(redis.call('GET', KEYS[5]) or '0') >= tonumber(ARGV[7]) then return {'rate_limited', 'number_24h'} end
if tonumber(redis.call('GET', KEYS[6]) or '0') >= tonumber(ARGV[8]) then
  local first = redis.call('SET', KEYS[7], '1', 'NX', 'EX', ARGV[9])
  if first then return {'daily_cap', 'first'} end
  return {'daily_cap', 'again'}
end
local function incr(key, ttl)
  local v = redis.call('INCR', key)
  if v == 1 then redis.call('EXPIRE', key, ttl) end
end
incr(KEYS[3], ARGV[10])
incr(KEYS[4], ARGV[11])
incr(KEYS[5], ARGV[12])
incr(KEYS[6], ARGV[13])
redis.call('SET', KEYS[2], '1', 'PX', ARGV[4])
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[1], 'state', 'pending', 'phone', ARGV[2], 'code', ARGV[3], 'attempts', ARGV[14], 'issue_id', ARGV[1], 'issued_ms', ARGV[15], 'expire_ms', ARGV[16])
if ARGV[18] then redis.call('HSET', KEYS[1], 'origin', ARGV[18]) end
redis.call('PEXPIRE', KEYS[1], ARGV[17])
return {'ok'}
`)

// cancelScript removes the pending state of the given issue. It does nothing when another issue
// replaced it or when the code was already checked.
//
// KEYS: 1 state, 2 cooldown, 3 conversation counter, 4 number 10m counter, 5 number 24h counter,
// 6 widget daily counter. ARGV: 1 issue_id, 2 refund ('1' or '0').
var cancelScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'state') ~= 'pending' or redis.call('HGET', KEYS[1], 'issue_id') ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[1])
if ARGV[2] == '1' then
  redis.call('DEL', KEYS[2])
  for i = 3, 6 do
    local v = tonumber(redis.call('GET', KEYS[i]) or '0')
    if v > 0 then redis.call('DECR', KEYS[i]) end
  end
end
return 1
`)

// attemptScript is the check of sms_verification. Unlike verifyScript, every input that is not the code is a wrong
// attempt (a text that is not a code shape, a text of another length, the number sent again), and an expired
// code keeps its state so that the next steps can tell that the code expired (only the code is removed).
//
// The result is {result, ...}: none, expired, locked, locked_final and mismatch have 2 elements; already_verified
// and success have 4. locked is a lock that leaves a send, locked_final one that leaves none: the counter of the
// issues of the conversation reached the limit.
//
// KEYS: 1 state, 2 conversation counter. ARGV: 1 now_ms, 2 code (” when the input is not a code shape),
// 3 verified_ttl_ms, 4 verified_expire_ms, 5 limit (the issues that the conversation may have).
var attemptScript = redis.NewScript(`
local st = redis.call('HGET', KEYS[1], 'state')
if not st then return {'none', '0'} end
if st == 'verified' then
  return {'already_verified', redis.call('HGET', KEYS[1], 'phone'), redis.call('HGET', KEYS[1], 'expire_ms'), '0'}
end
if tonumber(ARGV[1]) >= tonumber(redis.call('HGET', KEYS[1], 'expire_ms')) then
  redis.call('HDEL', KEYS[1], 'code')
  return {'expired', '0'}
end
local left = redis.call('HGET', KEYS[1], 'attempts')
local stored = redis.call('HGET', KEYS[1], 'code') or ''
if ARGV[2] ~= '' and stored == ARGV[2] then
  local phone = redis.call('HGET', KEYS[1], 'phone')
  redis.call('DEL', KEYS[1])
  redis.call('HSET', KEYS[1], 'state', 'verified', 'phone', phone, 'issued_ms', ARGV[1], 'expire_ms', ARGV[4])
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
  return {'success', phone, ARGV[4], left}
end
left = redis.call('HINCRBY', KEYS[1], 'attempts', -1)
if left <= 0 then
  redis.call('DEL', KEYS[1])
  if tonumber(redis.call('GET', KEYS[2]) or '0') >= tonumber(ARGV[5]) then return {'locked_final', '0'} end
  return {'locked', '0'}
end
return {'mismatch', tostring(left)}
`)

// failScript records the failure of sms_verification in the same step that consumes the state. A verified state
// is never overwritten (a parallel message verified the conversation): it returns 0 and writes nothing. The first
// reason of a conversation stays (a parallel message may fail later for another reason).
//
// KEYS: 1 state, 2 failure flag. ARGV: 1 reason, 2 flag_ttl_ms, 3 drop_state ('1' or '0').
var failScript = redis.NewScript(`
if redis.call('HGET', KEYS[1], 'state') == 'verified' then return 0 end
redis.call('SET', KEYS[2], ARGV[1], 'PX', ARGV[2], 'NX')
if ARGV[3] == '1' then redis.call('DEL', KEYS[1]) end
return 1
`)

// verifyScript checks the code. The result array is {result, ...}: none, expired, locked,
// mismatch and invalid_format have 2 elements; already_verified and success have 4.
//
// The length of the issued code is the length of the stored code (the code keeps its leading zeros), so no
// separate length is stored and a state of the version before the option (6 digits) is 6. A text whose length
// is not the issued length is invalid_format and does not use an attempt, as a text that is not a code.
//
// KEYS: 1 state. ARGV: 1 now_ms, 2 code, 3 format_ok ('1' or '0'), 4 verified_ttl_ms,
// 5 verified_expire_ms.
var verifyScript = redis.NewScript(`
local st = redis.call('HGET', KEYS[1], 'state')
if not st then return {'none', '0'} end
if st == 'verified' then
  return {'already_verified', redis.call('HGET', KEYS[1], 'phone'), redis.call('HGET', KEYS[1], 'expire_ms'), '0'}
end
if tonumber(ARGV[1]) >= tonumber(redis.call('HGET', KEYS[1], 'expire_ms')) then
  redis.call('DEL', KEYS[1])
  return {'expired', '0'}
end
local left = redis.call('HGET', KEYS[1], 'attempts')
local stored = redis.call('HGET', KEYS[1], 'code') or ''
if ARGV[3] ~= '1' or #ARGV[2] ~= #stored then return {'invalid_format', left} end
if stored == ARGV[2] then
  local phone = redis.call('HGET', KEYS[1], 'phone')
  redis.call('DEL', KEYS[1])
  redis.call('HSET', KEYS[1], 'state', 'verified', 'phone', phone, 'issued_ms', ARGV[1], 'expire_ms', ARGV[5])
  redis.call('PEXPIRE', KEYS[1], ARGV[4])
  return {'success', phone, ARGV[5], left}
end
left = redis.call('HINCRBY', KEYS[1], 'attempts', -1)
if left <= 0 then
  redis.call('DEL', KEYS[1])
  return {'locked', '0'}
end
return {'mismatch', tostring(left)}
`)

const (
	num10mKeyTTL  = 2 * verification.Number10mWindow
	num24hKeyTTL  = 2 * verification.Number24hWindow
	widgetKeyTTL  = 2 * verification.WidgetWindow
	widgetCapTTL  = 2 * verification.WidgetWindow
	secondsPerDay = int64(24 * 60 * 60)
)

// key prefixes. The two methods share nothing: not the state, not the failure and not a counter.
const (
	verifyPrefix      = "verify"
	verifyEmailPrefix = "verifyemail"

	originVisitor = "visitor"
	originFlow    = "flow"
)

func verifyPrefixOf(method verification.Method) string {
	if method == verification.MethodEmail {
		return verifyEmailPrefix
	}

	return verifyPrefix
}

func verifyKey(prefix string, kind string, conversationID uuid.UUID) string {
	return fmt.Sprintf("%s:%s:%s", prefix, kind, conversationID)
}

func verifyStateKey(conversationID uuid.UUID) string {
	return verifyKey(verifyPrefix, "state", conversationID)
}

func verifyFailedKey(conversationID uuid.UUID) string {
	return verifyKey(verifyPrefix, "failed", conversationID)
}

// verifyReserveKeys returns the keys of the reserve and the cancel scripts in the script order.
// The counter keys hold a fixed window bucket derived from p.Now, so cancel with the same p
// touches the same keys even when the window has passed in between.
func verifyReserveKeys(p *verification.ReserveParams) []string {
	prefix := verifyPrefixOf(p.Method)

	target := p.Phone
	if p.Method == verification.MethodEmail {
		target = verification.EmailLimitKey(p.Email)
	}
	sum := sha256.Sum256([]byte(p.CustomerID.String() + "|" + target))
	hash := hex.EncodeToString(sum[:16])

	sec := p.Now.Unix()
	return []string{
		verifyKey(prefix, "state", p.ConversationID),
		verifyKey(prefix, "cooldown", p.ConversationID),
		verifyKey(prefix, "conv", p.ConversationID),
		fmt.Sprintf("%s:num10m:%s:%s:%d", prefix, p.CustomerID, hash, sec/int64(verification.Number10mWindow.Seconds())),
		fmt.Sprintf("%s:num24h:%s:%s:%d", prefix, p.CustomerID, hash, sec/secondsPerDay),
		fmt.Sprintf("%s:widget:%s:%d", prefix, p.WidgetID, sec/secondsPerDay),
		fmt.Sprintf("%s:widgetcap:%s:%d", prefix, p.WidgetID, sec/secondsPerDay),
	}
}

// VerificationReserve checks the limits and, when all pass, stores a new pending state.
func (h *handler) VerificationReserve(ctx context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
	now := p.Now.UnixMilli()

	// a value that is not in 1..constant is the constant: a call can lower the limits, never raise them.
	conversationMax := verification.ConversationMax
	if p.ConversationLimit > 0 && p.ConversationLimit < conversationMax {
		conversationMax = p.ConversationLimit
	}
	attempts := verification.MaxAttempts
	if p.MaxAttempts > 0 && p.MaxAttempts < attempts {
		attempts = p.MaxAttempts
	}

	// the code lives for CodeTimeout, and the state outlives it for KeepExpired (the atomic actions leave both out:
	// CodeTTL and StateGrace).
	codeTimeout := verification.CodeTTL
	if p.CodeTimeout > 0 {
		codeTimeout = p.CodeTimeout
	}
	keepExpired := verification.StateGrace
	if p.KeepExpired > 0 {
		keepExpired = p.KeepExpired
	}

	args := []any{
		p.IssueID,
		p.Phone,
		p.Code,
		verification.Cooldown.Milliseconds(),
		conversationMax,
		verification.Number10mMax,
		verification.Number24hMax,
		verification.WidgetDailyMax,
		int64(widgetCapTTL.Seconds()),
		int64(verification.ConversationTTL.Seconds()),
		int64(num10mKeyTTL.Seconds()),
		int64(num24hKeyTTL.Seconds()),
		int64(widgetKeyTTL.Seconds()),
		attempts,
		now,
		p.Now.Add(codeTimeout).UnixMilli(),
		(codeTimeout + keepExpired).Milliseconds(),
	}

	if p.Method == verification.MethodEmail {
		origin := originFlow
		if p.FromVisitor {
			origin = originVisitor
		}
		args[1] = p.Email
		args = append(args, origin)
	}

	keys := append(verifyReserveKeys(p), verifyKey(verifyPrefixOf(p.Method), "failed", p.ConversationID))
	res, err := reserveScript.Run(ctx, h.Cache, keys, args...).StringSlice()
	if err != nil {
		return nil, errors.Wrap(err, "could not run the reserve script")
	}
	if len(res) == 0 {
		return nil, fmt.Errorf("the reserve script returned an empty result")
	}

	out := &verification.Reserved{Result: verification.ReserveResult(res[0])}
	if len(res) > 1 {
		out.Detail = res[1]
	}
	return out, nil
}

// VerificationCancel removes the pending state of the issue of p. It returns true when it did.
func (h *handler) VerificationCancel(ctx context.Context, p *verification.ReserveParams, refund bool) (bool, error) {
	refundArg := "0"
	if refund {
		refundArg = "1"
	}

	keys := verifyReserveKeys(p)[:6]
	n, err := cancelScript.Run(ctx, h.Cache, keys, p.IssueID, refundArg).Int()
	if err != nil {
		return false, errors.Wrap(err, "could not run the cancel script")
	}

	return n == 1, nil
}

// VerificationVerify checks the code against the state of the conversation.
func (h *handler) VerificationVerify(ctx context.Context, conversationID uuid.UUID, code string, formatOK bool, now time.Time) (*verification.Verified, error) {
	formatArg := "0"
	if formatOK {
		formatArg = "1"
	}

	res, err := verifyScript.Run(
		ctx,
		h.Cache,
		[]string{verifyStateKey(conversationID)},
		now.UnixMilli(),
		code,
		formatArg,
		verification.VerifiedTTL.Milliseconds(),
		now.Add(verification.VerifiedTTL).UnixMilli(),
	).StringSlice()
	if err != nil {
		return nil, errors.Wrap(err, "could not run the verify script")
	}
	return parseVerified(res)
}

// parseVerified reads the result of verifyScript and attemptScript.
func parseVerified(res []string) (*verification.Verified, error) {
	if len(res) < 2 {
		return nil, fmt.Errorf("the script returned a short result. len: %d", len(res))
	}

	out := &verification.Verified{Result: verification.VerifyResult(res[0])}
	switch out.Result {
	case verification.ResultSuccess, verification.ResultAlreadyVerified:
		if len(res) < 4 {
			return nil, fmt.Errorf("the script returned a short result. result: %s, len: %d", res[0], len(res))
		}
		out.PhoneNumber = res[1]
		if ms, errParse := strconv.ParseInt(res[2], 10, 64); errParse == nil {
			out.ExpireAt = time.UnixMilli(ms).UTC()
		}
		out.RemainingAttempts, _ = strconv.Atoi(res[3])
	default:
		out.RemainingAttempts, _ = strconv.Atoi(res[1])
	}

	return out, nil
}

// VerificationAttempt checks the input of the visitor against the code of the conversation for sms_verification.
// code is empty when the input is not a code shape. limit is the issues that the conversation may have.
func (h *handler) VerificationAttempt(ctx context.Context, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.Verified, error) {
	return h.verificationAttempt(ctx, verifyPrefix, conversationID, code, limit, now)
}

// VerificationEmailAttempt is VerificationAttempt of email_verification.
func (h *handler) VerificationEmailAttempt(ctx context.Context, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.EmailVerified, error) {
	res, err := h.verificationAttempt(ctx, verifyEmailPrefix, conversationID, code, limit, now)
	if err != nil {
		return nil, err
	}

	// the field of the shared script holds the address.
	return &verification.EmailVerified{
		Result:            res.Result,
		Email:             res.PhoneNumber,
		ExpireAt:          res.ExpireAt,
		RemainingAttempts: res.RemainingAttempts,
	}, nil
}

func (h *handler) verificationAttempt(ctx context.Context, prefix string, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.Verified, error) {
	res, err := attemptScript.Run(
		ctx,
		h.Cache,
		[]string{verifyKey(prefix, "state", conversationID), verifyKey(prefix, "conv", conversationID)},
		now.UnixMilli(),
		code,
		verification.VerifiedTTL.Milliseconds(),
		now.Add(verification.VerifiedTTL).UnixMilli(),
		limit,
	).StringSlice()
	if err != nil {
		return nil, errors.Wrap(err, "could not run the attempt script")
	}

	return parseVerified(res)
}

// VerificationFail records the failure of sms_verification: the reason is kept for the life of the conversation, and
// the state is removed when dropState is true. It returns false and writes nothing when the conversation is verified.
func (h *handler) VerificationFail(ctx context.Context, conversationID uuid.UUID, reason string, dropState bool) (bool, error) {
	return h.verificationFail(ctx, verifyPrefix, conversationID, reason, dropState)
}

// VerificationEmailFail is VerificationFail of email_verification.
func (h *handler) VerificationEmailFail(ctx context.Context, conversationID uuid.UUID, reason string, dropState bool) (bool, error) {
	return h.verificationFail(ctx, verifyEmailPrefix, conversationID, reason, dropState)
}

func (h *handler) verificationFail(ctx context.Context, prefix string, conversationID uuid.UUID, reason string, dropState bool) (bool, error) {
	dropArg := "0"
	if dropState {
		dropArg = "1"
	}

	n, err := failScript.Run(
		ctx,
		h.Cache,
		[]string{verifyKey(prefix, "state", conversationID), verifyKey(prefix, "failed", conversationID)},
		reason,
		verification.ConversationTTL.Milliseconds(),
		dropArg,
	).Int()
	if err != nil {
		return false, errors.Wrap(err, "could not run the fail script")
	}

	return n == 1, nil
}

// VerificationFailureGet returns the reason of the failure of the conversation, or an empty string.
func (h *handler) VerificationFailureGet(ctx context.Context, conversationID uuid.UUID) (string, error) {
	return h.verificationFailureGet(ctx, verifyPrefix, conversationID)
}

// VerificationEmailFailureGet is VerificationFailureGet of email_verification.
func (h *handler) VerificationEmailFailureGet(ctx context.Context, conversationID uuid.UUID) (string, error) {
	return h.verificationFailureGet(ctx, verifyEmailPrefix, conversationID)
}

func (h *handler) verificationFailureGet(ctx context.Context, prefix string, conversationID uuid.UUID) (string, error) {
	res, err := h.Cache.Get(ctx, verifyKey(prefix, "failed", conversationID)).Result()
	switch {
	case err == nil:
		return res, nil
	case errors.Is(err, redis.Nil):
		return "", nil
	default:
		return "", errors.Wrap(err, "could not get the failure of the conversation")
	}
}

// verificationStatusFromValues builds the status of the values of the HMGET of the state hash (state, phone,
// expire_ms). pendingPhone is the number of a pending code that has not expired.
func verificationStatusFromValues(vals []any, now time.Time) (out *verification.Status, pendingPhone string, err error) {
	out = &verification.Status{State: verification.StateNone}
	if len(vals) < 3 || vals[0] == nil {
		return out, "", nil
	}

	state, _ := vals[0].(string)
	expireStr, _ := vals[2].(string)
	expireMS, errParse := strconv.ParseInt(expireStr, 10, 64)
	if errParse != nil {
		return nil, "", errors.Wrap(errParse, "could not parse the expire time of the verification state")
	}
	expireAt := time.UnixMilli(expireMS).UTC()

	switch verification.State(state) {
	case verification.StatePending:
		if !now.Before(expireAt) {
			return out, "", nil
		}
		out.State = verification.StatePending
		out.ExpireAt = expireAt
		pendingPhone, _ = vals[1].(string)

	case verification.StateVerified:
		phone, _ := vals[1].(string)
		out.State = verification.StateVerified
		out.PhoneNumber = phone
		out.ExpireAt = expireAt
	}

	return out, pendingPhone, nil
}

// verificationPendingExpired is true when the values of the state hash are a pending state whose code has expired.
// Status reports it as none; Progress reports it as pending with Expired set. A value that can not be read is false
// (verificationStatusFromValues has returned the error of it).
func verificationPendingExpired(vals []any, now time.Time) bool {
	if len(vals) < 3 || vals[0] == nil {
		return false
	}

	state, _ := vals[0].(string)
	expireStr, _ := vals[2].(string)
	expireMS, err := strconv.ParseInt(expireStr, 10, 64)
	if err != nil {
		return false
	}

	return verification.State(state) == verification.StatePending && !now.Before(time.UnixMilli(expireMS))
}

// VerificationStatusGet returns the stored state of the conversation. A pending state whose code
// has expired is reported as none. The read is not atomic with the writers on purpose: the result
// is a snapshot for a new activeflow, and the actions read the store again.
//
// Email is the state of the email verification. It is nil when it could not be read, which leaves the result of the
// SMS verification as it is.
func (h *handler) VerificationStatusGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.Status, error) {
	out, err := h.verificationStatusGet(ctx, verifyPrefix, conversationID, now)
	if err != nil {
		return nil, err
	}

	email, errEmail := h.verificationStatusGet(ctx, verifyEmailPrefix, conversationID, now)
	if errEmail != nil {
		logrus.WithField("func", "VerificationStatusGet").Errorf("Could not get the email verification state. conversation_id: %s, err: %v", conversationID, errEmail)
		return out, nil
	}
	out.Email = &verification.EmailStatus{State: email.State, Email: email.PhoneNumber, ExpireAt: email.ExpireAt}

	return out, nil
}

func (h *handler) verificationStatusGet(ctx context.Context, prefix string, conversationID uuid.UUID, now time.Time) (*verification.Status, error) {
	vals, err := h.Cache.HMGet(ctx, verifyKey(prefix, "state", conversationID), "state", "phone", "expire_ms").Result()
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification state")
	}

	out, _, errStatus := verificationStatusFromValues(vals, now)
	if errStatus != nil {
		return nil, errStatus
	}

	return out, nil
}

// VerificationProgressGet returns the stored state of the conversation with the number of the pending code and the
// count of the issues of the conversation. The two reads are not atomic with each other nor with the writers.
func (h *handler) VerificationProgressGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.Progress, error) {
	return h.verificationProgressGet(ctx, verifyPrefix, conversationID, now)
}

// VerificationEmailProgressGet is VerificationProgressGet of email_verification.
func (h *handler) VerificationEmailProgressGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.EmailProgress, error) {
	pg, err := h.verificationProgressGet(ctx, verifyEmailPrefix, conversationID, now)
	if err != nil {
		return nil, err
	}

	out := &verification.EmailProgress{
		State:              pg.State,
		PendingEmail:       pg.PendingPhone, // the field of the shared script holds the address
		Email:              pg.PhoneNumber,
		ExpireAt:           pg.ExpireAt,
		ConversationIssues: pg.ConversationIssues,
		Expired:            pg.Expired,
	}

	origin, errOrigin := h.Cache.HGet(ctx, verifyKey(verifyEmailPrefix, "state", conversationID), "origin").Result()
	if errOrigin != nil && !errors.Is(errOrigin, redis.Nil) {
		return nil, errors.Wrap(errOrigin, "could not get the origin of the address")
	}
	// an origin that is not known is the flow: the visitor can not replace such an address.
	out.FromVisitor = origin == originVisitor

	return out, nil
}

func (h *handler) verificationProgressGet(ctx context.Context, prefix string, conversationID uuid.UUID, now time.Time) (*verification.Progress, error) {
	vals, err := h.Cache.HMGet(ctx, verifyKey(prefix, "state", conversationID), "state", "phone", "expire_ms").Result()
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification state")
	}

	status, pendingPhone, errStatus := verificationStatusFromValues(vals, now)
	if errStatus != nil {
		return nil, errStatus
	}

	out := &verification.Progress{
		Expired:      verificationPendingExpired(vals, now),
		State:        status.State,
		PendingPhone: pendingPhone,
		PhoneNumber:  status.PhoneNumber,
		ExpireAt:     status.ExpireAt,
	}

	if out.Expired {
		// an expired code is reported as pending with the mark; the atomic actions never read this
		out.State = verification.StatePending
		out.PendingPhone, _ = vals[1].(string)
		if expireMS, errParse := strconv.ParseInt(vals[2].(string), 10, 64); errParse == nil {
			out.ExpireAt = time.UnixMilli(expireMS).UTC()
		}
	}

	count, errCount := h.Cache.Get(ctx, verifyKey(prefix, "conv", conversationID)).Int()
	switch {
	case errCount == nil:
		out.ConversationIssues = count
	case errors.Is(errCount, redis.Nil):
		out.ConversationIssues = 0
	default:
		return nil, errors.Wrap(errCount, "could not get the issue count of the conversation")
	}

	return out, nil
}
