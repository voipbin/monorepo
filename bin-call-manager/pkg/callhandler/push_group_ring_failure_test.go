package callhandler

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

// Every failure of an accept rejects the app and releases the claim of the ring: before the call exists the leg is
// removed from the groupcall, after it exists the call is hung up.
func Test_startIncomingGroupRing_failures(t *testing.T) {
	errFail := errors.New("fail")

	tests := []struct {
		name string
		fail string
		// what releases the leg: "none" (never added), "count" (removed from the count), "hangup" (call hung up)
		release string
	}{
		{"customer lookup", "customer", "none"},
		{"customer not active", "status", "none"},
		{"no balance", "balance", "none"},
		{"groupcall refuses the leg", "add", "none"},
		{"bridge", "bridge", "count"},
		{"activeflow", "activeflow", "count"},
		{"call create", "create", "count"},
		{"call created but not readable", "created unreadable", "kept"},
		{"bridge after the ring was closed", "closed", "gone"},
		{"variables", "variables", "hangup"},
		{"master call ending", "master", "hangup"},
		{"groupcall stopped", "stopped", "hangup"},
		{"another answer won", "lost", "hangup"},
		{"channel answer", "answer", "hangup"},
		{"the app went away", "gone channel", "hangup"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			notify := notifyhandler.NewMockNotifyHandler(mc)
			channelMk := channelhandler.NewMockChannelHandler(mc)
			bridgeMk := bridgehandler.NewMockBridgeHandler(mc)
			groups := groupcallhandler.NewMockGroupcallHandler(mc)
			push := pushringhandler.NewMockPushRingHandler(mc)

			h := &callHandler{
				utilHandler:      utilhandler.NewUtilHandler(),
				reqHandler:       req,
				notifyHandler:    notify,
				db:               db,
				channelHandler:   channelMk,
				bridgeHandler:    bridgeMk,
				groupcallHandler: groups,
				pushRingHandler:  push,
			}

			customerID := uuid.Must(uuid.NewV4())
			masterID := uuid.Must(uuid.NewV4())
			callID := uuid.Must(uuid.NewV4())
			ring := &pushring.GroupRing{
				ID:          uuid.Must(uuid.NewV4()),
				CustomerID:  customerID,
				GroupcallID: uuid.Must(uuid.NewV4()),
				AgentID:     uuid.Must(uuid.NewV4()),
				Source:      commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000000"},
				Destination: commonaddress.Address{Type: commonaddress.TypeAgent, Target: uuid.Must(uuid.NewV4()).String()},
			}
			gc := &groupcall.Groupcall{
				Identity:     commonidentity.Identity{ID: ring.GroupcallID},
				Status:       groupcall.StatusProgressing,
				MasterCallID: masterID,
				FlowID:       uuid.Must(uuid.NewV4()),
			}
			created := &call.Call{Identity: commonidentity.Identity{ID: callID, CustomerID: customerID}, ChannelID: "app", Status: call.StatusRinging, Direction: call.DirectionOutgoing}
			master := &call.Call{Identity: commonidentity.Identity{ID: masterID}, Status: call.StatusProgressing}
			if tt.fail == "master" {
				master.Status = call.StatusHangup
			}

			status := cucustomer.StatusActive
			if tt.fail == "status" {
				status = cucustomer.StatusFrozen
			}
			var errCustomer error
			if tt.fail == "customer" {
				errCustomer = errFail
			}
			req.EXPECT().CustomerV1CustomerGet(gomock.Any(), customerID).Return(&cucustomer.Customer{ID: customerID, Status: status, Metadata: cucustomer.Metadata{RTPDebug: tt.fail == "create"}}, errCustomer)
			req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), customerID, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(tt.fail != "balance", nil)

			var errAdd error
			if tt.fail == "add" {
				errAdd = errFail
			}
			groups.EXPECT().PushRingAddCall(gomock.Any(), ring.GroupcallID, callID).AnyTimes().Return(gc, errAdd)

			var errBridge error
			if tt.fail == "bridge" || tt.fail == "closed" {
				errBridge = errFail
			}
			bridgeMk.EXPECT().Start(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&bridge.Bridge{}, errBridge)
			bridgeMk.EXPECT().ChannelJoin(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil)
			bridgeMk.EXPECT().Destroy(gomock.Any(), gomock.Any()).AnyTimes().Return(nil)

			var errFlow error
			if tt.fail == "activeflow" {
				errFlow = errFail
			}
			req.EXPECT().FlowV1ActiveflowCreate(gomock.Any(), gomock.Any(), customerID, gc.FlowID, fmactiveflow.ReferenceTypeCall, callID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&fmactiveflow.Activeflow{}, errFlow)

			var errCreate error
			if tt.fail == "create" {
				errCreate = errFail
				db.EXPECT().CallGet(gomock.Any(), callID).Return(nil, dbhandler.ErrNotFound)
			}
			if tt.fail == "created unreadable" {
				// the insert succeeded and the read back failed: the leg is left to the destroy of the channel.
				db.EXPECT().CallGet(gomock.Any(), callID).Times(2).Return(nil, errFail)
			}
			db.EXPECT().CallCreate(gomock.Any(), gomock.Any()).AnyTimes().Return(errCreate)
			db.EXPECT().CallGet(gomock.Any(), callID).AnyTimes().Return(created, nil)
			db.EXPECT().CallGet(gomock.Any(), masterID).AnyTimes().Return(master, nil)
			db.EXPECT().CallTXStart(gomock.Any(), masterID).AnyTimes().Return(nil, nil, errFail)
			notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			req.EXPECT().CallV1CallHealth(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(nil)

			var errVariables error
			if tt.fail == "variables" {
				errVariables = errFail
			}
			req.EXPECT().FlowV1VariableSetVariable(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(errVariables)

			cur := &groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerCallID: callID}
			switch tt.fail {
			case "stopped":
				cur.Status = groupcall.StatusHangingup
			case "lost":
				cur.AnswerCallID = uuid.Must(uuid.NewV4())
			}
			groups.EXPECT().Get(gomock.Any(), ring.GroupcallID).AnyTimes().Return(cur, nil)
			if tt.fail != "gone channel" {
				groups.EXPECT().AnswerCall(gomock.Any(), ring.GroupcallID, callID).AnyTimes().Return(errFail)
			}

			cnCur := &channel.Channel{ID: "app"}
			if tt.fail == "gone channel" {
				ended := time.Now()
				cnCur.TMEnd = &ended
			}
			channelMk.EXPECT().Get(gomock.Any(), "app").AnyTimes().Return(cnCur, nil)

			var errAnswer error
			if tt.fail == "answer" {
				errAnswer = errFail
			}
			channelMk.EXPECT().Answer(gomock.Any(), "app").AnyTimes().Return(errAnswer)
			channelMk.EXPECT().HangingUp(gomock.Any(), "app", gomock.Any()).AnyTimes().Return(&channel.Channel{}, nil)

			finished := 0
			push.EXPECT().GroupFinish(gomock.Any(), ring, gomock.Any()).AnyTimes().DoAndReturn(
				func(context.Context, *pushring.GroupRing, bool) bool {
					finished++
					// somebody else closed the ring already: the leg is not removed twice.
					return finished == 1 && tt.release != "gone"
				})

			switch tt.release {
			case "none":
				groups.EXPECT().PushRingEnded(gomock.Any(), ring, false)
			case "count":
				groups.EXPECT().HangupCall(gomock.Any(), ring.GroupcallID).Return(nil, errFail)
			case "hangup":
				// the call is hung up through the ordinary hangup, which removes it from the groupcall.
				db.EXPECT().CallSetStatus(gomock.Any(), callID, gomock.Any()).Return(errFail)
			}

			cn := &channel.Channel{ID: "app", State: ari.ChannelStateRing}
			if err := h.startIncomingGroupRing(ctx, cn, &pushring.TicketClaim{Group: ring, CallID: callID}); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if finished == 0 {
				t.Errorf("the claim was not released")
			}
		})
	}
}

