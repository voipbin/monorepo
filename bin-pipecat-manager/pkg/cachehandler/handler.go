package cachehandler

import (
	"monorepo/bin-common-handler/pkg/cachehelper"

	"context"
	"fmt"
	"monorepo/bin-pipecat-manager/models/pipecatcall"
	"time"

	"github.com/gofrs/uuid"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

func (h *handler) PipecatcallSet(ctx context.Context, pc *pipecatcall.Pipecatcall) error {
	key := fmt.Sprintf("pipecatcall:%s", pc.ID)

	if err := h.setSerialize(ctx, key, pc); err != nil {
		return err
	}

	return nil
}

func (h *handler) PipecatcallGet(ctx context.Context, id uuid.UUID) (*pipecatcall.Pipecatcall, error) {
	key := fmt.Sprintf("pipecatcall:%s", id)

	var res pipecatcall.Pipecatcall
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}
