package cachehandler

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	"monorepo/bin-call-manager/models/connectwait"
)

func connectWaitKey(flowID uuid.UUID) string {
	return fmt.Sprintf("call:connect:%s", flowID)
}

// ConnectWaitSet stores what the connect of the flow waits for.
func (h *handler) ConnectWaitSet(ctx context.Context, w *connectwait.Wait) error {
	return h.setSerialize(ctx, connectWaitKey(w.FlowID), w)
}

// ConnectWaitGet returns what the connect of the flow waits for. It returns nil without an error when the flow has no
// record.
func (h *handler) ConnectWaitGet(ctx context.Context, flowID uuid.UUID) (*connectwait.Wait, error) {
	res := &connectwait.Wait{}
	if err := h.getSerialize(ctx, connectWaitKey(flowID), res); err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}

	return res, nil
}
