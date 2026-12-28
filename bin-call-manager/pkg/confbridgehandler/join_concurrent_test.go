package confbridgehandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// joinEnv runs Join against the real database and bridge handlers, so that the order of overlapping joins decides the
// result. Only the Asterisk, the other services and the cache are replaced.
type joinEnv struct {
	t  *testing.T
	h  *confbridgeHandler
	db dbhandler.DBHandler

	req *requesthandler.MockRequestHandler

	mu      sync.Mutex
	created []string // bridge ids the asterisk was asked to create
	dials   []string // dial destinations of the join channels

	deleted chan string

	// onCreate runs after the asterisk has reported the bridge. onCallGet runs when Join reads its call.
	onCreate  func(n int)
	onCallGet func(callID uuid.UUID)

	// the answers of the asterisk to the bridge lookup and delete. nil means success.
	astGet    func(bridgeID string) error
	astDelete func(bridgeID string) error
	gets      int
	joined    []string // bridge ids the channels were added to

	// the cache entries, so that a test can leave a stale one behind.
	staleConfbridge func(cb confbridge.Confbridge)
	staleBridge     func(br bridge.Bridge)
}

func newJoinEnv(t *testing.T) *joinEnv {
	t.Helper()

	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, name := range []string{"table_bridges.sql", "table_confbridges.sql"} {
		query, errRead := os.ReadFile("../../scripts/database_scripts_test/" + name)
		if errRead != nil {
			t.Fatalf("could not read the schema. err: %v", errRead)
		}
		if _, errExec := sqlDB.Exec(string(query)); errExec != nil {
			t.Fatalf("could not create the table. err: %v", errExec)
		}
	}

	mc := gomock.NewController(t)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockChannel := channelhandler.NewMockChannelHandler(mc)

	var cacheMu sync.Mutex
	bridges := map[string]bridge.Bridge{}
	confbridges := map[uuid.UUID]confbridge.Confbridge{}
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, b *bridge.Bridge) error {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		bridges[b.ID] = *b
		return nil
	}).AnyTimes()
	mockCache.EXPECT().BridgeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id string) (*bridge.Bridge, error) {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		b, ok := bridges[id]
		if !ok {
			return nil, errors.New("cache miss")
		}
		return &b, nil
	}).AnyTimes()
	mockCache.EXPECT().ConfbridgeSet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, cb *confbridge.Confbridge) error {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		confbridges[cb.ID] = *cb
		return nil
	}).AnyTimes()
	mockCache.EXPECT().ConfbridgeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*confbridge.Confbridge, error) {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		cb, ok := confbridges[id]
		if !ok {
			return nil, errors.New("cache miss")
		}
		return &cb, nil
	}).AnyTimes()
	mockCache.EXPECT().AsteriskAddressInternalGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id string) (string, error) {
		return "address-" + id, nil
	}).AnyTimes()

	db := dbhandler.NewHandler(sqlDB, mockCache)
	e := &joinEnv{
		t:       t,
		db:      db,
		req:     mockReq,
		deleted: make(chan string, 16),
	}
	e.staleConfbridge = func(cb confbridge.Confbridge) {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		confbridges[cb.ID] = cb
	}
	e.staleBridge = func(br bridge.Bridge) {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		bridges[br.ID] = br
	}
	mockNotify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	mockReq.EXPECT().AstBridgeAddChannel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, bridgeID string, _ string, _ string, _ bool, _ bool) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.joined = append(e.joined, bridgeID)
			return nil
		}).AnyTimes()
	e.h = &confbridgeHandler{
		utilHandler:    utilhandler.NewUtilHandler(),
		reqHandler:     mockReq,
		notifyHandler:  mockNotify,
		db:             db,
		cache:          mockCache,
		channelHandler: mockChannel,
		bridgeHandler:  bridgehandler.NewBridgeHandler(mockReq, mockNotify, db),
	}

	mockReq.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*call.Call, error) {
		if e.onCallGet != nil {
			e.onCallGet(id)
		}
		return &call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: id.String(), BridgeID: id.String()}, nil
	}).AnyTimes()
	mockReq.EXPECT().AstBridgeCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ string, id string, _ string, _ []bridge.Type) error {
			e.mu.Lock()
			e.created = append(e.created, id)
			n := len(e.created)
			e.mu.Unlock()

			// the BridgeCreated event: the row gets the real asterisk id.
			asteriskID := fmt.Sprintf("00:00:00:00:00:%02d", n)
			if _, errUpdate := db.BridgeUpdateReported(ctx, id, asteriskID, bridge.TypeMixing, "", "", "", "", ""); errUpdate != nil {
				return errUpdate
			}
			if e.onCreate != nil {
				e.onCreate(n)
			}
			return nil
		}).AnyTimes()
	mockReq.EXPECT().AstBridgeGet(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, id string) (*bridge.Bridge, error) {
			e.mu.Lock()
			e.gets++
			e.mu.Unlock()
			if e.astGet != nil {
				return nil, e.astGet(id)
			}
			return nil, nil
		}).AnyTimes()
	mockReq.EXPECT().AstBridgeDelete(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, id string) error {
		e.deleted <- id
		if e.astDelete != nil {
			return e.astDelete(id)
		}
		return nil
	}).AnyTimes()
	mockChannel.EXPECT().StartChannelWithBaseChannel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ string, _ string, dial string, _ string, _ string, _ string, _ map[string]string) (*channel.Channel, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.dials = append(e.dials, dial)
			return &channel.Channel{}, nil
		}).AnyTimes()

	return e
}

