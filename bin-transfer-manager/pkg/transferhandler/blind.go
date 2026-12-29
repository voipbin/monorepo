package transferhandler

import (
	"context"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	commonaddress "monorepo/bin-common-handler/models/address"

	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-transfer-manager/models/transfer"
)

// BlindTransfer
func (h *transferHandler) BlindTransfer(ctx context.Context, transfererCall *cmcall.Call, flow *fmflow.Flow, transfereeAddresses []commonaddress.Address) (*transfer.Transfer, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                 "BlindTransfer",
		"transferer_call":      transfererCall,
		"flow":                 flow,
		"transferee_addresses": transfereeAddresses,
	})

	cb := h.getConfbridge(ctx, transfererCall.ConfbridgeID)
	if cb != nil && cb.Type == cmconfbridge.TypeConnect && countOtherParties(cb, transfererCall.ID) == 0 {
		log.Infof("Nobody to transfer. confbridge_id: %s", cb.ID)
		return nil, ErrNoParty
	}
	masterCallID := h.transfereeMasterCallID(ctx, cb, transfererCall)
	previous := h.previousTransfer(ctx, transfererCall.ID)

	if errBlock := h.blindBlock(ctx, transfererCall.ConfbridgeID); errBlock != nil {
		log.Errorf("Could not block the transfer. err: %v", errBlock)
		return nil, errors.Wrap(errBlock, "could not block the transfer")
	}

	h.markSet(ctx, transfererCall.ID, cmcall.TransferMark{Type: cmcall.TransferTypeBlind, ConfbridgeID: transfererCall.ConfbridgeID, FlowID: flow.ID})

	// transfer
	res, hungUp, err := h.blindExecute(ctx, transfererCall, flow, transfereeAddresses, masterCallID, previous)
	if err != nil {
		log.Errorf("Failed to blind transfer. err: %v", err)
		h.blindRollback(ctx, transfererCall, previous, hungUp)
		return nil, errors.Wrap(err, "failed to blind transfer")
	}

	return res, nil
}

// attendedSupersede ends an earlier attended transfer of a call which now leaves by a blind transfer: a target which
// has not answered is hung up, and the hold and mute of the other parties are removed, because the transferer who
// could release them leaves.
func (h *transferHandler) attendedSupersede(ctx context.Context, previous *transfer.Transfer) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "attendedSupersede",
		"transfer_id": previous.ID,
	})

	gc, err := h.reqHandler.CallV1GroupcallGet(ctx, previous.GroupcallID)
	if err != nil {
		log.Errorf("Could not get the groupcall of the previous transfer. groupcall_id: %s, err: %v", previous.GroupcallID, err)
	} else if gc.AnswerCallID == uuid.Nil && gc.Status != cmgroupcall.StatusHangup {
		if _, errHangup := h.reqHandler.CallV1GroupcallHangup(ctx, gc.ID); errHangup != nil {
			log.Errorf("Could not hang up the groupcall of the previous transfer. groupcall_id: %s, err: %v", gc.ID, errHangup)
		}
	}

	if errUnblock := h.attendedUnblock(ctx, previous.ConfbridgeID, previous.TransfererCallID); errUnblock != nil {
		log.Errorf("Could not unblock the previous transfer. err: %v", errUnblock)
	}
}

// blindRollback handles a blind transfer which failed after the block. hungUp tells that the hangup of the transferer
// call was accepted.
func (h *transferHandler) blindRollback(ctx context.Context, transfererCall *cmcall.Call, previous *transfer.Transfer, hungUp bool) {
	log := logrus.WithFields(logrus.Fields{
		"func":             "blindRollback",
		"transferer_call":  transfererCall.ID,
		"transferer_ended": hungUp,
	})

	// a transferer which is leaving keeps the record and the mark of this transfer.
	if !hungUp {
		h.recordRestore(ctx, previous)
		h.markRestore(ctx, transfererCall)
	}

	if errUnblock := h.blindUnblock(ctx, transfererCall.ConfbridgeID); errUnblock != nil {
		log.Errorf("Could not unblock the transfer. err: %v", errUnblock)
	}

	// a party which is left alone is not noticed by anyone: the confbridge ends itself only when a party leaves.
	cb := h.getConfbridge(ctx, transfererCall.ConfbridgeID)
	if cb == nil || cb.Type != cmconfbridge.TypeConnect {
		return
	}
	left := len(cb.ChannelCallIDs)
	if hungUp {
		left = countOtherParties(cb, transfererCall.ID)
	}
	if left > 1 {
		return
	}

	if _, errTerminate := h.reqHandler.CallV1ConfbridgeTerminate(ctx, cb.ID); errTerminate != nil {
		log.Errorf("Could not terminate the confbridge. err: %v", errTerminate)
	}
}

