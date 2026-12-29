package callhandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	bmbilling "monorepo/bin-billing-manager/models/billing"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	nmnumber "monorepo/bin-number-manager/models/number"
	rmprovider "monorepo/bin-route-manager/models/provider"
	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/common"
	outboundconfig "monorepo/bin-call-manager/models/outboundconfig"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/outboundconfighandler"
)

const (
	privacyTestSource      = "+14155550100"
	privacyTestDestination = "+821100000001"
)

var (
	privacyTestCallID     = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000001")
	privacyTestCustomerID = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000002")
	privacyTestMasterID   = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000003")
	privacyTestFlowID     = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000004")
	privacyTestRouteID    = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000005")
	privacyTestProviderID = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000006")
	privacyTestGroupID    = uuid.FromStringOrNil("18770000-0000-4000-8000-000000000007")
)

// privacyRequestedMaster returns an incoming call that asked to hide its caller ID.
func privacyRequestedMaster() *call.Call {
	return &call.Call{
		Identity:  commonidentity.Identity{ID: privacyTestMasterID, CustomerID: privacyTestCustomerID},
		Direction: call.DirectionIncoming,
		Data:      map[call.DataType]string{"caller_id_privacy_requested": "true"},
	}
}

type outgoingPrivacyResult struct {
	call      *call.Call
	variables map[string]string
	err       error
}

// runOutgoingPrivacy creates a tel call with a master call and returns the created call and the channel variables.
// When masterErr is set, the master lookup fails and nothing may be created.
func runOutgoingPrivacy(t *testing.T, anonymous string, groupcallID uuid.UUID, master *call.Call, masterErr error) outgoingPrivacyResult {
	t.Helper()

	mc := gomock.NewController(t)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockChannel := channelhandler.NewMockChannelHandler(mc)
	mockOutboundConfig := outboundconfighandler.NewMockOutboundConfigHandler(mc)

	h := &callHandler{
		utilHandler:           mockUtil,
		reqHandler:            mockReq,
		notifyHandler:         mockNotify,
		db:                    mockDB,
		channelHandler:        mockChannel,
		outboundConfigHandler: mockOutboundConfig,
	}
	ctx := context.Background()
	source := commonaddress.Address{Type: commonaddress.TypeTel, Target: privacyTestSource, TargetName: "src name"}
	destination := commonaddress.Address{Type: commonaddress.TypeTel, Target: privacyTestDestination}

	mockReq.EXPECT().CustomerV1CustomerGet(ctx, privacyTestCustomerID).Return(&cucustomer.Customer{
		ID:                         privacyTestCustomerID,
		Status:                     cucustomer.StatusActive,
		IdentityVerificationStatus: cucustomer.IdentityVerificationStatusVerified,
	}, nil)
	mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, privacyTestCustomerID, bmbilling.ReferenceTypeCall, gomock.Any(), 1).Return(true, nil)
	mockOutboundConfig.EXPECT().GetByCustomerID(ctx, privacyTestCustomerID).Return(&outboundconfig.OutboundConfig{
		DestinationWhitelist: []string{"kr"},
	}, nil)
	mockReq.EXPECT().RouteV1DialrouteList(ctx, gomock.Any(), gomock.Any()).Return([]rmroute.Route{{ID: privacyTestRouteID, ProviderID: privacyTestProviderID}}, nil)

	if masterErr != nil {
		mockDB.EXPECT().CallGet(ctx, privacyTestMasterID).Return(nil, masterErr)
		res, err := h.CreateCallOutgoing(ctx, privacyTestCallID, privacyTestCustomerID, privacyTestFlowID, uuid.Nil, privacyTestMasterID, groupcallID, source, destination, false, false, anonymous, nil, nil, 0)
		return outgoingPrivacyResult{call: res, err: err}
	}

	mockReq.EXPECT().FlowV1ActiveflowCreate(ctx, uuid.Nil, privacyTestCustomerID, privacyTestFlowID, fmactiveflow.ReferenceTypeCall, privacyTestCallID, uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any()).Return(&fmactiveflow.Activeflow{
		CurrentAction: fmaction.Action{ID: fmaction.IDStart},
	}, nil)
	mockUtil.EXPECT().UUIDCreate().Return(privacyTestCallID)
	mockReq.EXPECT().NumberV1NumberList(ctx, "", uint64(1), gomock.Any()).Return([]nmnumber.Number{{Number: privacyTestSource}}, nil)
	mockReq.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, privacyTestCustomerID, destination).Return(&amagent.Agent{}, nil)

	var created *call.Call
	mockDB.EXPECT().CallCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *call.Call) error {
		created = c
		return nil
	})
	mockDB.EXPECT().CallGet(ctx, privacyTestCallID).DoAndReturn(func(context.Context, uuid.UUID) (*call.Call, error) {
		return created, nil
	}).AnyTimes()
	mockDB.EXPECT().CallGet(ctx, privacyTestMasterID).Return(master, nil).AnyTimes()
	mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	mockReq.EXPECT().CallV1CallHealth(ctx, privacyTestCallID, defaultHealthDelay, 0).Return(nil)
	mockReq.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockDB.EXPECT().CallTXStart(ctx, privacyTestMasterID).Return(nil, &call.Call{}, nil)
	mockDB.EXPECT().CallTXAddChainedCallID(ctx, gomock.Any(), privacyTestMasterID, privacyTestCallID).Return(nil)
	mockDB.EXPECT().CallSetMasterCallID(ctx, privacyTestCallID, privacyTestMasterID).Return(nil)
	mockDB.EXPECT().CallTXFinish(gomock.Any(), true)
	mockReq.EXPECT().RouteV1ProviderGet(ctx, privacyTestProviderID).Return(&rmprovider.Provider{Hostname: "carrier.example.com"}, nil)

	var variables map[string]string
	mockChannel.EXPECT().StartChannel(ctx, requesthandler.AsteriskIDCall, gomock.Any(), gomock.Any(), gomock.Any(), "", "", "", gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ string, _ string, _ string, _ string, _ string, _ string, v map[string]string) (*channel.Channel, error) {
			variables = v
			return &channel.Channel{}, nil
		})

	res, err := h.CreateCallOutgoing(ctx, privacyTestCallID, privacyTestCustomerID, privacyTestFlowID, uuid.Nil, privacyTestMasterID, groupcallID, source, destination, false, false, anonymous, nil, nil, 0)
	return outgoingPrivacyResult{call: res, variables: variables, err: err}
}

