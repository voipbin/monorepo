package datagate

import (
	"context"
	"errors"
	"testing"
	"time"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

// Test_Ready: a closed gate reads the marker on every call, so it opens as soon as any instance copied the
// data, and then stays open without reading.
func Test_Ready(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	db := dbhandler.NewMockDBHandler(mc)
	gomock.InOrder(
		db.EXPECT().DataImportDone(gomock.Any()).Return(false, nil),
		db.EXPECT().DataImportDone(gomock.Any()).Return(true, errors.New("could not read")),
		db.EXPECT().DataImportDone(gomock.Any()).Return(true, nil),
	)

	g := NewGate(db)
	ctx := context.Background()
	for i, expect := range []bool{false, false, true, true} {
		if got := g.Ready(ctx); got != expect {
			t.Errorf("Wrong match. call: %d, expect: %t, got: %t", i, expect, got)
		}
	}
}

func Test_Run(t *testing.T) {
	for _, copied := range []bool{true, false} {
		mc := gomock.NewController(t)

		db := dbhandler.NewMockDBHandler(mc)
		gomock.InOrder(
			db.EXPECT().DataImport(gomock.Any()).Return(nil, dbhandler.ErrDataImportSourceNotReady),
			db.EXPECT().DataImport(gomock.Any()).Return(nil, errors.New("deadlock")),
			db.EXPECT().DataImport(gomock.Any()).Return(&dbhandler.DataImportResult{Copied: copied}, nil),
		)

		g := NewGate(db)
		got, err := g.Run(context.Background(), time.Millisecond)
		if err != nil || got != copied {
			t.Errorf("Wrong match. expect: %t, got: %t, err: %v", copied, got, err)
		}
		// no DataImportDone expectation: the gate is open without reading
		if !g.Ready(context.Background()) {
			t.Errorf("Wrong match. the gate is closed")
		}
		mc.Finish()
	}
}

func Test_Run_stops(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	db := dbhandler.NewMockDBHandler(mc)
	db.EXPECT().DataImport(gomock.Any()).Return(nil, dbhandler.ErrDataImportSourceNotReady).AnyTimes()
	db.EXPECT().DataImportDone(gomock.Any()).Return(false, nil)

	g := NewGate(db)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	if _, err := g.Run(ctx, time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Wrong match. expect: deadline, got: %v", err)
	}
	if g.Ready(context.Background()) {
		t.Errorf("Wrong match. the gate is open without the copy")
	}
}
