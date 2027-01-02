package callhandler

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	pmdevice "monorepo/bin-push-manager/models/device"
	pmnotification "monorepo/bin-push-manager/models/notification"
	"monorepo/bin-registrar-manager/models/astcontact"
	rmextension "monorepo/bin-registrar-manager/models/extension"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

// ringWorld runs the real groupcall, push ring, database and cache handlers against fakes of the other services, so
// that a group call which rings by push can be followed from its creation to its end.
type ringWorld struct {
	t   *testing.T
	ctx context.Context

	db        dbhandler.DBHandler
	calls     *callHandler
	groups    groupcallhandler.GroupcallHandler
	pushRing  pushringhandler.PushRingHandler
	channelMk *channelhandler.MockChannelHandler

	customerID uuid.UUID
	agentID    uuid.UUID
	extID      uuid.UUID
	devices    []uuid.UUID

	mu             sync.Mutex
	contacts       []string      // registered contact uris of the extension
	pushFails      bool          // every push reports no device reached
	pushGate       chan struct{} // a failing push answers only after it is closed, when it is set
	incoming       []map[string]string
	cancels        []string
	expires        []uuid.UUID
	hungupChannels []string
	nextActions    []uuid.UUID
	events         []string
}

func newRingWorld(t *testing.T) *ringWorld {
	t.Helper()
	ctx := context.Background()

	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_")))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	files, err := filepath.Glob("../../scripts/database_scripts_test/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("could not find the schema. err: %v", err)
	}
	for _, f := range files {
		tmp, errRead := os.ReadFile(f)
		if errRead != nil {
			t.Fatalf("could not read the schema. err: %v", errRead)
		}
		if _, errExec := sqlDB.Exec(string(tmp)); errExec != nil {
			t.Fatalf("could not load the schema. file: %s, err: %v", f, errExec)
		}
	}

	mr := miniredis.RunT(t)
	cache := cachehandler.NewHandler(mr.Addr(), "", 0)
	db := dbhandler.NewHandler(sqlDB, cache)

	mc := gomock.NewController(t)
	req := requesthandler.NewMockRequestHandler(mc)
	notify := notifyhandler.NewMockNotifyHandler(mc)
	channelMk := channelhandler.NewMockChannelHandler(mc)
	bridgeMk := bridgehandler.NewMockBridgeHandler(mc)

	w := &ringWorld{
		t:          t,
		ctx:        ctx,
		db:         db,
		channelMk:  channelMk,
		customerID: uuid.Must(uuid.NewV4()),
		agentID:    uuid.Must(uuid.NewV4()),
		extID:      uuid.Must(uuid.NewV4()),
		devices:    []uuid.UUID{uuid.Must(uuid.NewV4())},
	}

	w.pushRing = pushringhandler.NewPushRingHandler(req, db, cache)
	w.groups = groupcallhandler.NewGroupcallHandler(req, notify, db)
	w.calls = &callHandler{
		utilHandler:      utilhandler.NewUtilHandler(),
		reqHandler:       req,
		notifyHandler:    notify,
		db:               db,
		channelHandler:   channelMk,
		bridgeHandler:    bridgeMk,
		groupcallHandler: w.groups,
		pushRingHandler:  w.pushRing,
	}
	w.groups.SetPushRingHandler(w.pushRing)
	w.pushRing.SetGroupEnded(w.groups.PushRingEnded)

	record := func(name string) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.events = append(w.events, name)
	}
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Do(
		func(_ context.Context, _ uuid.UUID, eventType string, _ any) { record(eventType) })
	notify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	// agent, extension, contacts, devices, pushes
	agent := &amagent.Agent{
		Identity: commonidentity.Identity{ID: w.agentID, CustomerID: w.customerID},
		Addresses: []commonaddress.Address{
			{Type: commonaddress.TypeExtension, Target: w.extID.String(), TargetName: "1000"},
		},
	}
	req.EXPECT().AgentV1AgentGet(gomock.Any(), w.agentID).AnyTimes().Return(agent, nil)
	req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(gomock.Any(), gomock.Any(), w.customerID, gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, _ int, _ uuid.UUID, addr commonaddress.Address) (*amagent.Agent, error) {
			if addr.Target == w.extID.String() {
				return agent, nil
			}
			return nil, errors.New("not found")
		})
	ext := &rmextension.Extension{Identity: commonidentity.Identity{ID: w.extID, CustomerID: w.customerID}, Extension: "1000"}
	req.EXPECT().RegistrarV1ExtensionList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return([]rmextension.Extension{*ext}, nil)
	req.EXPECT().RegistrarV1ExtensionGet(gomock.Any(), w.extID).AnyTimes().Return(ext, nil)
	req.EXPECT().RegistrarV1ContactList(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, _ map[string]any) ([]astcontact.AstContact, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			res := []astcontact.AstContact{}
			for _, uri := range w.contacts {
				res = append(res, astcontact.AstContact{URI: uri})
			}
			return res, nil
		})
	req.EXPECT().PushV1DeviceList(gomock.Any(), w.customerID, w.agentID).AnyTimes().DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID) ([]pmdevice.Device, error) {
			res := []pmdevice.Device{}
			for _, id := range w.devices {
				d := pmdevice.Device{}
				d.ID = id
				res = append(res, d)
			}
			return res, nil
		})
	req.EXPECT().PushV1NotificationSend(gomock.Any(), w.customerID, w.agentID, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, _, _, _ uuid.UUID, kind pmnotification.Kind, data map[string]string) (*pmnotification.SendResult, error) {
			w.mu.Lock()
			if kind == pmnotification.KindCallIncoming {
				w.incoming = append(w.incoming, data)
			} else {
				w.cancels = append(w.cancels, data["cancel_key"])
			}
			fails, gate := w.pushFails, w.pushGate
			w.mu.Unlock()
			if fails {
				if gate != nil {
					select {
					case <-gate:
					case <-time.After(raceTimeout):
						t.Error("the failing push was not released")
					}
				}
				return &pmnotification.SendResult{}, nil
			}
			return &pmnotification.SendResult{SentCount: 1}, nil
		})
	req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id uuid.UUID, _ int) error {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.expires = append(w.expires, id)
			return nil
		})

	// call and groupcall RPCs, served in process
	req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) (*call.Call, error) {
			res, err := db.CallGet(ctx, id)
			if errors.Is(err, dbhandler.ErrNotFound) {
				return nil, requesthandler.ErrNotFound
			}
			return res, err
		})
	req.EXPECT().CallV1CallCreateWithID(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id, customerID, flowID, activeflowID, masterCallID uuid.UUID, source, destination *commonaddress.Address, groupcallID uuid.UUID, early, connect bool, anonymous string, _, _ any, _ int) (*call.Call, error) {
			// a leg of a group call never runs early, so it does not join a confbridge before it answers.
			if early || connect {
				t.Errorf("a group call leg must not run in early execution. early: %v, connect: %v", early, connect)
			}
			c := &call.Call{
				Identity:     commonidentity.Identity{ID: id, CustomerID: customerID},
				ChannelID:    "sip-" + id.String(),
				FlowID:       flowID,
				GroupcallID:  groupcallID,
				MasterCallID: masterCallID,
				Source:       *source,
				Destination:  *destination,
				Status:       call.StatusDialing,
				Direction:    call.DirectionOutgoing,
			}
			if err := db.CallCreate(ctx, c); err != nil {
				return nil, err
			}
			return c, nil
		})
	req.EXPECT().CallV1CallHangup(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id uuid.UUID) (*call.Call, error) {
			w.endCall(id)
			return &call.Call{}, nil
		})
	req.EXPECT().CallV1GroupcallCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id, customerID, flowID uuid.UUID, source commonaddress.Address, destinations []commonaddress.Address, masterCallID, masterGroupcallID uuid.UUID, ringMethod groupcall.RingMethod, answerMethod groupcall.AnswerMethod, anonymous string, variables map[string]string, dialTimeout int) (*groupcall.Groupcall, error) {
			return w.groups.Start(ctx, id, customerID, flowID, &source, destinations, masterCallID, masterGroupcallID, ringMethod, answerMethod, anonymous, variables, dialTimeout)
		})
	req.EXPECT().CallV1GroupcallHangup(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
			return w.groups.Hangingup(ctx, id)
		})
	req.EXPECT().CallV1GroupcallHangupCall(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) error { _, err := w.groups.HangupCall(ctx, id); return err })
	req.EXPECT().CallV1GroupcallHangupGroupcall(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) error { _, err := w.groups.HangupGroupcall(ctx, id); return err })
	req.EXPECT().CallV1GroupcallHangupOthers(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id uuid.UUID) error { _, err := w.groups.HangupOthers(ctx, id); return err })
	req.EXPECT().CallV1GroupcallUpdateAnswerGroupcallID(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(ctx context.Context, id, answerID uuid.UUID) (*groupcall.Groupcall, error) {
			return w.groups.AnswerGroupcall(ctx, id, answerID)
		})

	req.EXPECT().CallV1CallHealth(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil)
	// a ticket which is gone is looked up as an ordinary direct hash, which does not exist.
	req.EXPECT().DirectV1DirectGetByHash(gomock.Any(), gomock.Any()).AnyTimes().Return(nil, errors.New("not found"))

	// the accept of the app
	cu := &cucustomer.Customer{ID: w.customerID, Status: cucustomer.StatusActive}
	req.EXPECT().CustomerV1CustomerGet(gomock.Any(), w.customerID).AnyTimes().Return(cu, nil)
	req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), w.customerID, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(true, nil)
	req.EXPECT().FlowV1ActiveflowCreate(gomock.Any(), gomock.Any(), w.customerID, gomock.Any(), fmactiveflow.ReferenceTypeCall, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&fmactiveflow.Activeflow{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}}, nil)
	req.EXPECT().FlowV1VariableSetVariable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil)
	req.EXPECT().FlowV1ActiveflowGetNextAction(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID) (*fmaction.Action, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.nextActions = append(w.nextActions, uuid.Nil)
			return nil, errors.New("end of the test")
		})
	req.EXPECT().FlowV1ActiveflowStop(gomock.Any(), gomock.Any()).AnyTimes().Return(&fmactiveflow.Activeflow{}, nil)
	channelMk.EXPECT().Get(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id string) (*channel.Channel, error) { return &channel.Channel{ID: id}, nil })
	channelMk.EXPECT().AddressGetSource(gomock.Any(), gomock.Any()).AnyTimes().Return(&commonaddress.Address{Type: commonaddress.TypeTel, Target: "app"})
	channelMk.EXPECT().Answer(gomock.Any(), gomock.Any()).AnyTimes().Return(nil)
	channelMk.EXPECT().HangingUp(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, id string, _ ari.ChannelCause) (*channel.Channel, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.hungupChannels = append(w.hungupChannels, id)
			return &channel.Channel{}, nil
		})
	bridgeMk.EXPECT().Start(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&bridge.Bridge{}, nil)
	bridgeMk.EXPECT().ChannelJoin(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil)
	bridgeMk.EXPECT().Destroy(gomock.Any(), gomock.Any()).AnyTimes().Return(nil)

	return w
}

