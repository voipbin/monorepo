package callhandler

import (
	"context"
	"fmt"
	"monorepo/bin-call-manager/pkg/testhelper"
	"strings"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	bmbilling "monorepo/bin-billing-manager/models/billing"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cucustomer "monorepo/bin-customer-manager/models/customer"

	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"monorepo/bin-number-manager/models/number"

	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
)

func Test_GetTypeContextIncomingCall(t *testing.T) {
	type test struct {
		name       string
		domain     string
		expectType string
	}

	tests := []test{
		{
			"normal conference",
			"conference.voipbin.net",
			domainTypeConference,
		},
		{
			"pstn",
			"pstn.voipbin.net",
			domainTypePSTN,
		},
		{
			"sip",
			"sip.voipbin.net",
			domainTypeSIP,
		},
		{
			"registrar with short suffix",
			"ab12.reg.voipbin.net",
			domainTypeRegistrar,
		},
		{
			// regression pin: legacy suffix acceptance was removed on purpose
			// (VOIP-1385 cutover, downtime accepted). A legacy uuid realm no
			// longer classifies as registrar and gets rejected.
			"legacy registrar suffix with uuid label is rejected",
			"a7be89e0-8170-4f48-ac01-a81a31c6e344.registrar.voipbin.net",
			domainTypeNone,
		},
		{
			"trunk",
			"test.trunk.voipbin.net",
			domainTypeTrunk,
		},
		{
			"None type",
			"randome-invalid-domain.voipbin.net",
			domainTypeNone,
		},
		{
			"legacy registrar suffix with non-uuid label is rejected",
			"whatever.registrar.voipbin.net",
			domainTypeNone,
		},
		{
			"bare base domain is none",
			"voipbin.net",
			domainTypeNone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := getDomainTypeIncomingCall(tt.domain)
			if res != tt.expectType {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectType, res)
			}
		})
	}
}

