package groupcallhandler

import (
	"context"
	"fmt"
	"sync"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	rmastcontact "monorepo/bin-registrar-manager/models/astcontact"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/connecthandler"
)

var (
	linearExt1 = commonaddress.Address{Type: commonaddress.TypeExtension, Target: "c0a00000-0000-4000-8000-0000000000e1", TargetName: "1001"}
	linearExt2 = commonaddress.Address{Type: commonaddress.TypeExtension, Target: "c0a00000-0000-4000-8000-0000000000e2", TargetName: "1002"}
)

func linearAgent(ringMethod amagent.RingMethod, addresses ...commonaddress.Address) *amagent.Agent {
	return &amagent.Agent{
		Identity:   commonidentity.Identity{ID: covAgentID, CustomerID: covCustomer},
		RingMethod: ringMethod,
		Addresses:  addresses,
	}
}

// chainedRequest is one chained groupcall request.
type chainedRequest struct {
	destinations []commonaddress.Address
	master       uuid.UUID
	ringMethod   groupcall.RingMethod
	variables    map[string]string
	dialTimeout  int
}

func expectChained(m *covMocks, times int, wg *sync.WaitGroup) *[]chainedRequest {
	res := &[]chainedRequest{}
	var mu sync.Mutex
	wg.Add(times)
	m.req.EXPECT().CallV1GroupcallCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(times).DoAndReturn(
		func(_ context.Context, _, _, _ uuid.UUID, _ commonaddress.Address, destinations []commonaddress.Address, _, master uuid.UUID, ringMethod groupcall.RingMethod, _ groupcall.AnswerMethod, _ string, variables map[string]string, dialTimeout int) (*groupcall.Groupcall, error) {
			mu.Lock()
			*res = append(*res, chainedRequest{destinations, master, ringMethod, variables, dialTimeout})
			mu.Unlock()
			wg.Done()
			return &groupcall.Groupcall{}, nil
		})
	return res
}

func Test_startWithDestination_linearAgent(t *testing.T) {
	ctx := context.Background()
	tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000002"}
	variables := map[string]string{"k": "v"}

	many := []commonaddress.Address{}
	for i := 0; i < 12; i++ {
		many = append(many, commonaddress.Address{Type: commonaddress.TypeExtension, Target: fmt.Sprintf("ext-%d", i)})
	}

	tests := []struct {
		name  string
		agent *amagent.Agent

		expect []chainedRequest
	}{
		{
			name:  "linear with several addresses dials one linear child",
			agent: linearAgent(amagent.RingMethodLinear, linearExt1, tel, linearExt2),
			expect: []chainedRequest{
				{[]commonaddress.Address{linearExt1, tel, linearExt2}, covID, groupcall.RingMethodLinear, variables, 8000},
			},
		},
		{
			name:  "linear with too many addresses rings the first ten",
			agent: linearAgent(amagent.RingMethodLinear, many...),
			expect: []chainedRequest{
				{many[:10], covID, groupcall.RingMethodLinear, variables, 8000},
			},
		},
		{
			name:  "linear with one address is dialed as before",
			agent: linearAgent(amagent.RingMethodLinear, linearExt1),
			expect: []chainedRequest{
				{[]commonaddress.Address{linearExt1}, covID, groupcall.RingMethodLinear, variables, 8000},
			},
		},
		{
			name:  "ringall dials every address by itself",
			agent: linearAgent(amagent.RingMethodRingAll, linearExt1, linearExt2),
			expect: []chainedRequest{
				{[]commonaddress.Address{linearExt1}, covID, groupcall.RingMethodRingAll, variables, 8000},
				{[]commonaddress.Address{linearExt2}, covID, groupcall.RingMethodRingAll, variables, 8000},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			m.req.EXPECT().AgentV1AgentGet(ctx, covAgentID).AnyTimes().Return(tt.agent, nil)
			m.util.EXPECT().UUIDCreate().AnyTimes().DoAndReturn(func() uuid.UUID { return uuid.Must(uuid.NewV4()) })
			expectCreateOK(m, ctx)

			var wg sync.WaitGroup
			got := expectChained(m, len(tt.expect), &wg)

			dest := pushAgentDest
			if _, err := h.startWithDestination(ctx, covID, covCustomer, uuid.Nil, &covTel, &dest, uuid.Nil, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", variables, 8000); err != nil {
				t.Fatalf("expect ok, got %v", err)
			}
			waitCov(t, &wg)

			if len(tt.expect) == 1 {
				if fmt.Sprint(*got) != fmt.Sprint(tt.expect) {
					t.Errorf("wrong chained groupcall.\nexpect: %v\ngot: %v", tt.expect, *got)
				}
				return
			}
			// the children of a ringall agent start in no particular order.
			seen := map[string]bool{}
			for _, r := range *got {
				seen[fmt.Sprint(r)] = true
			}
			for _, r := range tt.expect {
				if !seen[fmt.Sprint(r)] {
					t.Errorf("missing chained groupcall: %v, got: %v", r, *got)
				}
			}
		})
	}
}