// endCall ends a dialed call the way the destroy of its channel does.
func (w *ringWorld) endCall(id uuid.UUID) {
	c, err := w.db.CallGet(w.ctx, id)
	if err != nil || c.Status == call.StatusHangup {
		return
	}
	if err := w.db.CallSetStatus(w.ctx, id, call.StatusHangup); err != nil {
		w.t.Errorf("could not end the call. err: %v", err)
		return
	}
	if c.GroupcallID != uuid.Nil {
		if _, err := w.groups.HangupCall(w.ctx, c.GroupcallID); err != nil {
			w.t.Errorf("could not tell the groupcall. err: %v", err)
		}
	}
}

func (w *ringWorld) wait(what string, cond func() bool) {
	w.t.Helper()
	for i := 0; i < 300; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for %s", what)
}

func (w *ringWorld) pushCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.incoming)
}

func (w *ringWorld) eventCount(name string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, e := range w.events {
		if e == name {
			n++
		}
	}
	return n
}

func (w *ringWorld) ticket(i int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSuffix(strings.TrimPrefix(w.incoming[i]["join_address"], "sip:"), "@sip.voipbin.net")
}

func (w *ringWorld) group(id uuid.UUID) *groupcall.Groupcall {
	w.t.Helper()
	res, err := w.db.GroupcallGet(w.ctx, id)
	if err != nil {
		w.t.Fatalf("could not get the groupcall. err: %v", err)
	}
	return res
}

