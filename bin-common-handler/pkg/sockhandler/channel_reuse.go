package sockhandler

import (
	"context"
	"monorepo/bin-common-handler/models/sock"

	"github.com/sirupsen/logrus"
)

// ChannelReuser is an optional capability of a SockHandler (VOIP-1783). A handler that has it can
// send the RPC requests, publish the events and delayed messages and answer the RPC requests
// without opening and closing a channel, and without declaring a response queue, for each message.
//
// It is a separate interface, not part of SockHandler, so that the existing SockHandler
// implementations and mocks keep compiling. Use WithChannelReuse to switch a SockHandler to it.
//
// The wire format of the events, the delayed messages and the responses is the same as of the
// methods of SockHandler. A request carries a CorrelationId and the direct reply-to as ReplyTo.
// A publish returns when the message is written to the socket, not after the broker handled it,
// and a failed publish is not retried by the callee.
type ChannelReuser interface {
	PublisherChannelPublisher

	RequestPublishOnRPCChannel(ctx context.Context, queueName string, req *sock.Request) (*sock.Response, error)
	EventPublishWithDelayOnPublisherChannel(topic string, key string, evt *sock.Event, delay int) error
	RequestPublishWithDelayOnPublisherChannel(key string, req *sock.Request, delay int) error
	ConsumeRPCReplyOnReplierChannel(ctx context.Context, queueName string, consumerName string, exclusive bool, noLocal bool, noWait bool, workerNum int, cbConsume sock.CbMsgRPC) error
}

// channelReuseHandler is a SockHandler whose RPC, event, delayed publish and RPC consumer methods
// use the channel reusing methods of ChannelReuser. Everything else is the wrapped handler.
type channelReuseHandler struct {
	SockHandler
	reuser ChannelReuser
}

// WithChannelReuse returns h with the RPC requests, the event and the delayed publishes and the
// responses of ConsumeRPC on long-lived channels (VOIP-1783). A service switches on with one line
// after NewSockHandler:
//
//	sockHandler = sockhandler.WithChannelReuse(sockHandler)
//
// The result also implements PublisherChannelPublisher and ChannelReuser, so that the raw event
// publish of notifyhandler keeps using the publisher channel. When h is not a ChannelReuser, h is
// returned as it is and the call is logged once, so the service keeps the original behavior.
func WithChannelReuse(h SockHandler) SockHandler {
	reuser, ok := h.(ChannelReuser)
	if !ok {
		logrus.WithField("func", "WithChannelReuse").Infof("The sock handler %T does not reuse channels. Keeping it as it is.", h)
		return h
	}

	return &channelReuseHandler{SockHandler: h, reuser: reuser}
}

func (c *channelReuseHandler) RequestPublish(ctx context.Context, queueName string, req *sock.Request) (*sock.Response, error) {
	return c.reuser.RequestPublishOnRPCChannel(ctx, queueName, req)
}

func (c *channelReuseHandler) RequestPublishOnRPCChannel(ctx context.Context, queueName string, req *sock.Request) (*sock.Response, error) {
	return c.reuser.RequestPublishOnRPCChannel(ctx, queueName, req)
}

func (c *channelReuseHandler) RequestPublishWithDelay(queueName string, req *sock.Request, delay int) error {
	return c.reuser.RequestPublishWithDelayOnPublisherChannel(queueName, req, delay)
}

func (c *channelReuseHandler) RequestPublishWithDelayOnPublisherChannel(key string, req *sock.Request, delay int) error {
	return c.reuser.RequestPublishWithDelayOnPublisherChannel(key, req, delay)
}

func (c *channelReuseHandler) EventPublish(topic string, key string, evt *sock.Event) error {
	return c.reuser.EventPublishOnPublisherChannel(topic, key, evt)
}

func (c *channelReuseHandler) EventPublishOnPublisherChannel(topic string, key string, evt *sock.Event) error {
	return c.reuser.EventPublishOnPublisherChannel(topic, key, evt)
}

func (c *channelReuseHandler) EventPublishWithDelay(topic string, key string, evt *sock.Event, delay int) error {
	return c.reuser.EventPublishWithDelayOnPublisherChannel(topic, key, evt, delay)
}

func (c *channelReuseHandler) EventPublishWithDelayOnPublisherChannel(topic string, key string, evt *sock.Event, delay int) error {
	return c.reuser.EventPublishWithDelayOnPublisherChannel(topic, key, evt, delay)
}

func (c *channelReuseHandler) ConsumeRPC(ctx context.Context, queueName string, consumerName string, exclusive bool, noLocal bool, noWait bool, workerNum int, cbConsume sock.CbMsgRPC) error {
	return c.reuser.ConsumeRPCReplyOnReplierChannel(ctx, queueName, consumerName, exclusive, noLocal, noWait, workerNum, cbConsume)
}

func (c *channelReuseHandler) ConsumeRPCReplyOnReplierChannel(ctx context.Context, queueName string, consumerName string, exclusive bool, noLocal bool, noWait bool, workerNum int, cbConsume sock.CbMsgRPC) error {
	return c.reuser.ConsumeRPCReplyOnReplierChannel(ctx, queueName, consumerName, exclusive, noLocal, noWait, workerNum, cbConsume)
}
