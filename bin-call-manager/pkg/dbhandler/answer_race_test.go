package dbhandler

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/testhelper"
)

// newAnswerRaceHandler returns a handler on the test database. The cache calls are set by the test.
func newAnswerRaceHandler(t *testing.T) (*handler, *cachehandler.MockCacheHandler) {
	t.Helper()
	resetTestDB(t)

	mc := gomock.NewController(t)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2020-04-20T03:23:20.995000Z")).AnyTimes()
	mockCache := cachehandler.NewMockCacheHandler(mc)

	return &handler{utilHandler: mockUtil, db: dbTest, cache: mockCache}, mockCache
}

func Test_CallSetStatusIf(t *testing.T) {
	ringing := func(h *handler, ctx context.Context, id uuid.UUID) (bool, error) {
		return h.CallSetStatusRingingIfDialing(ctx, id)
	}
	progressing := func(h *handler, ctx context.Context, id uuid.UUID) (bool, error) {
		return h.CallSetStatusProgressingIfUnanswered(ctx, id)
	}

	tests := []struct {
		name string

		status call.Status
		update func(h *handler, ctx context.Context, id uuid.UUID) (bool, error)

		expectRes    bool
		expectStatus call.Status
	}{
		{"ringing from dialing", call.StatusDialing, ringing, true, call.StatusRinging},
		{"ringing from ringing", call.StatusRinging, ringing, false, call.StatusRinging},
		{"ringing from progressing", call.StatusProgressing, ringing, false, call.StatusProgressing},
		{"ringing from canceling", call.StatusCanceling, ringing, false, call.StatusCanceling},
		{"progressing from dialing", call.StatusDialing, progressing, true, call.StatusProgressing},
		{"progressing from ringing", call.StatusRinging, progressing, true, call.StatusProgressing},
		{"progressing from progressing", call.StatusProgressing, progressing, false, call.StatusProgressing},
		{"progressing from canceling", call.StatusCanceling, progressing, false, call.StatusCanceling},
		{"progressing from hangup", call.StatusHangup, progressing, false, call.StatusHangup},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockCache := newAnswerRaceHandler(t)
			ctx := context.Background()
			mockCache.EXPECT().CallSet(ctx, gomock.Any()).AnyTimes()

			id := uuid.Must(uuid.NewV4())
			if err := h.CallCreate(ctx, &call.Call{Identity: commonidentity.Identity{ID: id}, Status: tt.status}); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			res, err := tt.update(h, ctx, id)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}

			c, err := h.CallGetFromDB(ctx, id)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if c.Status != tt.expectStatus {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectStatus, c.Status)
			}
			if (c.TMRinging != nil) != (tt.expectRes && tt.expectStatus == call.StatusRinging) {
				t.Errorf("Wrong tm_ringing. got: %v", c.TMRinging)
			}
			if (c.TMProgressing != nil) != (tt.expectRes && tt.expectStatus == call.StatusProgressing) {
				t.Errorf("Wrong tm_progressing. got: %v", c.TMProgressing)
			}
		})
	}
}

func Test_CallSettleCache(t *testing.T) {
	t.Run("the status changes while the cache is filled", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := uuid.Must(uuid.NewV4())

		mockCache.EXPECT().CallSet(ctx, gomock.Any())
		if err := h.CallCreate(ctx, &call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusRinging}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		cached := []call.Status{}
		mockCache.EXPECT().CallSet(ctx, gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, c *call.Call) error {
			cached = append(cached, c.Status)
			if len(cached) == 1 {
				// an answer is written between the read and the cache write.
				if _, err := dbTest.Exec("update call_calls set status = ? where id = ?", call.StatusProgressing, id.Bytes()); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
			}
			return nil
		})

		h.CallSettleCache(ctx, id)

		if len(cached) != 2 || cached[1] != call.StatusProgressing {
			t.Errorf("Wrong match. expect: ringing, progressing, got: %v", cached)
		}
	})

	t.Run("another field changes while the cache is filled", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := uuid.Must(uuid.NewV4())
		confbridgeID := uuid.Must(uuid.NewV4())

		mockCache.EXPECT().CallSet(ctx, gomock.Any())
		if err := h.CallCreate(ctx, &call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusRinging}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		cached := []uuid.UUID{}
		mockCache.EXPECT().CallSet(ctx, gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, c *call.Call) error {
			cached = append(cached, c.ConfbridgeID)
			if len(cached) == 1 {
				// a confbridge join is written between the read and the cache write. the status does not change.
				if _, err := dbTest.Exec("update call_calls set confbridge_id = ? where id = ?", confbridgeID.Bytes(), id.Bytes()); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
			}
			return nil
		})

		h.CallSettleCache(ctx, id)

		if len(cached) != 2 || cached[1] != confbridgeID {
			t.Errorf("Wrong match. expect: nil, %v, got: %v", confbridgeID, cached)
		}
	})

	t.Run("the row keeps changing", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := uuid.Must(uuid.NewV4())

		mockCache.EXPECT().CallSet(ctx, gomock.Any())
		if err := h.CallCreate(ctx, &call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusRinging}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		count := 0
		mockCache.EXPECT().CallSet(ctx, gomock.Any()).Times(cacheSettleReads).DoAndReturn(func(_ context.Context, _ *call.Call) error {
			count++
			if _, err := dbTest.Exec("update call_calls set confbridge_id = ? where id = ?", uuid.Must(uuid.NewV4()).Bytes(), id.Bytes()); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			return nil
		})

		h.CallSettleCache(ctx, id)

		if count != 3 {
			t.Errorf("Wrong match. expect: 3, got: %d", count)
		}
	})

	t.Run("no call", func(t *testing.T) {
		h, _ := newAnswerRaceHandler(t)
		h.CallSettleCache(context.Background(), uuid.Must(uuid.NewV4()))
	})

	t.Run("cache error", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := uuid.Must(uuid.NewV4())
		mockCache.EXPECT().CallSet(ctx, gomock.Any())
		if err := h.CallCreate(ctx, &call.Call{Identity: commonidentity.Identity{ID: id}, Status: call.StatusRinging}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		mockCache.EXPECT().CallSet(ctx, gomock.Any()).Return(errors.New("cache"))
		h.CallSettleCache(ctx, id)
	})
}