// accept runs the call of the app to the join address of the push.
func (w *ringWorld) accept(ticket string, channelID string) {
	w.t.Helper()
	cn := &channel.Channel{ID: channelID, State: ari.ChannelStateRing}
	if err := w.calls.startIncomingDomainTypeSIPDirect(w.ctx, cn, ticket); err != nil {
		w.t.Fatalf("could not accept. err: %v", err)
	}
}

func (w *ringWorld) isHungupChannel(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(w.hungupChannels, id)
}

func (w *ringWorld) masterCall() uuid.UUID {
	w.t.Helper()
	id := uuid.Must(uuid.NewV4())
	c := &call.Call{
		Identity:  commonidentity.Identity{ID: id, CustomerID: w.customerID},
		ChannelID: "master-" + id.String(),
		Status:    call.StatusProgressing,
		Direction: call.DirectionIncoming,
	}
	if err := w.db.CallCreate(w.ctx, c); err != nil {
		w.t.Fatalf("could not create the master call. err: %v", err)
	}
	return id
}

// entry is one of the ways a call reaches an agent through a group call, with the arguments its path gives to Start.
type ringEntry struct {
	name      string
	master    bool
	linear    bool // the destination is the second step of a linear group call
	extension bool // the destination is the extension, not the agent
}

var ringEntries = []ringEntry{
	{name: "queue agent", master: true},
	{name: "api call to an agent"},
	{name: "transfer to an extension", master: true, extension: true},
	{name: "add participant extension", extension: true},
	{name: "linear second destination", linear: true, master: true},
}

