package subscribehandler

import (
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-queue-manager/pkg/queuecallhandler"
)

func Test_processEvent_groupcallHangup(t *testing.T) {
	id := uuid.FromStringOrNil("2c1a7e30-0000-4000-8000-000000000001")

	tests := []struct {
		name string
		data []byte

		expectCall bool
	}{
		{name: "normal", data: []byte(`{"id":"2c1a7e30-0000-4000-8000-000000000001"}`), expectCall: true},
		{name: "broken data", data: []byte(`{`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockQueuecall := queuecallhandler.NewMockQueuecallHandler(mc)
			h := &subscribeHandler{queuecallHandler: mockQueuecall}

			if tt.expectCall {
				mockQueuecall.EXPECT().EventCallGroupcallHangup(gomock.Any(), id)
			}

			h.processEvent(&sock.Event{
				Publisher: string(commonoutline.ServiceNameCallManager),
				Type:      string(cmgroupcall.EventTypeGroupcallHangup),
				DataType:  "application/json",
				Data:      tt.data,
			})
		})
	}
}
