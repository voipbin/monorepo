package listenhandler

import (
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/callhandler"
)

// Test_processV1Calls_typedRefusal checks that both create routes answer the typed refusal of an outgoing call with
// its status and reason, and never with 200 and a null body: POST /v1/calls/<id> calls CreateCallOutgoing directly
// and POST /v1/calls goes through CreateCallsOutgoing.
func Test_processV1Calls_typedRefusal(t *testing.T) {
	tests := []struct {
		name string

		request *sock.Request
		direct  bool

		err          error
		expectStatus int
		expectReason string
	}{
		{
			name: "direct route, no route available",
			request: &sock.Request{
				URI:      "/v1/calls/47a468d4-ed66-11ea-be25-97f0d867d634",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"customer_id": "ff0a0722-7f50-11ec-a839-4be463701c2f", "flow_id": "59518eae-ed66-11ea-85ef-b77bdbc74ccc"}`),
			},
			direct:       true,
			err:          cerrors.FailedPrecondition(commonoutline.ServiceNameCallManager, call.ReasonNoRouteAvailable, "no route"),
			expectStatus: 409,
			expectReason: call.ReasonNoRouteAvailable,
		},
		{
			name: "direct route, destination not whitelisted",
			request: &sock.Request{
				URI:      "/v1/calls/47a468d4-ed66-11ea-be25-97f0d867d634",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"customer_id": "ff0a0722-7f50-11ec-a839-4be463701c2f", "flow_id": "59518eae-ed66-11ea-85ef-b77bdbc74ccc"}`),
			},
			direct:       true,
			err:          cerrors.PermissionDenied(commonoutline.ServiceNameCallManager, call.ReasonDestinationNotWhitelisted, "not allowed"),
			expectStatus: 403,
			expectReason: call.ReasonDestinationNotWhitelisted,
		},
		{
			name: "create route, insufficient balance",
			request: &sock.Request{
				URI:      "/v1/calls",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"customer_id": "ff0a0722-7f50-11ec-a839-4be463701c2f", "flow_id": "59518eae-ed66-11ea-85ef-b77bdbc74ccc", "destinations": [{"type": "tel", "target": "+14155550123"}]}`),
			},
			err:          cerrors.PaymentRequired(commonoutline.ServiceNameCallManager, call.ReasonInsufficientBalance, "not enough"),
			expectStatus: 402,
			expectReason: call.ReasonInsufficientBalance,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockCall := callhandler.NewMockCallHandler(mc)
			h := &listenHandler{sockHandler: mockSock, callHandler: mockCall}

			if tt.direct {
				mockCall.EXPECT().CreateCallOutgoing(gomock.Any(), uuid.FromStringOrNil("47a468d4-ed66-11ea-be25-97f0d867d634"), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), 0).Return(nil, tt.err)
			} else {
				mockCall.EXPECT().CreateCallsOutgoing(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), 0).Return(nil, nil, tt.err)
			}

			res, err := h.processRequest(tt.request)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong status. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if res.DataType != cerrors.DataTypeVoipbinError {
				t.Fatalf("Wrong data type. expect: %s, got: %s", cerrors.DataTypeVoipbinError, res.DataType)
			}

			ve := cerrors.FromResponse(res)
			if ve == nil || ve.Reason != tt.expectReason {
				t.Errorf("Wrong reason. expect: %s, got: %v", tt.expectReason, ve)
			}
		})
	}
}