func Test_Start_incoming_typeConferenceStart(t *testing.T) {

	tests := []struct {
		name string

		channel *channel.Channel

		responseSource      *commonaddress.Address
		responseDestination *commonaddress.Address
		responseUUIDCall    uuid.UUID
		responseUUIDBridge  uuid.UUID
		responseBridge      *bridge.Bridge
		responseCall        *call.Call
		responseConference  *cfconference.Conference
		responseFlow        *fmflow.Flow
		responseActiveflow  *fmactiveflow.Activeflow
		responseCurTime     *time.Time

		expectActions    []fmaction.Action
		expectBridgeName string
		expectCall       *call.Call
	}{
		{
			name: "normal",

			channel: &channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "c08ce47e-9b59-11ea-89c6-f3435f55a6ea",
				Name:              "PJSIP/in-voipbin-00000999",
				DestinationNumber: "bad943d8-9b59-11ea-b409-4ba263721f17",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context": string(channel.ContextCallIncoming),
					"domain":  "conference.voipbin.net",
				},
			},

			responseSource: &commonaddress.Address{
				Type: commonaddress.TypeTel,
			},
			responseDestination: &commonaddress.Address{
				Type:   commonaddress.TypeConference,
				Target: "bad943d8-9b59-11ea-b409-4ba263721f17",
			},
			responseUUIDCall:   uuid.FromStringOrNil("666ae678-5e55-11ed-8bbd-bbd66d73cbaf"),
			responseUUIDBridge: uuid.FromStringOrNil("56b24806-5e56-11ed-9b77-cf2a442594d7"),
			responseBridge: &bridge.Bridge{
				ID: "56b24806-5e56-11ed-9b77-cf2a442594d7",
			},
			responseCall: &call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c6914fcc-9b59-11ea-a5fc-4f4392f10a97"),
				},
				ChannelID:    "c08ce47e-9b59-11ea-89c6-f3435f55a6ea",
				Type:         call.TypeConference,
				Direction:    call.DirectionIncoming,
				FlowID:       uuid.FromStringOrNil("7d0c1efc-3fe2-11ec-b074-5b80d129f4ed"),
				ActiveflowID: uuid.FromStringOrNil("29c62b5e-a7b9-11ec-be7e-97f9236c5bb9"),
				Action: fmaction.Action{
					ID: fmaction.IDStart,
				},
			},
			responseConference: &cfconference.Conference{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("bad943d8-9b59-11ea-b409-4ba263721f17"),
					CustomerID: uuid.FromStringOrNil("2d6e83b0-5e56-11ed-9fcc-db15249e4a66"),
				},
				Type: cfconference.TypeConference,
			},
			responseFlow: &fmflow.Flow{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a5618d88-1e23-11f0-9604-1b52d14557cb"),
				},
			},
			responseActiveflow: &fmactiveflow.Activeflow{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("29c62b5e-a7b9-11ec-be7e-97f9236c5bb9"),
				},
				ReferenceType: fmactiveflow.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("c6914fcc-9b59-11ea-a5fc-4f4392f10a97"),
				FlowID:        uuid.FromStringOrNil("7d0c1efc-3fe2-11ec-b074-5b80d129f4ed"),
				CurrentAction: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
			},
			responseCurTime: testhelper.TimePtr("2020-04-18T03:22:17.995000Z"),

			expectActions: []fmaction.Action{
				{
					Type: fmaction.TypeAnswer,
				},
				{
					Type: fmaction.TypeConferenceJoin,
					Option: fmaction.ConvertOption(fmaction.OptionConferenceJoin{
						ConferenceID: uuid.FromStringOrNil("bad943d8-9b59-11ea-b409-4ba263721f17"),
					}),
				},
			},
			expectBridgeName: "reference_type=call,reference_id=666ae678-5e55-11ed-8bbd-bbd66d73cbaf",
			expectCall: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("666ae678-5e55-11ed-8bbd-bbd66d73cbaf"),
					CustomerID: uuid.FromStringOrNil("2d6e83b0-5e56-11ed-9fcc-db15249e4a66"),
				},

				ChannelID: "c08ce47e-9b59-11ea-89c6-f3435f55a6ea",
				BridgeID:  "56b24806-5e56-11ed-9b77-cf2a442594d7",

				FlowID:       uuid.FromStringOrNil("a5618d88-1e23-11f0-9604-1b52d14557cb"),
				ActiveflowID: uuid.FromStringOrNil("29c62b5e-a7b9-11ec-be7e-97f9236c5bb9"),
				Type:         call.TypeFlow,

				ChainedCallIDs:   []uuid.UUID{},
				RecordingIDs:     []uuid.UUID{},
				ExternalMediaIDs: []uuid.UUID{},

				Source: commonaddress.Address{
					Type: commonaddress.TypeTel,
				},
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeConference,
					Target: "bad943d8-9b59-11ea-b409-4ba263721f17",
				},
				Status: call.StatusRinging,

				Data: map[call.DataType]string{},
				Action: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
				Direction:  call.DirectionIncoming,
				Dialroutes: []rmroute.Route{},

				TMCreate:      testhelper.TimePtr("2020-04-18T03:22:17.995000Z"),
				TMUpdate:      nil,
				TMProgressing: nil,
				TMRinging:     nil,
				TMHangup:      nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}

			ctx := context.Background()

			mockChannel.EXPECT().HangingUpWithDelay(ctx, gomock.Any(), gomock.Any(), defaultTimeoutCallDuration).Return(&channel.Channel{}, nil)

			mockChannel.EXPECT().AddressGetSource(tt.channel, commonaddress.TypeSIP).Return(tt.responseSource)
			mockChannel.EXPECT().AddressGetDestination(tt.channel, commonaddress.TypeConference).Return(tt.responseDestination)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDCall)
			mockReq.EXPECT().ConferenceV1ConferenceGet(ctx, uuid.FromStringOrNil(tt.channel.DestinationNumber)).Return(tt.responseConference, nil)

			// addCallBridge
			// Times(1): ValidateCustomerStatusIncoming now returns the customer for reuse; rtp_debug embedded at creation, no second fetch
			mockReq.EXPECT().CustomerV1CustomerGet(ctx, tt.responseConference.CustomerID).Return(&cucustomer.Customer{Status: cucustomer.StatusActive}, nil).Times(1)
			mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, tt.responseConference.CustomerID, bmbilling.ReferenceTypeCall, gomock.Any(), 1).Return(true, nil)
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDBridge)
			mockBridge.EXPECT().Start(ctx, tt.channel.AsteriskID, tt.responseUUIDBridge.String(), tt.expectBridgeName, []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU}).Return(tt.responseBridge, nil)
			mockBridge.EXPECT().ChannelJoin(ctx, tt.responseUUIDBridge.String(), tt.channel.ID, "", false, false).Return(nil)

			mockReq.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, tt.responseConference.CustomerID, *tt.responseSource).Return(nil, fmt.Errorf(""))

			mockReq.EXPECT().FlowV1FlowCreate(ctx, tt.responseConference.CustomerID, fmflow.TypeFlow, gomock.Any(), gomock.Any(), tt.expectActions, uuid.Nil, false).Return(tt.responseFlow, nil)

			mockReq.EXPECT().FlowV1ActiveflowCreate(ctx, uuid.Nil, tt.responseConference.CustomerID, tt.responseFlow.ID, fmactiveflow.ReferenceTypeCall, gomock.Any(), uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.responseActiveflow, nil)

			mockDB.EXPECT().CallCreate(ctx, tt.expectCall).Return(nil)
			mockDB.EXPECT().CallGet(ctx, gomock.Any()).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseCall.CustomerID, call.EventTypeCallCreated, tt.responseCall)
			mockReq.EXPECT().CallV1CallHealth(ctx, tt.responseCall.ID, defaultHealthDelay, 0).Return(nil)

			// setVariables
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			// action next part.
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), gomock.Any()).Return(nil)
			mockReq.EXPECT().FlowV1ActiveflowGetNextAction(ctx, gomock.Any(), fmaction.IDStart).Return(nil, fmt.Errorf(""))
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), false).Return(nil)

			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_StartCallHandle_IncomingTypeFlow(t *testing.T) {

	type test struct {
		name string

		channel *channel.Channel

		responseSource      *commonaddress.Address
		responseDestination *commonaddress.Address
		responseUUIDCall    uuid.UUID
		responseUUIDBridge  uuid.UUID
		responseBridge      *bridge.Bridge
		responseNumbers     []number.Number
		responseActiveflow  *fmactiveflow.Activeflow
		responseCall        *call.Call

		expectFilters map[number.Field]any
		expectCall    *call.Call
	}

	tests := []test{
		{
			"normal",

			&channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "6e872d74-09ef-11eb-b3a6-37860f73cbd8",
				Name:              "PJSIP/in-voipbin-00000911",
				DestinationNumber: "+123456789",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context": string(channel.ContextCallIncoming),
					"domain":  "pstn.voipbin.net",
				},
			},

			&commonaddress.Address{
				Type: commonaddress.TypeTel,
			},
			&commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: "+123456789",
			},
			uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
			uuid.FromStringOrNil("ab5d36ce-5e5e-11ed-917e-a70e0240c226"),
			&bridge.Bridge{
				ID: "ab5d36ce-5e5e-11ed-917e-a70e0240c226",
			},
			[]number.Number{
				{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("bd484f7e-09ef-11eb-9347-377b97e1b9ea"),
						CustomerID: uuid.FromStringOrNil("138ca9fa-5e5f-11ed-a85f-9f66d5e00566"),
					},
					CallFlowID: uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				},
			},
			&fmactiveflow.Activeflow{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("38d55728-a7b9-11ec-9409-b77946009116"),
				},
				ReferenceType: fmactiveflow.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
				FlowID:        uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				CurrentAction: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
				},
				ChannelID:    "6e872d74-09ef-11eb-b3a6-37860f73cbd8",
				FlowID:       uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				ActiveflowID: uuid.FromStringOrNil("38d55728-a7b9-11ec-9409-b77946009116"),
				Type:         call.TypeSipService,
				Direction:    call.DirectionIncoming,
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeTel,
					Target: "+123456789",
				},
				Action: fmaction.Action{
					ID: fmaction.IDStart,
				},
			},

			map[number.Field]any{
				number.FieldNumber:  "+123456789",
				number.FieldDeleted: false,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
					CustomerID: uuid.FromStringOrNil("138ca9fa-5e5f-11ed-a85f-9f66d5e00566"),
				},

				ChannelID: "6e872d74-09ef-11eb-b3a6-37860f73cbd8",
				BridgeID:  "ab5d36ce-5e5e-11ed-917e-a70e0240c226",

				FlowID:       uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				ActiveflowID: uuid.FromStringOrNil("38d55728-a7b9-11ec-9409-b77946009116"),
				Type:         call.TypeFlow,

				ChainedCallIDs:   []uuid.UUID{},
				RecordingIDs:     []uuid.UUID{},
				ExternalMediaIDs: []uuid.UUID{},

				Source: commonaddress.Address{
					Type: commonaddress.TypeTel,
				},
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeTel,
					Target: "+123456789",
				},

				Status: call.StatusRinging,
				Data:   map[call.DataType]string{},
				Action: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
				Direction:  call.DirectionIncoming,
				Dialroutes: []rmroute.Route{},

				TMCreate:      testhelper.TimePtr("2020-04-18T03:22:17.995000Z"),
				TMUpdate:      nil,
				TMProgressing: nil,
				TMRinging:     nil,
				TMHangup:      nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}

			ctx := context.Background()

			mockChannel.EXPECT().HangingUpWithDelay(ctx, tt.channel.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration).Return(&channel.Channel{}, nil)

			mockChannel.EXPECT().AddressGetSource(tt.channel, commonaddress.TypeTel).Return(tt.responseSource)
			mockChannel.EXPECT().AddressGetDestination(tt.channel, commonaddress.TypeTel).Return(tt.responseDestination)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDCall)

			mockReq.EXPECT().NumberV1NumberList(ctx, "", uint64(1), tt.expectFilters).Return(tt.responseNumbers, nil)
			mockReq.EXPECT().FlowV1ActiveflowCreate(ctx, uuid.Nil, tt.responseNumbers[0].CustomerID, tt.responseNumbers[0].CallFlowID, fmactiveflow.ReferenceTypeCall, gomock.Any(), uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.responseActiveflow, nil)

			// Times(1): ValidateCustomerStatusIncoming now returns the customer for reuse; rtp_debug embedded at creation, no second fetch
			mockReq.EXPECT().CustomerV1CustomerGet(ctx, tt.responseNumbers[0].CustomerID).Return(&cucustomer.Customer{Status: cucustomer.StatusActive}, nil).Times(1)
			mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, tt.responseNumbers[0].CustomerID, bmbilling.ReferenceTypeCall, gomock.Any(), 1).Return(true, nil)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDBridge)
			mockBridge.EXPECT().Start(ctx, tt.channel.AsteriskID, tt.responseUUIDBridge.String(), gomock.Any(), []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU}).Return(tt.responseBridge, nil)
			mockBridge.EXPECT().ChannelJoin(ctx, tt.responseUUIDBridge.String(), tt.channel.ID, "", false, false).Return(nil)

			mockReq.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, tt.responseNumbers[0].CustomerID, *tt.responseSource).Return(nil, fmt.Errorf(""))

			mockDB.EXPECT().CallCreate(ctx, tt.expectCall).Return(nil)
			mockDB.EXPECT().CallGet(ctx, tt.responseUUIDCall).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseCall.CustomerID, call.EventTypeCallCreated, tt.responseCall)
			mockReq.EXPECT().CallV1CallHealth(ctx, tt.responseCall.ID, defaultHealthDelay, 0).Return(nil)

			// setVariables
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			// action next part.
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), gomock.Any()).Return(nil)
			mockReq.EXPECT().FlowV1ActiveflowGetNextAction(ctx, gomock.Any(), fmaction.IDStart).Return(nil, fmt.Errorf(""))
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), false).Return(nil)

			stagesBefore := stageSnapshot(t)
			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			assertStageDelta(t, stagesBefore, map[string]uint64{"delayed_hangup_set": 1, "number_lookup": 1, "customer_validate": 1, "balance_validate": 1, "bridge_add": 1, "owner_resolve": 1, "activeflow_create": 1, "call_create": 1, "variables_set": 1, "action_next": 1})
		})
	}
}

