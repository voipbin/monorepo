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
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

func (e *joinEnv) get(cbID uuid.UUID) *confbridge.Confbridge {
	e.t.Helper()

	res, err := e.db.ConfbridgeGetFromDB(context.Background(), cbID)
	if err != nil {
		e.t.Fatalf("could not get the confbridge. err: %v", err)
	}
	return res
}

// join runs one join with a new call.
func (e *joinEnv) join(cbID uuid.UUID) error {
	return e.h.Join(context.Background(), cbID, uuid.Must(uuid.NewV4()))
}

// existingBridge records a bridge row as the bridge of the confbridge.
func (e *joinEnv) existingBridge(cbID uuid.UUID) string {
	e.t.Helper()

	id := uuid.Must(uuid.NewV4()).String()
	if err := e.db.BridgeCreate(context.Background(), &bridge.Bridge{ID: id, AsteriskID: "00:00:00:00:00:99", ChannelIDs: []string{}}); err != nil {
		e.t.Fatalf("could not create the bridge. err: %v", err)
	}
	e.setBridge(cbID, id)

	return id
}

func (e *joinEnv) setBridge(cbID uuid.UUID, bridgeID string) {
	e.t.Helper()

	if err := e.db.ConfbridgeUpdate(context.Background(), cbID, map[confbridge.Field]any{confbridge.FieldBridgeID: bridgeID}); err != nil {
		e.t.Fatalf("could not set the bridge. err: %v", err)
	}
}

func (e *joinEnv) waitDeletes(n int) {
	e.t.Helper()

	for i := 0; i < n; i++ {
		select {
		case <-e.deleted:
		case <-time.After(5 * time.Second):
			e.t.Fatalf("expected %d deleted bridges, got %d", n, i)
		}
	}
}

func (e *joinEnv) expectEnded(bridgeID string, ended bool) {
	e.t.Helper()

	br, err := e.db.BridgeGetFromDB(context.Background(), bridgeID)
	if err != nil {
		e.t.Fatalf("could not get the bridge. err: %v", err)
	}
	if (br.TMDelete != nil) != ended {
		e.t.Errorf("wrong bridge row. expect ended: %v, got: %v", ended, br.TMDelete)
	}
}

// joinBoth holds every bridge creation until both joins reached it, then lets them go one after the other.
func (e *joinEnv) joinBoth(cbID uuid.UUID) {
	e.t.Helper()

	arrived := []chan struct{}{make(chan struct{}), make(chan struct{})}
	release := []chan struct{}{make(chan struct{}), make(chan struct{})}
	e.onCreate = func(n int) {
		close(arrived[n-1])
		<-release[n-1]
	}
	done := []chan error{make(chan error, 1), make(chan error, 1)}
	for i := range done {
		i := i
		go func() { done[i] <- e.join(cbID) }()
		select {
		case <-arrived[i]:
		case <-time.After(10 * time.Second):
			e.t.Fatal("the join did not reach the bridge creation")
		}
	}
	for i := range done {
		close(release[i])
		if err := <-done[i]; err != nil {
			e.t.Errorf("join %d failed. err: %v", i, err)
		}
	}
}

// two joins find that the recorded bridge is gone and create a new one.
func Test_Join_concurrent_recreate_gone_bridge(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConference)
	oldID := e.existingBridge(cbID)
	e.astGet = func(id string) error {
		if id == oldID {
			return requesthandler.ErrNotFound
		}
		return nil
	}

	e.joinBoth(cbID)

	if cur := e.get(cbID).BridgeID; cur == oldID {
		t.Errorf("the gone bridge is still recorded")
	}
	e.expectOneBridge(cbID, 2)
	e.expectEnded(oldID, true)
}

func Test_Join_concurrent_push_ring(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	if err := e.db.ConfbridgeSetFlags(context.Background(), cbID, []confbridge.Flag{confbridge.FlagPushRing}); err != nil {
		t.Fatalf("could not set the flags. err: %v", err)
	}
	push := pushringhandler.NewMockPushRingHandler(gomock.NewController(t))
	push.EXPECT().JoinGate(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(2)
	e.h.pushRingHandler = push

	e.joinBoth(cbID)

	e.expectOneBridge(cbID, 2)
}

// a single join sends the same requests to the asterisk as before.
func Test_Join_single_asterisk_requests(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)

	if err := e.join(cbID); err != nil {
		t.Fatalf("join failed. err: %v", err)
	}
	if len(e.created) != 1 || e.gets != 0 || len(e.deleted) != 0 {
		t.Errorf("wrong requests. creates: %d, gets: %d, deletes: %d", len(e.created), e.gets, len(e.deleted))
	}
}

