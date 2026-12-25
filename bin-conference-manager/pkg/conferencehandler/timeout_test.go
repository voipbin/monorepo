package conferencehandler

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-conference-manager/models/conference"
	"monorepo/bin-conference-manager/pkg/dbhandler"
)

type timeoutMocks struct {
	req    *requesthandler.MockRequestHandler
	notify *notifyhandler.MockNotifyHandler
	db     *dbhandler.MockDBHandler
}

func newTimeoutHandler(mc *gomock.Controller, now time.Time) (*conferenceHandler, timeoutMocks) {
	m := timeoutMocks{
		req:    requesthandler.NewMockRequestHandler(mc),
		notify: notifyhandler.NewMockNotifyHandler(mc),
		db:     dbhandler.NewMockDBHandler(mc),
	}
	util := utilhandler.NewMockUtilHandler(mc)
	util.EXPECT().TimeNow().Return(&now).AnyTimes()

	return &conferenceHandler{
		reqHandler:    m.req,
		notifyHandler: m.notify,
		db:            m.db,
		utilHandler:   util,
	}, m
}

// Test_TimeoutDelete covers every row of the timeout table: only a request that
// stands for the current timeout and whose deadline passed deletes.
func Test_TimeoutDelete(t *testing.T) {
	id := uuid.FromStringOrNil("7d000000-0000-0000-0000-000000000001")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	past := now.Add(-time.Second)
	future := now.Add(time.Hour)
	other := now.Add(-time.Hour)
	longAgo := now.Add(-48 * time.Hour)
	farFuture := now.Add(100 * 24 * time.Hour)

	tests := []struct {
		name      string
		stored    conference.Conference
		request   *time.Time
		wantDelay int // milliseconds of the re-scheduled request, 0: none
		wantEnd   bool
	}{
		{"deleted conference: nothing", conference.Conference{Timeout: 60, TMTimeout: &past, TMDelete: &longAgo}, &past, 0, false},
		{"deleted conference, old request: nothing", conference.Conference{Timeout: 60, TMDelete: &longAgo}, nil, 0, false},
		{"timeout 0: nothing", conference.Conference{Timeout: 0}, &past, 0, false},
		{"timeout 0, old request: nothing", conference.Conference{Timeout: 0}, nil, 0, false},
		{"superseded request: nothing", conference.Conference{Timeout: 60, TMTimeout: &future}, &other, 0, false},
		{"superseded, even after the stored deadline passed: nothing", conference.Conference{Timeout: 60, TMTimeout: &past}, &other, 0, false},
		{"old request while a deadline is stored: nothing", conference.Conference{Timeout: 60, TMTimeout: &past}, nil, 0, false},
		{"request without a stored deadline: nothing", conference.Conference{Timeout: 60}, &past, 0, false},
		{"early: re-scheduled for the remaining time", conference.Conference{Timeout: 3600, TMTimeout: &future}, &future, 3600000, false},
		{"longer than one delay: capped", conference.Conference{Timeout: 8640000, TMTimeout: &farFuture}, &farFuture, int(maxTimeoutDelay.Milliseconds()), false},
		{"deadline passed: deleted", conference.Conference{Timeout: 60, TMTimeout: &past}, &past, 0, true},
		{"old request of a row without a deadline: deleted", conference.Conference{Timeout: 60}, nil, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m := newTimeoutHandler(mc, now)
			ctx := context.Background()

			stored := tt.stored
			stored.Identity = commonidentity.Identity{ID: id}
			stored.Status = conference.StatusTerminated

			m.db.EXPECT().ConferenceGetFromDB(ctx, id).Return(&stored, nil)
			if tt.wantDelay > 0 {
				m.req.EXPECT().ConferenceV1ConferenceDeleteDelay(ctx, id, tt.wantDelay, *tt.request).Return(nil)
			}
			if tt.wantEnd {
				m.db.EXPECT().ConferenceGet(ctx, id).Return(&stored, nil).AnyTimes()
				m.db.EXPECT().ConferenceDelete(ctx, id).Return(nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, stored.CustomerID, conference.EventTypeConferenceDeleted, gomock.Any())
			}

			if _, err := h.TimeoutDelete(ctx, id, tt.request); err != nil {
				t.Errorf("TimeoutDelete() error = %v", err)
			}
		})
	}
}

// Test_Update_timeoutDeadline verifies that only a changed timeout moves the
// deadline and sends a request.
func Test_Update_timeoutDeadline(t *testing.T) {
	id := uuid.FromStringOrNil("7d000000-0000-0000-0000-000000000002")
	// nanoseconds are cut: the column keeps microseconds
	now := time.Date(2026, 1, 1, 0, 0, 0, 123456789, time.UTC)
	changed := time.Date(2026, 1, 1, 0, 2, 0, 123456000, time.UTC)

	tests := []struct {
		name       string
		stored     int
		timeout    int
		wantFields map[conference.Field]any
		wantDelay  bool
	}{
		{"changed", 3600, 120, map[conference.Field]any{conference.FieldTimeout: 120, conference.FieldTMTimeout: &changed}, true},
		{"same value keeps the deadline", 120, 120, map[conference.Field]any{conference.FieldTimeout: 120}, false},
		{"same value after the minimum rule", defaultConferenceTimeout, 30, map[conference.Field]any{conference.FieldTimeout: defaultConferenceTimeout}, false},
		{"removed", 120, 0, map[conference.Field]any{conference.FieldTimeout: 0, conference.FieldTMTimeout: (*time.Time)(nil)}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m := newTimeoutHandler(mc, now)
			ctx := context.Background()
			res := &conference.Conference{Identity: commonidentity.Identity{ID: id}}

			m.db.EXPECT().ConferenceGetFromDB(ctx, id).Return(&conference.Conference{Timeout: tt.stored}, nil)
			m.db.EXPECT().ConferenceUpdate(ctx, id, tt.wantFields).Return(nil)
			m.db.EXPECT().ConferenceGet(ctx, id).Return(res, nil)
			m.notify.EXPECT().PublishWebhookEvent(ctx, res.CustomerID, conference.EventTypeConferenceUpdated, res)
			if tt.wantDelay {
				m.req.EXPECT().ConferenceV1ConferenceDeleteDelay(ctx, id, 119999, changed).Return(nil)
			}

			if _, err := h.Update(ctx, id, nil, nil, nil, &tt.timeout, nil, nil); err != nil {
				t.Errorf("Update() error = %v", err)
			}
		})
	}
}