func Test_StartCallHandle_IncomingTypeSIP(t *testing.T) {

	type test struct {
		name string

		channel *channel.Channel

		responseSource      *commonaddress.Address
		responseDestination *commonaddress.Address
		responseUUIDCall    uuid.UUID
		responseUUIDBridge  uuid.UUID
		responseBridge      *bridge.Bridge
		responseNumbers     []number.Number
		responseActiveflow  *fmactiveflow.Activeflow
		responseCall        *call.Call

		expectFilters map[number.Field]any
		expectCall    *call.Call
	}

	tests := []test{
		{
			"normal",

			&channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "6e872d74-09ef-11eb-b3a6-37860f73cbd8",
				Name:              "PJSIP/in-voipbin-00000920",
				DestinationNumber: "+123456789",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context": string(channel.ContextCallIncoming),
					"domain":  "sip.voipbin.net",
				},
			},

			&commonaddress.Address{
				Type: commonaddress.TypeTel,
			},
			&commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: "+123456789",
			},
			uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
			uuid.FromStringOrNil("ab5d36ce-5e5e-11ed-917e-a70e0240c226"),
			&bridge.Bridge{
				ID: "ab5d36ce-5e5e-11ed-917e-a70e0240c226",
			},
			[]number.Number{
				{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("bd484f7e-09ef-11eb-9347-377b97e1b9ea"),
						CustomerID: uuid.FromStringOrNil("138ca9fa-5e5f-11ed-a85f-9f66d5e00566"),
					},
					CallFlowID: uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				},
			},
			&fmactiveflow.Activeflow{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("38d55728-a7b9-11ec-9409-b77946009116"),
				},
				ReferenceType: fmactiveflow.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
				FlowID:        uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				CurrentAction: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
				},
				ChannelID:    "6e872d74-09ef-11eb-b3a6-37860f73cbd8",
				FlowID:       uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				ActiveflowID: uuid.FromStringOrNil("38d55728-a7b9-11ec-9409-b77946009116"),
				Type:         call.TypeSipService,
				Direction:    call.DirectionIncoming,
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeTel,
					Target: "+123456789",
				},
				Action: fmaction.Action{
					ID: fmaction.IDStart,
				},
			},

			map[number.Field]any{
				number.FieldNumber:  "+123456789",
				number.FieldDeleted: false,
			},
			&call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72a902d8-09ef-11eb-92f7-1b906bde6408"),
					CustomerID: uuid.FromStringOrNil("138ca9fa-5e5f-11ed-a85f-9f66d5e00566"),
				},

				ChannelID: "6e872d74-09ef-11eb-b3a6-37860f73cbd8",
				BridgeID:  "ab5d36ce-5e5e-11ed-917e-a70e0240c226",

				FlowID:       uuid.FromStringOrNil("d2e558c2-09ef-11eb-bdec-e3ef3b78ac73"),
				ActiveflowID: uuid.FromStringOrNil("38d55728-a7b9-11ec-9409-b77946009116"),
				Type:         call.TypeFlow,

				ChainedCallIDs:   []uuid.UUID{},
				RecordingIDs:     []uuid.UUID{},
				ExternalMediaIDs: []uuid.UUID{},

				Source: commonaddress.Address{
					Type: commonaddress.TypeTel,
				},
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeTel,
					Target: "+123456789",
				},

				Status: call.StatusRinging,
				Data:   map[call.DataType]string{},
				Action: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
				Direction:  call.DirectionIncoming,
				Dialroutes: []rmroute.Route{},

				TMCreate:      testhelper.TimePtr("2020-04-18T03:22:17.995000Z"),
				TMUpdate:      nil,
				TMProgressing: nil,
				TMRinging:     nil,
				TMHangup:      nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}

			ctx := context.Background()

			mockChannel.EXPECT().HangingUpWithDelay(ctx, tt.channel.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration).Return(&channel.Channel{}, nil)

			mockChannel.EXPECT().AddressGetSource(tt.channel, commonaddress.TypeTel).Return(tt.responseSource)
			mockChannel.EXPECT().AddressGetDestination(tt.channel, commonaddress.TypeTel).Return(tt.responseDestination)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDCall)

			mockReq.EXPECT().NumberV1NumberList(ctx, "", uint64(1), tt.expectFilters).Return(tt.responseNumbers, nil)
			mockReq.EXPECT().FlowV1ActiveflowCreate(ctx, uuid.Nil, tt.responseNumbers[0].CustomerID, tt.responseNumbers[0].CallFlowID, fmactiveflow.ReferenceTypeCall, gomock.Any(), uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.responseActiveflow, nil)

			// Times(1): ValidateCustomerStatusIncoming now returns the customer for reuse; rtp_debug embedded at creation, no second fetch
			mockReq.EXPECT().CustomerV1CustomerGet(ctx, tt.responseNumbers[0].CustomerID).Return(&cucustomer.Customer{Status: cucustomer.StatusActive}, nil).Times(1)
			mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, tt.responseNumbers[0].CustomerID, bmbilling.ReferenceTypeCall, gomock.Any(), 1).Return(true, nil)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDBridge)
			mockBridge.EXPECT().Start(ctx, tt.channel.AsteriskID, tt.responseUUIDBridge.String(), gomock.Any(), []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU}).Return(tt.responseBridge, nil)
			mockBridge.EXPECT().ChannelJoin(ctx, tt.responseUUIDBridge.String(), tt.channel.ID, "", false, false).Return(nil)

			mockReq.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, tt.responseNumbers[0].CustomerID, *tt.responseSource).Return(nil, fmt.Errorf(""))

			mockDB.EXPECT().CallCreate(ctx, tt.expectCall).Return(nil)
			mockDB.EXPECT().CallGet(ctx, tt.responseUUIDCall).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseCall.CustomerID, call.EventTypeCallCreated, tt.responseCall)
			mockReq.EXPECT().CallV1CallHealth(ctx, tt.responseCall.ID, defaultHealthDelay, 0).Return(nil)

			// setVariables
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			// action next part.
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), gomock.Any()).Return(nil)
			mockReq.EXPECT().FlowV1ActiveflowGetNextAction(ctx, gomock.Any(), fmaction.IDStart).Return(nil, fmt.Errorf(""))
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), false).Return(nil)

			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// Test_StartCallTypeFlow_RTPDebug verifies that when the customer has RTPDebug=true,
