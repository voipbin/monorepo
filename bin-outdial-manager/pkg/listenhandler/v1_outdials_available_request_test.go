package listenhandler

import (
	"context"
	"testing"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-outdial-manager/models/outdialtarget"
	"monorepo/bin-outdial-manager/pkg/outdialtargethandler"
)

// The request is built by the real requester and handled by the real listener, so
// that both sides agree on where the parameters are.
func Test_v1OutdialsIDAvailableGet_requestOfRequestHandler(t *testing.T) {
	mc := gomock.NewController(t)

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockOutdialTarget := outdialtargethandler.NewMockOutdialTargetHandler(mc)
	h := &listenHandler{
		sockHandler:          mockSock,
		outdialTargetHandler: mockOutdialTarget,
	}
	// NewRequestHandler registers metrics: once per test binary.
	reqHandler := requesthandler.NewRequestHandler(mockSock, "outdial-listen-test")

	outdialID := uuid.FromStringOrNil("c9668112-b36d-11ec-9e02-0f190974012d")
	targetID := uuid.FromStringOrNil("96abf56c-b36e-11ec-a539-d76994cf6863")

	mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
			return h.processRequest(req)
		})
	mockOutdialTarget.EXPECT().GetAvailable(gomock.Any(), outdialID, 1, 2, 3, 4, 5, uint64(7)).
		Return([]*outdialtarget.OutdialTarget{{ID: targetID}}, nil)

	res, err := reqHandler.OutdialV1OutdialtargetGetsAvailable(context.Background(), outdialID, 1, 2, 3, 4, 5, 7)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if len(res) != 1 || res[0].ID != targetID {
		t.Errorf("wrong result: %+v", res)
	}
}
