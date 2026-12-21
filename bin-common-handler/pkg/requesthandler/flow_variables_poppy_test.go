package requesthandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

func Test_FlowV1VariableSetPoppyVariables(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{sock: mockSock}

	variableID := uuid.FromStringOrNil("4d3c129c-cd07-11ec-bd2f-2fcee708f983")
	expectRequest := &sock.Request{
		URI:      "/v1/variables/4d3c129c-cd07-11ec-bd2f-2fcee708f983/poppy_variables",
		Method:   sock.RequestMethodPost,
		DataType: ContentTypeJSON,
		Data:     []byte(`{"variables":{"voipbin.poppy.decision":"allow"}}`),
	}
	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.flow-manager.request", expectRequest).
		Return(&sock.Response{StatusCode: 200, DataType: "application/json"}, nil)

	if err := reqHandler.FlowV1VariableSetPoppyVariables(context.Background(), variableID, map[string]string{"voipbin.poppy.decision": "allow"}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_FlowV1VariableSetPoppyVariables_rejected(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{sock: mockSock}

	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.flow-manager.request", gomock.Any()).
		Return(&sock.Response{StatusCode: 400}, nil)

	err := reqHandler.FlowV1VariableSetPoppyVariables(context.Background(), uuid.FromStringOrNil("4d3c129c-cd07-11ec-bd2f-2fcee708f983"), map[string]string{"x": "1"})
	if err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}
