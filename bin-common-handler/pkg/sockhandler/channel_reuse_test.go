package sockhandler

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"
)

// fakeReuser is a SockHandler that is also a ChannelReuser. It records which method was called.
type fakeReuser struct {
	SockHandler
	calls []string
}

func (f *fakeReuser) EventPublishOnPublisherChannel(string, string, *sock.Event) error {
	f.calls = append(f.calls, "EventPublishOnPublisherChannel")
	return nil
}
func (f *fakeReuser) RequestPublishOnRPCChannel(context.Context, string, *sock.Request) (*sock.Response, error) {
	f.calls = append(f.calls, "RequestPublishOnRPCChannel")
	return &sock.Response{StatusCode: 200}, nil
}
func (f *fakeReuser) EventPublishWithDelayOnPublisherChannel(string, string, *sock.Event, int) error {
	f.calls = append(f.calls, "EventPublishWithDelayOnPublisherChannel")
	return nil
}
func (f *fakeReuser) RequestPublishWithDelayOnPublisherChannel(string, *sock.Request, int) error {
	f.calls = append(f.calls, "RequestPublishWithDelayOnPublisherChannel")
	return errors.New("delay")
}
func (f *fakeReuser) ConsumeRPCReplyOnReplierChannel(context.Context, string, string, bool, bool, bool, int, sock.CbMsgRPC) error {
	f.calls = append(f.calls, "ConsumeRPCReplyOnReplierChannel")
	return nil
}

func Test_WithChannelReuse_routesToChannelReusingMethods(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	inner := NewMockSockHandler(mc) // any unexpected call to it fails the test
	f := &fakeReuser{SockHandler: inner}

	h := WithChannelReuse(f)
	ctx := context.Background()

	if _, err := h.RequestPublish(ctx, "q", &sock.Request{}); err != nil {
		t.Fatal(err)
	}
	_ = h.EventPublish("t", "k", &sock.Event{})
	_ = h.EventPublishWithDelay("t", "k", &sock.Event{}, 1)
	if err := h.RequestPublishWithDelay("k", &sock.Request{}, 1); err == nil || err.Error() != "delay" {
		t.Errorf("Wrong match. the error of the delayed request was not passed through: %v", err)
	}
	_ = h.ConsumeRPC(ctx, "q", "c", false, false, false, 1, nil)

	want := []string{
		"RequestPublishOnRPCChannel",
		"EventPublishOnPublisherChannel",
		"EventPublishWithDelayOnPublisherChannel",
		"RequestPublishWithDelayOnPublisherChannel",
		"ConsumeRPCReplyOnReplierChannel",
	}
	if len(f.calls) != len(want) {
		t.Fatalf("Wrong match. calls=%v, want %v", f.calls, want)
	}
	for i := range want {
		if f.calls[i] != want[i] {
			t.Errorf("Wrong match. call %d=%s, want %s", i, f.calls[i], want[i])
		}
	}
}

func Test_WithChannelReuse_otherMethodsDelegate(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	inner := NewMockSockHandler(mc)
	inner.EXPECT().TopicCreate("x").Return(nil)
	inner.EXPECT().QueueCreate("q", "normal").Return(nil)
	inner.EXPECT().Connect()
	inner.EXPECT().Close()

	h := WithChannelReuse(&fakeReuser{SockHandler: inner})
	_ = h.TopicCreate("x")
	_ = h.QueueCreate("q", "normal")
	h.Connect()
	h.Close()
}

func Test_WithChannelReuse_keepsOptionalCapabilities(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h := WithChannelReuse(&fakeReuser{SockHandler: NewMockSockHandler(mc)})
	// notifyhandler asserts PublisherChannelPublisher on the handler it gets. The wrapper must pass it.
	if _, ok := h.(PublisherChannelPublisher); !ok {
		t.Errorf("Wrong match. %T lost PublisherChannelPublisher", h)
	}
	if _, ok := h.(ChannelReuser); !ok {
		t.Errorf("Wrong match. %T is not a ChannelReuser", h)
	}
}

func Test_WithChannelReuse_nonReuserIsReturnedAsIs(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	m := NewMockSockHandler(mc) // implements SockHandler only
	if got := WithChannelReuse(m); got != SockHandler(m) {
		t.Errorf("Wrong match. got %T, want the handler itself", got)
	}
}

// The RabbitMQ handler that NewSockHandler returns by default must be a ChannelReuser, or
// WithChannelReuse silently keeps the channel per call behavior.
func Test_NewSockHandler_isChannelReuser(t *testing.T) {
	h := NewSockHandler(sock.TypeRabbitMQ, "")
	if _, ok := h.(ChannelReuser); !ok {
		t.Fatalf("Wrong match. the default sock handler %T is not a ChannelReuser", h)
	}

	w := WithChannelReuse(h)
	if _, ok := w.(PublisherChannelPublisher); !ok {
		t.Errorf("Wrong match. the wrapped default handler %T lost PublisherChannelPublisher", w)
	}
	if _, ok := w.(ChannelReuser); !ok {
		t.Errorf("Wrong match. the wrapped default handler %T is not a ChannelReuser", w)
	}
}