func Test_ChannelSetStateRinging_answered(t *testing.T) {
	h, mockCache := newAnswerRaceHandler(t)
	ctx := context.Background()
	id := "c7a1c1de-6e6d-11ed-9544-937fb1cf3a60"

	mockCache.EXPECT().ChannelSet(ctx, gomock.Any())
	if err := h.ChannelCreate(ctx, &channel.Channel{ID: id, State: ari.ChannelStateUp}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// no cache write is expected for a refused write.
	if err := h.ChannelSetStateRinging(ctx, id, ari.ChannelStateRinging); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.ChannelGetFromDB(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.State != ari.ChannelStateUp || res.TMRinging != nil || res.TMUpdate != nil {
		t.Errorf("Wrong match. The channel has changed. got: %v", res)
	}
}

func Test_channelSettleCache(t *testing.T) {
	t.Run("the state changes while the cache is filled", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := "d1b2c1de-6e6d-11ed-9544-937fb1cf3a60"

		mockCache.EXPECT().ChannelSet(ctx, gomock.Any())
		if err := h.ChannelCreate(ctx, &channel.Channel{ID: id, State: ari.ChannelStateDown}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		cached := []ari.ChannelState{}
		mockCache.EXPECT().ChannelSet(ctx, gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, c *channel.Channel) error {
			cached = append(cached, c.State)
			if len(cached) == 1 {
				// an answer is written between the read and the cache write.
				if _, err := dbTest.Exec("update call_channels set state = ? where id = ?", ari.ChannelStateUp, id); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
			}
			return nil
		})

		if err := h.ChannelSetStateRinging(ctx, id, ari.ChannelStateRinging); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}

		if len(cached) != 2 || cached[1] != ari.ChannelStateUp {
			t.Errorf("Wrong match. expect: Ringing, Up, got: %v", cached)
		}
	})

	t.Run("another field changes while the cache is filled", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := "f3b2c1de-6e6d-11ed-9544-937fb1cf3a60"

		mockCache.EXPECT().ChannelSet(ctx, gomock.Any())
		if err := h.ChannelCreate(ctx, &channel.Channel{ID: id, State: ari.ChannelStateDown}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		cached := []string{}
		mockCache.EXPECT().ChannelSet(ctx, gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, c *channel.Channel) error {
			cached = append(cached, c.BridgeID)
			if len(cached) == 1 {
				// a bridge id is written between the read and the cache write. the state does not change.
				if _, err := dbTest.Exec("update call_channels set bridge_id = ? where id = ?", "bridge-id", id); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
			}
			return nil
		})

		if err := h.ChannelSetStateRinging(ctx, id, ari.ChannelStateRinging); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}

		if len(cached) != 2 || cached[1] != "bridge-id" {
			t.Errorf("Wrong match. expect: empty, bridge-id, got: %v", cached)
		}
	})

	t.Run("the row keeps changing", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := "a4b2c1de-6e6d-11ed-9544-937fb1cf3a60"

		mockCache.EXPECT().ChannelSet(ctx, gomock.Any())
		if err := h.ChannelCreate(ctx, &channel.Channel{ID: id, State: ari.ChannelStateDown}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		count := 0
		mockCache.EXPECT().ChannelSet(ctx, gomock.Any()).Times(cacheSettleReads).DoAndReturn(func(_ context.Context, _ *channel.Channel) error {
			count++
			if _, err := dbTest.Exec("update call_channels set bridge_id = ? where id = ?", strings.Repeat("b", count), id); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			return nil
		})

		h.channelSettleCache(ctx, id)

		if count != 3 {
			t.Errorf("Wrong match. expect: 3, got: %d", count)
		}
	})

	t.Run("no channel", func(t *testing.T) {
		h, _ := newAnswerRaceHandler(t)
		h.channelSettleCache(context.Background(), "no-channel")
	})

	t.Run("cache error", func(t *testing.T) {
		h, mockCache := newAnswerRaceHandler(t)
		ctx := context.Background()
		id := "e2b2c1de-6e6d-11ed-9544-937fb1cf3a60"
		mockCache.EXPECT().ChannelSet(ctx, gomock.Any())
		if err := h.ChannelCreate(ctx, &channel.Channel{ID: id, State: ari.ChannelStateDown}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		mockCache.EXPECT().ChannelSet(ctx, gomock.Any()).Return(errors.New("cache"))
		h.channelSettleCache(ctx, id)
	})
}

func Test_ChannelSetStateRinging_errors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e cov2Env)
	}{
		{
			name: "exec error",
			setup: func(e cov2Env) {
				e.mock.ExpectExec(cov2UpdateRe(channelTable)).WillReturnError(errCov2Query)
			},
		},
		{
			name: "rows affected error",
			setup: func(e cov2Env) {
				e.mock.ExpectExec(cov2UpdateRe(channelTable)).WillReturnResult(sqlmock.NewErrorResult(errCov2Row))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newCov2Env(t)
			tt.setup(e)

			if err := e.h.ChannelSetStateRinging(context.Background(), "channel-id", ari.ChannelStateRinging); err == nil {
				t.Errorf("Wrong match. expect: error, got: ok")
			}
		})
	}
}
