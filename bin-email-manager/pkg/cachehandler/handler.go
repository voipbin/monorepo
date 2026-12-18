package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/gofrs/uuid"

	"monorepo/bin-email-manager/models/email"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// EmailSet sets the email info into the cache.
func (h *handler) EmailSet(ctx context.Context, e *email.Email) error {
	key := fmt.Sprintf("email_email:%s", e.ID)

	if err := h.setSerialize(ctx, key, e); err != nil {
		return err
	}

	return nil
}

// EmailGet returns cached email info
func (h *handler) EmailGet(ctx context.Context, id uuid.UUID) (*email.Email, error) {
	key := fmt.Sprintf("email_email:%s", id)

	var res email.Email
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}
