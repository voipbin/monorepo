package listenhandler

import (
	"context"
	"errors"
	"testing"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/callhandler"
)

func Test_processV1CallsIDTransferPut_brokenBody(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// the call handler gets no request.
	h := &listenHandler{callHandler: callhandler.NewMockCallHandler(mc)}
	res, err := h.processV1CallsIDTransferPut(context.Background(), &sock.Request{
		URI:  "/v1/calls/638769c2-620d-11eb-bd1f-6b576e26b4e6/transfer",
		Data: []byte(`{`),
	})
	if err == nil || res != nil {
		t.Errorf("Wrong match. expect: error, got: %v, %v", res, err)
	}
}

func Test_processV1CallsIDTransferPut(t *testing.T) {
	callID := uuid.FromStringOrNil("638769c2-620d-11eb-bd1f-6b576e26b4e6")
	confbridgeID := uuid.FromStringOrNil("68e9edd8-3609-11ec-ad76-b72fa8f57f23")
	flowID := uuid.FromStringOrNil("f0000000-0000-0000-0000-000000000001")

	tests := []struct {
		name string
		data string
		err  error

		expectMark   call.TransferMark
		expectStatus int
	}{
		{
			name:         "set",
			data:         `{"type":"attended","confbridge_id":"68e9edd8-3609-11ec-ad76-b72fa8f57f23","flow_id":"f0000000-0000-0000-0000-000000000001"}`,
			expectMark:   call.TransferMark{Type: call.TransferTypeAttended, ConfbridgeID: confbridgeID, FlowID: flowID},
			expectStatus: 200,
		},
		{name: "remove", data: `{}`, expectStatus: 200},
		{name: "failure", data: `{}`, err: errors.New("boom"), expectStatus: 500},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCall := callhandler.NewMockCallHandler(mc)
			h := &listenHandler{callHandler: mockCall}
			mockCall.EXPECT().TransferMarkSet(gomock.Any(), callID, tt.expectMark).Return(&call.Call{}, tt.err)

			res, err := h.processRequest(&sock.Request{
				URI:    "/v1/calls/638769c2-620d-11eb-bd1f-6b576e26b4e6/transfer",
				Method: sock.RequestMethodPut,
				Data:   []byte(tt.data),
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
		})
	}
}
