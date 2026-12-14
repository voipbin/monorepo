package rabbitmqhandler

import (
	"context"
	"encoding/json"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	amqp "github.com/rabbitmq/amqp091-go"
)

// EventPublishWithDelayOnPublisherChannel is EventPublishWithDelay on the publisher channel
// (VOIP-1783). The wire format is the same: the x-delay header, transient delivery and the same
// exchange and key. The call returns when the message is written to the socket, see
// EventPublishOnPublisherChannel for the differences. delay is ms.
func (r *rabbit) EventPublishWithDelayOnPublisherChannel(exchange, key string, evt *sock.Event, delay int) error {
	message, err := json.Marshal(evt)
	if err != nil {
		return err
	}

	return r.publishTimed(&r.publisher, publisherMetricSet, exchange, key, amqp.Publishing{
		ContentType:  "text/plain",
		Body:         message,
		Headers:      amqp.Table{"x-delay": delay},
		DeliveryMode: amqp.Transient,
	})
}

// RequestPublishWithDelayOnPublisherChannel is RequestPublishWithDelay on the publisher channel
// (VOIP-1783). delay is ms.
func (r *rabbit) RequestPublishWithDelayOnPublisherChannel(key string, req *sock.Request, delay int) error {
	message, err := json.Marshal(req)
	if err != nil {
		return err
	}

	return r.publishTimed(&r.publisher, publisherMetricSet, string(commonoutline.QueueNameDelay), key, amqp.Publishing{
		ContentType:  "text/plain",
		Body:         message,
		Headers:      amqp.Table{"x-delay": delay},
		DeliveryMode: amqp.Transient,
	})
}

// ConsumeRPCReplyOnReplierChannel is ConsumeRPC that publishes its responses on the replier
// channel, one long-lived channel, instead of a channel opened and closed for each response
// (VOIP-1783). The request handling and the content of the responses are the same as ConsumeRPC.
//
// A ReplyTo that the broker rejects (for example a malformed direct reply-to token) may close the
// replier channel. The close is counted in rabbitmqhandler_replier_channel_error_total and the next response opens
// a new channel.
func (r *rabbit) ConsumeRPCReplyOnReplierChannel(ctx context.Context, queueName string, consumerName string, exclusive bool, noLocal bool, noWait bool, numWorkers int, cbConsume sock.CbMsgRPC) error {
	reg := &consumerRegistration{
		queueName:      queueName,
		consumerName:   consumerName,
		exclusive:      exclusive,
		noLocal:        noLocal,
		noWait:         noWait,
		numWorkers:     numWorkers,
		cType:          consumerTypeRPC,
		cbRPC:          cbConsume,
		replyOnReplier: true,
	}

	if err := r.registerConsumer(reg); err != nil {
		return err
	}

	if err := r.startConsumers(reg); err != nil { //nolint:contextcheck // consumer workers live as long as the connection, not as long as the Consume call ctx
		return err
	}

	<-ctx.Done()
	return nil
}

// replyOnReplierChannel publishes the response of an RPC request on the replier channel with the
// same exchange, key and properties as the response of ConsumeRPC.
func (r *rabbit) replyOnReplierChannel(message amqp.Delivery, resMsg []byte) error {
	return r.publishTimed(&r.replier, replierMetricSet, "", message.ReplyTo, amqp.Publishing{
		ContentType:   "text/plain",
		CorrelationId: message.CorrelationId,
		Body:          resMsg,
	})
}
