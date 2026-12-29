package callhandler

import (
	"context"
	"errors"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	dmdirect "monorepo/bin-direct-manager/models/direct"
	fmflow "monorepo/bin-flow-manager/models/flow"
	rmextension "monorepo/bin-registrar-manager/models/extension"

	amagent "monorepo/bin-agent-manager/models/agent"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
)

// The server made flows which connect an incoming call to an extension or an agent mark the call, so it ends with a
// response which tells why nothing answered.
func Test_directConnectFlowMarksTheCall(t *testing.T) {
	custID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000001")
	resID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000002")
	flowID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000003")
	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+155****0100"}
	cn := &channel.Channel{ID: "ch-1", AsteriskID: "ast-1"}
	identity := commonidentity.Identity{ID: resID, CustomerID: custID}
	agent := &amagent.Agent{Identity: identity}
	extension := &rmextension.Extension{Identity: identity, Extension: "1001"}

	tests := []struct {
		name   string
		expect func(ctx context.Context, m *covBMocks)
		run    func(ctx context.Context, h *callHandler) error
	}{
		{
			name: "registrar agent",
			expect: func(ctx context.Context, m *covBMocks) {
				m.req.EXPECT().AgentV1AgentGet(ctx, resID).Return(agent, nil)
			},
			run: func(ctx context.Context, h *callHandler) error {
				return h.startIncomingDomainTypeRegistrarDestinationTypeAgent(ctx, cn, custID, source, &commonaddress.Address{Type: commonaddress.TypeAgent, Target: resID.String()})
			},
		},
		{
			name: "registrar extension",
			expect: func(ctx context.Context, m *covBMocks) {
				m.req.EXPECT().RegistrarV1ExtensionGet(ctx, resID).Return(extension, nil)
			},
			run: func(ctx context.Context, h *callHandler) error {
				return h.startIncomingDomainTypeRegistrarDestinationTypeExtension(ctx, cn, custID, source, &commonaddress.Address{Type: commonaddress.TypeExtension, Target: resID.String()})
			},
		},
		{
			name: "sip direct agent",
			expect: func(ctx context.Context, m *covBMocks) {
				m.req.EXPECT().AgentV1AgentGet(ctx, resID).Return(agent, nil)
			},
			run: func(ctx context.Context, h *callHandler) error {
				return h.startIncomingDomainTypeSIPDirectAgent(ctx, cn, &dmdirect.Direct{ResourceID: resID}, source)
			},
		},
		{
			name: "sip direct extension",
			expect: func(ctx context.Context, m *covBMocks) {
				m.req.EXPECT().RegistrarV1ExtensionGet(ctx, resID).Return(extension, nil)
			},
			run: func(ctx context.Context, h *callHandler) error {
				return h.startIncomingDomainTypeSIPDirectExtension(ctx, cn, &dmdirect.Direct{ResourceID: resID}, source)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovBHandler(t)
			ctx := context.Background()

			tt.expect(ctx, m)
			m.req.EXPECT().FlowV1FlowCreate(ctx, custID, fmflow.TypeFlow, "tmp", gomock.Any(), gomock.Any(), uuid.Nil, false).Return(&fmflow.Flow{Identity: commonidentity.Identity{ID: flowID}}, nil)
			created := covBExpectStartCallTypeFlowUntilCreate(ctx, m, cn, custID, flowID)

			if err := tt.run(ctx, h); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if created.Data[call.DataTypeConnectFailureResponse] != "true" {
				t.Errorf("The call is not marked. data: %v", created.Data)
			}
		})
	}
}

// Other server made flows do not mark the call.
func Test_otherConnectFlowDoesNotMarkTheCall(t *testing.T) {
	custID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000003")
	cn := &channel.Channel{ID: "ch-1", AsteriskID: "ast-1"}
	source := &commonaddress.Address{Type: commonaddress.TypeExtension, Target: "1001"}
	destination := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+155****0100"}

	h, m := newCovBHandler(t)
	ctx := context.Background()
	m.req.EXPECT().FlowV1FlowCreate(ctx, custID, fmflow.TypeFlow, "tmp", gomock.Any(), gomock.Any(), uuid.Nil, false).Return(&fmflow.Flow{Identity: commonidentity.Identity{ID: flowID}}, nil)
	created := covBExpectStartCallTypeFlowUntilCreate(ctx, m, cn, custID, flowID)

	if err := h.startIncomingDomainTypeRegistrarDestinationTypeTel(ctx, cn, custID, source, destination); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(created.Data) != 0 {
		t.Errorf("The call must not be marked. data: %v", created.Data)
	}
}

