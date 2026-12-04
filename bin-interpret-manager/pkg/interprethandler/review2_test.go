package interprethandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

func Test_clampPageSize(t *testing.T) {
	tests := []struct {
		in     uint64
		expect uint64
	}{
		{0, 100},
		{1, 1},
		{100, 100},
		{101, 100},
		{^uint64(0), 100}, // a negative number that was converted
	}

	for _, tt := range tests {
		if got := clampPageSize(tt.in); got != tt.expect {
			t.Errorf("Wrong match. in: %d, expect: %d, got: %d", tt.in, tt.expect, got)
		}
	}
}

func Test_List_pageSizeClamped(t *testing.T) {
	fx := newFixture(t)
	fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), "", gomock.Any()).Return(nil, nil)
	if _, err := fx.h.List(context.Background(), 0, "", nil); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_UtteranceList_pageSizeClamped(t *testing.T) {
	fx := newFixture(t)
	fx.db.EXPECT().UtteranceList(gomock.Any(), uint64(100), "", gomock.Any()).Return(nil, nil)
	if _, err := fx.h.UtteranceList(context.Background(), idSession, 1000, ""); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_cleanupLate_retry(t *testing.T) {
	old := lateCleanupBackoff
	lateCleanupBackoff = time.Millisecond
	defer func() { lateCleanupBackoff = old }()

	t.Run("a failed restore is retried until it works", func(t *testing.T) {
		fx := newFixture(t)
		fx.useFakeCache()
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusFailed), nil).Times(2)
		gomock.InOrder(
			fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(errors.New("boom")),
			fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(nil),
			fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idPeerCall, 0.0).Return(nil),
		)

		fx.h.cleanupLate(context.Background(), idSession)
	})

	t.Run("it gives up after the attempts", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusFailed), nil).Times(lateCleanupAttempts)
		fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(errors.New("boom")).Times(lateCleanupAttempts)

		fx.h.cleanupLate(context.Background(), idSession)
	})

	t.Run("a read error is retried too", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, errors.New("db down")).Times(lateCleanupAttempts)

		fx.h.cleanupLate(context.Background(), idSession)
	})
}
