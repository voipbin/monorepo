package cachehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
)

// newTestHandler returns a handler backed by an isolated in-memory redis server.
// The client does not retry, so calls against a closed server fail immediately.
func newTestHandler(t *testing.T) (*handler, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	h := &handler{
		Addr:  mr.Addr(),
		Cache: redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1}),
	}
	t.Cleanup(func() { _ = h.Cache.Close() })

	return h, mr
}

func testCtx(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	return ctx
}

var (
	idA = uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000001")
	idB = uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000002")
	idC = uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000003")

	idListener = uuid.FromStringOrNil("a0000000-0000-4000-8000-0000000000f1")
)

func Test_Connect(t *testing.T) {
	h, mr := newTestHandler(t)

	if err := h.Connect(); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	mr.Close()
	if err := h.Connect(); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

// Test_sessionKeys runs the call key (reserve first, holder equal to the session id is allowed).
func Test_sessionKeys(t *testing.T) {
	tests := []struct {
		name      string
		key       string
		acquire   func(h *handler, ctx context.Context, owner uuid.UUID, session uuid.UUID) (bool, error)
		get       func(h *handler, ctx context.Context, owner uuid.UUID) (uuid.UUID, error)
		release   func(h *handler, ctx context.Context, owner uuid.UUID, session uuid.UUID) error
		keyFormat string
	}{
		{
			name:      "call",
			keyFormat: "interpret:call:" + idA.String(),
			acquire: func(h *handler, ctx context.Context, owner uuid.UUID, session uuid.UUID) (bool, error) {
				return h.CallSessionAcquire(ctx, owner, session)
			},
			get: func(h *handler, ctx context.Context, owner uuid.UUID) (uuid.UUID, error) {
				return h.CallSessionGet(ctx, owner)
			},
			release: func(h *handler, ctx context.Context, owner uuid.UUID, session uuid.UUID) error {
				return h.CallSessionRelease(ctx, owner, session)
			},
		},
		{
			name:      "flow",
			keyFormat: "interpret:flow:" + idA.String() + ":" + idListener.String(),
			acquire: func(h *handler, ctx context.Context, owner uuid.UUID, session uuid.UUID) (bool, error) {
				return h.FlowSessionAcquire(ctx, owner, idListener, session)
			},
			get: func(h *handler, ctx context.Context, owner uuid.UUID) (uuid.UUID, error) {
				return h.FlowSessionGet(ctx, owner, idListener)
			},
			release: func(h *handler, ctx context.Context, owner uuid.UUID, session uuid.UUID) error {
				return h.FlowSessionRelease(ctx, owner, idListener, session)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mr := newTestHandler(t)
			ctx := testCtx(t)

			// a missing key
			if _, err := tt.get(h, ctx, idA); !errors.Is(err, ErrNotFound) {
				t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
			}

			// the first caller gets it, the second does not (race free check)
			ok, err := tt.acquire(h, ctx, idA, idB)
			if err != nil || !ok {
				t.Fatalf("Wrong match. expect: true, got: %v, err: %v", ok, err)
			}
			ok, err = tt.acquire(h, ctx, idA, idC)
			if err != nil || ok {
				t.Errorf("Wrong match. expect: false, got: %v, err: %v", ok, err)
			}

			res, err := tt.get(h, ctx, idA)
			if err != nil || res != idB {
				t.Errorf("Wrong match. expect: %s, got: %s, err: %v", idB, res, err)
			}

			// the safety lifetime
			if ttl := mr.TTL(tt.keyFormat); ttl != TTLSession {
				t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSession, ttl)
			}

			// the owner that takes the key again renews the lifetime, another session does not
			mr.FastForward(TTLSession - time.Hour)
			if ok, err := tt.acquire(h, ctx, idA, idC); err != nil || ok {
				t.Errorf("Wrong match. expect: false, got: %v, err: %v", ok, err)
			}
			if ttl := mr.TTL(tt.keyFormat); ttl != time.Hour {
				t.Errorf("Wrong match. a loser must not renew the lifetime. expect ttl: %v, got: %v", time.Hour, ttl)
			}
			if ok, err := tt.acquire(h, ctx, idA, idB); err != nil || !ok {
				t.Errorf("Wrong match. expect: true, got: %v, err: %v", ok, err)
			}
			if ttl := mr.TTL(tt.keyFormat); ttl != TTLSession {
				t.Errorf("Wrong match. the owner renews the lifetime. expect ttl: %v, got: %v", TTLSession, ttl)
			}

			// a loser must not release the key of the winner
			if err := tt.release(h, ctx, idA, idC); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res, err := tt.get(h, ctx, idA); err != nil || res != idB {
				t.Errorf("Wrong match. the key of another session must stay. got: %s, err: %v", res, err)
			}

			// the owner releases, then another session can take it
			if err := tt.release(h, ctx, idA, idB); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if _, err := tt.get(h, ctx, idA); !errors.Is(err, ErrNotFound) {
				t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
			}
			if ok, err := tt.acquire(h, ctx, idA, idC); err != nil || !ok {
				t.Errorf("Wrong match. expect: true, got: %v, err: %v", ok, err)
			}

			// releasing a missing key is not an error
			if err := tt.release(h, ctx, idC, idB); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// Test_ConfbridgeSet runs the confbridge session set (add, remove, expiry refresh).
func Test_ConfbridgeSet(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)
	key := "interpret:confbridge_set:" + idA.String()

	// a missing key is an empty list
	res, err := h.ConfbridgeSetMembers(ctx, idA)
	if err != nil || len(res) != 0 {
		t.Fatalf("Wrong match. expect: empty, got: %v, err: %v", res, err)
	}

	// two sessions of one confbridge, a repeated add does not duplicate
	for _, id := range []uuid.UUID{idB, idC, idB} {
		if err := h.ConfbridgeSetAdd(ctx, idA, id); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}
	res, err = h.ConfbridgeSetMembers(ctx, idA)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	got := map[uuid.UUID]bool{}
	for _, id := range res {
		got[id] = true
	}
	if len(res) != 2 || !got[idB] || !got[idC] {
		t.Errorf("Wrong match. expect: %s and %s, got: %v", idB, idC, res)
	}
	if ttl := mr.TTL(key); ttl != TTLSession {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSession, ttl)
	}

	// the add renews the lifetime of the whole set
	mr.FastForward(TTLSession - time.Hour)
	if ttl := mr.TTL(key); ttl != time.Hour {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", time.Hour, ttl)
	}
	if err := h.ConfbridgeSetAdd(ctx, idA, idB); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if ttl := mr.TTL(key); ttl != TTLSession {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSession, ttl)
	}

	// members are removed one by one, the others stay
	if err := h.ConfbridgeSetRemove(ctx, idA, idB); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, err = h.ConfbridgeSetMembers(ctx, idA)
	if err != nil || len(res) != 1 || res[0] != idC {
		t.Errorf("Wrong match. expect: [%s], got: %v, err: %v", idC, res, err)
	}

	// removing a missing member or a missing key is not an error
	if err := h.ConfbridgeSetRemove(ctx, idA, idB); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if err := h.ConfbridgeSetRemove(ctx, idB, idB); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	// the last member removed leaves no key
	if err := h.ConfbridgeSetRemove(ctx, idA, idC); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if mr.Exists(key) {
		t.Errorf("Wrong match. an empty set must not leave a key")
	}

	// the old string key is not touched
	if mr.Exists("interpret:confbridge:" + idA.String()) {
		t.Errorf("Wrong match. the old string key must not be written")
	}

	// a stored value that is not an id is an error
	mr.SAdd(key, "not-an-id")
	if _, err := h.ConfbridgeSetMembers(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}

	// a closed server is an error
	mr.Close()
	if err := h.ConfbridgeSetAdd(ctx, idA, idB); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if err := h.ConfbridgeSetRemove(ctx, idA, idB); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.ConfbridgeSetMembers(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_Transcribe(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	if _, err := h.TranscribeGet(ctx, idA); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}

	active := &TranscribeValue{Session: idB, State: TranscribeStateActive}
	if err := h.TranscribeSet(ctx, idA, active); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the stored text is a contract with the other replicas
	raw, err := mr.Get("interpret:transcribe:" + idA.String())
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	expectRaw := `{"session":"a0000000-0000-4000-8000-000000000002","state":"active"}`
	if raw != expectRaw {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expectRaw, raw)
	}
	if ttl := mr.TTL("interpret:transcribe:" + idA.String()); ttl != TTLSession {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSession, ttl)
	}

	res, err := h.TranscribeGet(ctx, idA)
	if err != nil || *res != *active {
		t.Errorf("Wrong match. expect: %+v, got: %+v, err: %v", active, res, err)
	}

	// a rotation switches the old id to retiring
	retiring := &TranscribeValue{Session: idB, State: TranscribeStateRetiring}
	if err := h.TranscribeSet(ctx, idA, retiring); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, err = h.TranscribeGet(ctx, idA)
	if err != nil || res.State != TranscribeStateRetiring {
		t.Errorf("Wrong match. got: %+v, err: %v", res, err)
	}

	if err := h.TranscribeDelete(ctx, idA); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, err := h.TranscribeGet(ctx, idA); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}

	// a broken value is an error, not a miss
	if err := mr.Set("interpret:transcribe:"+idC.String(), "not json"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, err := h.TranscribeGet(ctx, idC); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: a parse error, got: %v", err)
	}
}

