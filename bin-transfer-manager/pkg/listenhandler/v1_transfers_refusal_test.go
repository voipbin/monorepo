package listenhandler

import (
	"context"
	"errors"
	"testing"

	"monorepo/bin-common-handler/models/sock"

	pkgerrors "github.com/pkg/errors"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-transfer-manager/pkg/transferhandler"
)

func Test_processV1TransfersPost_errorStatus(t *testing.T) {
	tests := []struct {
		name string
		err  error

		expectStatus int
	}{
		{name: "no party to transfer", err: pkgerrors.Wrap(transferhandler.ErrNoParty, "could not execute"), expectStatus: 409},
		{name: "any other failure", err: errors.New("failure"), expectStatus: 500},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockTransfer := transferhandler.NewMockTransferHandler(mc)
			h := &listenHandler{transferHandler: mockTransfer}
			ctx := context.Background()

			mockTransfer.EXPECT().ServiceStart(ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, tt.err)

			res, err := h.processV1TransfersPost(ctx, &sock.Request{URI: "/v1/transfers", Method: sock.RequestMethodPost, Data: []byte(`{}`)})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
		})
	}
}
