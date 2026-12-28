package subscribehandler

// VOIP-1860: the Ringing and Up events of one channel are consumed concurrently. These tests run the real event, channel,
// call, confbridge, database (sqlite) and cache (miniredis) handlers from processEventAsteriskProxy, and place the
// second event at an exact point with hooks on the database and cache handlers. Nothing depends on timing.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/arieventhandler"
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

const (
	ringUpChannel     = "chan-out"
	ringUpPeerChannel = "chan-in"
	ringUpConfChannel = "chan-conf"
	ringUpCallBridge  = "bridge-call"
)

// ringUpHooks holds one shot hooks. A hook is disarmed before it runs, so the events it delivers do not run it again.
type ringUpHooks struct {
	afterCallGetByChannelID func()
	afterStateAnswer        func()
	duringVariableGet       func()
	// cache hooks run when their match returns true. before runs ahead of the cache write, after follows it.
	channelSetMatch  func(*channel.Channel) bool
	channelSetBefore func()
	channelSetAfter  func()
	callSetMatch     func(*call.Call) bool
	callSetBefore    func()
	callSetAfter     func()
}

func ringUpFire(f *func()) {
	if tmp := *f; tmp != nil {
		*f = nil
		tmp()
	}
}

type ringUpDB struct {
	dbhandler.DBHandler
	sql   *sql.DB
	cache cachehandler.CacheHandler
	hooks *ringUpHooks
}

func (d *ringUpDB) CallGetByChannelID(ctx context.Context, channelID string) (*call.Call, error) {
	res, err := d.DBHandler.CallGetByChannelID(ctx, channelID)
	ringUpFire(&d.hooks.afterCallGetByChannelID)
	return res, err
}

func (d *ringUpDB) ChannelSetStateAnswer(ctx context.Context, id string, state ari.ChannelState) error {
	err := d.DBHandler.ChannelSetStateAnswer(ctx, id, state)
	ringUpFire(&d.hooks.afterStateAnswer)
	return err
}

// ConfbridgeAddChannelCallID replaces the statement of the db handler, which needs the MySQL JSON functions that the
// sqlite build does not have. The join of the test is not the subject, only the call status it reads afterwards.
func (d *ringUpDB) ConfbridgeAddChannelCallID(ctx context.Context, id uuid.UUID, channelID string, callID uuid.UUID) error {
	cb, err := d.ConfbridgeGet(ctx, id)
	if err != nil {
		return err
	}
	if cb.ChannelCallIDs == nil {
		cb.ChannelCallIDs = map[string]uuid.UUID{}
	}
	cb.ChannelCallIDs[channelID] = callID
	raw, err := json.Marshal(cb.ChannelCallIDs)
	if err != nil {
		return err
	}
	if _, errExec := d.sql.ExecContext(ctx, "update call_confbridges set channel_call_ids = ? where id = ?", raw, id.Bytes()); errExec != nil {
		return errExec
	}
	return d.cache.ConfbridgeSet(ctx, cb)
}

type ringUpCache struct {
	cachehandler.CacheHandler
	hooks *ringUpHooks
}

func (c *ringUpCache) ChannelSet(ctx context.Context, cn *channel.Channel) error {
	if c.hooks.channelSetMatch == nil || !c.hooks.channelSetMatch(cn) {
		return c.CacheHandler.ChannelSet(ctx, cn)
	}
	c.hooks.channelSetMatch = nil
	ringUpFire(&c.hooks.channelSetBefore)
	err := c.CacheHandler.ChannelSet(ctx, cn)
	ringUpFire(&c.hooks.channelSetAfter)
	return err
}

func (c *ringUpCache) CallSet(ctx context.Context, ca *call.Call) error {
	if c.hooks.callSetMatch == nil || !c.hooks.callSetMatch(ca) {
		return c.CacheHandler.CallSet(ctx, ca)
	}
	c.hooks.callSetMatch = nil
	ringUpFire(&c.hooks.callSetBefore)
	err := c.CacheHandler.CallSet(ctx, ca)
	ringUpFire(&c.hooks.callSetAfter)
	return err
}

