package cachehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/gofrs/uuid"

	"monorepo/bin-conference-manager/models/conference"
	"monorepo/bin-conference-manager/models/conferencecall"
)

// getSerialize returns cached serialized info.
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}, duration time.Duration) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, duration)
}

// ConferenceGet returns conference info
func (h *handler) ConferenceGet(ctx context.Context, id uuid.UUID) (*conference.Conference, error) {
	key := fmt.Sprintf("conference:conference:%s", id)

	var res conference.Conference
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// ConferenceSet sets the conference info into the cache.
func (h *handler) ConferenceSet(ctx context.Context, conference *conference.Conference) error {
	key := fmt.Sprintf("conference:conference:%s", conference.ID)

	if err := h.setSerialize(ctx, key, conference, time.Hour*24); err != nil {
		return err
	}

	return nil
}

// ConferencecallGet returns conferencecall info
func (h *handler) ConferencecallGet(ctx context.Context, id uuid.UUID) (*conferencecall.Conferencecall, error) {
	key := fmt.Sprintf("conference:conferencecall:%s", id)

	var res conferencecall.Conferencecall
	if err := h.getSerialize(ctx, key, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// ConferencecallSet sets the conferencecall info into the cache.
func (h *handler) ConferencecallSet(ctx context.Context, data *conferencecall.Conferencecall) error {
	key := fmt.Sprintf("conference:conferencecall:%s", data.ID)
	if err := h.setSerialize(ctx, key, data, time.Hour*24); err != nil {
		return err
	}

	return nil
}
