package cachehandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
)

// key formats
const (
	keyCall          = "interpret:call:%s"
	keyConfbridgeSet = "interpret:confbridge_set:%s"
	keyTranscribe    = "interpret:transcribe:%s"
	keySeen          = "interpret:seen:%s"
	keyLock          = "interpret:lock:%s"
	keyPlayUntil     = "interpret:playuntil:%s"
	keyFail          = "interpret:fail:%s"
	keySpeech        = "interpret:speech:%s"
	keySweep         = "interpret:sweep"
	keyEcho          = "interpret:echo:%s"
)

// key formats of the leg scoped direction. The in flow and the in and both sessions use their own keys, so
// a replica of the previous image never resolves them.
const (
	keyConfbridgeSetDir = "interpret:confbridge_set_dir:%s"
	keyTranscribeIn     = "interpret:transcribe_in:%s"
	keyFlow             = "interpret:flow:%s:%s"
)

// hash fields of interpret:speech:<transcribe id>
const (
	speechFieldStart = "start"
	speechFieldEnd   = "end"
)

// deleteIfEqual deletes the key only while it holds the given value.
var deleteIfEqual = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

// acquireOrRefresh sets the key when it is free, and renews the lifetime when it already holds the value.
var acquireOrRefresh = redis.NewScript(`
local cur = redis.call("get", KEYS[1])
if not cur then
	redis.call("set", KEYS[1], ARGV[1], "px", ARGV[2])
	return 1
end
if cur == ARGV[1] then
	redis.call("pexpire", KEYS[1], ARGV[2])
	return 1
end
return 0
`)

// setAddRefresh adds the member to the set and renews the lifetime of the set in one step.
var setAddRefresh = redis.NewScript(`
redis.call("sadd", KEYS[1], ARGV[1])
redis.call("pexpire", KEYS[1], ARGV[2])
return 1
`)

// acquire sets the key with SETNX and the given value.
func (h *handler) acquire(ctx context.Context, key string, value string, ttl time.Duration) (bool, error) {
	return h.Cache.SetNX(ctx, key, value, ttl).Result()
}

// acquireSession sets the key of a session. The owner that takes it again renews the lifetime, so a
// long running session keeps its keys while the reconcile of the reaper runs.
func (h *handler) acquireSession(ctx context.Context, key string, value string, ttl time.Duration) (bool, error) {
	res, err := acquireOrRefresh.Run(ctx, h.Cache, []string{key}, value, ttl.Milliseconds()).Int()
	if err != nil {
		return false, err
	}

	return res == 1, nil
}

// getUUID returns the uuid stored in the key.
func (h *handler) getUUID(ctx context.Context, key string) (uuid.UUID, error) {
	tmp, err := h.Cache.Get(ctx, key).Result()
	if err == redis.Nil {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}

	res, err := uuid.FromString(tmp)
	if err != nil {
		return uuid.Nil, fmt.Errorf("could not parse the stored id. key: %s, err: %w", key, err)
	}

	return res, nil
}

// release deletes the key only while it holds the value.
func (h *handler) release(ctx context.Context, key string, value string) error {
	return deleteIfEqual.Run(ctx, h.Cache, []string{key}, value).Err()
}

// CallSessionAcquire sets the session of the call.
func (h *handler) CallSessionAcquire(ctx context.Context, callID uuid.UUID, interpretID uuid.UUID) (bool, error) {
	return h.acquireSession(ctx, fmt.Sprintf(keyCall, callID), interpretID.String(), TTLSession)
}

// CallSessionGet returns the session of the call.
func (h *handler) CallSessionGet(ctx context.Context, callID uuid.UUID) (uuid.UUID, error) {
	return h.getUUID(ctx, fmt.Sprintf(keyCall, callID))
}

// CallSessionRelease releases the session of the call.
func (h *handler) CallSessionRelease(ctx context.Context, callID uuid.UUID, interpretID uuid.UUID) error {
	return h.release(ctx, fmt.Sprintf(keyCall, callID), interpretID.String())
}