type ringUpEvent struct {
	Type string
	Call call.WebhookMessage
	body map[string]any
}

type ringUpEnv struct {
	t     *testing.T
	ctx   context.Context
	sql   *sql.DB
	db    dbhandler.DBHandler
	cache cachehandler.CacheHandler // the unwrapped cache
	hooks *ringUpHooks

	sub     *subscribeHandler
	call    callhandler.CallHandler
	confb   confbridgehandler.ConfbridgeHandler
	logHook *logtest.Hook

	events         []ringUpEvent
	flowStarts     int
	groupAnswers   int
	rtpQueries     int
	answered       map[string]int
	keepActionHold bool

	callID uuid.UUID
}

func newRingUpEnv(t *testing.T) *ringUpEnv {
	t.Helper()
	mc := gomock.NewController(t)
	ctx := context.Background()

	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	files, err := filepath.Glob("../../scripts/database_scripts_test/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("could not find the schema files. err: %v", err)
	}
	for _, f := range files {
		contents, errRead := os.ReadFile(f)
		if errRead != nil {
			t.Fatalf("could not read %s. err: %v", f, errRead)
		}
		if _, errExec := sqlDB.Exec(string(contents)); errExec != nil {
			t.Fatalf("could not execute %s. err: %v", f, errExec)
		}
	}

	e := &ringUpEnv{
		t:        t,
		ctx:      ctx,
		sql:      sqlDB,
		cache:    cachehandler.NewHandler(miniredis.RunT(t).Addr(), "", 0),
		hooks:    &ringUpHooks{},
		answered: map[string]int{},
		logHook:  logtest.NewGlobal(),
	}
	t.Cleanup(func() { logrus.StandardLogger().ReplaceHooks(logrus.LevelHooks{}) })

	cache := &ringUpCache{CacheHandler: e.cache, hooks: e.hooks}
	e.db = &ringUpDB{DBHandler: dbhandler.NewHandler(sqlDB, cache), sql: sqlDB, cache: cache, hooks: e.hooks}

	req := requesthandler.NewMockRequestHandler(mc)
	notify := notifyhandler.NewMockNotifyHandler(mc)
	bridgeH := bridgehandler.NewMockBridgeHandler(mc)
	groupcallH := groupcallhandler.NewMockGroupcallHandler(mc)
	recordingH := recordinghandler.NewMockRecordingHandler(mc)
	externalH := externalmediahandler.NewMockExternalMediaHandler(mc)

	notify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Do(
		func(_ context.Context, _ uuid.UUID, eventType string, data notifyhandler.WebhookMessage) {
			c, ok := data.(*call.Call)
			if !ok || eventType == call.EventTypeCallUpdated {
				return
			}
			raw, errEvent := c.CreateWebhookEvent()
			if errEvent != nil {
				t.Errorf("could not create the webhook event. err: %v", errEvent)
			}
			ev := ringUpEvent{Type: eventType, body: map[string]any{
				"status":       c.Status,
				"confbridge":   c.ConfbridgeID,
				"groupcall":    c.GroupcallID,
				"metadata":     c.Metadata,
				"progressingX": c.TMProgressing != nil,
			}}
			if errJSON := json.Unmarshal(raw, &ev.Call); errJSON != nil {
				t.Errorf("could not parse the webhook event. err: %v", errJSON)
			}
			e.events = append(e.events, ev)
		})

	req.EXPECT().AstChannelVariableGet(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(context.Context, string, string, string) (string, error) {
			ringUpFire(&e.hooks.duringVariableGet)
			return "sip-call-id", nil
		})
	req.EXPECT().AstChannelAnswer(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, _ string, id string) error {
			e.answered[id]++
			return nil
		})
	req.EXPECT().AstChannelRing(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	req.EXPECT().AstChannelHangup(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	req.EXPECT().RTPEngineV1CommandsSend(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(context.Context, string, map[string]interface{}) (map[string]interface{}, error) {
			e.rtpQueries++
			return map[string]interface{}{}, nil
		})
	req.EXPECT().FlowV1ActiveflowGetNextAction(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil, errors.New("no action")).Do(
		func(context.Context, uuid.UUID, uuid.UUID) {
			e.flowStarts++
			if !e.keepActionHold {
				// release the hold, so a second start of the flow is visible.
				if errHold := e.db.CallSetActionNextHold(ctx, e.callID, false); errHold != nil {
					t.Errorf("could not release the hold. err: %v", errHold)
				}
			}
		})
	req.EXPECT().CallV1CallUpdateConfbridgeID(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(c context.Context, id uuid.UUID, confbridgeID uuid.UUID) (*call.Call, error) {
			return e.call.UpdateConfbridgeID(c, id, confbridgeID)
		})
	req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(c context.Context, id uuid.UUID) (*call.Call, error) {
			return e.call.Get(c, id)
		})

	bridgeH.EXPECT().Get(gomock.Any(), ringUpCallBridge).AnyTimes().Return(&bridge.Bridge{
		ID:            ringUpCallBridge,
		ReferenceType: bridge.ReferenceTypeCall,
		ChannelIDs:    []string{ringUpChannel, ringUpPeerChannel},
	}, nil)
	bridgeH.EXPECT().Start(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil, errors.New("no bridge"))
	groupcallH.EXPECT().AnswerCall(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID) error {
			e.groupAnswers++
			return nil
		})

	channelH := channelhandler.NewChannelHandler(req, notify, e.db, cache)
	e.confb = confbridgehandler.NewConfbridgeHandler(req, notify, e.db, cache, channelH, bridgeH, recordingH, externalH, nil)
	e.call = callhandler.NewCallHandler(req, notify, e.db, e.confb, channelH, bridgeH, recordingH, externalH, groupcallH, nil, nil, nil)
	ariH := arieventhandler.NewEventHandler(nil, e.db, cache, req, notify, e.call, e.confb, channelH, bridgeH, recordingH, externalH)
	e.sub = &subscribeHandler{ariEventHandler: ariH}

	e.addChannel(ringUpPeerChannel, channel.TypeCall, ari.ChannelStateRing, nil)
	return e
}

