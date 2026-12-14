package sockhandler

import "monorepo/bin-common-handler/models/sock"

// PublisherChannelPublisher is an optional capability of a SockHandler (VOIP-1782). A handler that
// has it publishes an event on one long-lived publish-only channel instead of opening and closing
// a channel for each event.
//
// It is a separate interface, not a method of SockHandler, so that the existing SockHandler
// implementations and mocks keep compiling. A caller asserts it:
//
//	if p, ok := h.(sockhandler.PublisherChannelPublisher); ok {
//		err = p.EventPublishOnPublisherChannel(topic, key, evt)
//	} else {
//		err = h.EventPublish(topic, key, evt)
//	}
//
// The wire format (exchange, routing key, body and properties) is the same as EventPublish. The
// call returns when the message is written to the socket, not after the broker handled it, and a
// failed publish is not retried by the callee.
type PublisherChannelPublisher interface {
	EventPublishOnPublisherChannel(topic string, key string, evt *sock.Event) error
}
