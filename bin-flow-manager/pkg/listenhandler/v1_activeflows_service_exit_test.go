package listenhandler

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-flow-manager/pkg/activeflowhandler"
)

func Test_v1ActiveflowsIDServiceExitPost(t *testing.T) {
	activeflowID := uuid.FromStringOrNil("3f0c1c10-0000-4000-8000-000000000001")
	serviceID := uuid.FromStringOrNil("3f0c1c10-0000-4000-8000-000000000002")
	uri := "/v1/activeflows/3f0c1c10-0000-4000-8000-000000000001/service_exit"
	data := []byte(`{"service_id":"3f0c1c10-0000-4000-8000-000000000002"}`)

	tests := []struct {
		name string
		data []byte

		expectCall bool
		exited     bool
		err        error

		expectStatus int
		expectData   string
	}{
		{name: "exited", data: data, expectCall: true, exited: true, expectStatus: 200, expectData: `{"exited":true}`},
		{name: "pending", data: data, expectCall: true, expectStatus: 200, expectData: `{"exited":false}`},
		{name: "handler failure", data: data, expectCall: true, err: errors.New("boom"), expectStatus: 400},
		{name: "broken data", data: []byte(`{`), expectStatus: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockActiveflow := activeflowhandler.NewMockActiveflowHandler(mc)
			h := &listenHandler{activeflowHandler: mockActiveflow}

			if tt.expectCall {
				mockActiveflow.EXPECT().ServiceExit(gomock.Any(), activeflowID, serviceID).Return(tt.exited, tt.err)
			}

			res, err := h.processRequest(&sock.Request{
				URI:      uri,
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     tt.data,
			})
			if err != nil {
				t.Fatalf("Wrong match. err: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if tt.expectData != "" && !reflect.DeepEqual(string(res.Data), tt.expectData) {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectData, res.Data)
			}
		})
	}
}
