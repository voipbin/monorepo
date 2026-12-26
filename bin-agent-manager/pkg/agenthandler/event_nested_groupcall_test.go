package agenthandler

import (
	"context"
	"testing"

	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-agent-manager/models/agent"
)

// Only the agent who answered becomes busy. The mocks are strict: marking any other agent fails the test.
func Test_EventGroupcallProgressing_nested(t *testing.T) {
	answered := &agent.Agent{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("a3000000-0000-4000-8000-000000000001")}}
	other := commonaddress.Address{Type: commonaddress.TypeAgent, Target: "a3000000-0000-4000-8000-000000000002"}
	answeredAddress := commonaddress.Address{Type: commonaddress.TypeAgent, Target: answered.ID.String()}
	tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"}
	child := uuid.FromStringOrNil("a3000000-0000-4000-8000-000000000003")

	tests := []struct {
		name       string
		groupcall  *cmgroupcall.Groupcall
		expectBusy bool
	}{
		{
			name:       "the chained groupcall of the answering agent",
			groupcall:  &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{answeredAddress}, RingMethod: cmgroupcall.RingMethodRingAll},
			expectBusy: true,
		},
		{
			name:      "ring_all master answered by one of the agents",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{answeredAddress, other}, RingMethod: cmgroupcall.RingMethodRingAll, AnswerGroupcallID: child},
		},
		{
			name:      "ring_all master answered by the tel call",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{tel, other}, RingMethod: cmgroupcall.RingMethodRingAll},
		},
		{
			name:      "linear master answered by the tel call",
			groupcall: &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{tel, other}, RingMethod: cmgroupcall.RingMethodLinear},
		},
		{
			name:       "linear master answered by the agent of the current step",
			groupcall:  &cmgroupcall.Groupcall{Destinations: []commonaddress.Address{other, answeredAddress}, RingMethod: cmgroupcall.RingMethodLinear, DialIndex: 1, AnswerGroupcallID: child},
			expectBusy: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			h, m := newErrTestHandler(mc)
			ctx := context.Background()

			if tt.expectBusy {
				m.db.EXPECT().AgentGet(ctx, answered.ID).Return(answered, nil).Times(2)
				m.db.EXPECT().AgentSetStatus(ctx, answered.ID, agent.StatusBusy).Return(nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, answered.CustomerID, agent.EventTypeAgentStatusUpdated, answered)
			}

			if err := h.EventGroupcallProgressing(ctx, tt.groupcall); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
