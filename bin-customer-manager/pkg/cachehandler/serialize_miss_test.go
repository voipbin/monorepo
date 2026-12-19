package cachehandler

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

func Test_getSerialize_miss(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Could not run miniredis. err: %v", err)
	}
	defer mr.Close()

	h := &handler{
		Addr:  mr.Addr(),
		Cache: redis.NewClient(&redis.Options{Addr: mr.Addr()}),
	}

	var res map[string]string
	if err := h.getSerialize(context.Background(), "missing-key", &res); err != redis.Nil {
		t.Errorf("Wrong match. expect: %v, got: %v", redis.Nil, err)
	}
}
