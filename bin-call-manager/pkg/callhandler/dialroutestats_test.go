package callhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-call-manager/models/dialroutestat"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_DialrouteStats_validation(t *testing.T) {
	id := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	now := time.Now().UTC()

	many := make([]uuid.UUID, dialrouteStatsMaxIDs+1)
	for i := range many {
		many[i] = uuid.Must(uuid.NewV4())
	}

	tests := []struct {
		name  string
		ids   []uuid.UUID
		start time.Time
		end   time.Time

		expectReason string
	}{
		{"no ids", nil, now.Add(-time.Hour), now, "INVALID_DIALROUTE_IDS"},
		{"too many ids", many, now.Add(-time.Hour), now, "INVALID_DIALROUTE_IDS"},
		{"nil id", []uuid.UUID{id, uuid.Nil}, now.Add(-time.Hour), now, "INVALID_DIALROUTE_IDS"},
		{"start after end", []uuid.UUID{id}, now, now.Add(-time.Hour), "INVALID_WINDOW"},
		{"empty window", []uuid.UUID{id}, now, now, "INVALID_WINDOW"},
		{"window too long", []uuid.UUID{id}, now.Add(-26 * time.Hour), now, "INVALID_WINDOW"},
		{"end in the future", []uuid.UUID{id}, now.Add(time.Hour), now.Add(2 * time.Hour), "INVALID_WINDOW"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// the database is never called: the mock has no expectation
			h := &callHandler{db: dbhandler.NewMockDBHandler(mc)}

			_, err := h.DialrouteStats(context.Background(), tt.ids, tt.start, tt.end)

			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Status != cerrors.StatusInvalidArgument || ve.Reason != tt.expectReason {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.expectReason, err)
			}
		})
	}
}

func Test_DialrouteStats_ok(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &callHandler{db: mockDB, dialrouteStatsLimiter: newDialrouteStatsLimiter()}

	id := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	end := time.Now().UTC().Truncate(time.Second)
	start := end.Add(-24 * time.Hour)
	expect := &dialroutestat.Stats{Total: 3, Answered: 2, HangupReasons: map[string]int{"normal": 2, "failed": 1}}

	mockDB.EXPECT().CallDialrouteStats(gomock.Any(), []uuid.UUID{id}, start, end).Return(expect, nil)

	res, err := h.DialrouteStats(context.Background(), []uuid.UUID{id}, start, end)
	if err != nil || res != expect {
		t.Fatalf("Wrong match. expect: ok, got: %v, %v", res, err)
	}

	if len(h.dialrouteStatsLimiter) != 0 {
		t.Errorf("The limiter slot was not released. len: %d", len(h.dialrouteStatsLimiter))
	}
}

func Test_DialrouteStats_dbError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &callHandler{db: mockDB, dialrouteStatsLimiter: newDialrouteStatsLimiter()}

	id := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	end := time.Now().UTC()
	mockDB.EXPECT().CallDialrouteStats(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))

	if _, err := h.DialrouteStats(context.Background(), []uuid.UUID{id}, end.Add(-time.Hour), end); err == nil {
		t.Fatalf("Wrong match. expect: error, got: ok")
	}
	if len(h.dialrouteStatsLimiter) != 0 {
		t.Errorf("The limiter slot was not released after an error. len: %d", len(h.dialrouteStatsLimiter))
	}
}

func Test_DialrouteStats_limiter(t *testing.T) {
	id := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	end := time.Now().UTC()
	start := end.Add(-time.Hour)

	t.Run("full limiter is refused with 429 and no query", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h := &callHandler{db: dbhandler.NewMockDBHandler(mc), dialrouteStatsLimiter: newDialrouteStatsLimiter()}
		for i := 0; i < dialrouteStatsMaxConcurrency; i++ {
			h.dialrouteStatsLimiter <- struct{}{}
		}

		_, err := h.DialrouteStats(context.Background(), []uuid.UUID{id}, start, end)

		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Status != cerrors.StatusResourceExhausted {
			t.Errorf("Wrong match. expect: resource exhausted, got: %v", err)
		}
		if len(h.dialrouteStatsLimiter) != dialrouteStatsMaxConcurrency {
			t.Errorf("The refused call changed the limiter. len: %d", len(h.dialrouteStatsLimiter))
		}
	})

	t.Run("nil limiter means no limit", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &callHandler{db: mockDB}
		mockDB.EXPECT().CallDialrouteStats(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&dialroutestat.Stats{}, nil)

		if _, err := h.DialrouteStats(context.Background(), []uuid.UUID{id}, start, end); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})
}

func Test_DialrouteStats_limitsAreInclusive(t *testing.T) {
	now := time.Now().UTC()

	maxIDs := make([]uuid.UUID, dialrouteStatsMaxIDs)
	for i := range maxIDs {
		maxIDs[i] = uuid.Must(uuid.NewV4())
	}

	tests := []struct {
		name  string
		ids   []uuid.UUID
		start time.Time
		end   time.Time
	}{
		{"exactly the id limit", maxIDs, now.Add(-time.Hour), now},
		{"exactly the window limit", maxIDs[:1], now.Add(-dialrouteStatsMaxWindow), now},
		{"an end just inside the future limit", maxIDs[:1], now.Add(time.Minute), now.Add(dialrouteStatsMaxFuture - time.Second)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &callHandler{db: mockDB}
			mockDB.EXPECT().CallDialrouteStats(gomock.Any(), tt.ids, tt.start, tt.end).Return(&dialroutestat.Stats{}, nil)

			if _, err := h.DialrouteStats(context.Background(), tt.ids, tt.start, tt.end); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