func Test_isContactRefusal(t *testing.T) {
	outgoing := func(status call.Status) *call.Call {
		return &call.Call{Status: status, Direction: call.DirectionOutgoing, Destination: commonaddress.Address{Type: commonaddress.TypeSIP}}
	}
	tests := []struct {
		name   string
		call   *call.Call
		cause  ari.ChannelCause
		expect bool
	}{
		{"busy", outgoing(call.StatusRinging), ari.ChannelCauseUserBusy, true},
		{"declined", outgoing(call.StatusDialing), ari.ChannelCauseCallRejected, true},
		{"busy phone number", &call.Call{Status: call.StatusRinging, Direction: call.DirectionOutgoing, Destination: commonaddress.Address{Type: commonaddress.TypeTel}}, ari.ChannelCauseUserBusy, false},
		{"no answer", outgoing(call.StatusRinging), ari.ChannelCauseNoAnswer, false},
		{"cancelled by the server", outgoing(call.StatusCanceling), ari.ChannelCauseUserBusy, false},
		{"incoming", &call.Call{Status: call.StatusRinging, Direction: call.DirectionIncoming}, ari.ChannelCauseUserBusy, false},
	}
	for _, tt := range tests {
		if res := isContactRefusal(tt.call, &channel.Channel{HangupCause: tt.cause}); res != tt.expect {
			t.Errorf("%s. wrong result: %v", tt.name, res)
		}
	}
}

