package connecthandler

import (
	"context"
	"errors"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/connectwait"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

// A lookup or a step which fails never goes further, so a lost signal leaves the call to its dial timeout.
func Test_Judge_failure(t *testing.T) {
	flowID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000001")
	masterID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000002")
	confbridgeID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000003")
	legID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000004")
	actionID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000005")
	sessionID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000006")
	otherFlowID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000007")

	errTest := errors.New("test")

	// the steps of a judgement in their order. the step named by failAt fails.
	steps := []string{
		"record", "calls", "groupcalls", "session index", "session", "master", "confbridge",
		"transfer groupcalls", "transfer flow", "channel", "hangup", "terminate", "close",
	}

	for _, failAt := range steps {
		t.Run(failAt, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			cache := cachehandler.NewMockCacheHandler(mc)
			channelH := channelhandler.NewMockChannelHandler(mc)
			confbH := confbridgehandler.NewMockConfbridgeHandler(mc)
			pushH := pushringhandler.NewMockPushRingHandler(mc)

			h := NewConnectHandler(req, db, cache, channelH, confbH, pushH)
			hungUp := false
			h.SetHangup(func(context.Context, uuid.UUID, ari.ChannelCause) error {
				if failAt == "hangup" {
					return errTest
				}
				hungUp = true
				return nil
			})

			// every step before the failing one succeeds, and no step after it is allowed.
			reached := false
			expect := func(step string, register func(err error)) {
				if reached {
					return
				}
				if step == failAt {
					reached = true
					register(errTest)
					return
				}
				register(nil)
			}

			expect("record", func(err error) {
				cache.EXPECT().ConnectWaitGet(gomock.Any(), flowID).Return(&connectwait.Wait{
					FlowID: flowID, MasterCallID: masterID, MasterActionID: actionID, ConfbridgeID: confbridgeID, CallIDs: []uuid.UUID{legID},
				}, err)
			})
			expect("calls", func(err error) {
				db.EXPECT().CallList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return([]*call.Call{
					{Identity: commonidentity.Identity{ID: legID}, ChannelID: "leg", Status: call.StatusHangup},
				}, err)
			})
			expect("groupcalls", func(err error) {
				db.EXPECT().GroupcallList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return(nil, err)
			})
			expect("session index", func(err error) {
				cache.EXPECT().PushRingSessionIDsGet(gomock.Any(), masterID, flowID).Return(sessionID, sessionID, err)
			})
			expect("session", func(err error) {
				cache.EXPECT().PushRingSessionGet(gomock.Any(), sessionID).Return(&pushring.Session{ID: sessionID, State: pushring.StatePushFailed}, err)
			})
			expect("master", func(err error) {
				db.EXPECT().CallGetFromDB(gomock.Any(), masterID).Return(&call.Call{
					Identity: commonidentity.Identity{ID: masterID},
					Status:   call.StatusRinging,
					Source:   commonaddress.Address{Target: "caller"},
					Action:   fmaction.Action{ID: actionID},
					Data:     map[call.DataType]string{call.DataTypeConnectFailureResponse: "true"},
				}, err)
			})
			expect("confbridge", func(err error) {
				db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), confbridgeID).Return(&confbridge.Confbridge{ReferenceType: confbridge.ReferenceTypeCall}, err)
			})
			expect("transfer groupcalls", func(err error) {
				db.EXPECT().GroupcallList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return([]*groupcall.Groupcall{
					{FlowID: otherFlowID, Source: &commonaddress.Address{Target: "caller"}},
				}, err)
			})
			expect("transfer flow", func(err error) {
				req.EXPECT().FlowV1FlowGet(gomock.Any(), otherFlowID).Return(&fmflow.Flow{Type: fmflow.TypeFlow}, err)
			})
			expect("channel", func(err error) {
				channelH.EXPECT().Get(gomock.Any(), "leg").Return(&channel.Channel{HangupCause: ari.ChannelCauseUserBusy}, err)
			})
			if failAt == "hangup" {
				reached = true
			}
			expect("terminate", func(err error) {
				confbH.EXPECT().Terminating(gomock.Any(), confbridgeID).Return(nil, err)
			})
			expect("close", func(err error) {
				pushH.EXPECT().Close(gomock.Any(), sessionID).Return(err)
			})

			if err := h.Judge(context.Background(), flowID); err == nil {
				t.Errorf("Wrong match. expect: error, got: ok")
			}
			if failAt != "terminate" && failAt != "close" && hungUp {
				t.Errorf("the caller was ended although a step failed")
			}
		})
	}
}

