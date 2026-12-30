package cachehandler

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func Test_keys(t *testing.T) {
	mr := miniredis.RunT(t)
	h := NewHandler(mr.Addr(), "", 0)
	ctx := context.Background()

	if v, err := h.KeyGet(ctx, "k"); err != nil || v != "" {
		t.Fatalf("a missing key is empty. v: %q, err: %v", v, err)
	}
	if won, err := h.KeySetNX(ctx, "k", "1", time.Minute); err != nil || !won {
		t.Fatalf("Wrong match. won: %v, err: %v", won, err)
	}
	if won, err := h.KeySetNX(ctx, "k", "2", time.Minute); err != nil || won {
		t.Fatalf("Wrong match. won: %v, err: %v", won, err)
	}
	if err := h.KeySet(ctx, "k", "3", time.Minute); err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}
	if v, err := h.KeyGet(ctx, "k"); err != nil || v != "3" {
		t.Fatalf("Wrong match. v: %q, err: %v", v, err)
	}
	if err := h.KeyDelete(ctx, "k"); err != nil || mr.Exists("k") {
		t.Fatalf("Wrong match. err: %v", err)
	}

	if err := h.HashSet(ctx, "h", "f", "v", time.Minute); err != nil || mr.TTL("h") != time.Minute {
		t.Fatalf("Wrong match. err: %v, ttl: %v", err, mr.TTL("h"))
	}
	if v, err := h.HashGetAll(ctx, "h"); err != nil || v["f"] != "v" {
		t.Fatalf("Wrong match. v: %v, err: %v", v, err)
	}

	if err := h.SetAdd(ctx, "s", "a"); err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}
	if v, err := h.SetMembers(ctx, "s"); err != nil || len(v) != 1 {
		t.Fatalf("Wrong match. v: %v, err: %v", v, err)
	}
	if err := h.SetRemove(ctx, "s", "a"); err != nil || mr.Exists("s") {
		t.Fatalf("Wrong match. err: %v", err)
	}

	mr.SetError("down")
	if err := h.HashSet(ctx, "h", "f", "v", time.Minute); err == nil {
		t.Errorf("expected an error")
	}
}
