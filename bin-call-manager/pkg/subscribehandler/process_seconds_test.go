package subscribehandler

import (
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	gomock "go.uber.org/mock/gomock"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-call-manager/pkg/arieventhandler"
)

// VOIP-1794: the *_seconds histograms are observed at the same places as the millisecond histograms.
//
// The tests read the delta of one series and do not run in parallel.

func histogramSampleCount(t *testing.T, o prometheus.Observer) uint64 {
	t.Helper()

	m, ok := o.(prometheus.Metric)
	if !ok {
		t.Fatalf("The observer is not a metric. type: %T", o)
	}

	var out dto.Metric
	if err := m.Write(&out); err != nil {
		t.Fatalf("Could not write the metric. err: %v", err)
	}

	return out.GetHistogram().GetSampleCount()
}

func Test_processEvent_secondsHistograms(t *testing.T) {
	publisher := string(commonoutline.ServiceNameAsteriskProxy)

	bridgeCreated := []byte(`{"type":"BridgeCreated","timestamp":"2020-05-09T12:41:43.591+0000","bridge":{"id":"4625f6e6-6330-48ea-9d93-5cca714322b3"},"asterisk_id":"ast-secs","application":"voipbin"}`)
	noHandler := []byte(`{"type":"ChannelHangupRequest","asterisk_id":"ast-secs"}`)

	tests := []struct {
		name string

		event      *sock.Event
		handlerErr error

		expectErr          bool
		expectSubscribe    uint64 // delta of the subscribe histograms
		expectARI          uint64 // delta of the ARI histograms
		ariType            string
		subscribeEventType string
	}{
		{
			name:               "ARI event with a handler is observed in both",
			event:              &sock.Event{Publisher: publisher, Type: "type-secs-ok", Data: bridgeCreated},
			expectSubscribe:    1,
			expectARI:          1,
			ariType:            "BridgeCreated",
			subscribeEventType: "type-secs-ok",
		},
		{
			name:               "handler error is swallowed and observed once",
			event:              &sock.Event{Publisher: publisher, Type: "type-secs-herr", Data: bridgeCreated},
			handlerErr:         errors.New("handler"),
			expectSubscribe:    1,
			expectARI:          1,
			ariType:            "BridgeCreated",
			subscribeEventType: "type-secs-herr",
		},
		{
			name:               "ARI event without a handler is observed by the subscribe timer only",
			event:              &sock.Event{Publisher: publisher, Type: "type-secs-nohandler", Data: noHandler},
			expectSubscribe:    1,
			expectARI:          0,
			ariType:            "ChannelHangupRequest",
			subscribeEventType: "type-secs-nohandler",
		},
		{
			name:               "unparsable ARI event returns the error and is observed by the subscribe timer once",
			event:              &sock.Event{Publisher: publisher, Type: "type-secs-bad", Data: []byte(`{invalid`)},
			expectErr:          true,
			expectSubscribe:    1,
			expectARI:          0,
			ariType:            "",
			subscribeEventType: "type-secs-bad",
		},
		{
			name:               "ignored event is not observed",
			event:              &sock.Event{Publisher: "unknown-publisher", Type: "type-secs-ignored"},
			expectSubscribe:    0,
			expectARI:          0,
			ariType:            "",
			subscribeEventType: "type-secs-ignored",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockARI := arieventhandler.NewMockARIEventHandler(mc)
			h := &subscribeHandler{ariEventHandler: mockARI}

			switch tt.ariType {
			case "BridgeCreated":
				mockARI.EXPECT().EventHandlerBridgeCreated(gomock.Any(), gomock.Any()).Return(tt.handlerErr)
			}

			pub := tt.event.Publisher
			subSecBefore := histogramSampleCount(t, promSubscribeProcessSeconds.WithLabelValues(pub, tt.subscribeEventType))
			subMsBefore := histogramSampleCount(t, promSubscribeProcessTime.WithLabelValues(pub, tt.subscribeEventType))
			ariSecBefore := histogramSampleCount(t, promARIProcessSeconds.WithLabelValues("ast-secs", tt.ariType))
			ariMsBefore := histogramSampleCount(t, promARIProcessTime.WithLabelValues("ast-secs", tt.ariType))

			err := h.processEvent(tt.event)
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect err: %v, got: %v", tt.expectErr, err)
			}

			subSec := histogramSampleCount(t, promSubscribeProcessSeconds.WithLabelValues(pub, tt.subscribeEventType)) - subSecBefore
			subMs := histogramSampleCount(t, promSubscribeProcessTime.WithLabelValues(pub, tt.subscribeEventType)) - subMsBefore
			ariSec := histogramSampleCount(t, promARIProcessSeconds.WithLabelValues("ast-secs", tt.ariType)) - ariSecBefore
			ariMs := histogramSampleCount(t, promARIProcessTime.WithLabelValues("ast-secs", tt.ariType)) - ariMsBefore

			if subSec != tt.expectSubscribe || subMs != tt.expectSubscribe {
				t.Errorf("Wrong match. subscribe seconds: %d, ms: %d, expect: %d", subSec, subMs, tt.expectSubscribe)
			}
			if ariSec != tt.expectARI || ariMs != tt.expectARI {
				t.Errorf("Wrong match. ari seconds: %d, ms: %d, expect: %d", ariSec, ariMs, tt.expectARI)
			}
		})
	}
}

// Test_secondsHistograms_buckets pins that the new histograms resolve below 50 ms, which the millisecond ones cannot.
func Test_secondsHistograms_buckets(t *testing.T) {
	want := []float64{0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 3}
	if len(processSecondsBuckets) != len(want) {
		t.Fatalf("Wrong match. buckets: %v, expect: %v", processSecondsBuckets, want)
	}
	for i := range want {
		if processSecondsBuckets[i] != want[i] {
			t.Errorf("Wrong match. bucket %d: %v, expect: %v", i, processSecondsBuckets[i], want[i])
		}
	}
}
