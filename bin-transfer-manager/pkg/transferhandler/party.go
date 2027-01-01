package transferhandler

import (
	"context"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-transfer-manager/models/transfer"
)

// ErrNoParty is returned for a blind transfer of a call which has nobody to hand over.
var ErrNoParty = cerrors.FailedPrecondition(commonoutline.ServiceNameTransferManager, "TRANSFER_NO_PARTY", "There is no other party to transfer.")

// getConfbridge returns the confbridge, or nil when it can not be read.
func (h *transferHandler) getConfbridge(ctx context.Context, confbridgeID uuid.UUID) *cmconfbridge.Confbridge {
	res, err := h.reqHandler.CallV1ConfbridgeGet(ctx, confbridgeID)
	if err != nil {
		logrus.WithField("func", "getConfbridge").Errorf("Could not get confbridge info. confbridge_id: %s, err: %v", confbridgeID, err)
		return nil
	}

	return res
}

// countOtherParties returns the number of the calls of the confbridge except the given one.
func countOtherParties(cb *cmconfbridge.Confbridge, callID uuid.UUID) int {
	res := 0
	for _, id := range cb.ChannelCallIDs {
		if id != callID {
			res++
		}
	}

	return res
}

// transfereeMasterCallID returns the master call of the transfer target's call: the original other party of the
// transferer, so that the two end together after the transfer.
//
// In a connect confbridge it is the transferer's master when that call is in it (an inbound call), else the oldest of
// the other calls (the original party exists before any added participant). Without such a call, for any other
// confbridge and when a call can not be read, it is the transferer's master.
func (h *transferHandler) transfereeMasterCallID(ctx context.Context, cb *cmconfbridge.Confbridge, transfererCall *cmcall.Call) uuid.UUID {
	if cb == nil || cb.Type != cmconfbridge.TypeConnect {
		return transfererCall.MasterCallID
	}

	var oldest *cmcall.Call
	for _, callID := range cb.ChannelCallIDs {
		if callID == transfererCall.ID {
			continue
		}

		c, err := h.reqHandler.CallV1CallGet(ctx, callID)
		if err != nil {
			// skipping it could chain the target to a party which was added later.
			logrus.WithField("func", "transfereeMasterCallID").Errorf("Could not get the participant call. call_id: %s, err: %v", callID, err)
			return transfererCall.MasterCallID
		}

		switch c.Status {
		case cmcall.StatusTerminating, cmcall.StatusCanceling, cmcall.StatusHangup:
			continue
		}

		if c.ID == transfererCall.MasterCallID {
			return c.ID
		}
		if oldest == nil || (c.TMCreate != nil && oldest.TMCreate != nil && c.TMCreate.Before(*oldest.TMCreate)) {
			oldest = c
		}
	}

	if oldest != nil {
		return oldest.ID
	}

	return transfererCall.MasterCallID
}

// markSet records the call as the transferer of the confbridge, so that call-manager keeps the answered parties
// of a connect confbridge when the call ends (attended: only when the transferee has joined). A failure is logged
// only: the transfer goes on, and without a mark the calls chained to the transferer are hung up with it.
func (h *transferHandler) markSet(ctx context.Context, callID uuid.UUID, mark cmcall.TransferMark) {
	if _, err := h.reqHandler.CallV1CallUpdateTransfer(ctx, callID, mark.Type, mark.ConfbridgeID, mark.FlowID); err != nil {
		logrus.WithField("func", "markSet").Errorf("Could not set the transfer mark. call_id: %s, transfer_type: %s, err: %v", callID, mark.Type, err)
	}
}

// markRestore puts back the mark which the call had before a failed transfer.
func (h *transferHandler) markRestore(ctx context.Context, transfererCall *cmcall.Call) {
	mark := transfererCall.TransferMark()
	if mark == nil {
		mark = &cmcall.TransferMark{Type: cmcall.TransferTypeNone}
	}
	h.markSet(ctx, transfererCall.ID, *mark)
}

// previousTransfer returns the newest transfer record of the transferer call, or nil.
func (h *transferHandler) previousTransfer(ctx context.Context, transfererCallID uuid.UUID) *transfer.Transfer {
	res, err := h.db.TransferGetByTransfererCallID(ctx, transfererCallID)
	if err != nil {
		return nil
	}

	return res
}

// recordRestore makes the previous record the newest one of its transferer again.
func (h *transferHandler) recordRestore(ctx context.Context, previous *transfer.Transfer) {
	if previous == nil {
		return
	}
	if err := h.db.TransferUpdate(ctx, previous); err != nil {
		logrus.WithField("func", "recordRestore").Errorf("Could not restore the previous transfer. transfer_id: %s, err: %v", previous.ID, err)
	}
}
