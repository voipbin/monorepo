package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	uuid "github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/models/summary"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// AIGet returns cached ai info
func (h *handler) AIGet(ctx context.Context, id uuid.UUID) (*ai.AI, error) {
	key := fmt.Sprintf("ai:ai:%s", id)

	var res ai.AI
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// AISet sets the ai info into the cache.
func (h *handler) AISet(ctx context.Context, data *ai.AI) error {
	key := fmt.Sprintf("ai:ai:%s", data.ID)

	if err := h.setSerialize(ctx, key, data); err != nil {
		return err
	}

	return nil
}

// AIcallGet returns cached aicall info
func (h *handler) AIcallGet(ctx context.Context, id uuid.UUID) (*aicall.AIcall, error) {
	key := fmt.Sprintf("ai:aicall:%s", id)

	var res aicall.AIcall
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// AIcallSet sets the aicall info into the cache.
func (h *handler) AIcallSet(ctx context.Context, data *aicall.AIcall) error {

	key := fmt.Sprintf("ai:aicall:%s", data.ID)
	if err := h.setSerialize(ctx, key, data); err != nil {
		return err
	}

	keyWithReferenceID := fmt.Sprintf("ai:aicall:reference_id:%s", data.ReferenceID)
	if err := h.setSerialize(ctx, keyWithReferenceID, data); err != nil {
		return err
	}

	keyWithPipecatcallID := fmt.Sprintf("ai:aicall:pipecatcall_id:%s", data.PipecatcallID)
	if err := h.setSerialize(ctx, keyWithPipecatcallID, data); err != nil {
		return err
	}

	return nil
}

// AIcallGetByPipecatcallID returns cached aicall info of the given pipecatcall id.
func (h *handler) AIcallGetByPipecatcallID(ctx context.Context, transcribeID uuid.UUID) (*aicall.AIcall, error) {
	key := fmt.Sprintf("ai:aicall:pipecatcall_id:%s", transcribeID)

	var res aicall.AIcall
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// AIcallGetByReferenceID returns cached aicall info of the given reference id.
func (h *handler) AIcallGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*aicall.AIcall, error) {
	key := fmt.Sprintf("ai:aicall:reference_id:%s", referenceID)

	var res aicall.AIcall
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// MessageGet returns cached message info
func (h *handler) MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	key := fmt.Sprintf("ai:message:%s", id)

	var res message.Message
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// MessageSet sets the ai info into the cache.
func (h *handler) MessageSet(ctx context.Context, data *message.Message) error {
	key := fmt.Sprintf("ai:message:%s", data.ID)

	if err := h.setSerialize(ctx, key, data); err != nil {
		return err
	}

	return nil
}

// SummaryGet returns cached summary info
func (h *handler) SummaryGet(ctx context.Context, id uuid.UUID) (*summary.Summary, error) {
	key := fmt.Sprintf("ai:summary:%s", id)

	var res summary.Summary
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// SummarySet sets the ai info into the cache.
func (h *handler) SummarySet(ctx context.Context, data *summary.Summary) error {
	key := fmt.Sprintf("ai:summary:%s", data.ID)

	if err := h.setSerialize(ctx, key, data); err != nil {
		return err
	}

	return nil
}
