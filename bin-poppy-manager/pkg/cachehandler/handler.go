package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/gofrs/uuid"

	"monorepo/bin-poppy-manager/models/poppy"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// PoppyGet returns cached poppy info. The key is the one bin-webchat-manager uses, because both services
// work on the same rows.
func (h *handler) PoppyGet(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	key := fmt.Sprintf("webchat:poppy:%s", id)

	var res poppy.Poppy
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// PoppySet sets the poppy info into the cache.
func (h *handler) PoppySet(ctx context.Context, p *poppy.Poppy) error {
	key := fmt.Sprintf("webchat:poppy:%s", p.ID)

	if err := h.setSerialize(ctx, key, p); err != nil {
		return err
	}

	return nil
}
