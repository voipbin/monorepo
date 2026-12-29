package callhandler

import (
	"context"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/connecthandler"
)

func (h *callHandler) SetConnectHandler(connectHandler connecthandler.ConnectHandler) {
	h.connectHandler = connectHandler
	connectHandler.SetHangup(func(ctx context.Context, id uuid.UUID, cause ari.ChannelCause) error {
		_, err := h.hangingUpWithCause(ctx, id, cause)
		return err
	})
}

// startConnectWait records that the master call waits for the created legs.
func (h *callHandler) startConnectWait(ctx context.Context, masterCallID, flowID uuid.UUID, calls []*call.Call, groupcalls []*groupcall.Groupcall, dialTimeout int) {
	if h.connectHandler == nil {
		return
	}

	callIDs := []uuid.UUID{}
	for _, c := range calls {
		callIDs = append(callIDs, c.ID)
	}
	groupcallIDs := []uuid.UUID{}
	for _, gc := range groupcalls {
		groupcallIDs = append(groupcallIDs, gc.ID)
	}

	h.connectHandler.Start(ctx, masterCallID, flowID, callIDs, groupcallIDs, h.connectJoinTimeout(ctx, groupcalls, dialTimeout))
}

// connectJoinTimeoutMargin covers what is between the ringing of the phones of a linear agent.
const connectJoinTimeoutMargin = 30

// connectJoinTimeout returns how many seconds the caller of a connect has to wait for the linear agents among its
// destinations, 0 for the default. The top level destinations ring at the same time, so the longest one counts. An agent
// which can not be read gives no extra time.
func (h *callHandler) connectJoinTimeout(ctx context.Context, groupcalls []*groupcall.Groupcall, dialTimeout int) int {
	res := 0
	for _, gc := range groupcalls {
		if len(gc.Destinations) == 0 || gc.Destinations[0].Type != commonaddress.TypeAgent {
			continue
		}

		ag, err := h.reqHandler.AgentV1AgentGet(ctx, uuid.FromStringOrNil(gc.Destinations[0].Target))
		if err != nil {
			logrus.WithFields(logrus.Fields{
				"func":         "connectJoinTimeout",
				"groupcall_id": gc.ID,
			}).Errorf("Could not get the agent. The wait ends with the dial timeout. err: %v", err)
			continue
		}
		if ag.RingMethod != amagent.RingMethodLinear || len(ag.Addresses) < 2 {
			continue
		}

		seconds := min(len(ag.Addresses), groupcall.MaxLinearAddresses)*call.DialTimeoutSeconds(dialTimeout, defaultDialTimeout) + connectJoinTimeoutMargin
		res = max(res, seconds)
	}

	if res <= defaultDialTimeout {
		return 0
	}

	return res
}

// connectLegEnded tells that a direct leg ended. A leg of a groupcall is told by the groupcall.
func (h *callHandler) connectLegEnded(ctx context.Context, c *call.Call) {
	if h.connectHandler == nil || c.Direction != call.DirectionOutgoing || c.GroupcallID != uuid.Nil {
		return
	}

	h.connectHandler.LegEnded(ctx, c.FlowID)
}

// startDirectConnectFlow starts the flow which the server made to connect an incoming call to an extension or an agent.
// Such a call ends with a response which tells why nothing answered.
func (h *callHandler) startDirectConnectFlow(ctx context.Context, cn *channel.Channel, customerID uuid.UUID, flowID uuid.UUID, source *commonaddress.Address, destination *commonaddress.Address) {
	h.startCallTypeFlowWithOwner(ctx, cn, customerID, flowID, source, destination, nil, nil, nil, map[call.DataType]string{
		call.DataTypeConnectFailureResponse: "true",
	})
}