func (e *ringUpEnv) addChannel(id string, chType channel.Type, state ari.ChannelState, mutate func(*channel.Channel)) {
	e.t.Helper()
	cn := &channel.Channel{
		ID:         id,
		AsteriskID: "asterisk-1",
		Name:       "PJSIP/" + id,
		Type:       chType,
		Tech:       channel.TechPJSIP,
		State:      state,
		Data:       map[string]interface{}{},
		StasisData: map[channel.StasisDataType]string{},
	}
	if mutate != nil {
		mutate(cn)
	}
	if err := e.db.ChannelCreate(e.ctx, cn); err != nil {
		e.t.Fatalf("could not create the channel. err: %v", err)
	}
}

// outgoing creates an outgoing dialing call with its channel, which has every post answer action enabled.
func (e *ringUpEnv) outgoing(mutate func(*call.Call)) {
	e.t.Helper()
	e.addChannel(ringUpChannel, channel.TypeCall, ari.ChannelStateDown, func(cn *channel.Channel) {
		cn.Direction = channel.DirectionOutgoing
		cn.BridgeID = ringUpCallBridge
		cn.SIPData = map[string]string{"rtpengine_address": "10.0.0.1:2223", "from_tag": "tag"}
		cn.StasisData[channel.StasisDataTypeContext] = string(channel.ContextCallOutgoing)
	})
	e.addCall(mutate)
}

func (e *ringUpEnv) addCall(mutate func(*call.Call)) {
	e.t.Helper()
	e.callID = uuid.Must(uuid.NewV4())
	c := &call.Call{
		Identity:     commonidentity.Identity{ID: e.callID, CustomerID: uuid.Must(uuid.NewV4())},
		ChannelID:    ringUpChannel,
		ActiveflowID: uuid.Must(uuid.NewV4()),
		Status:       call.StatusDialing,
		Direction:    call.DirectionOutgoing,
		Data:         map[call.DataType]string{},
	}
	if mutate != nil {
		mutate(c)
	}
	if err := e.db.CallCreate(e.ctx, c); err != nil {
		e.t.Fatalf("could not create the call. err: %v", err)
	}
}

