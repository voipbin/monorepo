package listenhandler

// Scenario tests of nested groupcalls. The groupcall handler, the request handler, the listen
// router and the database handler are the real ones (sqlite); the other services and the calls
// live in memory, so every internal groupcall request passes through the real routes.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"

	astcontact "monorepo/bin-registrar-manager/models/astcontact"

	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/listenhandler/models/request"
)

var (
	scenarioOnce    sync.Once
	scenarioReq     requesthandler.RequestHandler
	scenarioCurrent *scenarioWorld
	scenarioMu      sync.Mutex
)

type scenarioSock struct{ sockhandler.SockHandler }

func (scenarioSock) RequestPublish(ctx context.Context, queueName string, req *sock.Request) (*sock.Response, error) {
	scenarioMu.Lock()
	w := scenarioCurrent
	scenarioMu.Unlock()
	return w.serve(queueName, req)
}

type scenarioCall struct {
	id          uuid.UUID
	groupcallID uuid.UUID
	target      string
	status      call.Status
}

type scenarioWorld struct {
	t          *testing.T
	ctx        context.Context
	listen     *listenHandler
	gc         groupcallhandler.GroupcallHandler
	customerID uuid.UUID

	mu          sync.Mutex
	calls       map[uuid.UUID]*scenarioCall
	agents      map[uuid.UUID]*amagent.Agent
	contacts    map[string][]string // extension -> contact uris
	failTargets map[string]bool     // call destinations which can not be created
	events      []groupcall.Groupcall
	eventTypes  []string
	inflight    int
	lastActive  time.Time
}

// scenarioDB lets a test hold the callers of a counter decrement together.
type scenarioDB struct {
	dbhandler.DBHandler
	afterDecreaseCall func(id uuid.UUID)
}

func (d *scenarioDB) GroupcallDecreaseCallCount(ctx context.Context, id uuid.UUID) error {
	err := d.DBHandler.GroupcallDecreaseCallCount(ctx, id)
	if d.afterDecreaseCall != nil {
		d.afterDecreaseCall(id)
	}
	return err
}

func newScenario(t *testing.T) (*scenarioWorld, *scenarioDB) {
	mc := gomock.NewController(t)

	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	schema, err := os.ReadFile("../../scripts/database_scripts_test/table_groupcalls.sql")
	if err != nil {
		t.Fatalf("could not read the schema. err: %v", err)
	}
	if _, err := sqlDB.Exec(string(schema)); err != nil {
		t.Fatalf("could not create the schema. err: %v", err)
	}

	cache := cachehandler.NewMockCacheHandler(mc)
	cache.EXPECT().GroupcallSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	cache.EXPECT().GroupcallGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("miss")).AnyTimes()
	db := &scenarioDB{DBHandler: dbhandler.NewHandler(sqlDB, cache)}

	w := &scenarioWorld{
		t:           t,
		ctx:         context.Background(),
		customerID:  uuid.Must(uuid.NewV4()),
		calls:       map[uuid.UUID]*scenarioCall{},
		agents:      map[uuid.UUID]*amagent.Agent{},
		contacts:    map[string][]string{},
		failTargets: map[string]bool{},
		lastActive:  time.Now(),
	}

	notify := notifyhandler.NewMockNotifyHandler(mc)
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Do(
		func(_ context.Context, _ uuid.UUID, eventType string, data notifyhandler.WebhookMessage) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if gc, ok := data.(*groupcall.Groupcall); ok {
				w.events = append(w.events, *gc)
				w.eventTypes = append(w.eventTypes, eventType)
			}
		}).AnyTimes()

	scenarioOnce.Do(func() {
		scenarioReq = requesthandler.NewRequestHandler(scenarioSock{}, commonoutline.ServiceName("groupcall-scenario"))
	})
	w.gc = groupcallhandler.NewGroupcallHandler(scenarioReq, notify, db)
	w.listen = &listenHandler{groupcallHandler: w.gc}

	scenarioMu.Lock()
	scenarioCurrent = w
	scenarioMu.Unlock()
	t.Cleanup(w.settle)

	return w, db
}

