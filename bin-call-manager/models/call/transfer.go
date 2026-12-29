package call

import "github.com/gofrs/uuid"

// TransferType is the type of a transfer which a call started as the transferer.
type TransferType string

// list of TransferType
const (
	TransferTypeNone     TransferType = ""         // no transfer. it removes the mark.
	TransferTypeBlind    TransferType = "blind"    // the transferer leaves at once
	TransferTypeAttended TransferType = "attended" // the transferer consults the target first
)

// TransferMark tells that the call is the transferer of a confbridge. It is kept in the call's data and read when the
// call ends, to decide which chained calls stay in the confbridge (see pkg/callhandler). It is internal and is not part
// of the webhook message.
type TransferMark struct {
	Type         TransferType
	ConfbridgeID uuid.UUID // the confbridge of the transfer
	FlowID       uuid.UUID // the flow of the transfer. every leg of the transfer target runs it.
}

// TransferMark returns the transfer mark of the call. It returns nil when the call has no complete mark.
func (h *Call) TransferMark() *TransferMark {
	res := &TransferMark{
		Type:         TransferType(h.Data[DataTypeTransferType]),
		ConfbridgeID: uuid.FromStringOrNil(h.Data[DataTypeTransferConfbridgeID]),
		FlowID:       uuid.FromStringOrNil(h.Data[DataTypeTransferFlowID]),
	}
	if res.Type != TransferTypeBlind && res.Type != TransferTypeAttended {
		return nil
	}
	if res.ConfbridgeID == uuid.Nil || res.FlowID == uuid.Nil {
		return nil
	}

	return res
}
