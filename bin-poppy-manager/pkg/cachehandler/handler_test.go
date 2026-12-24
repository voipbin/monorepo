package cachehandler

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-poppy-manager/models/poppy"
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

func Test_NewHandler_Connect(t *testing.T) {
	mr := miniredis.RunT(t)

	res := NewHandler(mr.Addr(), "", 3)
	h, ok := res.(*handler)
	if !ok {
		t.Fatalf("Wrong match. expect: *handler, got: %T", res)
	}
	if h.Addr != mr.Addr() || h.Password != "" || h.DB != 3 {
		t.Errorf("Wrong match.\nexpect: %s, empty password, 3\ngot: %s, %q, %d", mr.Addr(), h.Addr, h.Password, h.DB)
	}
	t.Cleanup(func() { _ = h.Cache.Close() })

	if err := h.Connect(); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	// the database index must reach the client, and the key is the one bin-webchat-manager uses
	id := uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000001")
	key := "webchat:poppy:" + id.String()
	if err := h.PoppySet(testCtx(t), &poppy.Poppy{Identity: commonidentity.Identity{ID: id}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !mr.DB(3).Exists(key) || mr.Exists(key) {
		t.Errorf("Wrong match. expect: key in database 3 only, got in 3: %v, in 0: %v", mr.DB(3).Exists(key), mr.Exists(key))
	}
	if ttl := mr.DB(3).TTL(key); ttl != 24*time.Hour {
		t.Errorf("Wrong match. expect: %v, got: %v", 24*time.Hour, ttl)
	}

	mr.Close()
	if err := h.Connect(); err == nil {
		t.Errorf("Wrong match. expect: err, got: ok")
	}
}

func Test_setSerialize_marshalError(t *testing.T) {
	h, mr := newTestHandler(t)

	// a channel cannot be serialized
	if err := h.setSerialize(testCtx(t), "webchat:test:unserializable", make(chan int)); err == nil {
		t.Errorf("Wrong match. expect: err, got: ok")
	}
	if len(mr.Keys()) != 0 {
		t.Errorf("Wrong match. expect: no key, got: %v", mr.Keys())
	}
}
