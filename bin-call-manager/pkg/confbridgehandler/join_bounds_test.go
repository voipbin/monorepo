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

// the join returns while the removal of the lost bridge is still running.
func Test_Join_does_not_wait_for_discard(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	release := make(chan struct{})
	finished := make(chan struct{})
	e.astDelete = func(string) error {
		<-release
		close(finished)
		return nil
	}

	joined := make(chan struct{})
	go func() {
		defer close(joined)
		e.joinBoth(cbID)
	}()
	select {
	case <-joined:
	case <-time.After(2 * time.Second):
		t.Error("the join waited for the removal of the lost bridge")
	}
	close(release)
	<-joined
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the lost bridge was not deleted")
	}
}

// failingDB fails the reads of the confbridge from the database.
type failingDB struct {
	dbhandler.DBHandler
}

func (d *failingDB) ConfbridgeGetFromDB(context.Context, uuid.UUID) (*confbridge.Confbridge, error) {
	return nil, errors.New("read failed")
}

// the status is written already, so a failed read after it still destroys the bridge of the cached confbridge.
func Test_Terminating_read_failed(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConference)
	winner := e.existingBridge(cbID)
	e.h.db = &failingDB{DBHandler: e.db}

	if _, err := e.h.Terminating(context.Background(), cbID); err != nil {
		t.Fatalf("wrong error. err: %v", err)
	}
	select {
	case got := <-e.deleted:
		if got != winner {
			t.Errorf("wrong bridge deleted. expect: %s, got: %s", winner, got)
		}
	default:
		t.Error("the bridge was not destroyed")
	}
}

// a caller that gives up right after the record still gets the recorded confbridge of the database.
func Test_createConfbridgeBridge_cancelled_after_record(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.h.db = &hookedDB{DBHandler: e.db, afterRecord: cancel}

	res, err := e.h.createConfbridgeBridge(ctx, cbID, "", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("wrong error. err: %v", err)
	}
	// TMUpdate is set only in the row of the database, not in the value read before the write.
	if res.BridgeID != e.created[0] || res.TMUpdate == nil {
		t.Errorf("wrong confbridge. res: %v", res)
	}
}

// everything that is added for a join that overlaps runs with the deadline. the first attempt keeps the context of the
// caller.
func Test_createConfbridgeBridge_contexts(t *testing.T) {
	h, m := newWaitHandler(t)
	ctx := context.Background()
	cbID := uuid.FromStringOrNil(waitCBID)
	deadline := time.Now().Add(time.Minute)

	expectDeadline := func(c context.Context, expect bool) {
		got, ok := c.Deadline()
		if ok != expect || (expect && !got.Equal(deadline)) {
			t.Errorf("wrong deadline. expect: %v, got: %v (%v)", expect, got, ok)
		}
	}
	read := func(expect bool, bridgeID string) *gomock.Call {
		return m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).DoAndReturn(
			func(c context.Context, _ uuid.UUID) (*confbridge.Confbridge, error) {
				expectDeadline(c, expect)
				cb := waitConfbridge()
				cb.BridgeID = bridgeID
				return cb, nil
			})
	}
	start := func(expect bool) *gomock.Call {
		return m.bridge.EXPECT().Start(gomock.Any(), requesthandler.AsteriskIDConference, waitBridgeID, gomock.Any(), gomock.Any()).DoAndReturn(
			func(c context.Context, _, _, _ string, _ []bridge.Type) (*bridge.Bridge, error) {
				expectDeadline(c, expect)
				return &bridge.Bridge{AsteriskID: waitRealID, ID: waitBridgeID}, nil
			})
	}
	record := func(expect bool, recorded bool) *gomock.Call {
		return m.db.EXPECT().ConfbridgeSetBridgeIDIfOpen(gomock.Any(), cbID, gomock.Any(), waitBridgeID).DoAndReturn(
			func(c context.Context, _ uuid.UUID, _, _ string) (bool, error) {
				expectDeadline(c, expect)
				return recorded, nil
			})
	}

	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(waitBridgeID)).Times(2)
	discarded := make(chan struct{})
	m.bridge.EXPECT().Discard(gomock.Any(), waitBridgeID).DoAndReturn(func(context.Context, string) error {
		close(discarded)
		return nil
	})
	gomock.InOrder(
		read(false, ""),
		start(false),
		record(false, false),
		// the second attempt: another bridge was recorded and is gone.
		read(true, "gone"),
		m.bridge.EXPECT().IsAlive(gomock.Any(), "gone").DoAndReturn(func(c context.Context, _ string) (*bridge.Bridge, bool, error) {
			expectDeadline(c, true)
			return nil, false, nil
		}),
		start(true),
		record(true, true),
		m.db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), cbID).Return(waitConfbridge(), nil),
	)

	if _, err := h.createConfbridgeBridge(ctx, cbID, "", deadline); err != nil {
		t.Errorf("wrong error. err: %v", err)
	}
	select {
	case <-discarded:
	case <-time.After(5 * time.Second):
		t.Fatal("the lost bridge was not discarded")
	}
}