// ConfbridgeSetAdd adds the session to the set of the confbridge and renews the lifetime of the set.
func (h *handler) ConfbridgeSetAdd(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error {
	return setAddRefresh.Run(ctx, h.Cache, []string{fmt.Sprintf(keyConfbridgeSet, confbridgeID)}, interpretID.String(), TTLSession.Milliseconds()).Err()
}

// ConfbridgeSetRemove removes the session from the set of the confbridge.
func (h *handler) ConfbridgeSetRemove(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error {
	return h.Cache.SRem(ctx, fmt.Sprintf(keyConfbridgeSet, confbridgeID), interpretID.String()).Err()
}

// ConfbridgeSetMembers returns the sessions of the confbridge.
func (h *handler) ConfbridgeSetMembers(ctx context.Context, confbridgeID uuid.UUID) ([]uuid.UUID, error) {
	key := fmt.Sprintf(keyConfbridgeSet, confbridgeID)

	tmp, err := h.Cache.SMembers(ctx, key).Result()
	if err != nil {
		return nil, err
	}

	res := make([]uuid.UUID, 0, len(tmp))
	for _, v := range tmp {
		id, err := uuid.FromString(v)
		if err != nil {
			return nil, fmt.Errorf("could not parse the stored id. key: %s, err: %w", key, err)
		}
		res = append(res, id)
	}

	return res, nil
}

// TranscribeSet writes the value of the transcribe.
func (h *handler) TranscribeSet(ctx context.Context, transcribeID uuid.UUID, value *TranscribeValue) error {
	tmp, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return h.Cache.Set(ctx, fmt.Sprintf(keyTranscribe, transcribeID), tmp, TTLSession).Err()
}

// TranscribeGet returns the value of the transcribe.
func (h *handler) TranscribeGet(ctx context.Context, transcribeID uuid.UUID) (*TranscribeValue, error) {
	tmp, err := h.Cache.Get(ctx, fmt.Sprintf(keyTranscribe, transcribeID)).Result()
	if err == redis.Nil {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	res := &TranscribeValue{}
	if err := json.Unmarshal([]byte(tmp), res); err != nil {
		return nil, fmt.Errorf("could not parse the stored value. err: %w", err)
	}

	return res, nil
}

// TranscribeDelete deletes the value of the transcribe.
func (h *handler) TranscribeDelete(ctx context.Context, transcribeID uuid.UUID) error {
	return h.Cache.Del(ctx, fmt.Sprintf(keyTranscribe, transcribeID)).Err()
}

// TranscriptMarkSeen marks the transcript as handled.
func (h *handler) TranscriptMarkSeen(ctx context.Context, transcriptID uuid.UUID) (bool, error) {
	return h.acquire(ctx, fmt.Sprintf(keySeen, transcriptID), "1", TTLSeen)
}

// LockAcquire takes the say lock of the speaking.
func (h *handler) LockAcquire(ctx context.Context, speakingID uuid.UUID) (string, bool, error) {
	token := uuid.Must(uuid.NewV4()).String()

	ok, err := h.acquire(ctx, fmt.Sprintf(keyLock, speakingID), token, TTLLock)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, nil
	}

	return token, true, nil
}

// LockRelease releases the say lock of the speaking.
func (h *handler) LockRelease(ctx context.Context, speakingID uuid.UUID, token string) error {
	return h.release(ctx, fmt.Sprintf(keyLock, speakingID), token)
}

// PlayUntilGet returns the estimated end of the queued audio.
func (h *handler) PlayUntilGet(ctx context.Context, speakingID uuid.UUID) (time.Time, error) {
	tmp, err := h.Cache.Get(ctx, fmt.Sprintf(keyPlayUntil, speakingID)).Result()
	if err == redis.Nil {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}

	return parseUnixMilli(tmp)
}

// PlayUntilSet stores the estimated end of the queued audio.
func (h *handler) PlayUntilSet(ctx context.Context, speakingID uuid.UUID, until time.Time) error {
	return h.Cache.Set(ctx, fmt.Sprintf(keyPlayUntil, speakingID), formatUnixMilli(until), TTLPlayUntil).Err()
}

// FailIncr increments the consecutive failure counter.
func (h *handler) FailIncr(ctx context.Context, interpretID uuid.UUID) (int64, error) {
	key := fmt.Sprintf(keyFail, interpretID)

	res, err := h.Cache.Incr(ctx, key).Result()
	if err != nil {
		return 0, err
	}

	// the counter is a helper: a failed expire only leaves the safety lifetime out
	_ = h.Cache.Expire(ctx, key, TTLFail).Err()

	return res, nil
}

// FailReset resets the consecutive failure counter.
func (h *handler) FailReset(ctx context.Context, interpretID uuid.UUID) error {
	return h.Cache.Del(ctx, fmt.Sprintf(keyFail, interpretID)).Err()
}

// speechSet stores one field of the speech hash.
func (h *handler) speechSet(ctx context.Context, transcribeID uuid.UUID, field string, t time.Time) error {
	key := fmt.Sprintf(keySpeech, transcribeID)

	if err := h.Cache.HSet(ctx, key, field, formatUnixMilli(t)).Err(); err != nil {
		return err
	}

	return h.Cache.Expire(ctx, key, TTLSpeech).Err()
}

// SpeechStartSet stores the speech start time of the transcribe.
func (h *handler) SpeechStartSet(ctx context.Context, transcribeID uuid.UUID, t time.Time) error {
	return h.speechSet(ctx, transcribeID, speechFieldStart, t)
}

// SpeechEndSet stores the speech end time of the transcribe.
func (h *handler) SpeechEndSet(ctx context.Context, transcribeID uuid.UUID, t time.Time) error {
	return h.speechSet(ctx, transcribeID, speechFieldEnd, t)
}

// SpeechGet returns the stored speech start and end time of the transcribe.
func (h *handler) SpeechGet(ctx context.Context, transcribeID uuid.UUID) (*time.Time, *time.Time, error) {
	tmp, err := h.Cache.HGetAll(ctx, fmt.Sprintf(keySpeech, transcribeID)).Result()
	if err != nil {
		return nil, nil, err
	}

	var start, end *time.Time
	if v, ok := tmp[speechFieldStart]; ok {
		t, err := parseUnixMilli(v)
		if err != nil {
			return nil, nil, err
		}
		start = &t
	}
	if v, ok := tmp[speechFieldEnd]; ok {
		t, err := parseUnixMilli(v)
		if err != nil {
			return nil, nil, err
		}
		end = &t
	}

	return start, end, nil
}

// SweepLockAcquire takes the orphan sweep lock.
func (h *handler) SweepLockAcquire(ctx context.Context, ttl time.Duration) (bool, error) {
	return h.acquire(ctx, keySweep, "1", ttl)
}

// formatUnixMilli formats the time as unix milliseconds.
func formatUnixMilli(t time.Time) string {
	return strconv.FormatInt(t.UnixMilli(), 10)
}

// parseUnixMilli parses unix milliseconds to a UTC time.
func parseUnixMilli(s string) (time.Time, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("could not parse the stored time. err: %w", err)
	}

	return time.UnixMilli(n).UTC(), nil
}

// EchoPush remembers the translated text played to the call. Every entry carries its own time, so
// an entry older than TTLEcho is ignored on read even when the list key is still alive.
func (h *handler) EchoPush(ctx context.Context, callID uuid.UUID, text string) error {
	key := fmt.Sprintf(keyEcho, callID)

	value := formatUnixMilli(time.Now()) + "|" + text
	if err := h.Cache.LPush(ctx, key, value).Err(); err != nil {
		return err
	}
	if err := h.Cache.LTrim(ctx, key, 0, EchoMax-1).Err(); err != nil {
		return err
	}

	return h.Cache.Expire(ctx, key, TTLEcho).Err()
}

// EchoRecent returns the translated texts played to the call within TTLEcho.
func (h *handler) EchoRecent(ctx context.Context, callID uuid.UUID) ([]string, error) {
	tmp, err := h.Cache.LRange(ctx, fmt.Sprintf(keyEcho, callID), 0, EchoMax-1).Result()
	if err != nil {
		return nil, err
	}

	limit := time.Now().Add(-TTLEcho)
	res := make([]string, 0, len(tmp))
	for _, v := range tmp {
		idx := strings.Index(v, "|")
		if idx < 0 {
			continue
		}

		t, errParse := parseUnixMilli(v[:idx])
		if errParse != nil || t.Before(limit) {
			continue
		}
		res = append(res, v[idx+1:])
	}

	return res, nil
}

// TranscribeInSet writes the value of the in flow transcribe.
func (h *handler) TranscribeInSet(ctx context.Context, transcribeID uuid.UUID, value *TranscribeValue) error {
	tmp, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return h.Cache.Set(ctx, fmt.Sprintf(keyTranscribeIn, transcribeID), tmp, TTLSession).Err()
}

// TranscribeInGet returns the value of the in flow transcribe.
func (h *handler) TranscribeInGet(ctx context.Context, transcribeID uuid.UUID) (*TranscribeValue, error) {
	tmp, err := h.Cache.Get(ctx, fmt.Sprintf(keyTranscribeIn, transcribeID)).Result()
	if err == redis.Nil {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	res := &TranscribeValue{}
	if err := json.Unmarshal([]byte(tmp), res); err != nil {
		return nil, fmt.Errorf("could not parse the stored value. err: %w", err)
	}

	return res, nil
}

// TranscribeInDelete deletes the value of the in flow transcribe.
func (h *handler) TranscribeInDelete(ctx context.Context, transcribeID uuid.UUID) error {
	return h.Cache.Del(ctx, fmt.Sprintf(keyTranscribeIn, transcribeID)).Err()
}

// ConfbridgeSetDirAdd adds the in or both session to the direction set of the confbridge and renews the lifetime of the set.
func (h *handler) ConfbridgeSetDirAdd(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error {
	return setAddRefresh.Run(ctx, h.Cache, []string{fmt.Sprintf(keyConfbridgeSetDir, confbridgeID)}, interpretID.String(), TTLSession.Milliseconds()).Err()
}

// ConfbridgeSetDirRemove removes the session from the direction set of the confbridge.
func (h *handler) ConfbridgeSetDirRemove(ctx context.Context, confbridgeID uuid.UUID, interpretID uuid.UUID) error {
	return h.Cache.SRem(ctx, fmt.Sprintf(keyConfbridgeSetDir, confbridgeID), interpretID.String()).Err()
}

// ConfbridgeSetDirMembers returns the sessions of the direction set of the confbridge.
func (h *handler) ConfbridgeSetDirMembers(ctx context.Context, confbridgeID uuid.UUID) ([]uuid.UUID, error) {
	key := fmt.Sprintf(keyConfbridgeSetDir, confbridgeID)

	tmp, err := h.Cache.SMembers(ctx, key).Result()
	if err != nil {
		return nil, err
	}

	res := make([]uuid.UUID, 0, len(tmp))
	for _, v := range tmp {
		id, err := uuid.FromString(v)
		if err != nil {
			return nil, fmt.Errorf("could not parse the stored id. key: %s, err: %w", key, err)
		}
		res = append(res, id)
	}

	return res, nil
}

// flowKeyOf returns the key of one voice flow (speaker call to listener call).
func flowKeyOf(speakerCallID uuid.UUID, listenerCallID uuid.UUID) string {
	return fmt.Sprintf(keyFlow, speakerCallID, listenerCallID)
}

// FlowSessionAcquire sets the key of the voice flow to the session id. The same session id is allowed and renews the lifetime.
func (h *handler) FlowSessionAcquire(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID, interpretID uuid.UUID) (bool, error) {
	return h.acquireSession(ctx, flowKeyOf(speakerCallID, listenerCallID), interpretID.String(), TTLSession)
}

// FlowSessionGet returns the session id that holds the voice flow.
func (h *handler) FlowSessionGet(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID) (uuid.UUID, error) {
	return h.getUUID(ctx, flowKeyOf(speakerCallID, listenerCallID))
}

// FlowSessionAge returns how long the key of the voice flow exists: TTLSession minus the remaining lifetime.
// A missing key (PTTL -2) is ErrNotFound, so the caller acquires again. A key without a lifetime (PTTL -1)
// is as old as it can get, TTLSession.
func (h *handler) FlowSessionAge(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID) (time.Duration, error) {
	ttl, err := h.Cache.PTTL(ctx, flowKeyOf(speakerCallID, listenerCallID)).Result()
	if err != nil {
		return 0, err
	}

	switch {
	case ttl == -2:
		return 0, ErrNotFound
	case ttl == -1:
		return TTLSession, nil
	case ttl > TTLSession:
		return 0, nil
	}

	return TTLSession - ttl, nil
}

// FlowSessionRelease deletes the key of the voice flow only while it holds the session id.
func (h *handler) FlowSessionRelease(ctx context.Context, speakerCallID uuid.UUID, listenerCallID uuid.UUID, interpretID uuid.UUID) error {
	return h.release(ctx, flowKeyOf(speakerCallID, listenerCallID), interpretID.String())
}
