package subscribehandler

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/pkg/campaigncallhandler"
	"monorepo/bin-campaign-manager/pkg/campaignhandler"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
)

func Test_processEventFMActiveflowDeleted(t *testing.T) {

	tests := []struct {
		name  string
		event *sock.Event

		callID uuid.UUID

		responseCampaigncall *campaigncall.Campaigncall
	}{
		{
			"normal",
			&sock.Event{
				Publisher: "flow-manager",
				Type:      "activeflow_deleted",
				DataType:  "application/json",
				Data:      []byte(`{"id":"1f2da650-c473-11ec-871d-fbc80a740724"}`),
			},

			uuid.FromStringOrNil("1f2da650-c473-11ec-871d-fbc80a740724"),

			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("e6cca6a4-c46c-11ec-8175-3fd04df5a0dc"),
				},
				CampaignID:    uuid.FromStringOrNil("f4f81330-c46c-11ec-845b-634ec638de76"),
				ReferenceType: campaigncall.ReferenceTypeFlow,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCampaign := campaignhandler.NewMockCampaignHandler(mc)
			mockCampaigncall := campaigncallhandler.NewMockCampaigncallHandler(mc)
			h := subscribeHandler{
				campaignHandler:     mockCampaign,
				campaigncallHandler: mockCampaigncall,
			}

			mockCampaigncall.EXPECT().GetByActiveflowID(gomock.Any(), tt.callID).Return(tt.responseCampaigncall, nil)
			mockCampaigncall.EXPECT().EventHandleActiveflowDeleted(gomock.Any(), tt.responseCampaigncall).Return(nil)
			mockCampaign.EXPECT().EventHandleActiveflowFinished(gomock.Any(), tt.responseCampaigncall.CampaignID).Return(nil)

			h.processEvent(tt.event)
		})
	}
}

// Test_processEvent_ActiveflowUpdatedEnded checks that an ended campaign activeflow looks up its campaigncall.
func Test_processEvent_ActiveflowUpdatedEnded(t *testing.T) {
	mc := gomock.NewController(t)

	mockCampaign := campaignhandler.NewMockCampaignHandler(mc)
	mockCampaigncall := campaigncallhandler.NewMockCampaigncallHandler(mc)
	h := subscribeHandler{
		campaignHandler:     mockCampaign,
		campaigncallHandler: mockCampaigncall,
	}

	activeflowID := uuid.FromStringOrNil("1f2da650-c473-11ec-871d-fbc80a740724")
	mockCampaigncall.EXPECT().GetByActiveflowID(gomock.Any(), activeflowID).Return(nil, dbhandler.ErrNotFound)

	h.processEvent(&sock.Event{
		Publisher: "flow-manager",
		Type:      "activeflow_updated",
		DataType:  "application/json",
		Data:      []byte(`{"id":"1f2da650-c473-11ec-871d-fbc80a740724","status":"ended","reference_type":"campaign"}`),
	})
}

func Test_processEventFMActiveflowUpdated(t *testing.T) {
	activeflowID := uuid.FromStringOrNil("5e000002-0000-4000-8000-000000000001")
	campaignID := uuid.FromStringOrNil("5e000002-0000-4000-8000-000000000002")

	data := func(status, referenceType string, executeCount int) []byte {
		return fmt.Appendf(nil, `{"id":"%s","status":"%s","reference_type":"%s","execute_count":%d}`, activeflowID, status, referenceType, executeCount)
	}
	newCC := func(refType campaigncall.ReferenceType, status campaigncall.Status) *campaigncall.Campaigncall {
		return &campaigncall.Campaigncall{
			Identity:      commonidentity.Identity{ID: uuid.FromStringOrNil("5e000002-0000-4000-8000-000000000003")},
			CampaignID:    campaignID,
			ReferenceType: refType,
			Status:        status,
		}
	}
	// the strict mocks fail the test on any call which is not expected here.
	finished := func(cc *campaigncall.Campaigncall, executed bool, finishErr error) func(*campaignhandler.MockCampaignHandler, *campaigncallhandler.MockCampaigncallHandler) {
		return func(mockCampaign *campaignhandler.MockCampaignHandler, mockCampaigncall *campaigncallhandler.MockCampaigncallHandler) {
			gomock.InOrder(
				mockCampaigncall.EXPECT().GetByActiveflowID(gomock.Any(), activeflowID).Return(cc, nil),
				mockCampaigncall.EXPECT().EventHandleActiveflowEnded(gomock.Any(), cc, executed).Return(finishErr),
				mockCampaign.EXPECT().EventHandleActiveflowFinished(gomock.Any(), campaignID).Return(nil),
			)
		}
	}
	dropped := func(*campaignhandler.MockCampaignHandler, *campaigncallhandler.MockCampaigncallHandler) {}

	flowCC := newCC(campaigncall.ReferenceTypeFlow, campaigncall.StatusProgressing)
	doneCC := newCC(campaigncall.ReferenceTypeFlow, campaigncall.StatusDone)

	tests := []struct {
		name  string
		data  []byte
		setup func(*campaignhandler.MockCampaignHandler, *campaigncallhandler.MockCampaigncallHandler)

		expectErr bool
	}{
		{name: "running activeflow is dropped", data: data("running", "campaign", 1), setup: dropped},
		{name: "activeflow of a call is dropped", data: data("ended", "call", 1), setup: dropped},
		{name: "activeflow without a reference type is dropped", data: data("ended", "", 1), setup: dropped},
		{name: "malformed data is an error", data: []byte(`{"broken`), setup: dropped, expectErr: true},
		{name: "ended campaign activeflow finishes the campaigncall", data: data("ended", "campaign", 2), setup: finished(flowCC, true, nil)},
		{name: "activeflow which ran no action", data: data("ended", "campaign", 0), setup: finished(flowCC, false, nil)},
		{name: "done campaigncall still checks the campaign", data: data("ended", "campaign", 1), setup: finished(doneCC, true, nil)},
		{name: "finish failure still checks the campaign", data: data("ended", "campaign", 1), setup: finished(flowCC, true, errors.New("finish failed"))},
		{
			name: "unknown activeflow is dropped",
			data: data("ended", "campaign", 1),
			setup: func(_ *campaignhandler.MockCampaignHandler, mockCampaigncall *campaigncallhandler.MockCampaigncallHandler) {
				mockCampaigncall.EXPECT().GetByActiveflowID(gomock.Any(), activeflowID).Return(nil, dbhandler.ErrNotFound)
			},
		},
		{
			name: "call campaigncall is left to the call hangup",
			data: data("ended", "campaign", 1),
			setup: func(_ *campaignhandler.MockCampaignHandler, mockCampaigncall *campaigncallhandler.MockCampaigncallHandler) {
				mockCampaigncall.EXPECT().GetByActiveflowID(gomock.Any(), activeflowID).Return(newCC(campaigncall.ReferenceTypeCall, campaigncall.StatusProgressing), nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			mockCampaign := campaignhandler.NewMockCampaignHandler(mc)
			mockCampaigncall := campaigncallhandler.NewMockCampaigncallHandler(mc)
			h := &subscribeHandler{campaignHandler: mockCampaign, campaigncallHandler: mockCampaigncall}
			tt.setup(mockCampaign, mockCampaigncall)

			err := h.processEventFMActiveflowUpdated(context.Background(), &sock.Event{Data: tt.data})
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}