// the incoming call is created with rtp_debug=true in Metadata at creation time,
// and rtpDebugStartRecording is invoked (early-returns silently because there's no
// rtpengine_address in the channel's SIPData).
func Test_StartCallTypeFlow_RTPDebug(t *testing.T) {

	tests := []struct {
		name string

		channel *channel.Channel

		responseSource      *commonaddress.Address
		responseDestination *commonaddress.Address
		responseUUIDCall    uuid.UUID
		responseUUIDBridge  uuid.UUID
		responseBridge      *bridge.Bridge
		responseNumbers     []number.Number
		responseActiveflow  *fmactiveflow.Activeflow
		responseCall        *call.Call
		responseCustomer    *cucustomer.Customer

		expectFilters map[number.Field]any
		expectCall    *call.Call
	}{
		{
			name: "customer rtp_debug=true — call created with rtp_debug in metadata",

			channel: &channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "6e872d74-aaaa-11eb-b3a6-37860f73cbd8",
				Name:              "PJSIP/in-voipbin-00000999",
				DestinationNumber: "+123456789",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context": string(channel.ContextCallIncoming),
					"domain":  "pstn.voipbin.net",
				},
				// No SIPData.rtpengine_address — rtpDebugStartRecording will return early silently
			},

			responseSource: &commonaddress.Address{
				Type: commonaddress.TypeTel,
			},
			responseDestination: &commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: "+123456789",
			},
			responseUUIDCall:   uuid.FromStringOrNil("aaaa0001-09ef-11eb-92f7-1b906bde6408"),
			responseUUIDBridge: uuid.FromStringOrNil("bbbb0001-5e5e-11ed-917e-a70e0240c226"),
			responseBridge: &bridge.Bridge{
				ID: "bbbb0001-5e5e-11ed-917e-a70e0240c226",
			},
			responseNumbers: []number.Number{
				{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("cccc0001-09ef-11eb-9347-377b97e1b9ea"),
						CustomerID: uuid.FromStringOrNil("dddd0001-5e5f-11ed-a85f-9f66d5e00566"),
					},
					CallFlowID: uuid.FromStringOrNil("eeee0001-09ef-11eb-bdec-e3ef3b78ac73"),
				},
			},
			responseActiveflow: &fmactiveflow.Activeflow{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("ffff0001-a7b9-11ec-9409-b77946009116"),
				},
				ReferenceType: fmactiveflow.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("aaaa0001-09ef-11eb-92f7-1b906bde6408"),
				FlowID:        uuid.FromStringOrNil("eeee0001-09ef-11eb-bdec-e3ef3b78ac73"),
				CurrentAction: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
			},
			responseCall: &call.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("aaaa0001-09ef-11eb-92f7-1b906bde6408"),
				},
				ChannelID:    "6e872d74-aaaa-11eb-b3a6-37860f73cbd8",
				FlowID:       uuid.FromStringOrNil("eeee0001-09ef-11eb-bdec-e3ef3b78ac73"),
				ActiveflowID: uuid.FromStringOrNil("ffff0001-a7b9-11ec-9409-b77946009116"),
				Direction:    call.DirectionIncoming,
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeTel,
					Target: "+123456789",
				},
				Action: fmaction.Action{
					ID: fmaction.IDStart,
				},
			},
			// Customer with RTPDebug=true
			responseCustomer: &cucustomer.Customer{
				ID:     uuid.FromStringOrNil("dddd0001-5e5f-11ed-a85f-9f66d5e00566"),
				Status: cucustomer.StatusActive,
				Metadata: cucustomer.Metadata{
					RTPDebug: true,
				},
			},

			expectFilters: map[number.Field]any{
				number.FieldNumber:  "+123456789",
				number.FieldDeleted: false,
			},
			expectCall: &call.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("aaaa0001-09ef-11eb-92f7-1b906bde6408"),
					CustomerID: uuid.FromStringOrNil("dddd0001-5e5f-11ed-a85f-9f66d5e00566"),
				},

				ChannelID: "6e872d74-aaaa-11eb-b3a6-37860f73cbd8",
				BridgeID:  "bbbb0001-5e5e-11ed-917e-a70e0240c226",

				FlowID:       uuid.FromStringOrNil("eeee0001-09ef-11eb-bdec-e3ef3b78ac73"),
				ActiveflowID: uuid.FromStringOrNil("ffff0001-a7b9-11ec-9409-b77946009116"),
				Type:         call.TypeFlow,

				ChainedCallIDs:   []uuid.UUID{},
				RecordingIDs:     []uuid.UUID{},
				ExternalMediaIDs: []uuid.UUID{},

				Source: commonaddress.Address{
					Type: commonaddress.TypeTel,
				},
				Destination: commonaddress.Address{
					Type:   commonaddress.TypeTel,
					Target: "+123456789",
				},

				Status: call.StatusRinging,
				Data:   map[call.DataType]string{},
				Action: fmaction.Action{
					ID: uuid.FromStringOrNil("00000000-0000-0000-0000-000000000001"),
				},
				Direction:  call.DirectionIncoming,
				Dialroutes: []rmroute.Route{},

				// rtp_debug must be embedded at creation time
				Metadata: map[string]interface{}{
					call.MetadataKeyRTPDebug: true,
				},

				TMCreate: testhelper.TimePtr("2020-04-18T03:22:17.995000Z"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}

			ctx := context.Background()

			mockChannel.EXPECT().HangingUpWithDelay(ctx, tt.channel.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration).Return(&channel.Channel{}, nil)

			mockChannel.EXPECT().AddressGetSource(tt.channel, commonaddress.TypeTel).Return(tt.responseSource)
			mockChannel.EXPECT().AddressGetDestination(tt.channel, commonaddress.TypeTel).Return(tt.responseDestination)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDCall)

			mockReq.EXPECT().NumberV1NumberList(ctx, "", uint64(1), tt.expectFilters).Return(tt.responseNumbers, nil)
			mockReq.EXPECT().FlowV1ActiveflowCreate(ctx, uuid.Nil, tt.responseNumbers[0].CustomerID, tt.responseNumbers[0].CallFlowID, fmactiveflow.ReferenceTypeCall, gomock.Any(), uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.responseActiveflow, nil)

			// Times(1): ValidateCustomerStatusIncoming returns customer for reuse; rtp_debug embedded at creation, no second fetch
			mockReq.EXPECT().CustomerV1CustomerGet(ctx, tt.responseNumbers[0].CustomerID).Return(tt.responseCustomer, nil).Times(1)
			mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, tt.responseNumbers[0].CustomerID, bmbilling.ReferenceTypeCall, gomock.Any(), 1).Return(true, nil)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDBridge)
			mockBridge.EXPECT().Start(ctx, tt.channel.AsteriskID, tt.responseUUIDBridge.String(), gomock.Any(), []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU}).Return(tt.responseBridge, nil)
			mockBridge.EXPECT().ChannelJoin(ctx, tt.responseUUIDBridge.String(), tt.channel.ID, "", false, false).Return(nil)

			mockReq.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, tt.responseNumbers[0].CustomerID, *tt.responseSource).Return(nil, fmt.Errorf(""))

			// CallCreate must receive the call with rtp_debug=true in Metadata
			mockDB.EXPECT().CallCreate(ctx, tt.expectCall).Return(nil)
			mockDB.EXPECT().CallGet(ctx, tt.responseUUIDCall).Return(tt.responseCall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseCall.CustomerID, call.EventTypeCallCreated, tt.responseCall)
			mockReq.EXPECT().CallV1CallHealth(ctx, tt.responseCall.ID, defaultHealthDelay, 0).Return(nil)

			// setVariables
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

			// action next part.
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), gomock.Any()).Return(nil)
			mockReq.EXPECT().FlowV1ActiveflowGetNextAction(ctx, gomock.Any(), fmaction.IDStart).Return(nil, fmt.Errorf(""))
			mockDB.EXPECT().CallSetActionNextHold(ctx, gomock.Any(), false).Return(nil)

			// rtpDebugStartRecording: responseCall has no SIPData.rtpengine_address → returns early silently (no mock needed)

			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_StartCallHandle_Outgoing(t *testing.T) {

	tests := []struct {
		name string

		channel *channel.Channel

		responseUUIDBridge uuid.UUID
		responseBridge     *bridge.Bridge
		expectCallID       uuid.UUID
		expectDialTimeout  int
	}{
		{
			name: "normal without early exeuction",

			channel: &channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "08959a96-8b31-11eb-a5aa-cb0965a824f8",
				Name:              "PJSIP/in-voipbin-00000912",
				DestinationNumber: "+123456789",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context": string(channel.ContextCallOutgoing),
					"domain":  "pstn.voipbin.net",
					"call_id": "086c90e2-8b31-11eb-b3a0-4ba972148103",
				},
			},

			responseUUIDBridge: uuid.FromStringOrNil("694c7770-5e60-11ed-8fe2-7f388186ee27"),
			responseBridge: &bridge.Bridge{
				ID: "694c7770-5e60-11ed-8fe2-7f388186ee27",
			},
			expectCallID:      uuid.FromStringOrNil("086c90e2-8b31-11eb-b3a0-4ba972148103"),
			expectDialTimeout: 60,
		},
		{
			name: "normal with early exeuction",

			channel: &channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "947f55f5-fe18-4442-9ca4-a60463ce1381",
				Name:              "PJSIP/in-voipbin-00000913",
				DestinationNumber: "+123456789",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context":      string(channel.ContextCallOutgoing),
					"call_id":      "d4420dd7-0b31-4bc1-b933-9c0283b8e93d",
					"dial_timeout": "30500",
				},
			},

			responseUUIDBridge: uuid.FromStringOrNil("694c7770-5e60-11ed-8fe2-7f388186ee27"),
			responseBridge: &bridge.Bridge{
				ID: "694c7770-5e60-11ed-8fe2-7f388186ee27",
			},
			expectCallID:      uuid.FromStringOrNil("d4420dd7-0b31-4bc1-b933-9c0283b8e93d"),
			expectDialTimeout: 31,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}

			ctx := context.Background()

			mockUtil.EXPECT().TimeGetCurTime().Return(utilhandler.TimeGetCurTime()).AnyTimes()
			mockChannel.EXPECT().HangingUpWithDelay(ctx, tt.channel.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration).Return(&channel.Channel{}, nil)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDBridge)
			mockBridge.EXPECT().Start(ctx, tt.channel.AsteriskID, tt.responseUUIDBridge.String(), gomock.Any(), []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU}).Return(tt.responseBridge, nil)
			mockBridge.EXPECT().ChannelJoin(ctx, tt.responseUUIDBridge.String(), tt.channel.ID, "", false, false).Return(nil)
			mockDB.EXPECT().CallSetBridgeID(ctx, tt.expectCallID, gomock.Any()).Return(nil)
			mockChannel.EXPECT().Dial(ctx, tt.channel.ID, tt.channel.ID, tt.expectDialTimeout).Return(nil)

			stagesBefore := stageSnapshot(t)
			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			assertStageDelta(t, stagesBefore, map[string]uint64{"delayed_hangup_set": 1, "bridge_add": 1, "bridge_id_set": 1, "dial": 1})
		})
	}
}

