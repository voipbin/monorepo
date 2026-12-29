package call

import (
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
)

func Test_TransferMark(t *testing.T) {
	confbridgeID := uuid.FromStringOrNil("e0000000-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("f0000000-0000-0000-0000-000000000001")

	data := func(transferType, confbridge, flow string) map[DataType]string {
		return map[DataType]string{
			DataTypeTransferType:         transferType,
			DataTypeTransferConfbridgeID: confbridge,
			DataTypeTransferFlowID:       flow,
		}
	}

	tests := []struct {
		name string
		data map[DataType]string

		expect *TransferMark
	}{
		{name: "no data"},
		{name: "blind", data: data("blind", confbridgeID.String(), flowID.String()), expect: &TransferMark{Type: TransferTypeBlind, ConfbridgeID: confbridgeID, FlowID: flowID}},
		{name: "attended", data: data("attended", confbridgeID.String(), flowID.String()), expect: &TransferMark{Type: TransferTypeAttended, ConfbridgeID: confbridgeID, FlowID: flowID}},
		{name: "unknown type", data: data("other", confbridgeID.String(), flowID.String())},
		{name: "no confbridge id", data: data("blind", "", flowID.String())},
		{name: "broken flow id", data: data("blind", confbridgeID.String(), "x")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Call{Data: tt.data}
			if res := c.TransferMark(); !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}