func Test_CreateCallOutgoing_inheritsIncomingPrivacy(t *testing.T) {
	anonymousVariables := map[string]string{
		"CALLERID(name)":                        "Anonymous",
		"CALLERID(num)":                         "anonymous",
		"CALLERID(pres)":                        "prohib",
		"PJSIP_HEADER(add,P-Asserted-Identity)": "<tel:" + privacyTestSource + ">",
		"PJSIP_HEADER(add,Privacy)":             "id",
		"PJSIP_HEADER(add," + common.SIPHeaderSDPTransport + ")": "RTP/AVP",
	}
	visibleVariables := map[string]string{
		"CALLERID(name)": "src name",
		"CALLERID(num)":  privacyTestSource,
		"PJSIP_HEADER(add," + common.SIPHeaderSDPTransport + ")": "RTP/AVP",
	}

	outgoingMaster := privacyRequestedMaster()
	outgoingMaster.Direction = call.DirectionOutgoing

	tests := []struct {
		name string

		anonymous   string
		groupcallID uuid.UUID
		master      *call.Call

		expectAnonymous string
		expectVariables map[string]string
	}{
		{"empty option inherits", "", uuid.Nil, privacyRequestedMaster(), "true", anonymousVariables},
		{"auto inherits", "auto", uuid.Nil, privacyRequestedMaster(), "true", anonymousVariables},
		{"unknown value is auto", "bogus", uuid.Nil, privacyRequestedMaster(), "true", anonymousVariables},
		{"groupcall leg inherits", "auto", privacyTestGroupID, privacyRequestedMaster(), "true", anonymousVariables},
		{"yes", "yes", uuid.Nil, &call.Call{}, "true", anonymousVariables},
		{"yes_tel hides without a request on the master", "yes_tel", uuid.Nil, &call.Call{Direction: call.DirectionIncoming}, "true", anonymousVariables},
		{"no never hides", "no", uuid.Nil, privacyRequestedMaster(), "false", visibleVariables},
		{"incoming call without request", "auto", uuid.Nil, &call.Call{Direction: call.DirectionIncoming}, "false", visibleVariables},
		{"outgoing master", "auto", uuid.Nil, outgoingMaster, "false", visibleVariables},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runOutgoingPrivacy(t, tt.anonymous, tt.groupcallID, tt.master, nil)
			if res.err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", res.err)
			}
			if got := res.call.Data[call.DataTypeAnonymous]; got != tt.expectAnonymous {
				t.Errorf("Wrong anonymous data. expect: %s, got: %s", tt.expectAnonymous, got)
			}
			if res.call.Source.Target != privacyTestSource {
				t.Errorf("Wrong source. expect: %s, got: %s", privacyTestSource, res.call.Source.Target)
			}
			if !reflect.DeepEqual(res.variables, tt.expectVariables) {
				t.Errorf("Wrong variables.\nexpect: %v\ngot: %v", tt.expectVariables, res.variables)
			}
		})
	}
}

func Test_CreateCallOutgoing_privacyLookupFailure(t *testing.T) {
	errLookup := errors.New("db error")

	res := runOutgoingPrivacy(t, "auto", uuid.Nil, nil, errLookup)
	if res.call != nil {
		t.Errorf("Wrong match. expect: nil call, got: %v", res.call)
	}
	if !errors.Is(res.err, errLookup) {
		t.Errorf("Wrong match. expect: %v, got: %v", errLookup, res.err)
	}
}