func Test_StartHandlerContextExternalMedia(t *testing.T) {

	tests := []struct {
		name string

		channel *channel.Channel

		responseExternalMedia *externalmedia.ExternalMedia

		expectExternalMediaID uuid.UUID
		expectBridgeID        string
	}{
		{
			name: "normal",

			channel: &channel.Channel{
				AsteriskID:        "80:fa:5b:5e:da:81",
				ID:                "asterisk-call-5765d977d8-c4k5q-1629605410.6626",
				Name:              "PJSIP/in-voipbin-00000915",
				DestinationNumber: "+123456789",
				State:             ari.ChannelStateRing,
				StasisData: map[channel.StasisDataType]string{
					"context":           string(channel.ContextExternalMedia),
					"external_media_id": "45efbb3c-b33d-11ef-8648-fbef93b5f7dc",
				},
			},

			responseExternalMedia: &externalmedia.ExternalMedia{
				ID:            uuid.FromStringOrNil("45efbb3c-b33d-11ef-8648-fbef93b5f7dc"),
				BridgeID:      "5d3ab394-7ddd-11f0-a442-f3b299057094",
				ReferenceType: externalmedia.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("0648d6c0-0301-11ec-818e-53865044b15c"),
			},

			expectExternalMediaID: uuid.FromStringOrNil("45efbb3c-b33d-11ef-8648-fbef93b5f7dc"),
			expectBridgeID:        "5d3ab394-7ddd-11f0-a442-f3b299057094",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)
			mockExternal := externalmediahandler.NewMockExternalMediaHandler(mc)

			h := &callHandler{
				reqHandler:           mockReq,
				notifyHandler:        mockNotify,
				db:                   mockDB,
				channelHandler:       mockChannel,
				bridgeHandler:        mockBridge,
				externalMediaHandler: mockExternal,
			}
			ctx := context.Background()

			mockExternal.EXPECT().Get(ctx, tt.expectExternalMediaID).Return(tt.responseExternalMedia, nil)

			mockBridge.EXPECT().ChannelJoin(ctx, tt.expectBridgeID, tt.channel.ID, "", false, false).Return(nil)
			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_StartHandlerContextExternalSnoop(t *testing.T) {

	tests := []struct {
		name string

		channel        *channel.Channel
		expectBridgeID string
	}{
		{
			"normal",

			&channel.Channel{
				ID:         "asterisk-call-5765d977d8-c4k5q-1629607067.6639",
				AsteriskID: "80:fa:5b:5e:da:81",
				Name:       "Snoop/asterisk-call-5765d977d8-c4k5q-1629250154.132-00000000",
				StasisData: map[channel.StasisDataType]string{
					"context":   string(channel.ContextExternalSnoop),
					"bridge_id": "d6aecd56-0301-11ec-aee0-77d9356147eb",
					"call_id":   "da646758-0301-11ec-b3eb-f3c05485b756",
				},
			},
			"d6aecd56-0301-11ec-aee0-77d9356147eb",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			mockBridge.EXPECT().ChannelJoin(ctx, tt.expectBridgeID, tt.channel.ID, "", false, false).Return(nil)
			if err := h.Start(ctx, tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Start_ContextJoinCall(t *testing.T) {

	tests := []struct {
		name    string
		channel *channel.Channel

		expectBridgeID string
	}{
		{
			"normal",
			&channel.Channel{
				ID:         "asterisk-call-06627464-431a-11ec-bda3-2f0d6128b98f",
				AsteriskID: "80:fa:5b:5e:da:81",
				Name:       "Snoop/asterisk-call-5765d977d8-c4k5q-1629250154.139-00000000",
				StasisData: map[channel.StasisDataType]string{
					"context":       string(channel.ContextJoinCall),
					"bridge_id":     "ed08cbf8-4319-11ec-a768-23af5da287d4",
					"call_id":       "ed4ba266-4319-11ec-80b7-9f3d3acb4aa0",
					"confbridge_id": "ed70a890-4319-11ec-a8dc-8baa3bdb6a39",
				},
			},

			"ed08cbf8-4319-11ec-a768-23af5da287d4",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			mockBridge.EXPECT().ChannelJoin(ctx, tt.expectBridgeID, tt.channel.ID, "", false, false).Return(nil)
			mockBridge.EXPECT().Get(ctx, tt.expectBridgeID).Return(&bridge.Bridge{ID: tt.expectBridgeID}, nil)
			mockChannel.EXPECT().Dial(ctx, tt.channel.ID, "", defaultDialTimeout).Return(nil)

			if err := h.Start(context.Background(), tt.channel); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// the join of the caller of a connect waits as long as was recorded for it, never shorter than the default.
func Test_startContextJoinCall_connectTimeout(t *testing.T) {
	callID := uuid.Must(uuid.NewV4())
	confbridgeID := uuid.Must(uuid.NewV4())
	cn := &channel.Channel{
		ID: "join-channel",
		StasisData: map[channel.StasisDataType]string{
			"context":       string(channel.ContextJoinCall),
			"bridge_id":     "bridge",
			"call_id":       callID.String(),
			"confbridge_id": confbridgeID.String(),
		},
	}

	for _, tt := range []struct{ recorded, expect int }{{0, 60}, {30, 60}, {150, 150}} {
		t.Run(fmt.Sprintf("recorded %d", tt.recorded), func(t *testing.T) {
			mc := gomock.NewController(t)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)
			mockConnect := connecthandler.NewMockConnectHandler(mc)
			h := &callHandler{channelHandler: mockChannel, bridgeHandler: mockBridge, connectHandler: mockConnect}
			ctx := context.Background()

			mockBridge.EXPECT().ChannelJoin(ctx, "bridge", cn.ID, "", false, false).Return(nil)
			mockBridge.EXPECT().Get(ctx, "bridge").Return(&bridge.Bridge{ID: "bridge"}, nil)
			mockConnect.EXPECT().JoinTimeout(ctx, confbridgeID, callID).Return(tt.recorded)
			mockChannel.EXPECT().Dial(ctx, cn.ID, "", tt.expect).Return(nil)

			if err := h.startContextJoinCall(ctx, cn); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_getAddressOwner(t *testing.T) {

	tests := []struct {
		name string

		customerID uuid.UUID
		address    *commonaddress.Address

		responseAgent *amagent.Agent

		expectAgentID       uuid.UUID
		expectFilterAddress commonaddress.Address
		expectResOwnerType  commonidentity.OwnerType
		expectResOwnerID    uuid.UUID
	}{
		{
			name: "normal - address type is agent",

			customerID: uuid.FromStringOrNil("9129ad1a-2fd5-11ef-af80-1f74bf8dbf2b"),
			address: &commonaddress.Address{
				Type:   commonaddress.TypeAgent,
				Target: "91a56bc6-2fd5-11ef-b664-bf13af632f01",
			},

			responseAgent: &amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("91a56bc6-2fd5-11ef-b664-bf13af632f01"),
					CustomerID: uuid.FromStringOrNil("9129ad1a-2fd5-11ef-af80-1f74bf8dbf2b"),
				},
			},

			expectAgentID:      uuid.FromStringOrNil("91a56bc6-2fd5-11ef-b664-bf13af632f01"),
			expectResOwnerType: commonidentity.OwnerTypeAgent,
			expectResOwnerID:   uuid.FromStringOrNil("91a56bc6-2fd5-11ef-b664-bf13af632f01"),
		},
		{
			name: "normal - address type is not agent",

			customerID: uuid.FromStringOrNil("9129ad1a-2fd5-11ef-af80-1f74bf8dbf2b"),
			address: &commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: "+123456789",
			},

			// already canonical: normalize is a no-op, so input == lookup key
			expectFilterAddress: commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: mustNormalizeStart(commonaddress.TypeTel, "+123456789"),
			},

			responseAgent: &amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("91e8e824-2fd5-11ef-a8d1-6f57a27e6c6f"),
					CustomerID: uuid.FromStringOrNil("9129ad1a-2fd5-11ef-af80-1f74bf8dbf2b"),
				},
			},

			expectResOwnerType: commonidentity.OwnerTypeAgent,
			expectResOwnerID:   uuid.FromStringOrNil("91e8e824-2fd5-11ef-a8d1-6f57a27e6c6f"),
		},
		{
			name: "raw tel address is normalized before the lookup",

			customerID: uuid.FromStringOrNil("9129ad1a-2fd5-11ef-af80-1f74bf8dbf2b"),
			address: &commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: "+1-234-567-89",
			},

			// the RPC lookup key must be the canonical form
			expectFilterAddress: commonaddress.Address{
				Type:   commonaddress.TypeTel,
				Target: mustNormalizeStart(commonaddress.TypeTel, "+1-234-567-89"),
			},

			responseAgent: &amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("91e8e824-2fd5-11ef-a8d1-6f57a27e6c6f"),
					CustomerID: uuid.FromStringOrNil("9129ad1a-2fd5-11ef-af80-1f74bf8dbf2b"),
				},
			},

			expectResOwnerType: commonidentity.OwnerTypeAgent,
			expectResOwnerID:   uuid.FromStringOrNil("91e8e824-2fd5-11ef-a8d1-6f57a27e6c6f"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			if tt.expectAgentID != uuid.Nil {
				mockReq.EXPECT().AgentV1AgentGet(ctx, tt.expectAgentID).Return(tt.responseAgent, nil)
			} else {
				mockReq.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, tt.customerID, tt.expectFilterAddress).Return(tt.responseAgent, nil)
			}

			resOwnerType, resOwnerID, err := h.getAddressOwner(ctx, tt.customerID, tt.address)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if resOwnerType != tt.expectResOwnerType {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectResOwnerType, resOwnerType)
			}
			if resOwnerID != tt.expectResOwnerID {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectResOwnerID, resOwnerID)
			}
		})
	}
}

