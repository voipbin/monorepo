package cachehandler

import (
	"context"
	"strings"
	"testing"
	"time"

	uuid "github.com/gofrs/uuid"
)

func Test_providerHelperCountKey(t *testing.T) {
	customerID := uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555")

	got := providerHelperCountKey(customerID)
	if got != "ai:provider_helper:interpret:count:11111111-2222-3333-4444-555555555555" {
		t.Errorf("key mismatch. got: %s", got)
	}
	if got == builderChatCountKey(customerID) || got == builderFlowChatCountKey(customerID) {
		t.Errorf("the key must not collide with the builder keys: %s", got)
	}
	if strings.HasPrefix(got, "ai:listen:") {
		t.Errorf("the counter must not live under the listen prefix: %s", got)
	}
}

func Test_ProviderHelperCountIncr(t *testing.T) {
	customerID := uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555")

	h, mr := setupListenTestHandler(t)
	defer mr.Close()

	ctx := context.Background()
	key := providerHelperCountKey(customerID)

	got, err := h.ProviderHelperCountIncr(ctx, customerID, time.Hour)
	if err != nil || got != 1 {
		t.Fatalf("first increment. got: %d, err: %v", got, err)
	}
	if ttl := mr.TTL(key); ttl != time.Hour {
		t.Errorf("the first increment must arm the TTL. got: %s", ttl)
	}

	mr.FastForward(10 * time.Minute)
	got, err = h.ProviderHelperCountIncr(ctx, customerID, 24*time.Hour)
	if err != nil || got != 2 {
		t.Fatalf("second increment. got: %d, err: %v", got, err)
	}
	if ttl := mr.TTL(key); ttl != 50*time.Minute {
		t.Errorf("the window must not move. got: %s", ttl)
	}

	// the builder counter is untouched
	if mr.Exists(builderChatCountKey(customerID)) {
		t.Errorf("the builder counter must not be touched")
	}
}