func Test_startLinear_owner(t *testing.T) {
	ctx := context.Background()
	agentMaster := func() *groupcall.Groupcall {
		return &groupcall.Groupcall{
			Identity:     commonidentity.Identity{ID: covMasterGC, CustomerID: covCustomer},
			Owner:        commonidentity.Owner{OwnerType: commonidentity.OwnerTypeAgent, OwnerID: covAgentID},
			Destinations: []commonaddress.Address{pushAgentDest},
		}
	}

	tests := []struct {
		name   string
		master uuid.UUID
		gc     *groupcall.Groupcall
		err    error

		expectOwner uuid.UUID
	}{
		{name: "groupcall of one agent gives its owner", master: covMasterGC, gc: agentMaster(), expectOwner: covAgentID},
		{name: "no master", master: uuid.Nil},
		{name: "master can not be read", master: covMasterGC, err: errCov},
		{name: "master without an owner", master: covMasterGC, gc: &groupcall.Groupcall{Destinations: []commonaddress.Address{pushAgentDest}}},
		{name: "master with several destinations", master: covMasterGC, gc: func() *groupcall.Groupcall {
			res := agentMaster()
			res.Destinations = append(res.Destinations, linearExt1)
			return res
		}()},
		{name: "master of an extension", master: covMasterGC, gc: func() *groupcall.Groupcall {
			res := agentMaster()
			res.Destinations = []commonaddress.Address{linearExt1}
			return res
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovHandler(t)
			m.util.EXPECT().UUIDCreate().Return(covNewID)
			if tt.master != uuid.Nil {
				m.db.EXPECT().GroupcallGet(ctx, covMasterGC).Return(tt.gc, tt.err)
			}

			var owner commonidentity.Owner
			m.db.EXPECT().GroupcallCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, g *groupcall.Groupcall) error {
				owner = g.Owner
				return nil
			})
			res := &groupcall.Groupcall{Identity: commonidentity.Identity{ID: covID, CustomerID: covCustomer}}
			m.db.EXPECT().GroupcallGet(ctx, covID).Return(res, nil)
			m.notify.EXPECT().PublishWebhookEvent(ctx, covCustomer, groupcall.EventTypeGroupcallCreated, res)

			var wg sync.WaitGroup
			wg.Add(1)
			m.req.EXPECT().CallV1CallCreateWithID(ctx, covNewID, covCustomer, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), covID, false, false, gomock.Any(), gomock.Any(), gomock.Any(), 0).DoAndReturn(
				func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, *commonaddress.Address, *commonaddress.Address, uuid.UUID, bool, bool, string, map[string]any, map[string]string, int) (*call.Call, error) {
					wg.Done()
					return &call.Call{}, nil
				})

			if _, err := h.startLinear(ctx, covID, covCustomer, uuid.Nil, &covTel, []commonaddress.Address{covTel, covTel}, uuid.Nil, tt.master, groupcall.AnswerMethodHangupOthers, "", nil, 0); err != nil {
				t.Fatalf("expect ok, got %v", err)
			}
			waitCov(t, &wg)

			if owner.OwnerID != tt.expectOwner {
				t.Errorf("wrong owner. expect: %s, got: %v", tt.expectOwner, owner)
			}
		})
	}
}

// a later step must give the child the extension itself, so that the calls below it get the owner of the extension.
func Test_dialNextDestination_extensionKeepsTheDestination(t *testing.T) {
	ctx := context.Background()
	contacts := []rmastcontact.AstContact{{URI: "sip:ext1@203.0.113.1"}}

	t.Run("without push", func(t *testing.T) {
		h, m := newCovHandler(t)
		m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(contacts, nil)
		m.util.EXPECT().UUIDCreate().Return(covNewID)
		m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, []uuid.UUID{covNewID}, 1, 1).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(covGroupcall(), nil)

		var wg sync.WaitGroup
		got := expectChained(m, 1, &wg)
		if _, err := h.dialNextDestinationGroupcall(ctx, covGroupcall(), &linearExt1); err != nil {
			t.Fatalf("expect ok, got %v", err)
		}
		waitCov(t, &wg)

		if fmt.Sprint((*got)[0].destinations) != fmt.Sprint([]commonaddress.Address{linearExt1}) {
			t.Errorf("wrong destinations: %v", (*got)[0].destinations)
		}
	})

	t.Run("with push", func(t *testing.T) {
		h, m, push := newPushHandler(t)
		cand := &pushring.GroupCandidate{AgentID: covAgentID, Devices: []uuid.UUID{covNewID}}
		m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(contacts, nil)
		m.util.EXPECT().UUIDCreate().Return(covNewID).Times(2)
		m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, gomock.Any(), 1, 1).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(covGroupcall(), nil)
		m.db.EXPECT().GroupcallCreate(ctx, gomock.Any()).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covNewID).Return(&groupcall.Groupcall{
			Identity: commonidentity.Identity{ID: covNewID, CustomerID: covCustomer},
			Source:   &covTel,
		}, nil)
		m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
		push.EXPECT().GroupStart(ctx, gomock.Any(), cand.Devices, gomock.Any()).Return(false)

		var wg sync.WaitGroup
		got := expectChained(m, 1, &wg)
		if _, err := h.dialNextDestinationPush(ctx, covGroupcall(), &linearExt1, cand); err != nil {
			t.Fatalf("expect ok, got %v", err)
		}
		waitCov(t, &wg)

		if fmt.Sprint((*got)[0].destinations) != fmt.Sprint([]commonaddress.Address{linearExt1}) {
			t.Errorf("wrong destinations: %v", (*got)[0].destinations)
		}
	})
}