// mustNormalizeStart returns the canonical target via the shared normalizer so
// tests assert against real canonicalization rather than hardcoded literals.
func mustNormalizeStart(addressType commonaddress.Type, target string) string {
	res, _ := commonaddress.NormalizeTarget(addressType, target)
	return res
}

func Test_warnExternalMembersInCallBridge(t *testing.T) {
	tests := []struct {
		name string

		callID   string
		bridgeID string

		responseBridge    *bridge.Bridge
		responseBridgeErr error
		responseChannels  map[string]*channel.Channel

		expectWarn string
	}{
		{
			name:     "call bridge holding an external member",
			callID:   "ed4ba266-4319-11ec-80b7-9f3d3acb4aa0",
			bridgeID: "ed08cbf8-4319-11ec-a768-23af5da287d4",
			responseBridge: &bridge.Bridge{
				ID:            "ed08cbf8-4319-11ec-a768-23af5da287d4",
				ReferenceType: bridge.ReferenceTypeCall,
				ChannelIDs:    []string{"call-channel", "ext-channel", "missing-channel"},
			},
			responseChannels: map[string]*channel.Channel{
				"call-channel": {ID: "call-channel", Type: channel.TypeCall},
				"ext-channel":  {ID: "ext-channel", Type: channel.TypeExternal},
			},
			expectWarn: "external_channels: [ext-channel]",
		},
		{
			name:     "call bridge holding no external member",
			callID:   "ed4ba266-4319-11ec-80b7-9f3d3acb4aa0",
			bridgeID: "ed08cbf8-4319-11ec-a768-23af5da287d4",
			responseBridge: &bridge.Bridge{
				ID:            "ed08cbf8-4319-11ec-a768-23af5da287d4",
				ReferenceType: bridge.ReferenceTypeCall,
				ChannelIDs:    []string{"call-channel"},
			},
			responseChannels: map[string]*channel.Channel{
				"call-channel": {ID: "call-channel", Type: channel.TypeCall},
			},
		},
		{
			name:     "not a call bridge",
			callID:   "ed4ba266-4319-11ec-80b7-9f3d3acb4aa0",
			bridgeID: "ed08cbf8-4319-11ec-a768-23af5da287d4",
			responseBridge: &bridge.Bridge{
				ID:            "ed08cbf8-4319-11ec-a768-23af5da287d4",
				ReferenceType: bridge.ReferenceTypeConfbridge,
				ChannelIDs:    []string{"ext-channel"},
			},
		},
		{
			name:     "nil bridge without an error is ignored",
			callID:   "ed4ba266-4319-11ec-80b7-9f3d3acb4aa0",
			bridgeID: "ed08cbf8-4319-11ec-a768-23af5da287d4",
		},
		{
			name:              "bridge lookup error is ignored",
			callID:            "ed4ba266-4319-11ec-80b7-9f3d3acb4aa0",
			bridgeID:          "ed08cbf8-4319-11ec-a768-23af5da287d4",
			responseBridgeErr: fmt.Errorf("not found"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockBridge := bridgehandler.NewMockBridgeHandler(mc)

			h := &callHandler{
				channelHandler: mockChannel,
				bridgeHandler:  mockBridge,
			}
			ctx := context.Background()

			mockBridge.EXPECT().Get(ctx, tt.bridgeID).Return(tt.responseBridge, tt.responseBridgeErr)
			if tt.responseBridge != nil && tt.responseBridge.ReferenceType == bridge.ReferenceTypeCall {
				for _, channelID := range tt.responseBridge.ChannelIDs {
					if c, ok := tt.responseChannels[channelID]; ok {
						mockChannel.EXPECT().Get(ctx, channelID).Return(c, nil)
					} else {
						mockChannel.EXPECT().Get(ctx, channelID).Return(nil, fmt.Errorf("not found"))
					}
				}
			}

			hook := logrustest.NewGlobal()
			defer logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks))

			// log only: no return value and no further calls
			h.warnExternalMembersInCallBridge(ctx, tt.callID, tt.bridgeID)

			warns := []string{}
			for _, entry := range hook.AllEntries() {
				if entry.Level == logrus.WarnLevel {
					warns = append(warns, entry.Message)
				}
			}
			if tt.expectWarn == "" {
				if len(warns) != 0 {
					t.Errorf("Wrong match. expect: no warning, got: %v", warns)
				}
			} else if len(warns) != 1 || !strings.Contains(warns[0], tt.expectWarn) {
				t.Errorf("Wrong match. expect one warning containing: %s, got: %v", tt.expectWarn, warns)
			}
		})
	}
}
