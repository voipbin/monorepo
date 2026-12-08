package cachehandler

import (
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
)

// Test_FlowSession pins the key and the value of a voice flow: the key names the speaker and the listener
// call, the value is the session id only.
func Test_FlowSession(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	key := "interpret:flow:" + idA.String() + ":" + idB.String()

	ok, err := h.FlowSessionAcquire(ctx, idA, idB, idC)
	if err != nil || !ok {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", ok, err)
	}
	if v, errGet := mr.Get(key); errGet != nil || v != idC.String() {
		t.Errorf("Wrong match. the value is the session id only. got: %q, err: %v", v, errGet)
	}

	// the opposite flow is another key
	if ok, err := h.FlowSessionAcquire(ctx, idB, idA, idA); err != nil || !ok {
		t.Errorf("Wrong match. the opposite flow is a different key. got: %v, err: %v", ok, err)
	}
	if got, err := h.FlowSessionGet(ctx, idB, idA); err != nil || got != idA {
		t.Errorf("Wrong match. expect: %s, got: %s, err: %v", idA, got, err)
	}
}

// Test_FlowSessionAge pins the age: TTLSession minus the remaining lifetime, a missing key is ErrNotFound and a key
// without a lifetime is as old as it can be.
func Test_FlowSessionAge(t *testing.T) {
	tests := []struct {
		name string

		forward time.Duration

		expectAge time.Duration
		expectErr error
	}{
		{name: "fresh key", expectAge: 0},
		{name: "a minute old", forward: time.Minute, expectAge: time.Minute},
		{name: "an hour old", forward: time.Hour, expectAge: time.Hour},
		{name: "missing key", expectErr: ErrNotFound},
		{name: "key without a lifetime", expectAge: TTLSession},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mr := newTestHandler(t)
			ctx := testCtx(t)
			key := "interpret:flow:" + idA.String() + ":" + idB.String()

			switch tt.name {
			case "missing key":
			case "key without a lifetime":
				mr.Set(key, idC.String())
			default:
				if ok, err := h.FlowSessionAcquire(ctx, idA, idB, idC); err != nil || !ok {
					t.Fatalf("Wrong match. expect: true, got: %v, err: %v", ok, err)
				}
				mr.FastForward(tt.forward)
			}

			res, err := h.FlowSessionAge(ctx, idA, idB)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if res != tt.expectAge {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectAge, res)
			}
		})
	}
}

// Test_FlowSession_errors pins that a failing cache is an error, never a silent success.
func Test_FlowSession_errors(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)
	mr.Close()

	if _, err := h.FlowSessionAcquire(ctx, idA, idB, idC); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.FlowSessionGet(ctx, idA, idB); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: a cache error, got: %v", err)
	}
	if _, err := h.FlowSessionAge(ctx, idA, idB); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if err := h.FlowSessionRelease(ctx, idA, idB, idC); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

// Test_FlowSession_stored_value_not_an_id pins that a damaged value is an error, not a holder.
func Test_FlowSession_stored_value_not_an_id(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	mr.Set("interpret:flow:"+idA.String()+":"+idB.String(), "not-an-id")
	if _, err := h.FlowSessionGet(ctx, idA, idB); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: a parse error, got: %v", err)
	}
}

// Test_TranscribeIn runs the in flow transcribe key: its own key, the old key is not touched.
func Test_TranscribeIn(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)

	if _, err := h.TranscribeInGet(ctx, idA); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}

	value := &TranscribeValue{Session: idB, State: TranscribeStateActive, SinceMilli: 1700000000000, SwitchAtMilli: 1700000003000}
	if err := h.TranscribeInSet(ctx, idA, value); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	key := "interpret:transcribe_in:" + idA.String()
	if !mr.Exists(key) || mr.Exists("interpret:transcribe:"+idA.String()) {
		t.Errorf("Wrong match. the in transcribe must use its own key only")
	}
	if ttl := mr.TTL(key); ttl != TTLSession {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSession, ttl)
	}

	res, err := h.TranscribeInGet(ctx, idA)
	if err != nil || *res != *value {
		t.Errorf("Wrong match. expect: %+v, got: %+v, err: %v", value, res, err)
	}

	// the old key does not see the in transcribe
	if _, err := h.TranscribeGet(ctx, idA); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. the old key must not resolve an in transcribe. got: %v", err)
	}

	if err := h.TranscribeInDelete(ctx, idA); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if mr.Exists(key) {
		t.Errorf("Wrong match. the key must be deleted")
	}

	// a damaged value is an error
	mr.Set(key, "{not json")
	if _, err := h.TranscribeInGet(ctx, idA); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: a parse error, got: %v", err)
	}

	mr.Close()
	if err := h.TranscribeInSet(ctx, idA, value); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.TranscribeInGet(ctx, idA); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: a cache error, got: %v", err)
	}
}

// Test_ConfbridgeSetDir runs the direction set: its own key, the old set is not touched, and a repeated add renews it.
func Test_ConfbridgeSetDir(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := testCtx(t)
	key := "interpret:confbridge_set_dir:" + idA.String()

	res, err := h.ConfbridgeSetDirMembers(ctx, idA)
	if err != nil || len(res) != 0 {
		t.Fatalf("Wrong match. expect: empty, got: %v, err: %v", res, err)
	}

	// two sessions, a repeated add does not duplicate
	for _, id := range []uuid.UUID{idB, idC, idB} {
		if err := h.ConfbridgeSetDirAdd(ctx, idA, id); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	res, err = h.ConfbridgeSetDirMembers(ctx, idA)
	if err != nil || len(res) != 2 {
		t.Fatalf("Wrong match. expect: two members, got: %v, err: %v", res, err)
	}
	if ttl := mr.TTL(key); ttl != TTLSession {
		t.Errorf("Wrong match. expect ttl: %v, got: %v", TTLSession, ttl)
	}

	// the old set is a different key
	if mr.Exists("interpret:confbridge_set:" + idA.String()) {
		t.Errorf("Wrong match. the old set must not be written")
	}
	if old, err := h.ConfbridgeSetMembers(ctx, idA); err != nil || len(old) != 0 {
		t.Errorf("Wrong match. the old set must not see the members. got: %v, err: %v", old, err)
	}

	if err := h.ConfbridgeSetDirRemove(ctx, idA, idB); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, err = h.ConfbridgeSetDirMembers(ctx, idA)
	if err != nil || len(res) != 1 || res[0] != idC {
		t.Errorf("Wrong match. expect: [%s], got: %v, err: %v", idC, res, err)
	}
	if err := h.ConfbridgeSetDirRemove(ctx, idB, idB); err != nil {
		t.Errorf("Wrong match. a missing key is no error. got: %v", err)
	}

	mr.SAdd(key, "not-an-id")
	if _, err := h.ConfbridgeSetDirMembers(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: a parse error, got: nil")
	}

	mr.Close()
	if err := h.ConfbridgeSetDirAdd(ctx, idA, idB); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if _, err := h.ConfbridgeSetDirMembers(ctx, idA); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
	if err := h.ConfbridgeSetDirRemove(ctx, idA, idB); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}