func (e *joinEnv) newConfbridge(t confbridge.Type) uuid.UUID {
	e.t.Helper()

	id := uuid.Must(uuid.NewV4())
	if err := e.db.ConfbridgeCreate(context.Background(), &confbridge.Confbridge{
		Identity: commonidentity.Identity{ID: id},
		Type:     t,
		Status:   confbridge.StatusProgressing,
	}); err != nil {
		e.t.Fatalf("could not create the confbridge. err: %v", err)
	}

	return id
}

// dialedBridge returns the bridge id of a dial destination.
func dialedBridge(dial string) string {
	res, _, _ := strings.Cut(strings.TrimPrefix(dial, "PJSIP/conf-join/sip:"), "@")
	return res
}

// expectOneBridge checks that every join dialed the bridge of the confbridge and that every other created bridge was
// ended and deleted.
func (e *joinEnv) expectOneBridge(cbID uuid.UUID, joins int) {
	e.t.Helper()

	e.mu.Lock()
	defer e.mu.Unlock()

	if len(e.dials) != joins {
		e.t.Fatalf("wrong number of dials. expect: %d, got: %v", joins, e.dials)
	}
	cb, err := e.db.ConfbridgeGet(context.Background(), cbID)
	if err != nil {
		e.t.Fatalf("could not get the confbridge. err: %v", err)
	}
	for _, dial := range e.dials {
		if dialedBridge(dial) != cb.BridgeID {
			e.t.Errorf("a join dialed another bridge. recorded: %s, dials: %v", cb.BridgeID, e.dials)
			return
		}
	}

	for _, id := range e.created {
		if id == cb.BridgeID {
			continue
		}
		select {
		case got := <-e.deleted:
			if got == cb.BridgeID {
				e.t.Errorf("the recorded bridge was deleted. bridge_id: %s", got)
			}
		case <-time.After(5 * time.Second):
			e.t.Errorf("the other bridge was not deleted. bridge_id: %s", id)
		}
		br, errGet := e.db.BridgeGetFromDB(context.Background(), id)
		if errGet != nil || br.TMDelete == nil {
			e.t.Errorf("the other bridge row was not ended. bridge_id: %s, err: %v", id, errGet)
		}
	}
}

// both joins judge "no bridge" before either of them records one.
func Test_Join_concurrent_both_create(t *testing.T) {
	for _, cbType := range []confbridge.Type{confbridge.TypeConnect, confbridge.TypeConference} {
		t.Run(string(cbType), func(t *testing.T) {
			e := newJoinEnv(t)
			cbID := e.newConfbridge(cbType)

			arrived := []chan struct{}{make(chan struct{}), make(chan struct{})}
			release := []chan struct{}{make(chan struct{}), make(chan struct{})}
			e.onCreate = func(n int) {
				close(arrived[n-1])
				<-release[n-1]
			}

			done := []chan error{make(chan error, 1), make(chan error, 1)}
			wait := func(c chan struct{}) {
				select {
				case <-c:
				case <-time.After(10 * time.Second):
					t.Fatal("the join did not reach the bridge creation")
				}
			}
			for i := range done {
				i := i
				go func() { done[i] <- e.h.Join(context.Background(), cbID, uuid.Must(uuid.NewV4())) }()
				wait(arrived[i])
			}
			for i := range done {
				close(release[i])
				if err := <-done[i]; err != nil {
					t.Errorf("join %d failed. err: %v", i, err)
				}
			}

			e.expectOneBridge(cbID, 2)
		})
	}
}

// the other join records its bridge after this join judged "no bridge" and before this join creates one.
func Test_Join_concurrent_recorded_before_create(t *testing.T) {
	for _, cbType := range []confbridge.Type{confbridge.TypeConnect, confbridge.TypeConference} {
		t.Run(string(cbType), func(t *testing.T) {
			e := newJoinEnv(t)
			cbID := e.newConfbridge(cbType)

			callA, callB := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
			e.onCallGet = func(id uuid.UUID) {
				if id != callA {
					return
				}
				if err := e.h.Join(context.Background(), cbID, callB); err != nil {
					t.Errorf("the other join failed. err: %v", err)
				}
			}

			if err := e.h.Join(context.Background(), cbID, callA); err != nil {
				t.Errorf("join failed. err: %v", err)
			}

			e.expectOneBridge(cbID, 2)
		})
	}
}
