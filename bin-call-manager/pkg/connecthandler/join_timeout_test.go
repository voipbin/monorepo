package connecthandler

import (
	"context"
	"errors"
	"testing"
	"time"

	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/connectwait"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_Start_joinTimeout(t *testing.T) {
	flowID := uuid.Must(uuid.NewV4())
	masterID := uuid.Must(uuid.NewV4())
	confbridgeID := uuid.Must(uuid.NewV4())
	join := fmaction.Action{Type: fmaction.TypeConfbridgeJoin, Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{ConfbridgeID: confbridgeID})}

	tests := []struct {
		name    string
		timeout int
		setErr  error
		joinErr error

		expectStore bool
	}{
		{name: "stored after the record", timeout: 150, expectStore: true},
		{name: "default wait is not stored", timeout: 0},
		{name: "no record, no longer wait", timeout: 150, setErr: errors.New("test")},
		{name: "store failure keeps the judgement", timeout: 150, joinErr: errors.New("test"), expectStore: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			cache := cachehandler.NewMockCacheHandler(mc)
			h := NewConnectHandler(req, db, cache, nil, nil, nil)

			req.EXPECT().FlowV1FlowGet(gomock.Any(), flowID).Return(&fmflow.Flow{Actions: []fmaction.Action{join}}, nil)
			db.EXPECT().CallGetFromDB(gomock.Any(), masterID).Return(&call.Call{}, nil)
			record := cache.EXPECT().ConnectWaitSet(gomock.Any(), gomock.Any()).Return(tt.setErr)
			if tt.expectStore {
				cache.EXPECT().ConnectJoinTimeoutSet(gomock.Any(), confbridgeID, masterID, tt.timeout).Return(tt.joinErr).After(record)
			}
			if tt.setErr == nil {
				// the judgement of the start.
				cache.EXPECT().ConnectWaitGet(gomock.Any(), flowID).Return(nil, nil)
			}

			h.Start(context.Background(), masterID, flowID, nil, nil, tt.timeout)
			h.Wait()
		})
	}
}

func Test_JoinTimeout(t *testing.T) {
	ctx := context.Background()
	confbridgeID := uuid.Must(uuid.NewV4())
	callID := uuid.Must(uuid.NewV4())

	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	h := NewConnectHandler(nil, nil, cache, nil, nil, nil)

	cache.EXPECT().ConnectJoinTimeoutGet(ctx, confbridgeID, callID).Return(150, nil)
	if res := h.JoinTimeout(ctx, confbridgeID, callID); res != 150 {
		t.Errorf("expect 150, got %d", res)
	}

	cache.EXPECT().ConnectJoinTimeoutGet(ctx, confbridgeID, callID).Return(150, errors.New("test"))
	if res := h.JoinTimeout(ctx, confbridgeID, callID); res != 0 {
		t.Errorf("expect 0, got %d", res)
	}
}

func Test_Answered(t *testing.T) {
	ctx := context.Background()
	flowID := uuid.Must(uuid.NewV4())
	wait := &connectwait.Wait{FlowID: flowID, CustomerID: uuid.Must(uuid.NewV4())}
	now := time.Now()
	id := uuid.Must(uuid.NewV4())

	tests := []struct {
		name string

		wait         *connectwait.Wait
		waitErr      error
		calls        []*call.Call
		callErr      error
		groupcalls   []*groupcall.Groupcall
		groupcallErr error

		expect bool
	}{
		{name: "not a connect"},
		{name: "record read failure", waitErr: errors.New("test")},
		{name: "call list failure", wait: wait, callErr: errors.New("test")},
		{name: "groupcall list failure", wait: wait, groupcallErr: errors.New("test")},
		{name: "still ringing", wait: wait, calls: []*call.Call{{Status: call.StatusRinging}}, groupcalls: []*groupcall.Groupcall{{}}},
		{name: "a call was answered and left", wait: wait, calls: []*call.Call{{Status: call.StatusHangup, TMProgressing: &now}}, expect: true},
		{name: "a groupcall was answered by a call", wait: wait, groupcalls: []*groupcall.Groupcall{{AnswerCallID: id}}, expect: true},
		{name: "a groupcall was answered by a chained groupcall", wait: wait, groupcalls: []*groupcall.Groupcall{{AnswerGroupcallID: id}}, expect: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			db := dbhandler.NewMockDBHandler(mc)
			cache := cachehandler.NewMockCacheHandler(mc)
			h := NewConnectHandler(nil, db, cache, nil, nil, nil)

			cache.EXPECT().ConnectWaitGet(ctx, flowID).Return(tt.wait, tt.waitErr)
			if tt.wait != nil {
				db.EXPECT().CallList(ctx, uint64(listSize), "", gomock.Any()).Return(tt.calls, tt.callErr)
				if tt.callErr == nil {
					db.EXPECT().GroupcallList(ctx, uint64(listSize), "", gomock.Any()).Return(tt.groupcalls, tt.groupcallErr)
				}
			}

			if res := h.Answered(ctx, flowID); res != tt.expect {
				t.Errorf("expect %t, got %t", tt.expect, res)
			}
		})
	}
}
