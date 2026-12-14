package sockhandler

import (
	"testing"

	"monorepo/bin-common-handler/models/sock"
)

// The RabbitMQ handler that NewSockHandler returns by default must have the publisher channel,
// or the raw event publish of notifyhandler silently falls back to a channel per event (VOIP-1782).
func Test_NewSockHandler_hasPublisherChannel(t *testing.T) {
	h := NewSockHandler(sock.TypeRabbitMQ, "")
	if _, ok := h.(PublisherChannelPublisher); !ok {
		t.Errorf("Wrong match. the default sock handler %T does not implement PublisherChannelPublisher", h)
	}
}
