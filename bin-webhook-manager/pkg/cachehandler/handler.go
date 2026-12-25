package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/gofrs/uuid"

	"monorepo/bin-webhook-manager/models/account"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// AccountSet sets the account info into the cache.
func (h *handler) AccountSet(ctx context.Context, u *account.Account) error {
	key := fmt.Sprintf("webhook.account:%s", u.ID)

	if err := h.setSerialize(ctx, key, u); err != nil {
		return err
	}

	return nil
}

// AccountGet returns cached account info
func (h *handler) AccountGet(ctx context.Context, id uuid.UUID) (*account.Account, error) {
	key := fmt.Sprintf("webhook.account:%s", id)

	var res account.Account
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// AccountDelete deletes the cached account info
func (h *handler) AccountDelete(ctx context.Context, id uuid.UUID) error {
	key := fmt.Sprintf("webhook.account:%s", id)

	return cachehelper.DelSerialize(ctx, h.Cache, key)
}