// start starts the group call of the entry and returns its id and master call.
func (w *ringWorld) start(e ringEntry, dialTimeout int) (uuid.UUID, uuid.UUID) {
	w.t.Helper()
	master := uuid.Nil
	if e.master {
		master = w.masterCall()
	}
	destination := commonaddress.Address{Type: commonaddress.TypeAgent, Target: w.agentID.String()}
	if e.extension {
		destination = commonaddress.Address{Type: commonaddress.TypeExtension, Target: w.extID.String(), TargetName: "1000"}
	}
	destinations := []commonaddress.Address{destination}
	ringMethod := groupcall.RingMethodRingAll
	if e.linear {
		ringMethod = groupcall.RingMethodLinear
		destinations = []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "sip:first@example.com"}, destination}
	}

	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000000"}
	id := uuid.Must(uuid.NewV4())
	if _, err := w.groups.Start(w.ctx, id, w.customerID, uuid.Must(uuid.NewV4()), source, destinations, master, uuid.Nil, ringMethod, groupcall.AnswerMethodHangupOthers, "", map[string]string{"k": "v"}, dialTimeout); err != nil {
		w.t.Fatalf("could not start the groupcall. err: %v", err)
	}

	if e.linear {
		// the first destination does not answer.
		w.wait("the first leg", func() bool {
			gc := w.group(id)
			if len(gc.CallIDs) != 1 {
				return false
			}
			_, err := w.db.CallGet(w.ctx, gc.CallIDs[0])
			return err == nil
		})
		w.endCall(w.group(id).CallIDs[0])
	}

	return id, master
}

// ringGroup returns the groupcall which owns the ring of the entry.
func (w *ringWorld) ringGroup(e ringEntry, id uuid.UUID) uuid.UUID {
	w.t.Helper()
	if !e.linear {
		return id
	}
	return w.group(id).GroupcallIDs[0]
}

