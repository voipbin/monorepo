package confbridgehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

const (
	waitCBID     = "6b8a7c10-0001-11f0-8000-000000000001"
	waitBridgeID = "6b8a7c10-0001-11f0-8000-000000000002"
	waitRealID   = "00:11:22:33:44:55"
)

type waitMocks struct {
	util   *utilhandler.MockUtilHandler
	req    *requesthandler.MockRequestHandler
	db     *dbhandler.MockDBHandler
	cache  *cachehandler.MockCacheHandler
	bridge *bridgehandler.MockBridgeHandler
}

func newWaitHandler(t *testing.T) (*confbridgeHandler, *waitMocks) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	m := &waitMocks{
		util:   utilhandler.NewMockUtilHandler(mc),
		req:    requesthandler.NewMockRequestHandler(mc),
		db:     dbhandler.NewMockDBHandler(mc),
		cache:  cachehandler.NewMockCacheHandler(mc),
		bridge: bridgehandler.NewMockBridgeHandler(mc),
	}
	h := &confbridgeHandler{utilHandler: m.util, reqHandler: m.req, db: m.db, cache: m.cache, bridgeHandler: m.bridge}

	return h, m
}

func waitConfbridge() *confbridge.Confbridge {
	return &confbridge.Confbridge{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil(waitCBID)},
		Type:     confbridge.TypeConference,
	}
}

// the row that Start returns holds the routing alias, because the confbridge path does not know the asterisk that
// serves the bridge until the BridgeCreated event is handled.
func Test_createConfbridgeBridge_waits_for_real_asterisk_id(t *testing.T) {
	h, m := newWaitHandler(t)
	ctx := context.Background()
	cb := waitConfbridge()
	aliasRow := &bridge.Bridge{AsteriskID: requesthandler.AsteriskIDConference, ID: waitBridgeID}
	realRow := &bridge.Bridge{AsteriskID: waitRealID, ID: waitBridgeID}

	m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cb.ID).Return(cb, nil).Times(2)
	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(waitBridgeID))
	gomock.InOrder(
		m.bridge.EXPECT().Start(ctx, requesthandler.AsteriskIDConference, waitBridgeID, gomock.Any(), gomock.Any()).Return(aliasRow, nil),
		m.bridge.EXPECT().WaitAsteriskID(ctx, waitBridgeID, requesthandler.AsteriskIDConference).Return(realRow, nil),
		// the confbridge publishes the bridge id only after the real asterisk id is known.
		m.db.EXPECT().ConfbridgeSetBridgeIDIfOpen(ctx, cb.ID, "", waitBridgeID).Return(true, nil),
	)

	if _, err := h.createConfbridgeBridge(ctx, cb.ID, "", time.Now().Add(time.Minute)); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_createConfbridgeBridge_real_id_no_wait(t *testing.T) {
	h, m := newWaitHandler(t)
	ctx := context.Background()
	cb := waitConfbridge()
	realRow := &bridge.Bridge{AsteriskID: waitRealID, ID: waitBridgeID}

	m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cb.ID).Return(cb, nil).Times(2)
	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(waitBridgeID))
	m.bridge.EXPECT().Start(ctx, requesthandler.AsteriskIDConference, waitBridgeID, gomock.Any(), gomock.Any()).Return(realRow, nil)
	m.db.EXPECT().ConfbridgeSetBridgeIDIfOpen(ctx, cb.ID, "", waitBridgeID).Return(true, nil)

	if _, err := h.createConfbridgeBridge(ctx, cb.ID, "", time.Now().Add(time.Minute)); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_createConfbridgeBridge_wait_timeout_destroys(t *testing.T) {
	errWait := errors.New("wait failed")

	// the caller context is cancelled already (the wait ended because of it). the destroy must still run.
	h, m := newWaitHandler(t)
	ctx, cancel := context.WithCancel(context.Background())
	cb := waitConfbridge()
	aliasRow := &bridge.Bridge{AsteriskID: requesthandler.AsteriskIDConference, ID: waitBridgeID}

	m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cb.ID).Return(cb, nil)
	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(waitBridgeID))
	m.bridge.EXPECT().Start(gomock.Any(), requesthandler.AsteriskIDConference, waitBridgeID, gomock.Any(), gomock.Any()).Return(aliasRow, nil)
	m.bridge.EXPECT().WaitAsteriskID(gomock.Any(), waitBridgeID, requesthandler.AsteriskIDConference).DoAndReturn(
		func(_ context.Context, _, _ string) (*bridge.Bridge, error) {
			cancel()
			return nil, errWait
		})
	m.bridge.EXPECT().Destroy(gomock.Any(), waitBridgeID).DoAndReturn(func(c context.Context, _ string) error {
		if c.Err() != nil {
			t.Errorf("Wrong match. the destroy context is cancelled: %v", c.Err())
		}
		if _, ok := c.Deadline(); !ok {
			t.Errorf("Wrong match. the destroy has no deadline")
		}
		return nil
	})
	// no ConfbridgeSetBridgeIDIfOpen: the confbridge never learns the bridge.

	res, err := h.createConfbridgeBridge(ctx, cb.ID, "", time.Now().Add(time.Minute))
	if res != nil || !errors.Is(err, errWait) {
		t.Errorf("Wrong match. expect: (nil, %v), got: (%v, %v)", errWait, res, err)
	}
}
