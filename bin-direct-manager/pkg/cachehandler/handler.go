package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"monorepo/bin-direct-manager/models/direct"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// DirectGetByHash returns cached direct info by hash
func (h *handler) DirectGetByHash(ctx context.Context, hash string) (*direct.Direct, error) {
	key := fmt.Sprintf("direct:hash:%s", hash)

	var res direct.Direct
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// DirectSetByHash sets the direct info into the cache by hash.
func (h *handler) DirectSetByHash(ctx context.Context, hash string, d *direct.Direct) error {
	key := fmt.Sprintf("direct:hash:%s", hash)

	if err := h.setSerialize(ctx, key, d); err != nil {
		return err
	}

	return nil
}

// DirectDeleteByHash deletes the direct info from the cache by hash.
func (h *handler) DirectDeleteByHash(ctx context.Context, hash string) error {
	key := fmt.Sprintf("direct:hash:%s", hash)

	if err := h.Cache.Del(ctx, key).Err(); err != nil {
		return err
	}

	return nil
}