// a lookup error of the asterisk that is not "not found" keeps the recorded bridge.
func Test_Join_recorded_bridge_lookup_error(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)

	var winner string
	e.astGet = func(string) error { return errors.New("timeout") }
	e.onCallGet = func(uuid.UUID) { winner = e.existingBridge(cbID) }

	if err := e.join(cbID); err != nil {
		t.Fatalf("join failed. err: %v", err)
	}
	if len(e.created) != 0 || len(e.dials) != 1 || dialedBridge(e.dials[0]) != winner {
		t.Errorf("wrong join. winner: %s, created: %v, dials: %v", winner, e.created, e.dials)
	}
	e.expectEnded(winner, false)
}

// a recorded bridge that is gone by the time the join reads it is replaced.
func Test_Join_recorded_bridge_gone(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)

	var winner string
	e.astGet = func(string) error { return requesthandler.ErrNotFound }
	e.onCallGet = func(uuid.UUID) { winner = e.existingBridge(cbID) }

	if err := e.join(cbID); err != nil {
		t.Fatalf("join failed. err: %v", err)
	}
	if e.get(cbID).BridgeID == winner || len(e.created) != 1 {
		t.Errorf("the gone bridge was not replaced. created: %v", e.created)
	}
	e.expectOneBridge(cbID, 1)
}

// every bridge is taken over by another, vanished one. the join gives up after a fixed number of creations.
func Test_Join_attempts_exhausted(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	e.onCreate = func(int) { e.setBridge(cbID, uuid.Must(uuid.NewV4()).String()) }

	if err := e.join(cbID); err == nil {
		t.Fatal("expected an error")
	}
	if len(e.created) != joinBridgeMaxCreate || len(e.dials) != 0 {
		t.Errorf("wrong attempts. created: %v, dials: %v", e.created, e.dials)
	}
	e.waitDeletes(joinBridgeMaxCreate)
	for _, id := range e.created {
		e.expectEnded(id, true)
	}
}

// no attempt starts after the deadline.
func Test_createConfbridgeBridge_deadline(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	e.onCreate = func(int) { e.setBridge(cbID, uuid.Must(uuid.NewV4()).String()) }

	_, err := e.h.createConfbridgeBridge(context.Background(), cbID, "", time.Now().Add(-time.Second))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("wrong error. expect: deadline exceeded, got: %v", err)
	}
	if len(e.created) != 1 {
		t.Errorf("wrong attempts. created: %v", e.created)
	}
	e.waitDeletes(1)
}

// a confbridge that ends takes no new bridge and the created one does not stay.
func Test_Join_ending_confbridge(t *testing.T) {
	tests := []struct {
		name string
		end  func(e *joinEnv, cbID uuid.UUID)
	}{
		{"terminating runs before the record", func(e *joinEnv, cbID uuid.UUID) {
			if _, err := e.h.Terminating(context.Background(), cbID); err != nil {
				e.t.Errorf("could not terminate. err: %v", err)
			}
		}},
		{"terminating status", func(e *joinEnv, cbID uuid.UUID) {
			_ = e.db.ConfbridgeSetStatus(context.Background(), cbID, confbridge.StatusTerminating)
		}},
		{"deleted", func(e *joinEnv, cbID uuid.UUID) {
			_ = e.db.ConfbridgeDelete(context.Background(), cbID)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newJoinEnv(t)
			cbID := e.newConfbridge(confbridge.TypeConnect)
			e.onCreate = func(int) { tt.end(e, cbID) }

			if err := e.join(cbID); err == nil {
				t.Fatal("expected an error")
			}
			if len(e.created) != 1 || len(e.dials) != 0 || e.get(cbID).BridgeID != "" {
				t.Errorf("wrong result. created: %v, dials: %v, recorded: %s", e.created, e.dials, e.get(cbID).BridgeID)
			}
			e.waitDeletes(1)
			e.expectEnded(e.created[0], true)

			// a later join creates nothing.
			if err := e.join(cbID); err == nil || len(e.created) != 1 {
				t.Errorf("a bridge was created for an ending confbridge. err: %v, created: %v", err, e.created)
			}
		})
	}
}