func Test_groupRing_entries(t *testing.T) {
	for _, e := range ringEntries {
		t.Run(e.name+"/answered", func(t *testing.T) {
			w := newRingWorld(t)
			id, _ := w.start(e, 0)
			w.wait("the push", func() bool { return w.pushCount() == 1 })
			ringID := w.ringGroup(e, id)
			if gc := w.group(ringID); gc.Status != groupcall.StatusProgressing || gc.CallCount != 0 || gc.OwnerID != w.agentID {
				t.Fatalf("the groupcall does not wait for the push. status: %s, call_count: %d, owner: %s", gc.Status, gc.CallCount, gc.OwnerID)
			}
			data := w.incoming[0]
			if data["call_id"] == "" || data["call_id"] != data["cancel_key"] {
				t.Errorf("wrong push keys. data: %v", data)
			}

			w.accept(w.ticket(0), "app-channel")

			gc := w.group(ringID)
			if len(gc.CallIDs) != 1 || gc.AnswerCallID != gc.CallIDs[0] || gc.CallCount != 1 {
				t.Fatalf("the app call did not win. call_ids: %v, answer: %s, count: %d", gc.CallIDs, gc.AnswerCallID, gc.CallCount)
			}
			c, err := w.db.CallGet(w.ctx, gc.AnswerCallID)
			if err != nil {
				t.Fatalf("could not get the app call. err: %v", err)
			}
			if c.Direction != call.DirectionOutgoing || c.OwnerID != w.agentID || c.GroupcallID != ringID || c.FlowID != gc.FlowID ||
				c.MasterCallID != uuid.Nil && c.MasterCallID != gc.MasterCallID || c.Metadata[call.MetadataKeyPushRingSessionID] != data["cancel_key"] {
				t.Errorf("wrong app call. %+v", c)
			}
			if w.isHungupChannel("app-channel") {
				t.Errorf("the app call was hung up")
			}
			if e.linear {
				w.wait("the master groupcall answer", func() bool { return w.group(id).AnswerCallID == c.ID })
			}

			// the answer of the channel runs the flow and keeps the winner.
			if err := w.calls.updateStatusProgressing(w.ctx, &channel.Channel{ID: "app-channel"}, c); err == nil {
				t.Logf("flow stub returned no error")
			}
			if len(w.nextActions) == 0 {
				t.Errorf("the flow did not run")
			}
			if w.isHungupChannel("app-channel") && w.group(ringID).AnswerCallID != c.ID {
				t.Errorf("lost the winner")
			}
		})

		t.Run(e.name+"/no answer", func(t *testing.T) {
			w := newRingWorld(t)
			id, master := w.start(e, 5000)
			w.wait("the push", func() bool { return w.pushCount() == 1 })
			ringID := w.ringGroup(e, id)

			for _, expire := range append([]uuid.UUID{}, w.expires...) {
				if err := w.pushRing.Expire(w.ctx, expire); err != nil {
					t.Fatalf("could not expire. err: %v", err)
				}
			}

			w.wait("the hangup", func() bool { return w.group(ringID).Status == groupcall.StatusHangup })
			if e.linear {
				w.wait("the master hangup", func() bool { return w.group(id).Status == groupcall.StatusHangup })
			}
			if gc := w.group(ringID); gc.CallCount != 0 || gc.GroupcallCount != 0 {
				t.Errorf("wrong counts. %d %d", gc.CallCount, gc.GroupcallCount)
			}
			want := 1
			if e.linear {
				want = 2
			}
			w.wait("the hangup events", func() bool { return w.eventCount(groupcall.EventTypeGroupcallHangup) >= want })
			if n := w.eventCount(groupcall.EventTypeGroupcallHangup); n != want {
				t.Errorf("wrong hangup event count. expect: %d, got: %d", want, n)
			}
			w.wait("the cancel push", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.cancels) > 0 })
			if master != uuid.Nil {
				if c, _ := w.db.CallGet(w.ctx, master); c.Status != call.StatusProgressing {
					t.Errorf("the push ring touched the master call. status: %s", c.Status)
				}
			}
			// a late accept is refused.
			w.accept(w.ticket(0), "late-channel")
			if !w.isHungupChannel("late-channel") {
				t.Errorf("a late accept was not rejected")
			}
		})

		t.Run(e.name+"/every push failed", func(t *testing.T) {
			w := newRingWorld(t)
			w.pushFails = true
			// the pushes fail after the ring is started, so the start never finds an ended groupcall.
			w.pushGate = make(chan struct{})
			release := sync.OnceFunc(func() { close(w.pushGate) })
			t.Cleanup(release)
			id, _ := w.start(e, 0)
			release()
			w.wait("the push", func() bool { return w.pushCount() == 1 })
			w.wait("the hangup", func() bool { return w.group(id).Status == groupcall.StatusHangup })
			if n := w.group(id).GroupcallCount; n != 0 {
				t.Errorf("wrong groupcall count: %d", n)
			}
		})
	}
}