func scenarioResponse(data any) (*sock.Response, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &sock.Response{StatusCode: 200, DataType: "application/json", Data: b}, nil
}

func (w *scenarioWorld) begin() {
	w.mu.Lock()
	w.inflight++
	w.lastActive = time.Now()
	w.mu.Unlock()
}

func (w *scenarioWorld) done() {
	w.mu.Lock()
	w.inflight--
	w.lastActive = time.Now()
	w.mu.Unlock()
}

// settle waits until no request is running anymore.
func (w *scenarioWorld) settle() {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		idle := w.inflight == 0 && time.Since(w.lastActive) > 100*time.Millisecond
		w.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Errorf("the scenario did not settle")
}

func (w *scenarioWorld) serve(queueName string, req *sock.Request) (*sock.Response, error) {
	w.begin()
	defer w.done()

	switch queueName {
	case string(commonoutline.QueueNameCallRequest):
		if strings.HasPrefix(req.URI, "/v1/groupcalls") {
			return w.listen.processRequest(req)
		}
		return w.serveCall(req)

	case string(commonoutline.QueueNameAgentRequest):
		w.mu.Lock()
		defer w.mu.Unlock()
		for id, a := range w.agents {
			if req.URI == "/v1/agents/"+id.String() {
				return scenarioResponse(a)
			}
		}
		return &sock.Response{StatusCode: 404}, nil

	case string(commonoutline.QueueNameRegistrarRequest):
		filters := map[string]any{}
		if err := json.Unmarshal(req.Data, &filters); err != nil {
			return nil, err
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		res := []astcontact.AstContact{}
		extension, _ := filters["extension"].(string)
		for _, uri := range w.contacts[extension] {
			res = append(res, astcontact.AstContact{URI: uri})
		}
		return scenarioResponse(res)
	}

	return &sock.Response{StatusCode: 404}, nil
}

func (w *scenarioWorld) serveCall(req *sock.Request) (*sock.Response, error) {
	items := strings.Split(req.URI, "/")
	id := uuid.FromStringOrNil(items[3])

	w.mu.Lock()
	defer w.mu.Unlock()

	switch {
	case len(items) == 4 && req.Method == sock.RequestMethodPost:
		var data request.V1DataCallsIDPost
		if err := json.Unmarshal(req.Data, &data); err != nil {
			return nil, err
		}
		if w.failTargets[data.Destination.Target] {
			return &sock.Response{StatusCode: 500}, nil
		}
		w.calls[id] = &scenarioCall{id: id, groupcallID: data.GroupcallID, target: data.Destination.Target, status: call.StatusRinging}

	case len(items) == 5 && items[4] == "hangup":
		if c := w.calls[id]; c != nil && c.status != call.StatusHangup {
			c.status = call.StatusHangup
			w.inflight++
			go func(groupcallID uuid.UUID) {
				defer w.done()
				_ = scenarioReq.CallV1GroupcallHangupCall(w.ctx, groupcallID)
			}(c.groupcallID)
		}
	}

	c := w.calls[id]
	if c == nil {
		return &sock.Response{StatusCode: 404}, nil
	}
	return scenarioResponse(&call.Call{Identity: commonidentity.Identity{ID: c.id}, Status: c.status})
}

func (w *scenarioWorld) agent(addresses ...commonaddress.Address) commonaddress.Address {
	a := &amagent.Agent{
		Identity:  commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: w.customerID},
		Addresses: addresses,
	}
	w.mu.Lock()
	w.agents[a.ID] = a
	w.mu.Unlock()
	return commonaddress.Address{Type: commonaddress.TypeAgent, Target: a.ID.String()}
}

func scenarioSIP(target string) commonaddress.Address {
	return commonaddress.Address{Type: commonaddress.TypeSIP, Target: target}
}

func scenarioTel(target string) commonaddress.Address {
	return commonaddress.Address{Type: commonaddress.TypeTel, Target: target}
}

