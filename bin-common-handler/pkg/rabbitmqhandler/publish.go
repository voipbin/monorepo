package rabbitmqhandler

import (
	"context"
	"encoding/json"
	"fmt"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// publishedAtHeaders returns the headers that carry the publish time of a message (VOIP-1794). The consumer reads
// the time to observe the queue sojourn. Only the publishes that do not wait on purpose carry it.
func publishedAtHeaders(publishedAt int64) amqp.Table {
	return amqp.Table{headerPublishedAt: publishedAt}
}

// PublishMessage sends a message to rabbitmq
func (r *rabbit) publishExchange(exchange, key string, message []byte, headers amqp.Table, deliveryMode uint8) error {

	channel, err := r.connection.Channel()
	if err != nil {
		return fmt.Errorf("could not create a channel for PublishMessage. err: %w", err)
	}
	defer func() {
		_ = channel.Close()
	}()

	// Note: Using context.Background() intentionally. This is a low-level publish operation
	// where the channel lifecycle (via defer Close) handles cleanup. The RabbitMQ publish
	// itself is synchronous and doesn't benefit from context cancellation.
	err = channel.PublishWithContext(
		context.Background(),
		exchange, // exchange
		key,      // routing key
		false,    // mandatory
		false,    // immediate
		amqp.Publishing{
			ContentType:  "text/plain",
			Body:         message,
			Headers:      headers,
			DeliveryMode: deliveryMode,
		})
	if err != nil {
		return fmt.Errorf("could not send a message. err: %w", err)
	}

	return nil
}

// RequestPublish publishes request message and returns response.
func (r *rabbit) RequestPublish(ctx context.Context, queueName string, req *sock.Request) (*sock.Response, error) {
	publishedAt := time.Now().UnixNano() // taken before the channel open, so the sojourn contains it

	reqMsg, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("could not marshal the message. err: %w", err)
	}

	// create a channel
	channel, err := r.connection.Channel()
	if err != nil {
		return nil, fmt.Errorf("could not create a channel for PublishRPC. err: %w", err)
	}
	defer func() {
		_ = channel.Close()
	}()

	// declare the response queue
	resQueue, err := channel.QueueDeclare(
		"",    // name
		false, // durable
		true,  // delete when unused
		true,  // exclusive
		false, // no-wait
		nil,   // arguments
	)
	if err != nil {
		return nil, fmt.Errorf("could not declare the queue. err: %w", err)
	}

	// consuming the message from the tmpQueue
	chanRes, err := channel.Consume(
		resQueue.Name,
		"",
		true,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("could not consume the message. err: %w", err)
	}

	// publish the message
	// Note: Using context.Background() for publish. The passed ctx is used for the response
	// wait (select case below), not for the publish operation itself. RabbitMQ publish is
	// synchronous and completes immediately.
	err = channel.PublishWithContext( //nolint:contextcheck // publish intentionally ignores ctx, ctx only bounds the response wait (see note above)
		context.Background(),
		"",
		queueName,
		false,
		false,
		amqp.Publishing{
			ContentType: "text/plain",
			ReplyTo:     resQueue.Name,
			Body:        reqMsg,
			Headers:     publishedAtHeaders(publishedAt),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("could not send a message. err: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-chanRes:
		var response sock.Response
		if err := json.Unmarshal(res.Body, &response); err != nil {
			return nil, err
		}
		return &response, nil
	}
}

// EventPublish sends a message to rabbitmq
func (r *rabbit) EventPublish(exchange string, key string, evt *sock.Event) error {
	publishedAt := time.Now().UnixNano() // taken before the channel open, so the sojourn contains it

	message, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	// Preserves existing behavior exactly: delivery mode was never set before
	// this parameter existed, which defaults to amqp.Transient. Not changed
	// here -- durability of the platform's general event-publish path is a
	// separate, pre-existing gap tracked outside VOIP-1233 (see design doc
	// docs/plans/2026-07-12-voip-1233-rabbitmq-ack-after-process-design.md §4.2).
	return r.publishExchange(exchange, key, message, publishedAtHeaders(publishedAt), amqp.Transient)
}

// RequestPublishWithDelay sends a delayed request to the rabbitmq exchange
// delay is ms.
func (r *rabbit) RequestPublishWithDelay(key string, req *sock.Request, delay int) error {
	headers := make(amqp.Table)
	headers["x-delay"] = delay

	message, err := json.Marshal(req)
	if err != nil {
		return err
	}
	// See EventPublish comment above: preserves pre-existing transient behavior.
	return r.publishExchange(string(commonoutline.QueueNameDelay), key, message, headers, amqp.Transient)
}

// EventPublishWithDelay sends a delayed event to the rabbitmq exchange
// delay is ms.
func (r *rabbit) EventPublishWithDelay(exchange, key string, evt *sock.Event, delay int) error {
	headers := make(amqp.Table)
	headers["x-delay"] = delay

	message, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	// See EventPublish comment above: preserves pre-existing transient behavior.
	return r.publishExchange(exchange, key, message, headers, amqp.Transient)
}
