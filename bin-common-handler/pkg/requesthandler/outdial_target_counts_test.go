package requesthandler

import (
	"context"
	"reflect"
	"testing"
	"time"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	omoutdial "monorepo/bin-outdial-manager/models/outdial"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_OutdialV1OutdialTargetCounts(t *testing.T) {
	id := uuid.FromStringOrNil("0b8a3c0e-6c8e-4a53-9a55-3b6d2b0e9f11")

	tests := []struct {
		name     string
		response *sock.Response

		expectRes map[uuid.UUID]*omoutdial.TargetCounts
		expectErr bool
	}{
		{
			"normal",
			&sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"0b8a3c0e-6c8e-4a53-9a55-3b6d2b0e9f11":{"total":3,"idle":1,"progressing":1,"done":1}}`)},
			map[uuid.UUID]*omoutdial.TargetCounts{id: {Total: 3, Idle: 1, Progressing: 1, Done: 1}},
			false,
		},
		{"route not found", &sock.Response{StatusCode: 404}, nil, true},
		{"unavailable", &sock.Response{StatusCode: 503}, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{sock: mockSock}

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.outdial-manager.request", &sock.Request{
				URI:      "/v1/outdials/target_counts",
				Method:   sock.RequestMethodGet,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"outdial_ids":["0b8a3c0e-6c8e-4a53-9a55-3b6d2b0e9f11"]}`),
			}).Return(tt.response, nil)

			res, err := reqHandler.OutdialV1OutdialTargetCounts(context.Background(), []uuid.UUID{id})
			if (err != nil) != tt.expectErr {
				t.Fatalf("wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("wrong result. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_OutdialV1OutdialTargetCounts_sendError(t *testing.T) {
	mc := gomock.NewController(t)
	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{sock: mockSock}

	mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, context.DeadlineExceeded)

	res, err := reqHandler.OutdialV1OutdialTargetCounts(context.Background(), []uuid.UUID{uuid.Nil})
	if err == nil || res != nil {
		t.Errorf("expected an error. res: %v, err: %v", res, err)
	}
}

// outdial-manager answers after 2 seconds at the latest, so the request has to wait longer than that.
func Test_OutdialV1OutdialTargetCounts_timeout(t *testing.T) {
	mc := gomock.NewController(t)
	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{sock: mockSock}

	mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ string, _ *sock.Request) (*sock.Response, error) {
			deadline, ok := ctx.Deadline()
			if left := time.Until(deadline); !ok || left <= 2*time.Second || left > 3*time.Second {
				t.Errorf("wrong timeout. deadline: %v, left: %v", ok, left)
			}
			return &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{}`)}, nil
		})

	if _, err := reqHandler.OutdialV1OutdialTargetCounts(context.Background(), []uuid.UUID{uuid.Nil}); err != nil {
		t.Errorf("expected no error. err: %v", err)
	}
}