func scenarioExtension(name string) commonaddress.Address {
	return commonaddress.Address{Type: commonaddress.TypeExtension, Target: uuid.Must(uuid.NewV4()).String(), TargetName: name}
}

func (w *scenarioWorld) start(ringMethod groupcall.RingMethod, destinations ...commonaddress.Address) uuid.UUID {
	return w.startWithAnswerMethod(ringMethod, groupcall.AnswerMethodHangupOthers, destinations...)
}

func (w *scenarioWorld) startWithAnswerMethod(ringMethod groupcall.RingMethod, answerMethod groupcall.AnswerMethod, destinations ...commonaddress.Address) uuid.UUID {
	res, err := w.gc.Start(w.ctx, uuid.Nil, w.customerID, uuid.Must(uuid.NewV4()), &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000000"}, destinations, uuid.Nil, uuid.Nil, ringMethod, answerMethod, "", nil, 0)
	if err != nil {
		w.t.Fatalf("could not start the groupcall. err: %v", err)
	}
	w.settle()
	return res.ID
}

func (w *scenarioWorld) get(id uuid.UUID) *groupcall.Groupcall {
	res, err := w.gc.Get(w.ctx, id)
	if err != nil {
		w.t.Fatalf("could not get the groupcall. err: %v", err)
	}
	return res
}

func (w *scenarioWorld) leg(target string) *scenarioCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.calls {
		if c.target == target {
			return c
		}
	}
	return nil
}

func (w *scenarioWorld) legStatus(target string) call.Status {
	c := w.leg(target)
	if c == nil {
		return "not dialed"
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return c.status
}

func (w *scenarioWorld) expectLeg(target string, status call.Status) {
	w.t.Helper()
	if got := w.legStatus(target); got != status {
		w.t.Errorf("Wrong match. leg: %s, expect: %s, got: %s", target, status, got)
	}
}

// answer answers the leg. A leg which is hung up already can still answer: the hangup and the
// answer crossed each other.
func (w *scenarioWorld) answer(target string) uuid.UUID {
	c := w.leg(target)
	if c == nil {
		w.t.Fatalf("no leg to answer. target: %s", target)
	}
	w.mu.Lock()
	if c.status != call.StatusHangup {
		c.status = call.StatusProgressing
	}
	w.mu.Unlock()
	w.begin()
	_ = w.gc.AnswerCall(w.ctx, c.groupcallID, c.id)
	w.done()
	w.settle()
	return c.id
}

func (w *scenarioWorld) end(target string) {
	c := w.leg(target)
	if c == nil {
		w.t.Fatalf("no leg to end. target: %s", target)
	}
	_, _ = scenarioReq.CallV1CallHangup(w.ctx, c.id)
	w.settle()
}

func (w *scenarioWorld) countEvents(eventType string, id uuid.UUID) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	res := 0
	for i := range w.events {
		if w.eventTypes[i] == eventType && w.events[i].ID == id {
			res++
		}
	}
	return res
}

func (w *scenarioWorld) expectHungup(id uuid.UUID) {
	w.t.Helper()
	if got := w.get(id).Status; got != groupcall.StatusHangup {
		w.t.Errorf("Wrong match. status expect: hangup, got: %s", got)
	}
	if got := w.countEvents(groupcall.EventTypeGroupcallHangup, id); got != 1 {
		w.t.Errorf("Wrong match. hangup events expect: 1, got: %d", got)
	}
}

func (w *scenarioWorld) expectAnswer(id, callID uuid.UUID) {
	w.t.Helper()
	gc := w.get(id)
	if gc.AnswerCallID != callID {
		w.t.Errorf("Wrong match. answer_call_id expect: %s, got: %s", callID, gc.AnswerCallID)
	}
	if gc.AnswerGroupcallID == uuid.Nil {
		w.t.Errorf("Wrong match. answer_groupcall_id is empty")
	}
}

