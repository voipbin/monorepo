package callhandler

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_isSIPPrivacyHidingCallerID(t *testing.T) {
	tests := []struct {
		value  string
		expect bool
	}{
		{"", false},
		{"id", true},
		{"ID", true},
		{" id ", true},
		{"user", true},
		{"id;critical", true},
		{"user;id", true},
		{"header;id", true},
		{"none", false},
		{"none;id", true},
		{"header", false},
		{"session", false},
		{"critical", false},
		{"history", false},
		{"header;session;critical", false},
		// the dialplan replaces "," with "_"
		{"id_critical", true},
		{"header_ user", true},
		{"none_history", false},
		// not a token
		{"identity", false},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := isSIPPrivacyHidingCallerID(tt.value); got != tt.expect {
				t.Errorf("Wrong match. value: %q, expect: %v, got: %v", tt.value, tt.expect, got)
			}
		})
	}
}

func Test_resolveAnonymous(t *testing.T) {
	errDB := errors.New("db error")

	tests := []struct {
		name string

		option      call.AnonymousOption
		masterID    uuid.UUID
		destination commonaddress.Type

		lookup    bool
		master    *call.Call
		lookupErr error

		expect    bool
		expectErr error
	}{
		{"yes needs no lookup", call.AnonymousOptionYes, privacyTestMasterID, commonaddress.TypeTel, false, nil, nil, true, nil},
		{"no needs no lookup", call.AnonymousOptionNo, privacyTestMasterID, commonaddress.TypeTel, false, nil, nil, false, nil},
		{"sip destination needs no lookup", call.AnonymousOptionAuto, privacyTestMasterID, commonaddress.TypeSIP, false, nil, nil, false, nil},
		{"yes_tel hides a tel destination without lookup", call.AnonymousOption("yes_tel"), privacyTestMasterID, commonaddress.TypeTel, false, nil, nil, true, nil},
		{"yes_tel keeps a sip destination", call.AnonymousOption("yes_tel"), privacyTestMasterID, commonaddress.TypeSIP, false, nil, nil, false, nil},
		{"yes_tel keeps an extension destination", call.AnonymousOption("yes_tel"), privacyTestMasterID, commonaddress.TypeExtension, false, nil, nil, false, nil},
		{"no master", call.AnonymousOptionAuto, uuid.Nil, commonaddress.TypeTel, false, nil, nil, false, nil},
		{"master asked for privacy", call.AnonymousOptionAuto, privacyTestMasterID, commonaddress.TypeTel, true, privacyRequestedMaster(), nil, true, nil},
		{"master not found", call.AnonymousOptionAuto, privacyTestMasterID, commonaddress.TypeTel, true, nil, dbhandler.ErrNotFound, false, nil},
		{"master lookup fails", call.AnonymousOptionAuto, privacyTestMasterID, commonaddress.TypeTel, true, nil, errDB, false, errDB},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCov2bHandler(t)
			ctx := context.Background()
			if tt.lookup {
				m.db.EXPECT().CallGet(ctx, tt.masterID).Return(tt.master, tt.lookupErr)
			}

			got, err := h.resolveAnonymous(ctx, tt.option, tt.masterID, tt.destination)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
			if got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

// Test_startCallTypeFlow_callerIDPrivacy pins what an incoming call remembers about the Privacy header.
func Test_startCallTypeFlow_callerIDPrivacy(t *testing.T) {
	customerID := privacyTestCustomerID
	flowID := privacyTestFlowID
	callID := privacyTestCallID
	const chID = "ch-privacy"

	requested := map[call.DataType]string{call.DataTypeCallerIDPrivacyRequested: "true"}

	tests := []struct {
		name string

		privacy    string
		sourceName string
		direct     bool
		nilData    bool

		expectData map[call.DataType]string
	}{
		{name: "id", privacy: "id", expectData: requested},
		{name: "id without data from the caller", privacy: "id", nilData: true, expectData: requested},
		{name: "none", privacy: "none", expectData: map[call.DataType]string{}},
		{name: "anonymous From without a Privacy header", sourceName: "anonymous", expectData: map[call.DataType]string{}},
		{name: "direct connect keeps its data", privacy: "user", direct: true, expectData: map[call.DataType]string{
			call.DataTypeCallerIDPrivacyRequested: "true",
			call.DataTypeConnectFailureResponse:   "true",
		}},
		{name: "direct connect without request", direct: true, expectData: map[call.DataType]string{
			call.DataTypeConnectFailureResponse: "true",
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCov2bHandler(t)
			ctx := context.Background()

			cn := &channel.Channel{
				ID:         chID,
				AsteriskID: "ast-privacy",
				StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeSIPPrivacy: tt.privacy},
			}
			source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: privacyTestSource, TargetName: tt.sourceName}
			destination := &commonaddress.Address{Type: commonaddress.TypeTel, Target: privacyTestDestination}

			m.util.EXPECT().UUIDCreate().Return(callID).AnyTimes()
			m.req.EXPECT().CustomerV1CustomerGet(ctx, customerID).Return(&cucustomer.Customer{ID: customerID, Status: cucustomer.StatusActive}, nil)
			m.req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, customerID, gomock.Any(), gomock.Any(), 1).Return(true, nil)
			m.bridge.EXPECT().Start(ctx, "ast-privacy", callID.String(), gomock.Any(), gomock.Any()).Return(&bridge.Bridge{ID: callID.String()}, nil)
			m.bridge.EXPECT().ChannelJoin(ctx, callID.String(), chID, "", false, false).Return(nil)
			m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, customerID, gomock.Any()).Return(nil, nil)
			m.req.EXPECT().FlowV1ActiveflowCreate(ctx, uuid.Nil, customerID, flowID, fmactiveflow.ReferenceTypeCall, callID, uuid.Nil, nil, "", fmactiveflow.WebhookMethodNone).Return(&fmactiveflow.Activeflow{}, nil)

			// the call creation fails, so the test ends right after the data is seen.
			var data map[call.DataType]string
			m.db.EXPECT().CallCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *call.Call) error {
				data = c.Data
				return fmt.Errorf("stop here")
			})
			m.bridge.EXPECT().Destroy(ctx, callID.String()).Return(nil)
			m.channel.EXPECT().HangingUp(ctx, chID, gomock.Any()).Return(nil, nil)

			switch {
			case tt.direct:
				h.startDirectConnectFlow(ctx, cn, customerID, flowID, source, destination)
			case tt.nilData:
				h.startCallTypeFlowWithOwner(ctx, cn, customerID, flowID, source, destination, nil, nil, nil, nil)
			default:
				h.startCallTypeFlow(ctx, cn, customerID, flowID, source, destination, nil)
			}

			if !reflect.DeepEqual(data, tt.expectData) {
				t.Errorf("Wrong data. expect: %v, got: %v", tt.expectData, data)
			}
		})
	}
}

// Test_callerIDPrivacyRequest_notInWebhook pins that the stored request is internal only.
func Test_callerIDPrivacyRequest_notInWebhook(t *testing.T) {
	res, err := privacyRequestedMaster().CreateWebhookEvent()
	if err != nil {
		t.Fatalf("Could not create the webhook event. err: %v", err)
	}

	if strings.Contains(string(res), "privacy") {
		t.Errorf("The webhook message exposes the privacy request: %s", res)
	}
}
