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

// AttendedTransfer transfer the call in the attended mode.
func (h *transferHandler) AttendedTransfer(ctx context.Context, transfererCall *cmcall.Call, flow *fmflow.Flow, transfereeAddresses []commonaddress.Address) (*transfer.Transfer, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                 "transferAttended",
		"transferer_call":      transfererCall,
		"flow":                 flow,
		"transferee_addresses": transfereeAddresses,
	})

	previous := h.previousTransfer(ctx, transfererCall.ID)

	// preparation
	cb, errInit := h.attendedBlock(ctx, transfererCall)
	if errInit != nil {
		log.Errorf("Failed to transfer preparation. err: %v", errInit)
		return nil, errors.Wrap(errInit, "failed to transfer preparation")
	}
	masterCallID := h.transfereeMasterCallID(ctx, cb, transfererCall)

	h.markSet(ctx, transfererCall.ID, cmcall.TransferMark{Type: cmcall.TransferTypeAttended, ConfbridgeID: transfererCall.ConfbridgeID, FlowID: flow.ID})

	// execute
	res, err := h.attendedExecute(ctx, transfererCall, flow, transfereeAddresses, masterCallID)
	if err != nil {
		log.Errorf("Failed to attended transfer. err: %v", err)
		h.recordRestore(ctx, previous)
		h.markRestore(ctx, transfererCall)
		_ = h.attendedUnblock(ctx, transfererCall.ConfbridgeID, transfererCall.ID)
		return nil, errors.Wrap(err, "failed to attended transfer")
	}

	return res, nil
}

// attendedBlock handles preparation for attended transfer
func (h *transferHandler) attendedBlock(ctx context.Context, transfererCall *cmcall.Call) (*cmconfbridge.Confbridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "attendedBlock",
		"transferer_call": transfererCall,
	})

	// get confbridge info
	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, transfererCall.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not get confbridge info. err: %v", err)
		return nil, errors.Wrap(err, "could not get confbridge")
	}

	// put call on moh and mute
	for _, callID := range cb.ChannelCallIDs {
		if callID == transfererCall.ID {
			continue
		}

		// note: put the other calls to the moh and mute on the direction in is important here
		// because moh doesn't put the call's incoming stream, it allows talking to the bridge the moh call.
		// so we have to put the call to the mute on direction in as well.

		// moh
		if errMOH := h.reqHandler.CallV1CallMusicOnHoldOn(ctx, callID); errMOH != nil {
			// could not put the call on moh but we don't return the error here
			log.Errorf("Could not put the call on moh. err: %v", errMOH)
		}

		// mute
		if errMute := h.reqHandler.CallV1CallMuteOn(ctx, callID, cmcall.MuteDirectionIn); errMute != nil {
			// could not put the call on mute direction in but we don't return the error here
			log.Errorf("Could not put the call on mute direction in. err: %v", errMute)
		}
	}

	return cb, nil
}

// attendedUnblock handles terminates the failed attended transfer
func (h *transferHandler) attendedUnblock(ctx context.Context, confbridgeID uuid.UUID, transfererCallID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":               "attendedUnblock",
		"confbridge_id":      confbridgeID,
		"transferer_call_id": transfererCallID,
	})

	// get confbridge info
	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, confbridgeID)
	if err != nil {
		log.Errorf("Could not get confbridge info. err: %v", err)
		return errors.Wrap(err, "could not get confbridge")
	}

	// put call on moh and mute
	for _, callID := range cb.ChannelCallIDs {
		if callID == transfererCallID {
			continue
		}

		// moh
		if errMOH := h.reqHandler.CallV1CallMusicOnHoldOff(ctx, callID); errMOH != nil {
			// could not put the call on moh but we don't return the error here
			log.Errorf("Could not put the call on moh. err: %v", errMOH)
		}

		// mute
		if errMute := h.reqHandler.CallV1CallMuteOff(ctx, callID, cmcall.MuteDirectionIn); errMute != nil {
			// could not put the call on mute direction in but we don't return the error here
			log.Errorf("Could not put the call on mute direction in. err: %v", errMute)
		}
	}

	return nil
}

// attendedExecute starts attendedExecute transfer
//
// The record is written before the groupcall exists, so that every event of the transfer finds it.
func (h *transferHandler) attendedExecute(ctx context.Context, transfererCall *cmcall.Call, flow *fmflow.Flow, transfereeAddresses []commonaddress.Address, masterCallID uuid.UUID) (*transfer.Transfer, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                 "attendedExecute",
		"transferer_call":      transfererCall,
		"flow":                 flow,
		"transferee_addresses": transfereeAddresses,
	})

	groupcallID := h.utilHandler.UUIDCreate()

	// create transfer
	tr, err := h.Create(ctx, transfererCall.CustomerID, transfer.TypeAttended, transfererCall.ID, transfereeAddresses, groupcallID, transfererCall.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not create transfer. err: %v", err)
		return nil, errors.Wrap(err, "could not create transfer")
	}
	log.WithField("transfer", tr).Debugf("Created transfer. transfer_id: %s", tr.ID)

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
		return nil, errors.Wrap(err, "could not create groupcall")
	}
	log.WithField("groupcall", gc).Debugf("Created groupcall. groupcall_id: %s", gc.ID)

	return tr, nil
}
