package requesthandler

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
)

// only the async method asks transcribe-manager to respond before the transcription completes.
func Test_TranscribeV1TranscribeStart_asyncFlag(t *testing.T) {
	for _, async := range []bool{false, true} {
		mc := gomock.NewController(t)
		mockSock := sockhandler.NewMockSockHandler(mc)
		h := requestHandler{sock: mockSock}

		var sent map[string]any
		mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.transcribe-manager.request", gomock.Any()).DoAndReturn(
			func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
				if err := json.Unmarshal(req.Data, &sent); err != nil {
					return nil, err
				}
				return &sock.Response{StatusCode: 200, DataType: ContentTypeJSON, Data: []byte(`{}`)}, nil
			})

		start := h.TranscribeV1TranscribeStart
		if async {
			start = h.TranscribeV1TranscribeStartAsync
		}
		if _, err := start(context.Background(), uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, tmtranscribe.ReferenceTypeRecording, uuid.Nil, "en-US", tmtranscribe.DirectionBoth, "", 30000); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		if got, _ := sent["async"].(bool); got != async {
			t.Errorf("Wrong match. expect: async %v, got: %v", async, sent)
		}
		mc.Finish()
	}
}
