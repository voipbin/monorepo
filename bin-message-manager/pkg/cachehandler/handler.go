package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/gofrs/uuid"

	"monorepo/bin-message-manager/models/message"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// delSerialize deletes cached serialized info.
//
//nolint:unused // this is ok.
func (h *handler) delSerialize(ctx context.Context, key string) error {
	return cachehelper.DelSerialize(ctx, h.Cache, key)
}

// MessageGet returns message info
func (h *handler) MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	key := fmt.Sprintf("message:%s", id)

	var res message.Message
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// MessageSet sets the message info into the cache.
func (h *handler) MessageSet(ctx context.Context, m *message.Message) error {
	key := fmt.Sprintf("message:%s", m.ID)

	if err := h.setSerialize(ctx, key, m); err != nil {
		return err
	}

	return nil
}
