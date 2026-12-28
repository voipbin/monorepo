package confbridgehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// a write that returned an error may still have recorded the bridge. the bridge is discarded only when the database
// says that it is not recorded.
func Test_createConfbridgeBridge_write_error(t *testing.T) {
	errWrite := errors.New("write failed")
	cbID := uuid.FromStringOrNil(waitCBID)
	recorded := func(status confbridge.Status, bridgeID string) *confbridge.Confbridge {
		cb := waitConfbridge()
		cb.Status = status
		cb.BridgeID = bridgeID
		return cb
	}

	tests := []struct {
		name string

		reread    *confbridge.Confbridge
		rereadErr error

		expectDiscard bool
		expectOK      bool
	}{
		{name: "recorded", reread: recorded(confbridge.StatusProgressing, waitBridgeID), expectOK: true},
		{name: "recorded but ending", reread: recorded(confbridge.StatusTerminating, waitBridgeID)},
		{name: "not recorded", reread: recorded(confbridge.StatusProgressing, ""), expectDiscard: true},
		{name: "another bridge is recorded", reread: recorded(confbridge.StatusProgressing, "other"), expectDiscard: true},
		{name: "no row", rereadErr: dbhandler.ErrNotFound, expectDiscard: true},
		{name: "the read fails too", rereadErr: errors.New("read failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newWaitHandler(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			independent := func(c context.Context) {
				if c.Err() != nil {
					t.Errorf("the context depends on the caller. err: %v", c.Err())
				}
				if _, ok := c.Deadline(); !ok {
					t.Errorf("the context has no deadline")
				}
			}

			gomock.InOrder(
				m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).Return(waitConfbridge(), nil),
				m.db.EXPECT().ConfbridgeSetBridgeIDIfOpen(gomock.Any(), cbID, "", waitBridgeID).DoAndReturn(
					func(context.Context, uuid.UUID, string, string) (bool, error) {
						cancel() // the caller gave up while the write ran.
						return false, errWrite
					}),
				m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).DoAndReturn(
					func(c context.Context, _ uuid.UUID) (*confbridge.Confbridge, error) {
						independent(c)
						return tt.reread, tt.rereadErr
					}),
			)
			m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(waitBridgeID))
			m.bridge.EXPECT().Start(gomock.Any(), requesthandler.AsteriskIDConference, waitBridgeID, gomock.Any(), gomock.Any()).
				Return(&bridge.Bridge{AsteriskID: waitRealID, ID: waitBridgeID}, nil)
			if tt.expectDiscard {
				m.bridge.EXPECT().Discard(gomock.Any(), waitBridgeID).DoAndReturn(func(c context.Context, _ string) error {
					independent(c)
					return nil
				})
			}

			res, err := h.createConfbridgeBridge(ctx, cbID, "", time.Now().Add(time.Minute))
			if tt.expectOK {
				if err != nil || res.BridgeID != waitBridgeID {
					t.Errorf("wrong result. res: %v, err: %v", res, err)
				}
				return
			}
			if res != nil || !errors.Is(err, errWrite) {
				t.Errorf("wrong result. expect: (nil, %v), got: (%v, %v)", errWrite, res, err)
			}
		})
	}
}

// the bridge stays recorded when the read after the write fails.
func Test_createConfbridgeBridge_read_after_write_fails(t *testing.T) {
	h, m := newWaitHandler(t)
	cbID := uuid.FromStringOrNil(waitCBID)

	gomock.InOrder(
		m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).Return(waitConfbridge(), nil),
		m.db.EXPECT().ConfbridgeSetBridgeIDIfOpen(gomock.Any(), cbID, "", waitBridgeID).Return(true, nil),
		m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).Return(nil, errors.New("read failed")),
	)
	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(waitBridgeID))
	m.bridge.EXPECT().Start(gomock.Any(), requesthandler.AsteriskIDConference, waitBridgeID, gomock.Any(), gomock.Any()).
		Return(&bridge.Bridge{AsteriskID: waitRealID, ID: waitBridgeID}, nil)

	res, err := h.createConfbridgeBridge(context.Background(), cbID, "", time.Now().Add(time.Minute))
	if err != nil || res.BridgeID != waitBridgeID {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}
}

// a failing check of the recorded bridge ends the join, and nothing is created.
func Test_createConfbridgeBridge_check_error(t *testing.T) {
	h, m := newWaitHandler(t)
	cbID := uuid.FromStringOrNil(waitCBID)
	errCheck := errors.New("check failed")
	cb := waitConfbridge()
	cb.BridgeID = waitBridgeID

	m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).Return(cb, nil)
	m.bridge.EXPECT().IsAlive(gomock.Any(), waitBridgeID).Return(nil, false, errCheck)

	if _, err := h.createConfbridgeBridge(context.Background(), cbID, "", time.Now().Add(time.Minute)); !errors.Is(err, errCheck) {
		t.Errorf("wrong error: %v", err)
	}
}
