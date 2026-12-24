package subscribehandler

import (
	"testing"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/logtest"
)

func Test_processEventRun_dropLogHasKindAndPublisherOnly(t *testing.T) {
	logs := logtest.New(t)
	h := &subscribeHandler{eventCh: make(chan *sock.Event, 1)}
	h.eventCh <- &sock.Event{}

	if err := h.processEventRun(&sock.Event{
		Type:      "account_updated",
		Publisher: "conversation-manager",
		DataType:  "application/json",
		Data:      []byte(`{"provider_data":{"app_secret":"sentinel-app-secret"}}`),
	}); err != nil {
		t.Fatalf("Wrong error. expect: ok, got: %v", err)
	}

	if logs.Len() != 1 {
		t.Fatalf("Wrong log count. expect: 1, got: %d", logs.Len())
	}
	logs.AssertField(t, "event_type")
	logs.AssertField(t, "publisher")
	logs.AssertAbsent(t, "sentinel-app-secret", "provider_data")
}
