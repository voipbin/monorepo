package subscribehandler

import (
	"context"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-call-manager/pkg/arieventhandler"
)

// VOIP-1802: ari_event_listen_total is declared with the labels {type, asterisk_id}. The values must land in the
// label of the same name.
//
// The counter is process global, so the tests read the delta of one series and do not run in parallel.

// counterValue returns the current value of the series of promARIEventTotal.
// Reading a series creates it with the value 0 if it does not exist yet. That only affects the test process.
func counterValue(t *testing.T, eventType, asteriskID string) float64 {
	t.Helper()

	c, err := promARIEventTotal.GetMetricWith(prometheus.Labels{"type": eventType, "asterisk_id": asteriskID})
	if err != nil {
		t.Fatalf("Could not get the series. err: %v", err)
	}

	var out dto.Metric
	if err := c.Write(&out); err != nil {
		t.Fatalf("Could not write the metric. err: %v", err)
	}

	return out.GetCounter().GetValue()
}

func Test_processEventAsteriskProxy_ariEventTotalLabels(t *testing.T) {
	tests := []struct {
		name string

		eventType  string
		asteriskID string // never equal to an ARI event type name, so that a swap is detectable
		data       string

		mockBridgeCreated bool
		expectErr         bool
		expectDelta       float64
	}{
		{
			name:              "event with a handler",
			eventType:         "BridgeCreated",
			asteriskID:        "ast-1802-handler",
			data:              `{"type":"BridgeCreated","timestamp":"2020-05-09T12:41:43.591+0000","bridge":{"id":"4625f6e6-6330-48ea-9d93-5cca714322b3"},"asterisk_id":"ast-1802-handler","application":"voipbin"}`,
			mockBridgeCreated: true,
			expectDelta:       1,
		},
		{
			// the counter is incremented before the handler lookup
			name:        "event without a handler",
			eventType:   "ChannelHangupRequest",
			asteriskID:  "ast-1802-nohandler",
			data:        `{"type":"ChannelHangupRequest","asterisk_id":"ast-1802-nohandler"}`,
			expectDelta: 1,
		},
		{
			// regression guard only: it passes before and after the fix
			name:        "unparsable event does not increment",
			eventType:   "BridgeCreated",
			asteriskID:  "ast-1802-handler",
			data:        `{invalid`,
			expectErr:   true,
			expectDelta: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockARI := arieventhandler.NewMockARIEventHandler(mc)
			h := &subscribeHandler{ariEventHandler: mockARI}

			if tt.mockBridgeCreated {
				mockARI.EXPECT().EventHandlerBridgeCreated(gomock.Any(), gomock.Any()).Return(nil)
			}

			rightBefore := counterValue(t, tt.eventType, tt.asteriskID)
			swappedBefore := counterValue(t, tt.asteriskID, tt.eventType)

			err := h.processEventAsteriskProxy(context.Background(), &sock.Event{Publisher: "asterisk-proxy", Data: []byte(tt.data)})
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect err: %v, got: %v", tt.expectErr, err)
			}

			right := counterValue(t, tt.eventType, tt.asteriskID) - rightBefore
			swapped := counterValue(t, tt.asteriskID, tt.eventType) - swappedBefore

			if right != tt.expectDelta {
				t.Errorf("Wrong label values. {type=%s, asterisk_id=%s} delta: %v, expect: %v", tt.eventType, tt.asteriskID, right, tt.expectDelta)
			}
			if swapped != 0 {
				t.Errorf("Swapped label values were counted. {type=%s, asterisk_id=%s} delta: %v, expect: 0", tt.asteriskID, tt.eventType, swapped)
			}
		})
	}
}
