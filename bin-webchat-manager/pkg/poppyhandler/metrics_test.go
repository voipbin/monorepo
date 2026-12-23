package poppyhandler

import (
	"context"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
)

func Test_domainCheckMetric(t *testing.T) {
	tests := []struct {
		name     string
		verified bool
		stored   bool
		expect   poppy.DomainStatus
	}{
		{"verified", true, true, poppy.DomainStatusVerified},
		{"failed", false, true, poppy.DomainStatusFailed},
		{"a discarded result counts", false, false, poppy.DomainStatusFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, mockDB, mockUtil := newTestHandler(mc)
			now := testNow()
			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

			p := checkPoppy("example.com")
			expectCheck(t, h, p, "example.com", tt.verified)
			mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, tt.expect, &now).Return(tt.stored, nil)

			before := testutil.ToFloat64(promDomainCheckTotal.WithLabelValues(string(tt.expect)))
			if _, _, err := h.checkAndStore(context.Background(), p, testIssuer); err != nil {
				t.Fatalf("Wrong match. err: %v", err)
			}
			if got := testutil.ToFloat64(promDomainCheckTotal.WithLabelValues(string(tt.expect))) - before; got != 1 {
				t.Errorf("Wrong match. got: %v", got)
			}
		})
	}
}