func ringUpEarly(c *call.Call) {
	c.Data[call.DataTypeEarlyExecution] = "true"
}

// confbridgeWithPeer creates a connect confbridge which already holds one channel.
func (e *ringUpEnv) confbridgeWithPeer() uuid.UUID {
	e.t.Helper()
	id := uuid.Must(uuid.NewV4())
	e.addChannel(ringUpConfChannel, channel.TypeConfbridge, ari.ChannelStateRing, nil)
	if err := e.db.ConfbridgeCreate(e.ctx, &confbridge.Confbridge{
		Identity:       commonidentity.Identity{ID: id, CustomerID: uuid.Must(uuid.NewV4())},
		Type:           confbridge.TypeConnect,
		ChannelCallIDs: map[string]uuid.UUID{},
	}); err != nil {
		e.t.Fatalf("could not create the confbridge. err: %v", err)
	}
	other := uuid.Must(uuid.NewV4())
	if err := e.db.CallCreate(e.ctx, &call.Call{
		Identity:  commonidentity.Identity{ID: other, CustomerID: uuid.Must(uuid.NewV4())},
		ChannelID: "chan-other",
		Status:    call.StatusRinging,
		Direction: call.DirectionIncoming,
	}); err != nil {
		e.t.Fatalf("could not create the call. err: %v", err)
	}
	if err := e.db.ConfbridgeAddChannelCallID(e.ctx, id, ringUpConfChannel, other); err != nil {
		e.t.Fatalf("could not add the channel. err: %v", err)
	}
	return id
}

// join puts the call of the test into the confbridge, as the entered bridge event of its join does.
func (e *ringUpEnv) join(confbridgeID uuid.UUID) {
	e.t.Helper()
	e.addChannel("chan-join-conf", channel.TypeConfbridge, ari.ChannelStateRing, func(cn *channel.Channel) {
		cn.StasisData[channel.StasisDataTypeConfbridgeID] = confbridgeID.String()
		cn.StasisData[channel.StasisDataTypeCallID] = e.callID.String()
	})
	cn, err := e.cache.ChannelGet(e.ctx, "chan-join-conf")
	if err != nil {
		e.t.Fatalf("could not get the channel. err: %v", err)
	}
	if errJoin := e.confb.Joined(e.ctx, cn, &bridge.Bridge{ID: "bridge-conf"}); errJoin != nil {
		e.t.Fatalf("could not join. err: %v", errJoin)
	}
}

func (e *ringUpEnv) deliver(channelID string, state ari.ChannelState) {
	e.t.Helper()
	data := fmt.Sprintf(`{"type":"ChannelStateChange","application":"voipbin","timestamp":"2020-04-25T19:17:13.786+0000","asterisk_id":"asterisk-1","channel":{"id":%q,"name":%q,"state":%q}}`,
		channelID, "PJSIP/"+channelID, state)
	// processEventAsteriskProxy logs a failed event and does not return the error.
	if err := e.sub.processEventAsteriskProxy(e.ctx, &sock.Event{Publisher: "asterisk-proxy", DataType: "application/json", Data: json.RawMessage(data)}); err != nil {
		e.t.Fatalf("could not process the event. err: %v", err)
	}
}

func (e *ringUpEnv) ringing() { e.t.Helper(); e.deliver(ringUpChannel, ari.ChannelStateRinging) }
func (e *ringUpEnv) up()      { e.t.Helper(); e.deliver(ringUpChannel, ari.ChannelStateUp) }

func (e *ringUpEnv) channelState(id string) string {
	e.t.Helper()
	var res string
	if err := e.sql.QueryRow("select state from call_channels where id = ?", id).Scan(&res); err != nil {
		e.t.Fatalf("could not get the channel state. err: %v", err)
	}
	return res
}

func (e *ringUpEnv) dbCall() *call.Call {
	e.t.Helper()
	res, err := e.db.CallGetFromDB(e.ctx, e.callID)
	if err != nil {
		e.t.Fatalf("could not get the call. err: %v", err)
	}
	return res
}