// sipWorld starts a ring for an extension which also has a registered contact and returns the groupcall and SIP call.
func sipWorld(t *testing.T, contacts int) (*ringWorld, uuid.UUID, []uuid.UUID) {
	w := newRingWorld(t)
	for i := 0; i < contacts; i++ {
		w.contacts = append(w.contacts, fmt.Sprintf("sip:desk%d@example.com", i))
	}
	id, _ := w.start(ringEntry{extension: true, master: true}, 0)
	w.wait("the push", func() bool { return w.pushCount() == 1 })
	w.wait("the SIP legs", func() bool {
		gc := w.group(id)
		for _, callID := range gc.CallIDs {
			if _, err := w.db.CallGet(w.ctx, callID); err != nil {
				return false
			}
		}
		return len(gc.CallIDs) == contacts
	})
	return w, id, w.group(id).CallIDs
}

func Test_groupRing_sipFirst(t *testing.T) {
	w, id, sip := sipWorld(t, 1)

	if err := w.groups.AnswerCall(w.ctx, id, sip[0]); err != nil {
		t.Fatalf("could not answer. err: %v", err)
	}
	w.accept(w.ticket(0), "app-channel")

	if !w.isHungupChannel("app-channel") {
		t.Errorf("the app was not rejected")
	}
	if gc := w.group(id); gc.AnswerCallID != sip[0] || gc.CallCount != 1 || len(gc.CallIDs) != 1 {
		t.Errorf("wrong winner. %+v", gc)
	}
}

func Test_groupRing_appFirst(t *testing.T) {
	w, id, sip := sipWorld(t, 1)

	w.accept(w.ticket(0), "app-channel")
	w.wait("the SIP leg hangup", func() bool {
		c, err := w.db.CallGet(w.ctx, sip[0])
		return err == nil && c.Status == call.StatusHangup
	})

	// the late SIP answer does not take the groupcall.
	if err := w.groups.AnswerCall(w.ctx, id, sip[0]); err != nil {
		t.Fatalf("could not answer. err: %v", err)
	}
	gc := w.group(id)
	if gc.AnswerCallID == sip[0] || gc.AnswerCallID == uuid.Nil || gc.CallCount != 1 || w.isHungupChannel("app-channel") {
		t.Errorf("wrong winner. answer: %s, count: %d", gc.AnswerCallID, gc.CallCount)
	}

	// one device answers once.
	w.accept(w.ticket(0), "second-channel")
	if !w.isHungupChannel("second-channel") {
		t.Errorf("a second accept was not rejected")
	}
}

func Test_groupRing_contactRefused(t *testing.T) {
	refuse := func(w *ringWorld, id uuid.UUID, callID uuid.UUID) {
		w.pushRing.ContactRefused(w.ctx, id)
		w.endCall(callID)
	}

	t.Run("the only contact", func(t *testing.T) {
		w, id, sip := sipWorld(t, 1)
		refuse(w, id, sip[0])
		if gc := w.group(id); gc.Status != groupcall.StatusHangup || gc.CallCount != 0 {
			t.Errorf("the ring did not end. status: %s", gc.Status)
		}
	})

	t.Run("another contact still rings", func(t *testing.T) {
		w, id, sip := sipWorld(t, 2)
		refuse(w, id, sip[0])
		if gc := w.group(id); gc.Status != groupcall.StatusProgressing {
			t.Fatalf("the groupcall ended. status: %s", gc.Status)
		}
		w.endCall(sip[1]) // unreachable or unanswered
		if gc := w.group(id); gc.Status != groupcall.StatusHangup {
			t.Errorf("the ring did not end. status: %s", gc.Status)
		}
	})

	t.Run("unreachable contact keeps the push", func(t *testing.T) {
		w, id, sip := sipWorld(t, 1)
		w.endCall(sip[0])
		if gc := w.group(id); gc.Status != groupcall.StatusProgressing || gc.CallCount != 0 {
			t.Errorf("the push ring ended. status: %s, count: %d", gc.Status, gc.CallCount)
		}
		w.accept(w.ticket(0), "app-channel")
		if gc := w.group(id); gc.AnswerCallID == uuid.Nil || w.isHungupChannel("app-channel") {
			t.Errorf("the app did not answer")
		}
	})
}

