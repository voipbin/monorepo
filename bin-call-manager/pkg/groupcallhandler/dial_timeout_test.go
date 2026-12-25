package groupcallhandler

import (
	"context"
	"errors"
	"sync"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
)

const testDialTimeout = 30500

// expectCreateWithDialTimeout expects a successful h.Create and verifies the stored dial timeout.
func expectCreateWithDialTimeout(t *testing.T, m *covMocks, ctx context.Context) {
	gc := &groupcall.Groupcall{Identity: commonidentity.Identity{ID: covID, CustomerID: covCustomer}}
	m.db.EXPECT().GroupcallCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, v *groupcall.Groupcall) error {
		if v.DialTimeout != testDialTimeout {
			t.Errorf("Wrong stored dial timeout. expect: %d, got: %d", testDialTimeout, v.DialTimeout)
		}
		return nil
	})
	m.db.EXPECT().GroupcallGet(ctx, gomock.Any()).Return(gc, nil)
	m.notify.EXPECT().PublishWebhookEvent(ctx, covCustomer, groupcall.EventTypeGroupcallCreated, gc)
}

// expectCall expects a chained call creation which dials with the given dial timeout.
func expectCall(m *covMocks, ctx context.Context, wg *sync.WaitGroup, dialTimeout int) {
	wg.Add(1)
	m.req.EXPECT().CallV1CallCreateWithID(ctx, gomock.Any(), covCustomer, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), false, false, gomock.Any(), gomock.Any(), gomock.Any(), dialTimeout).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, *commonaddress.Address, *commonaddress.Address, uuid.UUID, bool, bool, string, map[string]any, map[string]string, int) (*call.Call, error) {
			defer wg.Done()
			return &call.Call{}, nil
		})
}

// expectChainedGroupcall expects a chained groupcall creation which dials with the given dial timeout.
func expectChainedGroupcall(m *covMocks, ctx context.Context, wg *sync.WaitGroup, dialTimeout int) {
	wg.Add(1)
	m.req.EXPECT().CallV1GroupcallCreate(ctx, gomock.Any(), covCustomer, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), dialTimeout).DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, commonaddress.Address, []commonaddress.Address, uuid.UUID, uuid.UUID, groupcall.RingMethod, groupcall.AnswerMethod, string, map[string]string, int) (*groupcall.Groupcall, error) {
			defer wg.Done()
			return &groupcall.Groupcall{}, nil
		})
}

// testAgent has a tel address(dialed as a call) and an extension address(dialed as a nested groupcall).
func testAgent() *amagent.Agent {
	return &amagent.Agent{
		Identity:  commonidentity.Identity{ID: covAgentID, CustomerID: covCustomer},
		Addresses: []commonaddress.Address{covTel, covExt},
	}
}

func testAgentAddress() commonaddress.Address {
	return commonaddress.Address{Type: commonaddress.TypeAgent, Target: covAgentID.String()}
}

func Test_Start_dialTimeoutPropagation(t *testing.T) {
	tests := []struct {
		name         string
		destinations []commonaddress.Address
		ringMethod   groupcall.RingMethod

		agent              bool
		expectCalls        int
		expectedGroupcalls int
	}{
		{"ringall single destination", []commonaddress.Address{covTel}, groupcall.RingMethodRingAll, false, 1, 0},
		{"ringall multiple destinations", []commonaddress.Address{covTel, covTel}, groupcall.RingMethodRingAll, false, 2, 0},
		{"ringall with a groupcall destination", []commonaddress.Address{covTel, testAgentAddress()}, groupcall.RingMethodRingAll, true, 2, 1},
		{"linear call destination", []commonaddress.Address{covTel, covTel}, groupcall.RingMethodLinear, false, 1, 0},
		{"linear groupcall destination", []commonaddress.Address{testAgentAddress(), covTel}, groupcall.RingMethodLinear, true, 1, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			h, m := newCovHandler(t)

			m.util.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return uuid.Must(uuid.NewV4()) }).AnyTimes()
			m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, gomock.Any(), covCustomer, gomock.Any()).Return(nil, errCov).AnyTimes()
			if tt.agent {
				m.req.EXPECT().AgentV1AgentGet(ctx, covAgentID).Return(testAgent(), nil).AnyTimes()
			}

			// the top groupcall, plus the sub groupcalls created in this process.
			creates := 1
			if tt.name == "ringall with a groupcall destination" || tt.name == "linear groupcall destination" {
				creates = 2
			}
			var wg sync.WaitGroup
			for range creates {
				expectCreateWithDialTimeout(t, m, ctx)
			}
			for range tt.expectCalls {
				expectCall(m, ctx, &wg, testDialTimeout)
			}
			for range tt.expectedGroupcalls {
				expectChainedGroupcall(m, ctx, &wg, testDialTimeout)
			}

			destinations := append([]commonaddress.Address{}, tt.destinations...)
			source := covTel
			if _, err := h.Start(ctx, covID, covCustomer, uuid.Nil, &source, destinations, uuid.Nil, uuid.Nil, tt.ringMethod, groupcall.AnswerMethodHangupOthers, "", nil, testDialTimeout); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			waitCov(t, &wg)
		})
	}
}

func Test_Start_invalidDialTimeout(t *testing.T) {
	for _, v := range []int{-1, 30, 4999, 120001} {
		// no mock expectation: nothing must be created.
		h, _ := newCovHandler(t)
		_, err := h.Start(context.Background(), covID, covCustomer, uuid.Nil, &covTel, []commonaddress.Address{covTel}, uuid.Nil, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, v)

		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Reason != call.ReasonInvalidDialTimeout || ve.Status != cerrors.StatusInvalidArgument {
			t.Errorf("Wrong error for %d: %v", v, err)
		}
	}
}

func Test_dialNextDestination_dialTimeout(t *testing.T) {
	ctx := context.Background()

	t.Run("call destination", func(t *testing.T) {
		h, m := newCovHandler(t)
		gc := covGroupcall()
		gc.DialTimeout = testDialTimeout
		m.util.EXPECT().UUIDCreate().Return(covNewID)
		m.db.EXPECT().GroupcallSetCallIDsAndCallCountAndDialIndex(ctx, covID, []uuid.UUID{covNewID}, 1, 1).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)

		var wg sync.WaitGroup
		expectCall(m, ctx, &wg, testDialTimeout)

		if _, err := h.dialNextDestination(ctx, gc); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		waitCov(t, &wg)
	})

	t.Run("groupcall destination", func(t *testing.T) {
		h, m := newCovHandler(t)
		gc := covGroupcall()
		gc.DialTimeout = testDialTimeout
		gc.Destinations = []commonaddress.Address{covTel, testAgentAddress()}
		m.req.EXPECT().AgentV1AgentGet(ctx, covAgentID).Return(testAgent(), nil).AnyTimes()
		m.util.EXPECT().UUIDCreate().Return(covNewID)
		m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, gomock.Any(), gomock.Any(), 1).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)

		var wg sync.WaitGroup
		expectChainedGroupcall(m, ctx, &wg, testDialTimeout)

		if _, err := h.dialNextDestination(ctx, gc); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		waitCov(t, &wg)
	})
}