func Test_scenarioRingAll_childAnswers(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, scenarioTel("+15550000001"), w.agent(scenarioSIP("sip:a1"), scenarioSIP("sip:a2")), w.agent(scenarioSIP("sip:b1")))

	callID := w.answer("sip:a1")

	w.expectLeg("sip:a1", call.StatusProgressing)
	w.expectLeg("sip:a2", call.StatusHangup)
	w.expectLeg("sip:b1", call.StatusHangup)
	w.expectLeg("+15550000001", call.StatusHangup)
	w.expectAnswer(id, callID)

	w.end("sip:a1")
	w.expectHungup(id)
}

// the route the chained groupcall is told on: POST /v1/groupcalls/<id>/hangup_others.
func Test_scenarioHangupOthersRoute(t *testing.T) {
	w, _ := newScenario(t)
	w.start(groupcall.RingMethodRingAll, scenarioTel("+15550000001"), w.agent(scenarioSIP("sip:a1"), scenarioSIP("sip:a2")))

	if err := scenarioReq.CallV1GroupcallHangupOthers(w.ctx, w.leg("sip:a1").groupcallID); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	w.settle()

	w.expectLeg("sip:a1", call.StatusHangup)
	w.expectLeg("sip:a2", call.StatusHangup)
	w.expectLeg("+15550000001", call.StatusRinging)
}

func Test_scenarioRingAll_directCallAnswers(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, scenarioTel("+15550000001"), w.agent(scenarioSIP("sip:a1"), scenarioSIP("sip:a2")))

	w.answer("+15550000001")

	w.expectLeg("+15550000001", call.StatusProgressing)
	w.expectLeg("sip:a1", call.StatusHangup)
	w.expectLeg("sip:a2", call.StatusHangup)

	w.end("+15550000001")
	w.expectHungup(id)
}

func Test_scenarioRingAll_twoLevels(t *testing.T) {
	w, _ := newScenario(t)
	w.contacts["2001"] = []string{"sip:x1", "sip:x2"}
	id := w.start(groupcall.RingMethodRingAll, scenarioTel("+15550000001"), w.agent(scenarioExtension("2001"), scenarioSIP("sip:a1")))

	callID := w.answer("sip:x1")

	w.expectLeg("sip:x1", call.StatusProgressing)
	w.expectLeg("sip:x2", call.StatusHangup)
	w.expectLeg("sip:a1", call.StatusHangup)
	w.expectLeg("+15550000001", call.StatusHangup)
	w.expectAnswer(id, callID)

	w.end("sip:x1")
	w.expectHungup(id)
}

func Test_scenarioRingAll_twoAnswers(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, w.agent(scenarioSIP("sip:a1")), w.agent(scenarioSIP("sip:b1")))

	callID := w.answer("sip:a1")
	w.answer("sip:b1")

	w.expectLeg("sip:a1", call.StatusProgressing)
	w.expectLeg("sip:b1", call.StatusHangup)
	w.expectAnswer(id, callID)
}

func Test_scenarioRingAll_twoAnswersInOneChild(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, scenarioTel("+15550000001"), w.agent(scenarioSIP("sip:a1"), scenarioSIP("sip:a2")))

	callID := w.answer("sip:a1")
	w.answer("sip:a2")

	w.expectLeg("sip:a1", call.StatusProgressing)
	w.expectLeg("sip:a2", call.StatusHangup)
	w.expectAnswer(id, callID)
}

func Test_scenarioLinear_nextDestination(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodLinear, w.agent(scenarioSIP("sip:a1")), w.agent(scenarioSIP("sip:b1")))

	w.end("sip:a1")
	w.expectLeg("sip:b1", call.StatusRinging)

	w.end("sip:b1")
	w.expectHungup(id)
}

func Test_scenarioLinear_answeredNoRedial(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodLinear, scenarioTel("+15550000001"), w.agent(scenarioSIP("sip:a1")), scenarioTel("+15550000002"))
	w.end("+15550000001")

	callID := w.answer("sip:a1")
	w.expectAnswer(id, callID)

	w.end("sip:a1")
	w.expectLeg("+15550000002", "not dialed")
	w.expectHungup(id)
}

