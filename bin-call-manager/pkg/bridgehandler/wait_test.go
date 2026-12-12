package bridgehandler

import (
	"context"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_WaitAsteriskID(t *testing.T) {
	const alias = "conference"
	const realID = "00:11:22:33:44:55"
	endedAt := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

	row := func(asteriskID string) *bridge.Bridge {
		return &bridge.Bridge{AsteriskID: asteriskID, ID: leakBridgeID}
	}

	t.Run("already reported, no wait", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(row(realID), nil)

		start := time.Now()
		res, err := h.WaitAsteriskID(context.Background(), leakBridgeID, alias)
		if err != nil || res == nil || res.AsteriskID != realID {
			t.Fatalf("Wrong match. got: (%v, %v)", res, err)
		}
		if time.Since(start) > defaultDelayTimeout {
			t.Errorf("Wrong match. it waited although the id was reported")
		}
	})

	t.Run("alias twice, then the reported id. reads the database every time", func(t *testing.T) {
		h, m := newCovHandler(t)
		gomock.InOrder(
			m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(row(alias), nil),
			m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(row(alias), nil),
			m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(row(realID), nil),
		)

		res, err := h.WaitAsteriskID(context.Background(), leakBridgeID, alias)
		if err != nil || res == nil || res.AsteriskID != realID {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("ended row fails at once", func(t *testing.T) {
		h, m := newCovHandler(t)
		ended := row(alias)
		ended.TMDelete = &endedAt
		m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(ended, nil)

		start := time.Now()
		if res, err := h.WaitAsteriskID(context.Background(), leakBridgeID, alias); res != nil || err == nil {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
		if time.Since(start) > defaultDelayTimeout {
			t.Errorf("Wrong match. it waited for an ended row")
		}
	})

	t.Run("missing row and read error fail at once", func(t *testing.T) {
		for _, e := range []error{dbhandler.ErrNotFound, errCov} {
			h, m := newCovHandler(t)
			m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(nil, e)

			if res, err := h.WaitAsteriskID(context.Background(), leakBridgeID, alias); res != nil || err == nil {
				t.Errorf("Wrong match. got: (%v, %v)", res, err)
			}
		}
	})

	t.Run("never reported: stops at the bound of the context", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.db.EXPECT().BridgeGetFromDB(gomock.Any(), leakBridgeID).Return(row(alias), nil).MinTimes(1)

		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()

		if res, err := h.WaitAsteriskID(ctx, leakBridgeID, alias); res != nil || err == nil {
			t.Errorf("Wrong match. got: (%v, %v)", res, err)
		}
	})

	t.Run("the bound of the wait itself", func(t *testing.T) {
		if waitAsteriskIDTimeout != 3*time.Second || waitAsteriskIDInterval != 150*time.Millisecond {
			t.Errorf("Wrong match. timeout: %v, interval: %v", waitAsteriskIDTimeout, waitAsteriskIDInterval)
		}
	})
}