func (e *ringUpEnv) eventTypes() []string {
	res := []string{}
	for _, ev := range e.events {
		res = append(res, ev.Type)
	}
	return res
}

func (e *ringUpEnv) count(eventType string) int {
	res := 0
	for _, ev := range e.events {
		if ev.Type == eventType {
			res++
		}
	}
	return res
}

func (e *ringUpEnv) errorLogs() []string {
	res := []string{}
	for _, entry := range e.logHook.AllEntries() {
		if entry.Level <= logrus.ErrorLevel {
			res = append(res, entry.Message)
		}
	}
	return res
}

// checkAnswered checks the channel is Up, the call is progressing and call_progressing was published once with the
// values of the answered call.
func (e *ringUpEnv) checkAnswered() {
	e.t.Helper()
	if state := e.channelState(ringUpChannel); state != string(ari.ChannelStateUp) {
		e.t.Errorf("Wrong channel state. expect: Up, got: %s", state)
	}
	c := e.dbCall()
	if c.Status != call.StatusProgressing || c.TMProgressing == nil {
		e.t.Errorf("Wrong call. expect: progressing with tm_progressing, got: %s, %v", c.Status, c.TMProgressing)
	}
	if n := e.count(call.EventTypeCallProgressing); n != 1 {
		e.t.Fatalf("Wrong call_progressing count. expect: 1, got: %d, events: %v", n, e.eventTypes())
	}
	for _, ev := range e.events {
		if ev.Type != call.EventTypeCallProgressing {
			continue
		}
		if ev.body["status"] != call.StatusProgressing || ev.body["progressingX"] != true {
			e.t.Errorf("Wrong call_progressing body. got: %v", ev.body)
		}
		if ev.body["confbridge"] != c.ConfbridgeID || ev.body["groupcall"] != c.GroupcallID || fmt.Sprint(ev.body["metadata"]) != fmt.Sprint(c.Metadata) {
			e.t.Errorf("Wrong call_progressing body. got: %v, db: %v, %v, %v", ev.body, c.ConfbridgeID, c.GroupcallID, c.Metadata)
		}
	}
}

func (e *ringUpEnv) checkFlowStarts(expect int) {
	e.t.Helper()
	if e.flowStarts != expect {
		e.t.Errorf("Wrong flow start count. expect: %d, got: %d", expect, e.flowStarts)
	}
}

func Test_ringUpRace_ringingBeforeReadBack(t *testing.T) {
	e := newRingUpEnv(t)
	e.outgoing(nil)
	e.hooks.afterStateAnswer = e.ringing

	e.up()

	e.checkAnswered()
	e.checkFlowStarts(1)
}

func Test_ringUpRace_ringingDuringSIPInfoUpdate(t *testing.T) {
	e := newRingUpEnv(t)
	e.outgoing(nil)
	e.hooks.duringVariableGet = e.ringing

	e.up()

	e.checkAnswered()
	e.checkFlowStarts(1)
}

