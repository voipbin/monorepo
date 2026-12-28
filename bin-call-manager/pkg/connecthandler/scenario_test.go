package connecthandler_test

// The scenario tests run the real call, groupcall, confbridge, channel and connect handlers on a real database
// (sqlite) and a real cache (miniredis). Only the remote services are mocked. The test decides the order of the events:
// every background step is awaited through a signal, never through a delay.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmflow "monorepo/bin-flow-manager/models/flow"
	rmastcontact "monorepo/bin-registrar-manager/models/astcontact"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/recordinghandler"
)

const awaitLimit = 10 * time.Second // only guards a broken test against hanging

type hangupRequest struct {
	channelID string
	cause     ari.ChannelCause
}

type world struct {
	t   *testing.T
	ctx context.Context

	customerID uuid.UUID

	db    dbhandler.DBHandler
	cache cachehandler.CacheHandler

	callH    callhandler.CallHandler
	gcH      groupcallhandler.GroupcallHandler
	confbH   confbridgehandler.ConfbridgeHandler
	channelH channelhandler.ChannelHandler

	connect connectWiring
	req     *requesthandler.MockRequestHandler

	mu       sync.Mutex
	flows    map[uuid.UUID]*fmflow.Flow
	contacts map[string]int // extension name -> number of registered contacts
	agents   map[uuid.UUID]*amagent.Agent
	hangups  []hangupRequest

	created chan uuid.UUID // a leg call was created
	handled chan struct{}  // a groupcall counter request was handled
}

func newWorld(t *testing.T) *world {
	t.Helper()
	mc := gomock.NewController(t)

	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, table := range []string{"calls", "channels", "confbridges", "groupcalls", "bridges"} {
		schema, errRead := os.ReadFile("../../scripts/database_scripts_test/table_" + table + ".sql")
		if errRead != nil {
			t.Fatalf("could not read the schema. err: %v", errRead)
		}
		if _, errExec := sqlDB.Exec(string(schema)); errExec != nil {
			t.Fatalf("could not create the schema. table: %s, err: %v", table, errExec)
		}
	}

	w := &world{
		t:          t,
		ctx:        context.Background(),
		customerID: uuid.Must(uuid.NewV4()),
		flows:      map[uuid.UUID]*fmflow.Flow{},
		contacts:   map[string]int{},
		agents:     map[uuid.UUID]*amagent.Agent{},
		created:    make(chan uuid.UUID, 100),
		handled:    make(chan struct{}, 100),
	}
	w.cache = cachehandler.NewHandler(miniredis.RunT(t).Addr(), "", 0)
	if errConnect := w.cache.Connect(); errConnect != nil {
		t.Fatalf("could not connect the cache. err: %v", errConnect)
	}
	w.db = dbhandler.NewHandler(sqlDB, w.cache)

	req := requesthandler.NewMockRequestHandler(mc)
	notify := notifyhandler.NewMockNotifyHandler(mc)
	notify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	bridgeH := bridgehandler.NewMockBridgeHandler(mc)
	bridgeH.EXPECT().Destroy(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	recordingH := recordinghandler.NewMockRecordingHandler(mc)
	externalH := externalmediahandler.NewMockExternalMediaHandler(mc)

	w.req = req
	w.expectRemote(req)

	w.channelH = channelhandler.NewChannelHandler(req, notify, w.db, w.cache)
	w.confbH = confbridgehandler.NewConfbridgeHandler(req, notify, w.db, w.cache, w.channelH, bridgeH, recordingH, externalH, nil)
	w.gcH = groupcallhandler.NewGroupcallHandler(req, notify, w.db)
	w.callH = callhandler.NewCallHandler(req, notify, w.db, w.confbH, w.channelH, bridgeH, recordingH, externalH, w.gcH, nil, nil, nil)
	w.connect = wireConnect(w, req)

	t.Cleanup(w.wait)

	return w
}

func (w *world) expectRemote(req *requesthandler.MockRequestHandler) {
	req.EXPECT().FlowV1FlowGet(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id uuid.UUID) (*fmflow.Flow, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			f, ok := w.flows[id]
			if !ok {
				return nil, errors.New("no flow")
			}
			return f, nil
		})
	req.EXPECT().FlowV1ActiveflowStop(gomock.Any(), gomock.Any()).AnyTimes().Return(&fmactiveflow.Activeflow{}, nil)
	req.EXPECT().RegistrarV1ContactList(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, filters map[string]any) ([]rmastcontact.AstContact, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			extension, _ := filters["extension"].(string)
			res := []rmastcontact.AstContact{}
			for i := 0; i < w.contacts[extension]; i++ {
				res = append(res, rmastcontact.AstContact{URI: fmt.Sprintf("sip:%s-%d@test", extension, i)})
			}
			return res, nil
		})
	req.EXPECT().AgentV1AgentGet(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id uuid.UUID) (*amagent.Agent, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			a, ok := w.agents[id]
			if !ok {
				return nil, errors.New("no agent")
			}
			return a, nil
		})
	req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil, errors.New("no agent"))
	req.EXPECT().AstChannelHangup(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, _ string, channelID string, cause ari.ChannelCause, _ int) error {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.hangups = append(w.hangups, hangupRequest{channelID: channelID, cause: cause})
			return nil
		})

	req.EXPECT().CallV1CallCreateWithID(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id, customerID, flowID, _, masterCallID uuid.UUID, _, destination *commonaddress.Address, groupcallID uuid.UUID, _, _ bool, _ string, _ map[string]interface{}, _ map[string]string, _ int) (*call.Call, error) {
			c := w.addLeg(id, flowID, masterCallID, groupcallID, *destination)
			w.created <- id
			return c, nil
		})
	req.EXPECT().CallV1GroupcallCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id, customerID, flowID uuid.UUID, source commonaddress.Address, destinations []commonaddress.Address, masterCallID, masterGroupcallID uuid.UUID, ringMethod groupcall.RingMethod, answerMethod groupcall.AnswerMethod, anonymous string, variables map[string]string, dialTimeout int) (*groupcall.Groupcall, error) {
			return w.gcH.Start(ctx, id, customerID, flowID, &source, destinations, masterCallID, masterGroupcallID, ringMethod, answerMethod, anonymous, variables, dialTimeout)
		})
	req.EXPECT().CallV1GroupcallHangupCall(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) error {
			defer func() { w.handled <- struct{}{} }()
			_, err := w.gcH.HangupCall(ctx, id)
			return err
		})
	req.EXPECT().CallV1GroupcallHangupGroupcall(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) error {
			defer func() { w.handled <- struct{}{} }()
			_, err := w.gcH.HangupGroupcall(ctx, id)
			return err
		})
	req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) (*call.Call, error) { return w.callH.Get(ctx, id) })
}