// a linear groupcall of a connect dials its next destination only while nothing of the connect has answered.
func Test_hangupRingMethodLinear_answeredConnect(t *testing.T) {
	ctx := context.Background()
	flowID := uuid.Must(uuid.NewV4())

	for _, answered := range []bool{true, false} {
		t.Run(fmt.Sprintf("answered %t", answered), func(t *testing.T) {
			h, m := newCovHandler(t)
			connect := connecthandler.NewMockConnectHandler(gomock.NewController(t))
			h.SetConnectHandler(connect)

			gc := covGroupcall()
			gc.FlowID = flowID
			gc.MasterCallID = covMasterCL
			m.req.EXPECT().CallV1CallGet(ctx, covMasterCL).Return(&call.Call{Status: call.StatusProgressing}, nil)
			connect.EXPECT().Answered(ctx, flowID).Return(answered)

			if answered {
				m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangup).Return(nil)
				m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), groupcall.EventTypeGroupcallHangup, gc)
				connect.EXPECT().LegEnded(ctx, flowID)
			} else {
				// the next dial starts. it stops here at recording the call.
				m.util.EXPECT().UUIDCreate().Return(covNewID)
				m.db.EXPECT().GroupcallSetCallIDsAndCallCountAndDialIndex(ctx, covID, gomock.Any(), 1, 1).Return(errCov)
				m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangup).Return(errCov)
			}

			_, err := h.hangupRingMethodLinear(ctx, gc)
			if (err != nil) == answered {
				t.Errorf("unexpected result: %v", err)
			}
		})
	}
}

// an extension without a registered phone at the head of the addresses is skipped at once.
func Test_startLinear_unregisteredFirstExtension(t *testing.T) {
	ctx := context.Background()
	h, m := newCovHandler(t)

	gc := covGroupcall()
	gc.Destinations = []commonaddress.Address{linearExt1, covTel}
	gc.GroupcallCount = 0
	gc.RingMethod = groupcall.RingMethodLinear

	m.util.EXPECT().UUIDCreate().Return(covNewID).AnyTimes()
	m.db.EXPECT().GroupcallCreate(ctx, gomock.Any()).Return(nil)
	m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil).AnyTimes()
	m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), groupcall.EventTypeGroupcallCreated, gomock.Any())
	m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(nil, nil)
	m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errCov).AnyTimes()
	m.db.EXPECT().GroupcallDecreaseGroupcallCount(ctx, covID).Return(nil)

	var wg sync.WaitGroup
	wg.Add(1)
	m.db.EXPECT().GroupcallSetCallIDsAndCallCountAndDialIndex(ctx, covID, []uuid.UUID{covNewID}, 1, 1).Return(nil)
	m.req.EXPECT().CallV1CallCreateWithID(ctx, covNewID, covCustomer, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), &covTel, covID, false, false, gomock.Any(), gomock.Any(), gomock.Any(), 0).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, *commonaddress.Address, *commonaddress.Address, uuid.UUID, bool, bool, string, map[string]any, map[string]string, int) (*call.Call, error) {
			wg.Done()
			return &call.Call{}, nil
		})

	if _, err := h.startLinear(ctx, covID, covCustomer, uuid.Nil, &covTel, gc.Destinations, uuid.Nil, uuid.Nil, groupcall.AnswerMethodHangupOthers, "", nil, 0); err != nil {
		t.Fatalf("expect ok, got %v", err)
	}
	waitCov(t, &wg)
}

// one tel address of a linear agent is still dialed by a call directly under the groupcall of the agent.
func Test_startWithDestination_linearAgentOneTel(t *testing.T) {
	ctx := context.Background()
	h, m := newCovHandler(t)
	tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000002"}

	m.req.EXPECT().AgentV1AgentGet(ctx, covAgentID).AnyTimes().Return(linearAgent(amagent.RingMethodLinear, tel), nil)
	m.util.EXPECT().UUIDCreate().Return(covNewID)
	expectCreateOK(m, ctx)

	var wg sync.WaitGroup
	wg.Add(1)
	m.req.EXPECT().CallV1CallCreateWithID(ctx, covNewID, covCustomer, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), &tel, covID, false, false, gomock.Any(), gomock.Any(), gomock.Any(), 0).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, *commonaddress.Address, *commonaddress.Address, uuid.UUID, bool, bool, string, map[string]any, map[string]string, int) (*call.Call, error) {
			wg.Done()
			return &call.Call{}, nil
		})

	dest := pushAgentDest
	if _, err := h.startWithDestination(ctx, covID, covCustomer, uuid.Nil, &covTel, &dest, uuid.Nil, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, 0); err != nil {
		t.Fatalf("expect ok, got %v", err)
	}
	waitCov(t, &wg)
}
