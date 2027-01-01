package listenhandler

import (
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/pkg/transcribehandler"
)

// the async flag of the request reaches the transcribe handler.
func Test_processV1TranscribesPost_async(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockTranscribe := transcribehandler.NewMockTranscribeHandler(mc)
	h := &listenHandler{transcribeHandler: mockTranscribe}

	mockTranscribe.EXPECT().Start(gomock.Any(), uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, transcribe.ReferenceTypeRecording, uuid.Nil, "en-US", transcribe.DirectionBoth, transcribe.ProviderEmpty, true).Return(&transcribe.Transcribe{}, nil)

	res, err := h.processRequest(&sock.Request{
		URI:    "/v1/transcribes",
		Method: sock.RequestMethodPost,
		Data:   []byte(`{"reference_type":"recording","language":"en-US","direction":"both","async":true}`),
	})
	if err != nil || res.StatusCode != 200 {
		t.Errorf("Wrong match. expect: 200, got: %v and %v", res, err)
	}
}