// a groupcall without an answer method hangs up nothing of its own, but the chained groupcall of one
// destination still stops ringing the destination's other addresses.
func Test_scenarioNoAnswerMethod_chainedGroupcallStopsItsOtherLegs(t *testing.T) {
	// the agent's groupcall is created with hangup_others as the first linear step, and inherits the answer method
	// of a ring_all groupcall. The extension's groupcall under it always has hangup_others.
	tests := []struct {
		ringMethod       groupcall.RingMethod
		expectAgentOther call.Status
	}{
		{ringMethod: groupcall.RingMethodLinear, expectAgentOther: call.StatusHangup},
		{ringMethod: groupcall.RingMethodRingAll, expectAgentOther: call.StatusRinging},
	}

	for _, tt := range tests {
		t.Run(string(tt.ringMethod), func(t *testing.T) {
			w, _ := newScenario(t)
			w.contacts["2004"] = []string{"sip:x1", "sip:x2"}
			id := w.startWithAnswerMethod(tt.ringMethod, groupcall.AnswerMethodNone, w.agent(scenarioExtension("2004"), scenarioSIP("sip:a1")), scenarioTel("+15550000002"))

			callID := w.answer("sip:x1")

			w.expectLeg("sip:x1", call.StatusProgressing)
			w.expectLeg("sip:x2", call.StatusHangup)
			w.expectLeg("sip:a1", tt.expectAgentOther)
			w.expectAnswer(id, callID)
		})
	}
}

func Test_scenarioLinear_unresolvableDestinationIsSkipped(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodLinear, scenarioTel("+15550000001"), scenarioExtension("2002"), scenarioTel("+15550000002"))

	w.end("+15550000001")
	w.expectLeg("+15550000002", call.StatusRinging)
	if got := w.get(id).CallCount; got != 1 {
		t.Errorf("Wrong match. call_count expect: 1, got: %d", got)
	}

	w.end("+15550000002")
	w.expectHungup(id)
}

func Test_scenarioFailure_nestedChildIsNotCreated(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, w.agent(scenarioExtension("2003")))

	w.expectHungup(id)
}

func Test_scenarioFailure_callLegIsNotCreated(t *testing.T) {
	for _, ringMethod := range []groupcall.RingMethod{groupcall.RingMethodRingAll, groupcall.RingMethodLinear} {
		t.Run(string(ringMethod), func(t *testing.T) {
			w, _ := newScenario(t)
			w.failTargets["+15550000001"] = true
			id := w.start(ringMethod, scenarioTel("+15550000001"), scenarioTel("+15550000002"))

			w.expectLeg("+15550000002", call.StatusRinging)
			w.end("+15550000002")
			w.expectHungup(id)
		})
	}
}

func Test_scenarioFailure_agentWithoutAddress(t *testing.T) {
	w, _ := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, scenarioTel("+15550000001"), w.agent())

	w.end("+15550000001")
	w.expectHungup(id)
}

func Test_scenarioConcurrentEnds(t *testing.T) {
	w, db := newScenario(t)
	id := w.start(groupcall.RingMethodRingAll, w.agent(scenarioSIP("sip:a1")), w.agent(scenarioSIP("sip:b1"), scenarioSIP("sip:b2")))
	child := w.leg("sip:b1").groupcallID

	// both ends decrement the counter of the child before either of them reads it.
	barrier := sync.WaitGroup{}
	barrier.Add(2)
	db.afterDecreaseCall = func(groupcallID uuid.UUID) {
		if groupcallID == child {
			barrier.Done()
			barrier.Wait()
		}
	}

	wg := sync.WaitGroup{}
	for _, target := range []string{"sip:b1", "sip:b2"} {
		wg.Add(1)
		go func(callID uuid.UUID) {
			defer wg.Done()
			_, _ = scenarioReq.CallV1CallHangup(w.ctx, callID)
		}(w.leg(target).id)
	}
	wg.Wait()
	w.settle()

	w.expectHungup(child)
	if got := w.get(id).Status; got != groupcall.StatusProgressing {
		t.Errorf("Wrong match. the parent still has a ringing child. got: %s", got)
	}

	w.end("sip:a1")
	w.expectHungup(id)
}