// old rows have no status or no bridge id value. they take a bridge.
func Test_Join_old_rows(t *testing.T) {
	for _, status := range []any{nil, ""} {
		e := newJoinEnv(t)
		cbID := e.newConfbridge(confbridge.TypeConference)
		if err := e.db.ConfbridgeUpdate(context.Background(), cbID, map[confbridge.Field]any{
			confbridge.FieldStatus:   status,
			confbridge.FieldBridgeID: nil,
		}); err != nil {
			t.Fatalf("could not update. err: %v", err)
		}

		if err := e.join(cbID); err != nil {
			t.Fatalf("join failed. status: %v, err: %v", status, err)
		}
		e.expectOneBridge(cbID, 1)
	}
}

// a failing delete of the lost bridge does not fail the join.
func Test_Join_discard_failure(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	e.astDelete = func(string) error { return errors.New("delete failed") }

	e.joinBoth(cbID)

	e.expectOneBridge(cbID, 2)
}

// the destroy event of a bridge that is not recorded does not end a terminating confbridge.
func Test_ARIBridgeDestroyed_other_bridge(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	winner := e.existingBridge(cbID)
	if err := e.db.ConfbridgeSetStatus(context.Background(), cbID, confbridge.StatusTerminating); err != nil {
		t.Fatalf("could not set the status. err: %v", err)
	}
	destroyed := &bridge.Bridge{ID: uuid.Must(uuid.NewV4()).String(), ReferenceType: bridge.ReferenceTypeConfbridge, ReferenceID: cbID}

	if err := e.h.ARIBridgeDestroyed(context.Background(), destroyed); err != nil {
		t.Fatalf("wrong error. err: %v", err)
	}
	if got := e.get(cbID).Status; got != confbridge.StatusTerminating {
		t.Errorf("the other bridge ended the confbridge. status: %s", got)
	}

	destroyed.ID = winner
	if err := e.h.ARIBridgeDestroyed(context.Background(), destroyed); err != nil {
		t.Fatalf("wrong error. err: %v", err)
	}
	if got := e.get(cbID).Status; got != confbridge.StatusTerminated {
		t.Errorf("the recorded bridge did not end the confbridge. status: %s", got)
	}

	if err := e.h.ARIBridgeDestroyed(context.Background(), &bridge.Bridge{ID: winner, ReferenceType: bridge.ReferenceTypeConfbridge, ReferenceID: uuid.Must(uuid.NewV4())}); err == nil {
		t.Error("expected an error for a missing confbridge")
	}
}

