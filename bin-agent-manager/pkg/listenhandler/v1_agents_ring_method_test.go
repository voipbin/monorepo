package listenhandler

import (
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-agent-manager/pkg/agenthandler"
)

// Test_processV1AgentsIDPut_ringMethodReason verifies that a rejected ring
// method answers 400 with its reason.
func Test_processV1AgentsIDPut_ringMethodReason(t *testing.T) {
	id := uuid.FromStringOrNil("8b000000-0000-0000-0000-000000000001")

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockAgent := agenthandler.NewMockAgentHandler(mc)
	h := &listenHandler{agentHandler: mockAgent}

	mockAgent.EXPECT().UpdateBasicInfo(gomock.Any(), id, gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, cerrors.InvalidArgument(commonoutline.ServiceNameAgentManager, "INVALID_RING_METHOD", "unsupported ring_method"))

	res, err := h.processRequest(&sock.Request{URI: "/v1/agents/" + id.String(), Method: sock.RequestMethodPut, Data: []byte(`{"ring_method":"x"}`)})
	if err != nil {
		t.Fatalf("processRequest() error = %v", err)
	}
	if res.StatusCode != 400 || !strings.Contains(string(res.Data), "INVALID_RING_METHOD") {
		t.Errorf("response = %d %s", res.StatusCode, res.Data)
	}
}