func Test_ringUpRace_staleCacheAfterUpWrites(t *testing.T) {
	e := newRingUpEnv(t)
	confbridgeID := e.confbridgeWithPeer()
	e.outgoing(func(c *call.Call) {
		c.GroupcallID = uuid.Must(uuid.NewV4())
		c.ConfbridgeID = confbridgeID
		c.Metadata = map[string]interface{}{call.MetadataKeyRTPDebug: true}
	})

	staleChannel, err := e.cache.ChannelGet(e.ctx, ringUpChannel)
	if err != nil {
		t.Fatalf("could not get the channel. err: %v", err)
	}
	staleChannel.State = ari.ChannelStateRinging
	staleChannel.BridgeID = ""
	staleChannel.SIPData = nil
	staleCall := e.dbCall()
	staleCall.Status = call.StatusRinging
	staleCall.ConfbridgeID = uuid.Nil
	staleCall.GroupcallID = uuid.Nil
	staleCall.Metadata = map[string]interface{}{}

	e.hooks.channelSetMatch = func(cn *channel.Channel) bool { return cn.State == ari.ChannelStateUp && cn.SIPCallID != "" }
	e.hooks.channelSetAfter = func() {
		if errSet := e.cache.ChannelSet(e.ctx, staleChannel); errSet != nil {
			t.Fatalf("could not set the cache. err: %v", errSet)
		}
	}
	e.hooks.callSetMatch = func(c *call.Call) bool { return c.Status == call.StatusProgressing }
	e.hooks.callSetAfter = func() {
		if errSet := e.cache.CallSet(e.ctx, staleCall); errSet != nil {
			t.Fatalf("could not set the cache. err: %v", errSet)
		}
	}

	e.up()

	e.checkAnswered()
	if e.count(call.EventTypeCallRinging) != 0 {
		t.Errorf("Wrong events. got: %v", e.eventTypes())
	}
	if e.groupAnswers != 1 || e.rtpQueries != 1 || e.answered[ringUpConfChannel] != 1 || e.answered[ringUpPeerChannel] != 1 {
		t.Errorf("Wrong actions. groupcall: %d, rtp: %d, answered: %v", e.groupAnswers, e.rtpQueries, e.answered)
	}
}

func Test_ringUpRace_upBetweenRingingCheckAndWrite(t *testing.T) {
	e := newRingUpEnv(t)
	e.outgoing(nil)
	e.hooks.afterCallGetByChannelID = e.up

	e.ringing()

	e.checkAnswered()
	e.checkFlowStarts(1)
	if e.count(call.EventTypeCallRinging) != 0 {
		t.Errorf("Wrong events. got: %v", e.eventTypes())
	}
	if logs := e.errorLogs(); len(logs) != 0 {
		t.Errorf("Wrong logs. got: %v", logs)
	}
}

func Test_ringUpRace_ringingBetweenUpCheckAndWrite(t *testing.T) {
	e := newRingUpEnv(t)
	e.outgoing(ringUpEarly)
	e.hooks.afterCallGetByChannelID = e.ringing

	e.up()

	e.checkAnswered()
	e.checkFlowStarts(1)
}

func Test_ringUpRace_upRightAfterRingingChangedCall(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprintf("early_execution_%t", early), func(t *testing.T) {
			e := newRingUpEnv(t)
			e.outgoing(func(c *call.Call) {
				if early {
					ringUpEarly(c)
				}
			})
			e.hooks.callSetMatch = func(c *call.Call) bool { return c.Status == call.StatusRinging }
			e.hooks.callSetBefore = e.up

			e.ringing()

			e.checkAnswered()
			e.checkFlowStarts(1)
		})
	}
}

func Test_ringUpRace_duplicatedUp(t *testing.T) {
	e := newRingUpEnv(t)
	confbridgeID := e.confbridgeWithPeer()
	e.outgoing(func(c *call.Call) {
		c.GroupcallID = uuid.Must(uuid.NewV4())
		c.ConfbridgeID = confbridgeID
		c.Metadata = map[string]interface{}{call.MetadataKeyRTPDebug: true}
	})
	e.hooks.afterCallGetByChannelID = e.up

	e.up()

	e.checkAnswered()
	e.checkFlowStarts(1)
	if e.groupAnswers != 1 || e.rtpQueries != 1 || e.answered[ringUpConfChannel] != 1 || e.answered[ringUpPeerChannel] != 1 {
		t.Errorf("Wrong actions. groupcall: %d, rtp: %d, answered: %v", e.groupAnswers, e.rtpQueries, e.answered)
	}
}

func Test_ringUpRace_joinBetweenReadAndTransition(t *testing.T) {
	e := newRingUpEnv(t)
	confbridgeID := e.confbridgeWithPeer()
	e.outgoing(nil)
	e.hooks.afterCallGetByChannelID = func() { e.join(confbridgeID) }

	e.up()

	e.checkAnswered()
	if e.answered[ringUpConfChannel] == 0 {
		t.Errorf("Wrong actions. The confbridge was not answered. answered: %v", e.answered)
	}
}

