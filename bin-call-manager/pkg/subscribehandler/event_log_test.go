package subscribehandler

import (
	"testing"

	"monorepo/bin-common-handler/models/sock"
)

func Test_eventForLog(t *testing.T) {
	dtmf := &sock.Event{Type: "ari_event", Publisher: "asterisk-proxy", Data: []byte(`{"type":"ChannelDtmfReceived","digit":"7"}`)}
	if got := eventForLog(dtmf); len(got.Data) != 0 || got.Publisher != dtmf.Publisher {
		t.Errorf("the key must be left out: %s", got.Data)
	}
	if len(dtmf.Data) == 0 {
		t.Errorf("the event itself must not change")
	}
	other := &sock.Event{Data: []byte(`{"type":"ChannelDestroyed"}`)}
	if eventForLog(other) != other || eventForLog(nil) != nil {
		t.Errorf("other events are logged as they are")
	}
}