// Only the legs of a connect which have no groupcall are told by the call handler, and nothing happens without a
// connect handler.
func Test_connectHooks(t *testing.T) {
	ctx := context.Background()
	flowID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000004")
	masterID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000005")
	callID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000006")
	groupcallID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000007")

	leg := &call.Call{Identity: commonidentity.Identity{ID: callID}, FlowID: flowID, Direction: call.DirectionOutgoing}
	grouped := &call.Call{FlowID: flowID, Direction: call.DirectionOutgoing, GroupcallID: groupcallID}
	incoming := &call.Call{FlowID: flowID, Direction: call.DirectionIncoming}

	none := &callHandler{}
	none.startConnectWait(ctx, masterID, flowID, []*call.Call{leg}, nil, 0)
	none.connectLegEnded(ctx, leg)

	mc := gomock.NewController(t)
	mockConnect := connecthandler.NewMockConnectHandler(mc)
	h := &callHandler{}

	var hangup connecthandler.HangupFunc
	mockConnect.EXPECT().SetHangup(gomock.Any()).Do(func(f connecthandler.HangupFunc) { hangup = f })
	h.SetConnectHandler(mockConnect)

	mockConnect.EXPECT().Start(ctx, masterID, flowID, []uuid.UUID{callID}, []uuid.UUID{groupcallID}, 0)
	h.startConnectWait(ctx, masterID, flowID, []*call.Call{leg}, []*groupcall.Groupcall{{Identity: commonidentity.Identity{ID: groupcallID}}}, 0)

	mockConnect.EXPECT().LegEnded(ctx, flowID).Times(1)
	h.connectLegEnded(ctx, leg)
	h.connectLegEnded(ctx, grouped)
	h.connectLegEnded(ctx, incoming)

	covB, m := newCovBHandler(t)
	mockConnect.EXPECT().SetHangup(gomock.Any()).Do(func(f connecthandler.HangupFunc) { hangup = f })
	covB.SetConnectHandler(mockConnect)
	m.db.EXPECT().CallGet(ctx, callID).Return(&call.Call{Identity: commonidentity.Identity{ID: callID}, Status: call.StatusTerminating}, nil)
	if err := hangup(ctx, callID, ari.ChannelCauseUserBusy); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// A create calls request records the wait only when a master call waits for the legs.
func Test_CreateCallsOutgoing_connectWait(t *testing.T) {
	customerID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000004")
	masterID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000005")
	groupcallID := uuid.FromStringOrNil("eeeeeeee-0000-0000-0000-000000000007")
	destination := commonaddress.Address{Type: commonaddress.TypeExtension, Target: "1001"}

	tests := []struct {
		name     string
		connect  bool
		masterID uuid.UUID
		record   bool
	}{
		{"connect with a master call", true, masterID, true},
		{"no connect", false, masterID, false},
		{"no master call", true, uuid.Nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			groupcallH := groupcallhandler.NewMockGroupcallHandler(mc)
			connectH := connecthandler.NewMockConnectHandler(mc)
			h := &callHandler{groupcallHandler: groupcallH, connectHandler: connectH}
			ctx := context.Background()

			groupcallH.EXPECT().IsGroupcallTypeAddress(gomock.Any()).Return(true)
			groupcallH.EXPECT().Start(ctx, uuid.Nil, customerID, flowID, gomock.Any(), gomock.Any(), tt.masterID, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, 0).
				Return(&groupcall.Groupcall{Identity: commonidentity.Identity{ID: groupcallID}}, nil)
			if tt.record {
				connectH.EXPECT().Start(ctx, tt.masterID, flowID, []uuid.UUID{}, []uuid.UUID{groupcallID}, 0)
			}

			if _, _, err := h.CreateCallsOutgoing(ctx, customerID, flowID, tt.masterID, commonaddress.Address{}, []commonaddress.Address{destination}, false, tt.connect, "", nil, nil, 0); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// the dial timeout of the request reaches the wait of the caller.
func Test_CreateCallsOutgoing_connectJoinTimeout(t *testing.T) {
	ctx := context.Background()
	customerID := uuid.Must(uuid.NewV4())
	flowID := uuid.Must(uuid.NewV4())
	masterID := uuid.Must(uuid.NewV4())
	agentID := uuid.Must(uuid.NewV4())
	destination := commonaddress.Address{Type: commonaddress.TypeAgent, Target: agentID.String()}
	gc := &groupcall.Groupcall{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}, Destinations: []commonaddress.Address{destination}}

	mc := gomock.NewController(t)
	groupcallH := groupcallhandler.NewMockGroupcallHandler(mc)
	connectH := connecthandler.NewMockConnectHandler(mc)
	req := requesthandler.NewMockRequestHandler(mc)
	h := &callHandler{groupcallHandler: groupcallH, connectHandler: connectH, reqHandler: req}

	groupcallH.EXPECT().IsGroupcallTypeAddress(gomock.Any()).Return(true)
	groupcallH.EXPECT().Start(ctx, uuid.Nil, customerID, flowID, gomock.Any(), gomock.Any(), masterID, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, 120000).Return(gc, nil)
	req.EXPECT().AgentV1AgentGet(ctx, agentID).Return(&amagent.Agent{RingMethod: amagent.RingMethodLinear, Addresses: make([]commonaddress.Address, 3)}, nil)
	connectH.EXPECT().Start(ctx, masterID, flowID, []uuid.UUID{}, []uuid.UUID{gc.ID}, 390)

	if _, _, err := h.CreateCallsOutgoing(ctx, customerID, flowID, masterID, commonaddress.Address{}, []commonaddress.Address{destination}, false, true, "", nil, nil, 120000); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_connectJoinTimeout(t *testing.T) {
	agent1 := uuid.Must(uuid.NewV4())
	agent2 := uuid.Must(uuid.NewV4())
	groupcallOf := func(id uuid.UUID) *groupcall.Groupcall {
		return &groupcall.Groupcall{Destinations: []commonaddress.Address{{Type: commonaddress.TypeAgent, Target: id.String()}}}
	}
	agentOf := func(ringMethod amagent.RingMethod, addresses int) *amagent.Agent {
		return &amagent.Agent{RingMethod: ringMethod, Addresses: make([]commonaddress.Address, addresses)}
	}

	tests := []struct {
		name string

		groupcalls  []*groupcall.Groupcall
		agents      map[uuid.UUID]*amagent.Agent
		dialTimeout int

		expect int
	}{
		{name: "no groupcall"},
		{name: "extension", groupcalls: []*groupcall.Groupcall{{Destinations: []commonaddress.Address{{Type: commonaddress.TypeExtension}}}, {}}},
		{name: "ringall agent", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}, agents: map[uuid.UUID]*amagent.Agent{agent1: agentOf(amagent.RingMethodRingAll, 3)}},
		{name: "one address", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}, agents: map[uuid.UUID]*amagent.Agent{agent1: agentOf(amagent.RingMethodLinear, 1)}},
		{name: "agent can not be read", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}},
		{name: "two addresses", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}, agents: map[uuid.UUID]*amagent.Agent{agent1: agentOf(amagent.RingMethodLinear, 2)}, expect: 150},
		{name: "the longest of two agents", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1), groupcallOf(agent2)}, agents: map[uuid.UUID]*amagent.Agent{
			agent1: agentOf(amagent.RingMethodLinear, 2), agent2: agentOf(amagent.RingMethodLinear, 3),
		}, expect: 210},
		{name: "dial timeout of the request", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}, agents: map[uuid.UUID]*amagent.Agent{agent1: agentOf(amagent.RingMethodLinear, 3)}, dialTimeout: 120000, expect: 390},
		{name: "short ringing keeps the default", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}, agents: map[uuid.UUID]*amagent.Agent{agent1: agentOf(amagent.RingMethodLinear, 2)}, dialTimeout: 5000},
		{name: "only the addresses which ring", groupcalls: []*groupcall.Groupcall{groupcallOf(agent1)}, agents: map[uuid.UUID]*amagent.Agent{agent1: agentOf(amagent.RingMethodLinear, 25)}, expect: 630},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			h := &callHandler{reqHandler: req}
			req.EXPECT().AgentV1AgentGet(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(func(_ context.Context, id uuid.UUID) (*amagent.Agent, error) {
				if a, ok := tt.agents[id]; ok {
					return a, nil
				}
				return nil, errors.New("test")
			})

			if res := h.connectJoinTimeout(context.Background(), tt.groupcalls, tt.dialTimeout); res != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expect, res)
			}
		})
	}
}
