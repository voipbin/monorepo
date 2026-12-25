package listenhandler

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-conference-manager/models/conference"
	"monorepo/bin-conference-manager/pkg/conferencehandler"
)

// Test_processV1ConferencesIDDelete_publisher verifies that the delayed delete
// of conference-manager passes the timeout check and any other delete acts at once.
func Test_processV1ConferencesIDDelete_publisher(t *testing.T) {
	id := uuid.FromStringOrNil("7e000000-0000-0000-0000-000000000001")
	deadline := time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC)

	tests := []struct {
		name      string
		publisher commonoutline.ServiceName
		body      []byte

		wantTimeout  bool
		wantDeadline *time.Time
	}{
		{"delayed request", commonoutline.ServiceNameConferenceManager, []byte(`{"tm_timeout":"2026-01-01T00:00:00.123456Z"}`), true, &deadline},
		{"delayed request of an older instance", commonoutline.ServiceNameConferenceManager, nil, true, nil},
		{"user delete", commonoutline.ServiceNameAPIManager, nil, false, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockConference := conferencehandler.NewMockConferenceHandler(mc)
			h := &listenHandler{conferenceHandler: mockConference}

			res := &conference.Conference{}
			if tt.wantTimeout {
				mockConference.EXPECT().TimeoutDelete(gomock.Any(), id, tt.wantDeadline).Return(res, nil)
			} else {
				mockConference.EXPECT().Delete(gomock.Any(), id).Return(res, nil)
			}

			m := &sock.Request{URI: "/v1/conferences/" + id.String(), Method: sock.RequestMethodDelete, Publisher: string(tt.publisher), Data: tt.body}
			got, err := h.processRequest(m)
			if err != nil || got.StatusCode != 200 || !json.Valid(got.Data) {
				t.Errorf("processRequest() = %v, %v", got, err)
			}
		})
	}
}