func Test_TranscriptMarkSeen(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	first, err := h.TranscriptMarkSeen(ctx, idA)
	if err != nil || !first {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", first, err)
	}
	second, err := h.TranscriptMarkSeen(ctx, idA)
	if err != nil || second {
		t.Errorf("Wrong match. expect: false, got: %v, err: %v", second, err)
	}
	other, err := h.TranscriptMarkSeen(ctx, idB)
	if err != nil || !other {
		t.Errorf("Wrong match. expect: true, got: %v, err: %v", other, err)
	}

	if ttl := mr.TTL("interpret:seen:" + idA.String()); ttl != TTLSeen {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSeen, ttl)
	}
}

func Test_Lock(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	token, ok, err := h.LockAcquire(ctx, idA)
	if err != nil || !ok || token == "" {
		t.Fatalf("Wrong match. expect: token, true, got: %q, %v, err: %v", token, ok, err)
	}
	if ttl := mr.TTL("interpret:lock:" + idA.String()); ttl != TTLLock {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLLock, ttl)
	}

	// held: the second caller does not get it
	token2, ok, err := h.LockAcquire(ctx, idA)
	if err != nil || ok || token2 != "" {
		t.Errorf("Wrong match. expect: empty, false, got: %q, %v, err: %v", token2, ok, err)
	}

	// the direction of another speaking is independent
	if _, ok, err := h.LockAcquire(ctx, idB); err != nil || !ok {
		t.Errorf("Wrong match. expect: true, got: %v, err: %v", ok, err)
	}

	// a wrong token does not release
	if err := h.LockRelease(ctx, idA, "other-token"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !mr.Exists("interpret:lock:" + idA.String()) {
		t.Errorf("Wrong match. a lock must not be released with the token of another holder")
	}

	if err := h.LockRelease(ctx, idA, token); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if mr.Exists("interpret:lock:" + idA.String()) {
		t.Errorf("Wrong match. the lock must be released")
	}

	// the lock expires by itself
	if _, ok, _ := h.LockAcquire(ctx, idC); !ok {
		t.Fatalf("Wrong match. expect: true")
	}
	mr.FastForward(TTLLock + time.Second)
	if _, ok, err := h.LockAcquire(ctx, idC); err != nil || !ok {
		t.Errorf("Wrong match. an expired lock must be free. got: %v, err: %v", ok, err)
	}
}