func (h *transferHandler) blindBlock(ctx context.Context, confbridgeID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "blindBlock",
		"conbridge_id": confbridgeID,
	})

	// set confbridge flag
	cb, err := h.reqHandler.CallV1ConfbridgeFlagAdd(ctx, confbridgeID, cmconfbridge.FlagNoAutoLeave)
	if err != nil {
		log.Errorf("Could not add the confbridge flag. err: %v", err)
		return errors.Wrap(err, "could not add the confbridge flag")
	}
	log.WithField("confbridge", cb).Debugf("Added confbridge flag. confbridge_id: %s", cb.ID)

	return nil
}

func (h *transferHandler) blindUnblock(ctx context.Context, confbridgeID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func": "blindUnblock",
	})

	// set confbridge flag
	cb, err := h.reqHandler.CallV1ConfbridgeFlagRemove(ctx, confbridgeID, cmconfbridge.FlagNoAutoLeave)
	if err != nil {
		log.Errorf("Could not remove the confbridge flag. err: %v", err)
		return errors.Wrap(err, "could not remove the confbridge flag")
	}
	log.WithField("confbridge", cb).Debugf("Removed confbridge flag. confbridge_id: %s", cb.ID)

	return nil
}

// blindExecute starts blins transfer. It returns whether the hangup of the transferer call was accepted.
//
// The record is written before the transferer is hung up and before the groupcall exists, so that every event of the
// transfer finds it.
func (h *transferHandler) blindExecute(ctx context.Context, transfererCall *cmcall.Call, flow *fmflow.Flow, transfereeAddresses []commonaddress.Address, masterCallID uuid.UUID, previous *transfer.Transfer) (*transfer.Transfer, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                 "blind",
		"transferer_call":      transfererCall,
		"flow":                 flow,
		"transferee_addresses": transfereeAddresses,
	})

	groupcallID := h.utilHandler.UUIDCreate()

	// create transfer
	res, err := h.Create(ctx, transfererCall.CustomerID, transfer.TypeBlind, transfererCall.ID, transfereeAddresses, groupcallID, transfererCall.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not create transfer. err: %v", err)
		return nil, false, errors.Wrap(err, "could not create transfer")
	}
	log.WithField("transfer", res).Debugf("Created transfer. transfer_id: %s", res.ID)

	// hangup the transferer call
	if _, err := h.reqHandler.CallV1CallHangup(ctx, transfererCall.ID); err != nil {
		log.Errorf("Could not hangup the transferer call. err: %v", err)
		return nil, false, errors.Wrap(err, "could not hangup the transferer call")
	}

	// the transferer is leaving: an earlier consultation is over. it is kept until here, so that a transferer who
	// could not be hung up still has it.
	if previous != nil && previous.Type == transfer.TypeAttended {
		h.attendedSupersede(ctx, previous)
	}

	// set confbridge ring
	if errRing := h.reqHandler.CallV1ConfbridgeRing(ctx, transfererCall.ConfbridgeID); errRing != nil {
		log.Errorf("Could not ring the confbridge. err: %v", errRing)
	}

	// create outgoing call to the transferee
	gc, err := h.reqHandler.CallV1GroupcallCreate(
		ctx,
		groupcallID,
		transfererCall.CustomerID,
		flow.ID,
		transfererCall.Source,
		transfereeAddresses,
		masterCallID,
		uuid.Nil,
		cmgroupcall.RingMethodRingAll,
		cmgroupcall.AnswerMethodHangupOthers,
		string(cmcall.AnonymousOptionNo), // a transfer keeps showing the number
		nil,
		0, // dial_timeout: default
	)
	if err != nil {
		log.Errorf("Could not create groupcall. err: %v", err)
		return nil, true, errors.Wrap(err, "could not create groupcall")
	}
	log.WithField("groupcall", gc).Debugf("Created groupcall. groupcall_id: %s", gc.ID)

	return res, true, nil
}