// wait waits for the background work of the connect handler.
func (w *world) wait() {
	w.connect.wait()
}

func (w *world) addChannel(id string) {
	w.t.Helper()
	if err := w.db.ChannelCreate(w.ctx, &channel.Channel{
		ID:         id,
		AsteriskID: "asterisk-test",
		Type:       channel.TypeCall,
		State:      ari.ChannelStateRing,
		Data:       map[string]interface{}{},
		StasisData: map[channel.StasisDataType]string{},
	}); err != nil {
		w.t.Errorf("could not create the channel. err: %v", err)
	}
}

func (w *world) addLeg(id, flowID, masterCallID, groupcallID uuid.UUID, destination commonaddress.Address) *call.Call {
	w.t.Helper()
	c := &call.Call{
		Identity:     commonidentity.Identity{ID: id, CustomerID: w.customerID},
		ChannelID:    "leg-" + id.String(),
		FlowID:       flowID,
		MasterCallID: masterCallID,
		GroupcallID:  groupcallID,
		Type:         call.TypeFlow,
		Status:       call.StatusRinging,
		Direction:    call.DirectionOutgoing,
		Destination:  destination,
		Data:         map[call.DataType]string{},
	}
	w.addChannel(c.ChannelID)
	if err := w.db.CallCreate(w.ctx, c); err != nil {
		w.t.Errorf("could not create the leg. err: %v", err)
	}
	return c
}

// connectFixture is one connect action of one caller.
type connectFixture struct {
	master     *call.Call
	confbridge *confbridge.Confbridge
	flowID     uuid.UUID
	source     commonaddress.Address
}

// newConnect creates the caller, the confbridge and the temporary flow as flow-manager does before it creates the legs.
// A direct fixture is the server made connect flow of an extension or agent call.
func (w *world) newConnect(direct bool) *connectFixture {
	w.t.Helper()

	cb := &confbridge.Confbridge{
		Identity:       commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: w.customerID},
		ReferenceType:  confbridge.ReferenceTypeCall,
		Type:           confbridge.TypeConnect,
		Status:         confbridge.StatusProgressing,
		ChannelCallIDs: map[string]uuid.UUID{},
	}
	if err := w.db.ConfbridgeCreate(w.ctx, cb); err != nil {
		w.t.Fatalf("could not create the confbridge. err: %v", err)
	}

	f := &fmflow.Flow{
		Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: w.customerID},
		Type:     fmflow.TypeFlow,
		Actions: []fmaction.Action{
			{Type: fmaction.TypeConfbridgeJoin, Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{ConfbridgeID: cb.ID})},
			{Type: fmaction.TypeHangup},
		},
	}
	w.mu.Lock()
	w.flows[f.ID] = f
	w.mu.Unlock()

	source := commonaddress.Address{Type: commonaddress.TypeExtension, Target: "caller-" + uuid.Must(uuid.NewV4()).String()}
	master := &call.Call{
		Identity:  commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: w.customerID},
		Type:      call.TypeFlow,
		Status:    call.StatusRinging,
		Direction: call.DirectionIncoming,
		Source:    source,
		Action:    fmaction.Action{ID: uuid.Must(uuid.NewV4()), Type: fmaction.TypeAnswer},
		Data:      map[call.DataType]string{},
	}
	master.ChannelID = "master-" + master.ID.String()
	if direct {
		master.Data["connect_failure_response"] = "true"
	}
	w.addChannel(master.ChannelID)
	if err := w.db.CallCreate(w.ctx, master); err != nil {
		w.t.Fatalf("could not create the master. err: %v", err)
	}

	return &connectFixture{master: master, confbridge: cb, flowID: f.ID, source: source}
}