func Test_PlayUntil(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	// a missing key is the zero time
	res, err := h.PlayUntilGet(ctx, idA)
	if err != nil || !res.IsZero() {
		t.Errorf("Wrong match. expect: zero, got: %v, err: %v", res, err)
	}

	until := time.Date(2026, time.December, 4, 10, 0, 5, 123000000, time.UTC)
	if err := h.PlayUntilSet(ctx, idA, until); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, err = h.PlayUntilGet(ctx, idA)
	if err != nil || !res.Equal(until) {
		t.Errorf("Wrong match. expect: %v, got: %v, err: %v", until, res, err)
	}
	if ttl := mr.TTL("interpret:playuntil:" + idA.String()); ttl != TTLPlayUntil {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLPlayUntil, ttl)
	}

	// the two directions use separate keys
	if res, err := h.PlayUntilGet(ctx, idB); err != nil || !res.IsZero() {
		t.Errorf("Wrong match. expect: zero, got: %v, err: %v", res, err)
	}

	// a broken value is an error
	if err := mr.Set("interpret:playuntil:"+idC.String(), "x"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, err := h.PlayUntilGet(ctx, idC); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_Fail(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	for i := int64(1); i <= 5; i++ {
		res, err := h.FailIncr(ctx, idA)
		if err != nil || res != i {
			t.Fatalf("Wrong match. expect: %d, got: %d, err: %v", i, res, err)
		}
	}
	if ttl := mr.TTL("interpret:fail:" + idA.String()); ttl != TTLFail {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLFail, ttl)
	}

	// another session counts on its own
	if res, err := h.FailIncr(ctx, idB); err != nil || res != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d, err: %v", res, err)
	}

	// a success resets
	if err := h.FailReset(ctx, idA); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res, err := h.FailIncr(ctx, idA); err != nil || res != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d, err: %v", res, err)
	}
}

