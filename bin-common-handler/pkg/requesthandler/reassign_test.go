package requesthandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

func Test_CallV1CallActionNextIfNotAt(t *testing.T) {
	callID := uuid.FromStringOrNil("8b7a3c10-0000-4000-8000-000000000001")
	targetID := uuid.FromStringOrNil("8b7a3c10-0000-4000-8000-000000000002")
	expectRequest := &sock.Request{
		URI:      "/v1/calls/8b7a3c10-0000-4000-8000-000000000001/action-next",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(`{"force":true,"target_action_id":"8b7a3c10-0000-4000-8000-000000000002"}`),
	}

	tests := []struct {
		name     string
		response *sock.Response
		err      error

		expectErr bool
	}{
		{name: "normal", response: &sock.Response{StatusCode: 200, DataType: "application/json"}},
		{name: "publish error", err: errors.New("boom"), expectErr: true},
		{name: "error response", response: &sock.Response{StatusCode: 500}, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			h := requestHandler{sock: mockSock}
			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", expectRequest).Return(tt.response, tt.err)

			if err := h.CallV1CallActionNextIfNotAt(context.Background(), callID, targetID); (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expectErr: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_FlowV1ActiveflowServiceExit(t *testing.T) {
	activeflowID := uuid.FromStringOrNil("8b7a3c10-0000-4000-8000-000000000003")
	serviceID := uuid.FromStringOrNil("8b7a3c10-0000-4000-8000-000000000004")
	expectRequest := &sock.Request{
		URI:      "/v1/activeflows/8b7a3c10-0000-4000-8000-000000000003/service_exit",
		Method:   sock.RequestMethodPost,
		DataType: ContentTypeJSON,
		Data:     []byte(`{"service_id":"8b7a3c10-0000-4000-8000-000000000004"}`),
	}

	tests := []struct {
		name     string
		response *sock.Response
		err      error

		expectRes bool
		expectErr bool
	}{
		{name: "exited", response: &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"exited":true}`)}, expectRes: true},
		{name: "pending", response: &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"exited":false}`)}},
		{name: "publish error", err: errors.New("boom"), expectErr: true},
		{name: "not supported yet", response: &sock.Response{StatusCode: 404}, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			h := requestHandler{sock: mockSock}
			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.flow-manager.request", expectRequest).Return(tt.response, tt.err)

			res, err := h.FlowV1ActiveflowServiceExit(context.Background(), activeflowID, serviceID)
			if (err != nil) != tt.expectErr || res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v/%v, got: %v/%v", tt.expectRes, tt.expectErr, res, err)
			}
		})
	}
}
