package requesthandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	fmverification "monorepo/bin-flow-manager/models/verification"
)

func Test_FlowV1Verification(t *testing.T) {
	customerID := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	id := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")

	tests := []struct {
		uri  string
		data string
		call func(h *requestHandler) (any, error)
	}{
		{
			"/v1/verifications/start",
			`{"customer_id":"11111111-1111-4111-8111-111111111111","reference_type":"call","reference_id":"33333333-3333-4333-8333-333333333333","activeflow_id":"33333333-3333-4333-8333-333333333333","method":"sms"}`,
			func(h *requestHandler) (any, error) {
				return h.FlowV1VerificationStart(context.Background(), customerID, fmverification.ReferenceTypeCall, id, id, fmverification.MethodSMS)
			},
		},
		{
			"/v1/verifications/input",
			`{"customer_id":"11111111-1111-4111-8111-111111111111","conversation_id":"33333333-3333-4333-8333-333333333333","activeflow_id":"33333333-3333-4333-8333-333333333333"}`,
			func(h *requestHandler) (any, error) {
				return h.FlowV1VerificationInput(context.Background(), customerID, id, id)
			},
		},
		{
			"/v1/verifications/digit",
			`{"customer_id":"11111111-1111-4111-8111-111111111111","call_id":"33333333-3333-4333-8333-333333333333","digit":"1","tm_pressed":null}`,
			func(h *requestHandler) (any, error) {
				return h.FlowV1VerificationDigit(context.Background(), customerID, id, "1", nil)
			},
		},
		{
			"/v1/verifications/status",
			`{"customer_id":"11111111-1111-4111-8111-111111111111","reference_type":"call","reference_id":"33333333-3333-4333-8333-333333333333"}`,
			func(h *requestHandler) (any, error) {
				return h.FlowV1VerificationStatusGet(context.Background(), customerID, fmverification.ReferenceTypeCall, id)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockSock := sockhandler.NewMockSockHandler(mc)
			h := &requestHandler{sock: mockSock}

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.flow-manager.request", &sock.Request{
				URI:      tt.uri,
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(tt.data),
			}).Return(&sock.Response{StatusCode: 200, DataType: ContentTypeJSON, Data: []byte(`{}`)}, nil)
			if res, err := tt.call(h); err != nil || res == nil {
				t.Errorf("result: %v, %v", res, err)
			}

			mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).Return(&sock.Response{StatusCode: 500}, nil)
			if _, err := tt.call(h); err == nil {
				t.Errorf("expected an error")
			}
		})
	}
}
