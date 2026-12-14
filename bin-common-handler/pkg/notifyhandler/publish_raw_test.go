package notifyhandler

import (
	"context"
	"testing"

	gomock "go.uber.org/mock/gomock"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

// publisherSock is a sock handler with the publisher channel. The embedded interface is nil, so a
// call to anything but EventPublishOnPublisherChannel panics.
type publisherSock struct {
	sockhandler.SockHandler
	topic string
	key   string
	evt   *sock.Event
	err   error
	calls int
}

func (s *publisherSock) EventPublishOnPublisherChannel(topic string, key string, evt *sock.Event) error {
	s.calls++
	s.topic, s.key, s.evt = topic, key, evt
	return s.err
}

func Test_PublishEventRaw_publisherChannel(t *testing.T) {
	ps := &publisherSock{}
	h := &notifyHandler{
		sockHandler: ps,
		queueNotify: commonoutline.QueueNameCallEvent,
		publisher:   testPublisher,
	}

	timeBefore := notifyProcessTimeCount("ChannelCreated")
	totalBefore := notifyTotalCount("ChannelCreated")

	h.PublishEventRaw(context.Background(), "ChannelCreated", "application/json", []byte(`{"type":"ChannelCreated"}`))

	// the existing metrics stay on the new path
	if notifyProcessTimeCount("ChannelCreated")-timeBefore != 1 || notifyTotalCount("ChannelCreated")-totalBefore != 1 {
		t.Errorf("Wrong match. promNotifyProcessTime and promNotifyTotal must each grow by 1")
	}

	if ps.calls != 1 {
		t.Fatalf("Wrong match. expect 1 call on the publisher channel, got: %d", ps.calls)
	}
	if ps.topic != string(commonoutline.QueueNameCallEvent) || ps.key != "" {
		t.Errorf("Wrong match. topic: %s, key: %q", ps.topic, ps.key)
	}
	if ps.evt.Type != "ChannelCreated" || ps.evt.Publisher != testPublisher || ps.evt.DataType != "application/json" || string(ps.evt.Data) != `{"type":"ChannelCreated"}` {
		t.Errorf("Wrong match. evt: %+v", ps.evt)
	}
}

// A sock handler without the publisher channel (the gomock one) publishes with EventPublish, and
// the other publish paths never use the publisher channel.
func Test_PublishEventRaw_fallbackAndOtherPaths(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockSock := sockhandler.NewMockSockHandler(mc)
	h := &notifyHandler{sockHandler: mockSock, queueNotify: commonoutline.QueueNameCallEvent, publisher: testPublisher}

	mockSock.EXPECT().EventPublish(string(h.queueNotify), "", gomock.Any()).Return(nil)
	h.PublishEventRaw(context.Background(), "e", "application/json", []byte(`{}`))

	// publishEvent (the typed paths) keeps EventPublish even on a sock handler that has the channel.
	ps := &publisherSock{SockHandler: mockSock}
	h2 := &notifyHandler{sockHandler: ps, queueNotify: commonoutline.QueueNameCallEvent, publisher: testPublisher}
	mockSock.EXPECT().EventPublish(string(h2.queueNotify), "", gomock.Any()).Return(nil)
	if err := h2.publishEvent("e", "application/json", []byte(`{}`), requestTimeoutDefault, 0, ""); err != nil {
		t.Fatal(err)
	}
	if ps.calls != 0 {
		t.Errorf("Wrong match. publishEvent used the publisher channel %d times", ps.calls)
	}
}

func Test_PublishEventRaw_publisherChannelError(t *testing.T) {
	ps := &publisherSock{err: context.DeadlineExceeded}
	h := &notifyHandler{sockHandler: ps, queueNotify: commonoutline.QueueNameCallEvent, publisher: testPublisher}
	if err := h.publishEventWith(h.publishDirectEventRaw, "e", "application/json", []byte(`{}`), requestTimeoutDefault, 0, ""); err == nil {
		t.Error("Wrong match. expect the publish error")
	}
}