// The wait is not recorded without its confbridge or its caller.
func Test_Start_failure(t *testing.T) {
	flowID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-000000000001")
	masterID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-000000000002")
	confbridgeID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-000000000003")
	errTest := errors.New("test")

	join := fmaction.Action{Type: fmaction.TypeConfbridgeJoin, Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{ConfbridgeID: confbridgeID})}
	answer := fmaction.Action{Type: fmaction.TypeAnswer}

	tests := []struct {
		name    string
		actions []fmaction.Action
		flowErr error
		callErr error
		setErr  error
	}{
		{name: "no flow", flowErr: errTest},
		{name: "a flow which joins no confbridge", actions: []fmaction.Action{answer}},
		{name: "no caller", actions: []fmaction.Action{answer, join}, callErr: errTest},
		{name: "the record is not written", actions: []fmaction.Action{join}, setErr: errTest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			cache := cachehandler.NewMockCacheHandler(mc)
			h := NewConnectHandler(req, db, cache, nil, nil, nil)

			req.EXPECT().FlowV1FlowGet(gomock.Any(), flowID).Return(&fmflow.Flow{Actions: tt.actions}, tt.flowErr)
			if tt.flowErr == nil && len(tt.actions) > 0 && tt.actions[len(tt.actions)-1].Type == fmaction.TypeConfbridgeJoin {
				db.EXPECT().CallGetFromDB(gomock.Any(), masterID).Return(&call.Call{}, tt.callErr)
				if tt.callErr == nil {
					cache.EXPECT().ConnectWaitSet(gomock.Any(), gomock.Any()).Return(tt.setErr)
				}
			}

			h.Start(context.Background(), masterID, flowID, nil, nil, 0)
			h.Wait() // nothing is judged: no ConnectWaitGet is expected.
		})
	}
}

