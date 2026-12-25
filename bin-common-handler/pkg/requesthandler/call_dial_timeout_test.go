package requesthandler

import (
	"context"
	"encoding/json"
	"testing"

	address "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// Test_CallV1_dialTimeout: every create RPC puts the dial_timeout on the wire.
func Test_CallV1_dialTimeout(t *testing.T) {
	tests := []struct {
		name string
		send func(ctx context.Context, r *requestHandler)
	}{
		{"calls create", func(ctx context.Context, r *requestHandler) {
			_, _, _ = r.CallV1CallsCreate(ctx, uuid.Nil, uuid.Nil, uuid.Nil, &address.Address{}, nil, false, false, "", nil, nil, 30500)
		}},
		{"call create with id", func(ctx context.Context, r *requestHandler) {
			_, _ = r.CallV1CallCreateWithID(ctx, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, &address.Address{}, &address.Address{}, uuid.Nil, false, false, "", nil, nil, 30500)
		}},
		{"groupcall create", func(ctx context.Context, r *requestHandler) {
			_, _ = r.CallV1GroupcallCreate(ctx, uuid.Nil, uuid.Nil, uuid.Nil, address.Address{}, nil, uuid.Nil, uuid.Nil, cmgroupcall.RingMethodRingAll, cmgroupcall.AnswerMethodHangupOthers, "", nil, 30500)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			r := &requestHandler{sock: mockSock}

			mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
					var body struct {
						DialTimeout int `json:"dial_timeout"`
					}
					if err := json.Unmarshal(req.Data, &body); err != nil || body.DialTimeout != 30500 {
						t.Errorf("Wrong request. err: %v, data: %s", err, req.Data)
					}
					return &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{}`)}, nil
				})

			tt.send(context.Background(), r)
		})
	}
}