// a stale cache does not decide which bridge is used.
func Test_stale_confbridge_cache(t *testing.T) {
	newStale := func(t *testing.T) (*joinEnv, uuid.UUID, string) {
		e := newJoinEnv(t)
		cbID := e.newConfbridge(confbridge.TypeConference)
		stale := *e.get(cbID)
		winner := e.existingBridge(cbID)
		e.staleConfbridge(stale)
		return e, cbID, winner
	}

	t.Run("join", func(t *testing.T) {
		e, cbID, winner := newStale(t)
		if err := e.join(cbID); err != nil {
			t.Fatalf("join failed. err: %v", err)
		}
		if len(e.created) != 0 || dialedBridge(e.dials[0]) != winner {
			t.Errorf("wrong bridge. created: %v, dials: %v", e.created, e.dials)
		}
	})

	t.Run("join channel arrives", func(t *testing.T) {
		e, cbID, winner := newStale(t)
		cn := &channel.Channel{ID: "ch-1", StasisData: map[channel.StasisDataType]string{
			channel.StasisDataTypeConfbridgeID: cbID.String(),
			channel.StasisDataTypeCallID:       uuid.Must(uuid.NewV4()).String(),
		}}
		if err := e.h.StartContextIncoming(context.Background(), cn); err != nil {
			t.Fatalf("wrong error. err: %v", err)
		}
		if len(e.joined) != 1 || e.joined[0] != winner {
			t.Errorf("wrong bridge. joined: %v", e.joined)
		}
	})

	// the cache turns stale after the status write, which refreshes it. only the read after the write sees the bridge.
	t.Run("terminating destroys the recorded bridge", func(t *testing.T) {
		e, cbID, winner := newStale(t)
		stale := *e.get(cbID)
		stale.BridgeID = ""
		stale.Status = confbridge.StatusTerminating
		e.h.db = &hookedDB{DBHandler: e.db, afterSetStatus: func() { e.staleConfbridge(stale) }}

		if _, err := e.h.Terminating(context.Background(), cbID); err != nil {
			t.Fatalf("wrong error. err: %v", err)
		}
		select {
		case got := <-e.deleted:
			if got != winner {
				t.Errorf("wrong bridge deleted. expect: %s, got: %s", winner, got)
			}
		default:
			t.Error("the recorded bridge was not deleted")
		}
	})

	t.Run("terminate reads the status", func(t *testing.T) {
		e, cbID, _ := newStale(t)
		stale := *e.get(cbID)
		if err := e.db.ConfbridgeSetStatus(context.Background(), cbID, confbridge.StatusTerminating); err != nil {
			t.Fatalf("could not set the status. err: %v", err)
		}
		e.staleConfbridge(stale)
		if err := e.h.Terminate(context.Background(), cbID); err != nil {
			t.Fatalf("wrong error. err: %v", err)
		}
		if got := e.get(cbID).Status; got != confbridge.StatusTerminated {
			t.Errorf("wrong status: %s", got)
		}
	})
}

// hookedDB runs a hook right after a write of the database, between two steps of a handler.
type hookedDB struct {
	dbhandler.DBHandler

	afterSetStatus func()
	afterRecord    func()
}

func (d *hookedDB) ConfbridgeSetStatus(ctx context.Context, id uuid.UUID, status confbridge.Status) error {
	err := d.DBHandler.ConfbridgeSetStatus(ctx, id, status)
	if d.afterSetStatus != nil {
		d.afterSetStatus()
	}
	return err
}

func (d *hookedDB) ConfbridgeSetBridgeIDIfOpen(ctx context.Context, id uuid.UUID, expect string, bridgeID string) (bool, error) {
	res, err := d.DBHandler.ConfbridgeSetBridgeIDIfOpen(ctx, id, expect, bridgeID)
	if d.afterRecord != nil {
		d.afterRecord()
	}
	return res, err
}

// a confbridge that starts ending right after the record fails the join. the ending side destroys the recorded bridge.
func Test_Join_ending_after_record(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)
	e.h.db = &hookedDB{DBHandler: e.db, afterRecord: func() {
		_ = e.db.ConfbridgeSetStatus(context.Background(), cbID, confbridge.StatusTerminating)
	}}

	if err := e.join(cbID); err == nil {
		t.Fatal("expected an error")
	}
	if len(e.dials) != 0 || len(e.deleted) != 0 || e.get(cbID).BridgeID != e.created[0] {
		t.Errorf("wrong result. dials: %v, deletes: %d, recorded: %s", e.dials, len(e.deleted), e.get(cbID).BridgeID)
	}
}

// a cached bridge row that still holds the routing alias does not make the dial address or the liveness check.
func Test_stale_bridge_cache(t *testing.T) {
	e := newJoinEnv(t)
	cbID := e.newConfbridge(confbridge.TypeConnect)

	e.onCallGet = func(uuid.UUID) {
		winner := e.existingBridge(cbID)
		e.staleBridge(bridge.Bridge{ID: winner, AsteriskID: requesthandler.AsteriskIDConference})
	}

	if err := e.join(cbID); err != nil {
		t.Fatalf("join failed. err: %v", err)
	}
	if len(e.dials) != 1 || e.dials[0] != "PJSIP/conf-join/sip:"+e.get(cbID).BridgeID+"@address-00:00:00:00:00:99:5060" {
		t.Errorf("wrong dial: %v", e.dials)
	}
}
