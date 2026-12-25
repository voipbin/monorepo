package listenhandler

import (
	"errors"
	"reflect"
	"testing"

	"monorepo/bin-common-handler/models/sock"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/pkg/campaignhandler"
)

func Test_processRequest_v1CampaigncallsReconcilePost(t *testing.T) {
	tests := []struct {
		name string

		result campaigncall.ReconcileResult
		err    error

		expectStatus int
		expectData   string
	}{
		{
			name:         "a pass with failed rows returns 200",
			result:       campaigncall.ReconcileResult{Checked: 3, Finished: 1, Skipped: 1, Failed: 1},
			expectStatus: 200,
			expectData:   `{"checked":3,"finished":1,"skipped":1,"failed":1,"stopped":0,"partial":false}`,
		},
		{
			name:         "a list failure is not a success",
			err:          errors.New("db error"),
			expectStatus: 400,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockCampaign := campaignhandler.NewMockCampaignHandler(mc)
			h := &listenHandler{campaignHandler: mockCampaign}

			mockCampaign.EXPECT().ReconcileCampaigncalls(gomock.Any()).Return(tt.result, tt.err)

			res, err := h.processRequest(&sock.Request{
				URI:    "/v1/campaigncalls/reconcile",
				Method: sock.RequestMethodPost,
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if got := string(res.Data); tt.expectData != "" && !reflect.DeepEqual(got, tt.expectData) {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectData, got)
			}
		})
	}
}
