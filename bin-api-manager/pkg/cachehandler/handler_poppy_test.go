package cachehandler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"
)

func Test_PoppyAgentSetGet(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	clientID := "https://agent.example.org/agent.json"
	rec := &poppy.AgentRecord{
		FetchedAt:   1790000000,
		RefreshedAt: 1790000030,
		Keys:        []poppy.AgentKey{{KID: "k1", Kty: "EC", Crv: "P-256", X: "x", Y: "y"}},
	}

	if err := h.PoppyAgentSet(ctx, clientID, rec, 10*time.Minute); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	got, err := h.PoppyAgentGet(ctx, clientID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !reflect.DeepEqual(got, rec) {
		t.Errorf("Wrong match. expect: %v, got: %v", rec, got)
	}

	key := poppyAgentKey(clientID)
	sum := sha256.Sum256([]byte(clientID))
	if expect := "api-manager.poppy_agent." + hex.EncodeToString(sum[:]); key != expect {
		t.Errorf("Wrong key. expect: %s, got: %s", expect, key)
	}
	if !mr.Exists(key) {
		t.Errorf("Wrong match. expect: the record is stored under the key")
	}
	if ttl := mr.TTL(key); ttl != 10*time.Minute {
		t.Errorf("Wrong ttl. expect: %v, got: %v", 10*time.Minute, ttl)
	}
	if key == poppyAgentKey(clientID+"x") {
		t.Errorf("Wrong key. different client ids must have different keys")
	}
}

func Test_PoppyAgentGet_miss(t *testing.T) {
	h, _ := newTestHandler(t)

	got, err := h.PoppyAgentGet(context.Background(), "https://nobody.example.org/agent.json")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got != nil {
		t.Errorf("Wrong match. expect: nil, got: %v", got)
	}
}

func Test_PoppyAgentGet_errors(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()
	clientID := "https://agent.example.org/agent.json"

	if err := mr.Set(poppyAgentKey(clientID), "{not json"); err != nil {
		t.Fatalf("could not set the value: %v", err)
	}
	if _, err := h.PoppyAgentGet(ctx, clientID); err == nil {
		t.Errorf("Wrong match. expect: parse error, got: nil")
	}

	mr.Close()
	if _, err := h.PoppyAgentGet(ctx, clientID); err == nil {
		t.Errorf("Wrong match. expect: connection error, got: nil")
	}
	if err := h.PoppyAgentSet(ctx, clientID, &poppy.AgentRecord{}, time.Minute); err == nil {
		t.Errorf("Wrong match. expect: connection error, got: nil")
	}
}

func Test_PoppyAssertionUse(t *testing.T) {
	h, mr := newTestHandler(t)
	ctx := context.Background()

	use := func(clientID, jti string) bool {
		t.Helper()
		res, err := h.PoppyAssertionUse(ctx, clientID, jti, time.Minute)
		if err != nil {
			t.Fatalf("could not record. err: %v", err)
		}
		return res
	}
	if !use("https://example.com/a", "b") || use("https://example.com/a", "b") {
		t.Errorf("A jti is accepted once.")
	}
	// the boundary between client id and jti is part of the key
	if !use("https://example.com/ab", "") {
		t.Errorf("Another pair was refused.")
	}
	mr.FastForward(time.Minute + time.Second)
	if !use("https://example.com/a", "b") {
		t.Errorf("The record did not expire.")
	}

	mr.Close()
	if _, err := h.PoppyAssertionUse(ctx, "https://example.com/a", "c", time.Minute); err == nil {
		t.Errorf("Expected an error.")
	}
}