// extension registers an extension with the given number of devices and returns its address.
func (w *world) extension(devices int) commonaddress.Address {
	name := uuid.Must(uuid.NewV4()).String()
	w.mu.Lock()
	w.contacts[name] = devices
	w.mu.Unlock()
	return commonaddress.Address{Type: commonaddress.TypeExtension, Target: uuid.Must(uuid.NewV4()).String(), TargetName: name}
}

// dial creates the legs as the create calls request of the connect does and waits for the expected number of legs.
func (w *world) dial(c *connectFixture, legs int, destinations ...commonaddress.Address) []uuid.UUID {
	w.t.Helper()

	if _, _, err := w.callH.CreateCallsOutgoing(w.ctx, w.customerID, c.flowID, c.master.ID, c.source, destinations, false, true, "", nil, nil, 0); err != nil {
		w.t.Fatalf("could not create the calls. err: %v", err)
	}
	res := []uuid.UUID{}
	for range legs {
		select {
		case id := <-w.created:
			res = append(res, id)
		case <-time.After(awaitLimit):
			w.t.Fatalf("the leg was not created. created: %d, expected: %d", len(res), legs)
		}
	}
	w.wait()
	return res
}

// end ends the leg with the channel cause, as the channel destroyed event does, and waits for what follows from it.
func (w *world) end(legID uuid.UUID, cause ari.ChannelCause) {
	w.t.Helper()

	c, err := w.db.CallGetFromDB(w.ctx, legID)
	if err != nil {
		w.t.Fatalf("could not get the leg. err: %v", err)
	}
	if errEnd := w.db.ChannelEndAndDelete(w.ctx, c.ChannelID, cause); errEnd != nil {
		w.t.Fatalf("could not end the channel. err: %v", errEnd)
	}
	cn, err := w.db.ChannelGet(w.ctx, c.ChannelID)
	if err != nil {
		w.t.Fatalf("could not get the channel. err: %v", err)
	}
	if _, errHangup := w.callH.Hangup(w.ctx, cn); errHangup != nil {
		w.t.Fatalf("could not hang up the leg. err: %v", errHangup)
	}
	if c.GroupcallID != uuid.Nil {
		w.awaitGroupcall()
	}
	w.wait()
}

// awaitGroupcall waits for one groupcall counter request, and for the requests of the chain of master groupcalls.
func (w *world) awaitGroupcall() {
	w.t.Helper()
	select {
	case <-w.handled:
	case <-time.After(awaitLimit):
		w.t.Fatalf("the groupcall request was not handled")
	}
}

func (w *world) released(c *connectFixture) bool {
	w.t.Helper()
	cb, err := w.db.ConfbridgeGetFromDB(w.ctx, c.confbridge.ID)
	if err != nil {
		w.t.Fatalf("could not get the confbridge. err: %v", err)
	}
	return cb.Status == confbridge.StatusTerminated || cb.Status == confbridge.StatusTerminating
}

// masterHangups returns the causes of the hang up requests of the caller channel.
func (w *world) masterHangups(c *connectFixture) []ari.ChannelCause {
	w.mu.Lock()
	defer w.mu.Unlock()
	res := []ari.ChannelCause{}
	for _, h := range w.hangups {
		if h.channelID == c.master.ChannelID {
			res = append(res, h.cause)
		}
	}
	return res
}

// Test_Scenario_rejectedExtension is the reproduction of the defect: the only leg is rejected and nothing releases the
// caller.
func Test_Scenario_rejectedExtension(t *testing.T) {
	t.Run("customer flow releases the wait", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		legs := w.dial(c, 1, w.extension(1))

		w.end(legs[0], ari.ChannelCauseCallRejected)

		if !w.released(c) {
			t.Errorf("the confbridge of the connect was not terminated, the caller keeps waiting")
		}
		if got := w.masterHangups(c); len(got) != 0 {
			t.Errorf("the caller of a customer flow was hung up. causes: %v", got)
		}
	})

	t.Run("direct call ends the caller with the reason", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(true)
		legs := w.dial(c, 1, w.extension(1))

		w.end(legs[0], ari.ChannelCauseCallRejected)

		if got := w.masterHangups(c); len(got) != 1 || got[0] != ari.ChannelCauseNormalClearing {
			t.Errorf("wrong hang up of the caller. expect: [%d], got: %v", ari.ChannelCauseNormalClearing, got)
		}
		if !w.released(c) {
			t.Errorf("the confbridge of the connect was not terminated")
		}
	})
}
