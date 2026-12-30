package billinghandler

import (
	"context"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"monorepo/bin-billing-manager/models/billing"
	"monorepo/bin-billing-manager/pkg/dbhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// The end of a call can be earlier than the start event of the record. It still ends the billing,
// at the end of the call; a stop without tm_end that is older is still ignored.
func Test_EventTTSSpeakingStopped_endBeforeStartEvent(t *testing.T) {
	tmStart := time.Date(2026, 2, 23, 10, 0, 0, 0, time.UTC)
	tmRecord := tmStart.Add(3 * time.Second)

	tests := []struct {
		name   string
		tmEnd  time.Time
		marked bool

		expectUnits    int
		expectDuration int
		expectEnded    bool
	}{
		{name: "end of the call before the start event", tmEnd: tmStart.Add(2 * time.Second), marked: true, expectUnits: 1, expectDuration: 2, expectEnded: true},
		{name: "end of the call before the billing start", tmEnd: tmStart.Add(-time.Minute), marked: true, expectEnded: true},
		{name: "older stop without tm_end", tmEnd: tmStart.Add(2 * time.Second)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := billingHandler{db: mockDB, notifyHandler: mockNotify}
			ctx := context.Background()

			s := &tmspeaking.Speaking{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}, TMUpdate: &tt.tmEnd}
			if tt.marked {
				s.TMEnd = &tt.tmEnd
			}
			b := &billing.Billing{
				Identity:       commonidentity.Identity{ID: uuid.Must(uuid.NewV4())},
				ReferenceType:  billing.ReferenceTypeSpeaking,
				ReferenceID:    s.ID,
				CostType:       billing.CostTypeTTS,
				Status:         billing.StatusProgressing,
				TMBillingStart: &tmStart,
				TMUpdate:       &tmRecord,
			}
			mockDB.EXPECT().BillingGetByReferenceID(ctx, s.ID).Return(b, nil)
			if tt.expectEnded {
				mockDB.EXPECT().BillingConsumeAndRecord(ctx, b, b.AccountID, tt.expectUnits, tt.expectDuration, billing.GetCostInfo(b.CostType), s.TMUpdate).Return(b, nil)
				mockNotify.EXPECT().PublishEvent(ctx, billing.EventTypeBillingUpdated, b)
			}

			if err := h.EventTTSSpeakingStopped(ctx, s); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