// a busy or declining contact of a groupcall leg is reported to the push ring before the groupcall learns of the hangup.
func Test_Hangup_reportsContactRefusal(t *testing.T) {
	ctx := context.Background()
	mc := gomock.NewController(t)
	db := dbhandler.NewMockDBHandler(mc)
	req := requesthandler.NewMockRequestHandler(mc)
	notify := notifyhandler.NewMockNotifyHandler(mc)
	bridgeMk := bridgehandler.NewMockBridgeHandler(mc)
	push := pushringhandler.NewMockPushRingHandler(mc)
	h := &callHandler{utilHandler: utilhandler.NewUtilHandler(), db: db, reqHandler: req, notifyHandler: notify, bridgeHandler: bridgeMk, pushRingHandler: push}

	c := &call.Call{
		Identity:    commonidentity.Identity{ID: uuid.Must(uuid.NewV4())},
		GroupcallID: uuid.Must(uuid.NewV4()),
		Status:      call.StatusRinging,
		Direction:   call.DirectionOutgoing,
		Destination: commonaddress.Address{Type: commonaddress.TypeSIP},
	}
	db.EXPECT().CallGetByChannelID(gomock.Any(), "sip").Return(c, nil)
	bridgeMk.EXPECT().Destroy(gomock.Any(), gomock.Any()).Return(nil)
	db.EXPECT().CallSetHangup(gomock.Any(), c.ID, gomock.Any(), gomock.Any()).AnyTimes().Return(nil)
	db.EXPECT().CallGet(gomock.Any(), c.ID).AnyTimes().Return(c, nil)
	db.EXPECT().CallGetFromDB(gomock.Any(), c.ID).AnyTimes().Return(c, nil)
	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	push.EXPECT().CallHangup(gomock.Any(), c)
	push.EXPECT().ContactRefused(gomock.Any(), c.GroupcallID)
	done := make(chan struct{})
	req.EXPECT().CallV1GroupcallHangupCall(gomock.Any(), c.GroupcallID).DoAndReturn(func(context.Context, uuid.UUID) error {
		close(done)
		return nil
	})
	req.EXPECT().FlowV1ActiveflowStop(gomock.Any(), gomock.Any()).Return(&fmactiveflow.Activeflow{}, nil)

	if _, err := h.Hangup(ctx, &channel.Channel{ID: "sip", HangupCause: ari.ChannelCauseUserBusy}); err != nil {
		t.Fatalf("could not hang up. err: %v", err)
	}
	<-done
}
