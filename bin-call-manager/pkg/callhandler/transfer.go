package callhandler

import (
	"context"
	"maps"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/confbridge"
)

// TransferMarkSet records the call as the transferer of a confbridge. A mark of the type call.TransferTypeNone removes
// the record. The latest mark wins.
func (h *callHandler) TransferMarkSet(ctx context.Context, id uuid.UUID, mark call.TransferMark) (*call.Call, error) {
	// the data is written as a whole, so it is read from the database.
	c, err := h.db.CallGetFromDB(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the call. call_id: %s", id)
	}

	data := map[call.DataType]string{}
	maps.Copy(data, c.Data)
	if mark.Type == call.TransferTypeNone {
		delete(data, call.DataTypeTransferType)
		delete(data, call.DataTypeTransferConfbridgeID)
		delete(data, call.DataTypeTransferFlowID)
	} else {
		data[call.DataTypeTransferType] = string(mark.Type)
		data[call.DataTypeTransferConfbridgeID] = mark.ConfbridgeID.String()
		data[call.DataTypeTransferFlowID] = mark.FlowID.String()
	}

	res, err := h.UpdateData(ctx, id, data)
	if err != nil {
		return nil, errors.Wrapf(err, "could not set the transfer mark. call_id: %s", id)
	}

	return res, nil
}

// transferKeepCallIDs returns the chained calls of an ending call which must not be hung up with it, because the call
// has handed them over by a transfer.
//
// The call has to be the transferer of a connect confbridge (the transfer mark). A blind transfer keeps the answered
// calls of that confbridge. An attended transfer keeps them only when a leg of the transfer target is answered in the
// confbridge at this moment. Everything is read from the database, so the decision does not depend on the events.
//
// It returns nil, which hangs up every chained call, when there is no mark or when a read fails.
func (h *callHandler) transferKeepCallIDs(ctx context.Context, c *call.Call) map[uuid.UUID]bool {
	log := logrus.WithFields(logrus.Fields{
		"func":    "transferKeepCallIDs",
		"call_id": c.ID,
	})

	// the cached call can be older than the mark.
	cur, err := h.db.CallGetFromDB(ctx, c.ID)
	if err != nil {
		log.Errorf("Could not get the call. err: %v", err)
		return nil
	}

	mark := cur.TransferMark()
	if mark == nil {
		return nil
	}

	cb, err := h.db.ConfbridgeGetFromDB(ctx, mark.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not get the confbridge of the transfer. confbridge_id: %s, err: %v", mark.ConfbridgeID, err)
		return nil
	}
	// only a connect confbridge ends by itself when one party is left.
	if cb.Type != confbridge.TypeConnect {
		return nil
	}

	res := map[uuid.UUID]bool{}
	targetJoined := false
	for _, callID := range cb.ChannelCallIDs {
		if callID == c.ID {
			continue
		}

		p, err := h.db.CallGetFromDB(ctx, callID)
		if err != nil {
			log.Errorf("Could not get the participant call. participant_call_id: %s, err: %v", callID, err)
			return nil
		}
		if p.Status != call.StatusProgressing {
			continue
		}

		res[p.ID] = true
		if p.FlowID == mark.FlowID {
			targetJoined = true
		}
	}

	if mark.Type == call.TransferTypeAttended && !targetJoined {
		return nil
	}
	log.Infof("The call has transferred its party. Keeping the calls of the confbridge. confbridge_id: %s, transfer_type: %s", mark.ConfbridgeID, mark.Type)

	return res
}