func Test_ringUpRace_joinAfterAnswer(t *testing.T) {
	e := newRingUpEnv(t)
	confbridgeID := e.confbridgeWithPeer()
	e.outgoing(nil)

	e.up()
	e.checkAnswered()
	if e.answered[ringUpConfChannel] != 0 {
		t.Fatalf("Wrong actions. answered: %v", e.answered)
	}

	e.join(confbridgeID)
	if e.answered[ringUpConfChannel] != 1 {
		t.Errorf("Wrong actions. The confbridge was not answered. answered: %v", e.answered)
	}
}

func Test_ringUpRace_lateCacheWriteOfRinging(t *testing.T) {
	t.Run("channel", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.outgoing(nil)
		e.hooks.channelSetMatch = func(cn *channel.Channel) bool { return cn.State == ari.ChannelStateRinging }
		e.hooks.channelSetBefore = e.up

		e.ringing()

		e.checkAnswered()
		cn, err := e.cache.ChannelGet(e.ctx, ringUpChannel)
		if err != nil || cn.State != ari.ChannelStateUp {
			t.Errorf("Wrong cached channel. got: %v, err: %v", cn, err)
		}
	})

	t.Run("call", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.outgoing(nil)
		e.hooks.callSetMatch = func(c *call.Call) bool { return c.Status == call.StatusRinging }
		e.hooks.callSetBefore = e.up

		e.ringing()

		e.checkAnswered()
		c, err := e.cache.CallGet(e.ctx, e.callID)
		if err != nil || c.Status != call.StatusProgressing {
			t.Errorf("Wrong cached call. got: %v, err: %v", c, err)
		}
	})

	t.Run("call, action write of the early execution flow", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.keepActionHold = true // the hold is then the last write of the flow start
		e.outgoing(ringUpEarly)
		e.hooks.callSetMatch = func(c *call.Call) bool { return c.Status == call.StatusRinging && c.ActionNextHold }
		e.hooks.callSetBefore = e.up

		e.ringing()

		e.checkAnswered()
		e.checkFlowStarts(1)
		c, err := e.cache.CallGet(e.ctx, e.callID)
		if err != nil || c.Status != call.StatusProgressing {
			t.Errorf("Wrong cached call. got: %v, err: %v", c, err)
		}
	})
}

// checkLate delivers a Ringing which must not move the call, and checks that it does nothing and logs no error.
func (e *ringUpEnv) checkLate(channelID string) {
	e.t.Helper()
	before := e.dbCall()
	events, flows := len(e.events), e.flowStarts
	e.logHook.Reset()

	e.deliver(channelID, ari.ChannelStateRinging)

	after := e.dbCall()
	if !reflect.DeepEqual(before, after) {
		e.t.Errorf("Wrong call. The late ringing changed it.\nbefore: %v\nafter: %v", before, after)
	}
	if len(e.events) != events || e.flowStarts != flows {
		e.t.Errorf("Wrong actions. events: %v, flow starts: %d", e.eventTypes(), e.flowStarts)
	}
	if logs := e.errorLogs(); len(logs) != 0 {
		e.t.Errorf("Wrong logs. got: %v", logs)
	}
}

func Test_ringUpRace_lateRinging(t *testing.T) {
	t.Run("after the answer", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.outgoing(ringUpEarly)
		e.up()

		e.checkLate(ringUpChannel)
		e.checkAnswered()
	})

	t.Run("repeated", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.outgoing(ringUpEarly)
		e.ringing()

		e.checkLate(ringUpChannel)
		e.checkFlowStarts(1)
	})

	t.Run("second channel of a route failover", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.outgoing(nil)
		e.ringing()
		e.addChannel("chan-failover", channel.TypeCall, ari.ChannelStateDown, func(cn *channel.Channel) {
			cn.Direction = channel.DirectionOutgoing
		})
		if err := e.db.CallSetForRouteFailover(e.ctx, e.callID, "chan-failover", uuid.Nil); err != nil {
			t.Fatalf("could not fail over. err: %v", err)
		}

		e.checkLate("chan-failover")
	})

	t.Run("incoming call created as ringing", func(t *testing.T) {
		e := newRingUpEnv(t)
		e.addChannel(ringUpChannel, channel.TypeCall, ari.ChannelStateRing, nil)
		e.addCall(func(c *call.Call) {
			c.Status = call.StatusRinging
			c.Direction = call.DirectionIncoming
		})

		e.checkLate(ringUpChannel)
	})
}

