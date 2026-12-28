package callhandler

import (
	"context"

	commonaddress "monorepo/bin-common-handler/models/address"

	"github.com/gofrs/uuid"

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
func (h *callHandler) startConnectWait(ctx context.Context, masterCallID, flowID uuid.UUID, calls []*call.Call, groupcalls []*groupcall.Groupcall) {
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

	h.connectHandler.Start(ctx, masterCallID, flowID, callIDs, groupcallIDs)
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