// The states which keep the caller, and the ones which are passed over on the way to the release.
func Test_Judge_state(t *testing.T) {
	flowID := uuid.FromStringOrNil("cccccccc-0000-0000-0000-000000000001")
	masterID := uuid.FromStringOrNil("cccccccc-0000-0000-0000-000000000002")
	confbridgeID := uuid.FromStringOrNil("cccccccc-0000-0000-0000-000000000003")
	legID := uuid.FromStringOrNil("cccccccc-0000-0000-0000-000000000004")
	actionID := uuid.FromStringOrNil("cccccccc-0000-0000-0000-000000000005")
	sessionID := uuid.FromStringOrNil("cccccccc-0000-0000-0000-000000000006")

	type state struct {
		groupcall  *groupcall.Groupcall
		sessionID  uuid.UUID
		sessionErr error
		confbridge confbridge.Confbridge
		channelErr error
		direct     bool
		noHangup   bool
		transfer   []*groupcall.Groupcall
	}

	tests := []struct {
		name          string
		change        func(s *state)
		expectRelease bool
		expectError   bool
	}{
		{"released", func(*state) {}, true, false},
		{"another groupcall of the connect itself", func(s *state) { s.transfer = []*groupcall.Groupcall{{FlowID: flowID}} }, true, false},
		{"an answered groupcall", func(s *state) {
			s.groupcall = &groupcall.Groupcall{Status: groupcall.StatusHangup, AnswerCallID: legID}
		}, false, false},
		{"a master without a push session", func(s *state) { s.sessionID = uuid.Nil }, true, false},
		{"an expired push session", func(s *state) { s.sessionErr = pushring.ErrSessionNotFound }, true, false},
		{"a confbridge which is ending", func(s *state) { s.confbridge.Status = confbridge.StatusTerminating }, false, false},
		{"the caller and the leg in the confbridge", func(s *state) {
			s.confbridge.ChannelCallIDs = map[string]uuid.UUID{"a": masterID, "b": legID}
		}, true, false},
		{"a leg without a channel", func(s *state) {
			s.direct = true
			s.channelErr = dbhandler.ErrNotFound
		}, true, false},
		{"no hang up function", func(s *state) {
			s.direct = true
			s.noHangup = true
			s.channelErr = dbhandler.ErrNotFound
		}, false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &state{sessionID: sessionID, confbridge: confbridge.Confbridge{ReferenceType: confbridge.ReferenceTypeCall}}
			tt.change(s)

			mc := gomock.NewController(t)
			db := dbhandler.NewMockDBHandler(mc)
			cache := cachehandler.NewMockCacheHandler(mc)
			channelH := channelhandler.NewMockChannelHandler(mc)
			confbH := confbridgehandler.NewMockConfbridgeHandler(mc)
			pushH := pushringhandler.NewMockPushRingHandler(mc)

			h := NewConnectHandler(nil, db, cache, channelH, confbH, pushH)
			if !s.noHangup {
				h.SetHangup(func(context.Context, uuid.UUID, ari.ChannelCause) error { return nil })
			}

			groupcalls := []*groupcall.Groupcall{}
			if s.groupcall != nil {
				groupcalls = append(groupcalls, s.groupcall)
			}
			master := &call.Call{
				Identity: commonidentity.Identity{ID: masterID},
				Status:   call.StatusRinging,
				Action:   fmaction.Action{ID: actionID},
				Data:     map[call.DataType]string{},
			}
			if s.direct {
				master.Data[call.DataTypeConnectFailureResponse] = "true"
			}

			cache.EXPECT().ConnectWaitGet(gomock.Any(), flowID).Return(&connectwait.Wait{FlowID: flowID, MasterCallID: masterID, MasterActionID: actionID, ConfbridgeID: confbridgeID}, nil)
			db.EXPECT().CallList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return([]*call.Call{{Identity: commonidentity.Identity{ID: legID}, ChannelID: "leg", Status: call.StatusHangup}}, nil)
			db.EXPECT().GroupcallList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return(groupcalls, nil)
			cache.EXPECT().PushRingSessionIDsGet(gomock.Any(), masterID, flowID).Return(uuid.Nil, s.sessionID, nil).AnyTimes()
			cache.EXPECT().PushRingSessionGet(gomock.Any(), sessionID).Return(&pushring.Session{ID: sessionID, State: pushring.StatePushFailed}, s.sessionErr).AnyTimes()
			db.EXPECT().CallGetFromDB(gomock.Any(), masterID).Return(master, nil).AnyTimes()
			db.EXPECT().ConfbridgeGetFromDB(gomock.Any(), confbridgeID).Return(&s.confbridge, nil).AnyTimes()
			db.EXPECT().GroupcallList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return(s.transfer, nil).AnyTimes()
			channelH.EXPECT().Get(gomock.Any(), "leg").Return(nil, s.channelErr).AnyTimes()
			pushH.EXPECT().Close(gomock.Any(), sessionID).Return(nil).AnyTimes()
			if tt.expectRelease {
				confbH.EXPECT().Terminating(gomock.Any(), confbridgeID).Return(nil, nil)
			}

			if err := h.Judge(context.Background(), flowID); (err != nil) != tt.expectError {
				t.Errorf("Wrong error. expect: %t, got: %v", tt.expectError, err)
			}
		})
	}
}

// A judgement in the background only logs its failure, and an option which cannot be read joins no confbridge.
func Test_LegEnded_failure(t *testing.T) {
	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	h := NewConnectHandler(nil, nil, cache, nil, nil, nil)

	cache.EXPECT().ConnectWaitGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("test"))
	h.LegEnded(context.Background(), uuid.Nil)
	h.Wait()

	if id := joinedConfbridgeID(fmaction.Action{Type: fmaction.TypeConfbridgeJoin, Option: map[string]any{"confbridge_id": 1}}); id != uuid.Nil {
		t.Errorf("Wrong match. expect: nil id, got: %s", id)
	}
}