func Test_ringUpRace_redeliveredUp(t *testing.T) {
	e := newRingUpEnv(t)
	e.outgoing(nil)
	// the instance died after the channel write: the channel is Up and the call is not answered yet.
	if err := e.db.ChannelSetStateAnswer(e.ctx, ringUpChannel, ari.ChannelStateUp); err != nil {
		t.Fatalf("could not set the channel state. err: %v", err)
	}

	e.up()

	e.checkAnswered()
	e.checkFlowStarts(1)
}

func Test_ringUpRace_earlyExecutionWithoutRinging(t *testing.T) {
	e := newRingUpEnv(t)
	e.outgoing(ringUpEarly)

	e.up()

	e.checkAnswered()
	e.checkFlowStarts(1)
}

func Test_ringUpRace_normalOrder(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprintf("early_execution_%t", early), func(t *testing.T) {
			e := newRingUpEnv(t)
			e.outgoing(func(c *call.Call) {
				if early {
					ringUpEarly(c)
				}
			})

			e.ringing()
			startsAtRinging := e.flowStarts
			e.up()

			e.checkAnswered()
			e.checkFlowStarts(1)
			if early != (startsAtRinging == 1) {
				t.Errorf("Wrong flow start point. starts at ringing: %d", startsAtRinging)
			}
			if expect := []string{call.EventTypeCallRinging, call.EventTypeCallProgressing}; !slices.Equal(e.eventTypes(), expect) {
				t.Errorf("Wrong events. expect: %v, got: %v", expect, e.eventTypes())
			}
			c := e.dbCall()
			if c.TMRinging == nil || c.TMProgressing == nil || !c.TMRinging.Before(*c.TMProgressing) {
				t.Errorf("Wrong times. ringing: %v, progressing: %v", c.TMRinging, c.TMProgressing)
			}
			if logs := e.errorLogs(); len(logs) != 0 {
				t.Errorf("Wrong logs. got: %v", logs)
			}
		})
	}
}

func Test_ringUpRace_joinChannel(t *testing.T) {
	e := newRingUpEnv(t)
	e.addChannel("chan-join", channel.TypeJoin, ari.ChannelStateDown, func(cn *channel.Channel) {
		cn.StasisData[channel.StasisDataTypeContext] = string(channel.ContextJoinCall)
		cn.StasisData[channel.StasisDataTypeBridgeID] = ringUpCallBridge
	})
	e.hooks.afterStateAnswer = func() { e.deliver("chan-join", ari.ChannelStateRinging) }

	e.deliver("chan-join", ari.ChannelStateUp)

	if e.answered[ringUpPeerChannel] != 1 {
		t.Errorf("Wrong actions. The peer was not answered. answered: %v", e.answered)
	}
}

func Test_ringUpRace_recoveryChannel(t *testing.T) {
	e := newRingUpEnv(t)
	e.addCall(func(c *call.Call) {
		c.ChannelID = "chan-old"
		c.Status = call.StatusProgressing
	})
	e.addChannel("chan-recovery", channel.TypeCall, ari.ChannelStateDown, func(cn *channel.Channel) {
		cn.StasisData[channel.StasisDataTypeContext] = string(channel.ContextCallRecovery)
		cn.StasisData[channel.StasisDataTypeCallID] = e.callID.String()
		cn.StasisData[channel.StasisDataTypeRecoveryChannelID] = "chan-old"
	})
	e.hooks.afterStateAnswer = func() { e.deliver("chan-recovery", ari.ChannelStateRinging) }

	e.deliver("chan-recovery", ari.ChannelStateUp)

	if c := e.dbCall(); c.ChannelID != "chan-recovery" {
		t.Errorf("Wrong call. The call was not switched. channel_id: %s", c.ChannelID)
	}
}
