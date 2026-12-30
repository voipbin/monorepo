package listenhandler

import (
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/pkg/speakinghandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// /end is the stop served from the shared queue.
func Test_v1SpeakingsIDEndPost(t *testing.T) {
	mc := gomock.NewController(t)
	mockSpeaking := speakinghandler.NewMockSpeakingHandler(mc)
	id := uuid.Must(uuid.NewV4())
	mockSpeaking.EXPECT().Stop(gomock.Any(), id).Return(&speaking.Speaking{Identity: commonidentity.Identity{ID: id}}, nil)

	h := &listenHandler{speakingHandler: mockSpeaking}
	res, err := h.processRequest(&sock.Request{URI: "/v1/speakings/" + id.String() + "/end", Method: sock.RequestMethodPost})
	if err != nil || res.StatusCode != 200 {
		t.Errorf("Wrong result. res: %v, err: %v", res, err)
	}
}