func Test_groupRing_cancelAndCallerHangup(t *testing.T) {
	for _, e := range ringEntries {
		if !e.master {
			continue
		}
		t.Run(e.name+"/caller hangup", func(t *testing.T) {
			w := newRingWorld(t)
			id, master := w.start(e, 0)
			w.wait("the push", func() bool { return w.pushCount() == 1 })
			ringID := w.ringGroup(e, id)

			c, err := w.db.CallGet(w.ctx, master)
			if err != nil {
				t.Fatalf("could not get the master call. err: %v", err)
			}
			if err := w.db.CallSetStatus(w.ctx, master, call.StatusHangup); err != nil {
				t.Fatalf("could not end the master call. err: %v", err)
			}
			w.pushRing.CallHangup(w.ctx, c)
			w.pushRing.CallHangup(w.ctx, c)

			w.wait("the hangup", func() bool { return w.group(ringID).Status == groupcall.StatusHangup })
			if e.linear {
				w.wait("the master hangup", func() bool { return w.group(id).Status == groupcall.StatusHangup })
				if n := w.group(id).GroupcallCount; n != 0 {
					t.Errorf("wrong groupcall count: %d", n)
				}
			}
		})
	}

	t.Run("stop of the groupcall", func(t *testing.T) {
		w := newRingWorld(t)
		id, _ := w.start(ringEntry{}, 0)
		w.wait("the push", func() bool { return w.pushCount() == 1 })
		if _, err := w.groups.Hangingup(w.ctx, id); err != nil {
			t.Fatalf("could not stop. err: %v", err)
		}
		w.wait("the hangup", func() bool { return w.group(id).Status == groupcall.StatusHangup })
		w.wait("the hangup event", func() bool { return w.eventCount(groupcall.EventTypeGroupcallHangup) > 0 })
		if n := w.eventCount(groupcall.EventTypeGroupcallHangup); n != 1 {
			t.Errorf("wrong hangup event count: %d", n)
		}
	})
}

// a restart can interrupt an accept between the claim and the call. The second expire request cleans it up.
func Test_groupRing_interruptedAccept(t *testing.T) {
	w := newRingWorld(t)
	id, _ := w.start(ringEntry{}, 5000)
	w.wait("the push", func() bool { return w.pushCount() == 1 })
	// the extension of the agent has no contact. Its failed groupcall is removed from the count before the accept.
	w.wait("the failure of the SIP child", func() bool { return w.group(id).GroupcallCount == 0 })

	claim, err := w.pushRing.TicketClaim(w.ctx, w.ticket(0))
	if err != nil || claim == nil || claim.Group == nil {
		t.Fatalf("could not claim. claim: %v, err: %v", claim, err)
	}
	if _, err := w.groups.PushRingAddCall(w.ctx, id, claim.CallID); err != nil {
		t.Fatalf("could not add. err: %v", err)
	}

	// the window end leaves the claim alone.
	if err := w.pushRing.Expire(w.ctx, w.expires[0]); err != nil {
		t.Fatalf("could not expire. err: %v", err)
	}
	if gc := w.group(id); gc.Status != groupcall.StatusProgressing || gc.CallCount != 1 {
		t.Fatalf("the claim was not left alone. status: %s, count: %d", gc.Status, gc.CallCount)
	}

	// long after the window end it is taken as interrupted.
	w.pushRing.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
	if err := w.pushRing.Expire(w.ctx, w.expires[1]); err != nil {
		t.Fatalf("could not expire. err: %v", err)
	}
	if gc := w.group(id); gc.Status != groupcall.StatusHangup || gc.CallCount != 0 {
		t.Errorf("the interrupted accept was not cleaned up. status: %s, count: %d", gc.Status, gc.CallCount)
	}
}

// an agent rings for one call at a time.
func Test_groupRing_oneRingPerAgent(t *testing.T) {
	w := newRingWorld(t)
	w.start(ringEntry{}, 0)
	w.wait("the push", func() bool { return w.pushCount() == 1 })

	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"}
	id := uuid.Must(uuid.NewV4())
	destinations := []commonaddress.Address{{Type: commonaddress.TypeExtension, Target: w.extID.String(), TargetName: "1000"}}
	_, err := w.groups.Start(w.ctx, id, w.customerID, uuid.Must(uuid.NewV4()), source, destinations, uuid.Nil, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, 0)
	if err == nil {
		t.Errorf("expected the error of an unregistered extension")
	}
	if n := w.pushCount(); n != 1 {
		t.Errorf("wrong push count: %d", n)
	}
}