func Test_Speech(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	// nothing seen
	start, end, err := h.SpeechGet(ctx, idA)
	if err != nil || start != nil || end != nil {
		t.Errorf("Wrong match. expect: nil, nil, got: %v, %v, err: %v", start, end, err)
	}

	startTime := time.Date(2026, time.December, 4, 10, 0, 1, 500000000, time.UTC)
	endTime := time.Date(2026, time.December, 4, 10, 0, 3, 250000000, time.UTC)

	// only the start was seen (best effort)
	if err := h.SpeechStartSet(ctx, idA, startTime); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	start, end, err = h.SpeechGet(ctx, idA)
	if err != nil || start == nil || !start.Equal(startTime) || end != nil {
		t.Errorf("Wrong match. expect: start only, got: %v, %v, err: %v", start, end, err)
	}

	if err := h.SpeechEndSet(ctx, idA, endTime); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	start, end, err = h.SpeechGet(ctx, idA)
	if err != nil || start == nil || !start.Equal(startTime) || end == nil || !end.Equal(endTime) {
		t.Errorf("Wrong match. got: %v, %v, err: %v", start, end, err)
	}
	if ttl := mr.TTL("interpret:speech:" + idA.String()); ttl != TTLSpeech {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSpeech, ttl)
	}

	// the latest value wins
	later := endTime.Add(10 * time.Second)
	if err := h.SpeechEndSet(ctx, idA, later); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, end, err := h.SpeechGet(ctx, idA); err != nil || end == nil || !end.Equal(later) {
		t.Errorf("Wrong match. expect: %v, got: %v, err: %v", later, end, err)
	}

	// a transcribe id is not inherited by another one
	if start, end, err := h.SpeechGet(ctx, idB); err != nil || start != nil || end != nil {
		t.Errorf("Wrong match. expect: nil, nil, got: %v, %v, err: %v", start, end, err)
	}
}

func Test_SweepLockAcquire(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	ttl := 5 * time.Minute
	first, err := h.SweepLockAcquire(ctx, ttl)
	if err != nil || !first {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", first, err)
	}
	second, err := h.SweepLockAcquire(ctx, ttl)
	if err != nil || second {
		t.Errorf("Wrong match. expect: false, got: %v, err: %v", second, err)
	}
	if got := mr.TTL("interpret:sweep"); got != ttl {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", ttl, got)
	}

	mr.FastForward(ttl + time.Second)
	if again, err := h.SweepLockAcquire(ctx, ttl); err != nil || !again {
		t.Errorf("Wrong match. expect: true, got: %v, err: %v", again, err)
	}
}

func Test_serverDown(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)
	mr.Close()

	if _, err := h.CallSessionAcquire(ctx, idA, idB); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.CallSessionGet(ctx, idA); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. a connection error is not a miss. got: %v", err)
	}
	if _, _, err := h.LockAcquire(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.FailIncr(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.PlayUntilGet(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, _, err := h.SpeechGet(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_Echo(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := testCtx(t)

	res, err := h.EchoRecent(ctx, idA)
	if err != nil || len(res) != 0 {
		t.Fatalf("Wrong match. expect: empty, got: %v, %v", res, err)
	}

	for _, text := range []string{"one", "two|with pipe", "three", "four", "five", "six"} {
		if errPush := h.EchoPush(ctx, idA, text); errPush != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", errPush)
		}
	}

	res, err = h.EchoRecent(ctx, idA)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(res) != EchoMax || res[0] != "six" || res[EchoMax-1] != "two|with pipe" {
		t.Errorf("Wrong match. expect: newest first and capped, got: %v", res)
	}

	other, _ := h.EchoRecent(ctx, idB)
	if len(other) != 0 {
		t.Errorf("Wrong match. expect: other call empty, got: %v", other)
	}
}

func Test_EchoRecent_old_entry_ignored(t *testing.T) {
	h, _ := newTestHandler(t)
	ctx := testCtx(t)

	old := formatUnixMilli(time.Now().Add(-TTLEcho-time.Second)) + "|stale"
	if err := h.Cache.LPush(ctx, "interpret:echo:"+idA.String(), old).Err(); err != nil {
		t.Fatalf("setup: %v", err)
	}

	res, err := h.EchoRecent(ctx, idA)
	if err != nil || len(res) != 0 {
		t.Errorf("Wrong match. expect: empty, got: %v, %v", res, err)
	}
}
