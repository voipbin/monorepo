package cachehandler

import (
	"context"
	"errors"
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

// PoppyGet returns cached poppy info.
func (h *handler) PoppyGet(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	key := fmt.Sprintf("poppy:poppy:%s", id)

	// an entry written before there was an email sign-in does not tell whether it is on, so it is a miss
	var res struct {
		poppy.Poppy
		SignInEmailEnabled *bool `json:"sign_in_email_enabled"`
	}
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}
	if res.SignInEmailEnabled == nil {
		return nil, errors.New("outdated cache entry")
	}
	res.Poppy.SignInEmailEnabled = *res.SignInEmailEnabled

	return &res.Poppy, nil
}

// PoppySet sets the poppy info into the cache.
func (h *handler) PoppySet(ctx context.Context, p *poppy.Poppy) error {
	key := fmt.Sprintf("poppy:poppy:%s", p.ID)

	if err := h.setSerialize(ctx, key, p); err != nil {
		return err
	}

	return nil
}
