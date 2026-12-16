package rabbitmqhandler

import (
	"context"
	"encoding/json"
	"fmt"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"strconv"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/sirupsen/logrus"
)

// headerRetryCount is the amqp delivery header key used to track how many
// times an event message has already been retried. Absent/malformed header
// is treated as retry 0 (first-time failure).
const headerRetryCount = "x-retry-count"

// maxEventRetries is the fixed number of retries applied to a failed event
// message before it is permanently dropped. Total delivery attempts are
// therefore at most maxEventRetries+1 (the original attempt plus retries).
const maxEventRetries = 3

// retryBackoff holds the delay (in ms) applied before the Nth retry.
// retryBackoff[i] is the delay before retry attempt i+1 (i.e. index 0 is the
// delay before the 1st retry, retryCount at that point is 0).
var retryBackoff = []int{5000, 30000, 120000} // 5s, 30s, 120s

// startConsumers starts consuming from the queue and spawns worker goroutines.
// Used by both initial ConsumeMessage/ConsumeRPC and by reconsumerAll during reconnection.
func (r *rabbit) startConsumers(reg *consumerRegistration) error {
	queue := r.queueGet(reg.queueName)
	if queue == nil {
		return fmt.Errorf("queue '%s' not found", reg.queueName)
	}

	// Prefetch must cover the full worker pool, or ack-after-process would
	// serialize workers behind a single in-flight message. Re-applied on
	// every call (both initial registration and reconsumerAll during
	// reconnection) so it survives reconnection -- queueConfig's QueueQoS
	// call at queue-creation time alone does not, since redeclareAll opens a
	// fresh channel with no Qos re-application.
	if err := queue.channel.Qos(reg.numWorkers, 0, false); err != nil {
		return fmt.Errorf("could not set qos for queue '%s': %w", reg.queueName, err)
	}

	messages, err := queue.channel.Consume(
		reg.queueName,
		reg.consumerName,
		false,
		reg.exclusive,
		reg.noLocal,
		reg.noWait,
		nil,
	)
	if err != nil {
		return fmt.Errorf("could not start consuming from queue '%s': %w", reg.queueName, err)
	}

	for i := 0; i < reg.numWorkers; i++ {
		switch reg.cType {
		case consumerTypeMessage:
			go r.consumeMessageWorker(messages, reg.queueName, reg.cbMessage)
		case consumerTypeRPC:
			go r.consumeRPCWorker(messages, reg.queueName, reg.cbRPC, reg.replyOnReplier)
		}
	}

	return nil
}

// ConsumeMessage consumes messages from the given queue with provided options.
// If the queueName is not provided, it defaults to a pre-configured queue.
// It uses goroutines with a worker pool to process messages concurrently.
func (r *rabbit) ConsumeMessage(ctx context.Context, queueName string, consumerName string, exclusive bool, noLocal bool, noWait bool, numWorkers int, messageConsume sock.CbMsgConsume) error {
	reg := &consumerRegistration{
		queueName:    queueName,
		consumerName: consumerName,
		exclusive:    exclusive,
		noLocal:      noLocal,
		noWait:       noWait,
		numWorkers:   numWorkers,
		cType:        consumerTypeMessage,
		cbMessage:    messageConsume,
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

// registerConsumer adds a consumer registration to r.consumers, enforcing a
// one-queue-one-registration invariant: registering a second consumer for a
// queueName that already has one is rejected. Qos (prefetch) is a per-channel
// setting, not per-consumer, so two registrations sharing a queue would
// silently overwrite each other's intended prefetch value via startConsumers.
// The existence check and the append happen under the same lock acquisition
// to avoid a TOCTOU race between concurrent ConsumeMessage/ConsumeRPC calls
// for the same queue name.
func (r *rabbit) registerConsumer(reg *consumerRegistration) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, existing := range r.consumers {
		if existing.queueName == reg.queueName {
			return fmt.Errorf("queue '%s' already has a registered consumer", reg.queueName)
		}
	}

	r.consumers = append(r.consumers, reg)
	return nil
}

func (r *rabbit) consumeMessageWorker(messages <-chan amqp.Delivery, queueName string, messageConsume sock.CbMsgConsume) {
	for message := range messages {
		r.consumeOne(message, queueName, messageConsume)
	}
}

// consumeOne handles one delivery of an event worker and observes the worker side metrics (VOIP-1794): the queue
// sojourn, the inflight gauge and the time the worker is occupied by the message.
func (r *rabbit) consumeOne(message amqp.Delivery, queueName string, messageConsume sock.CbMsgConsume) {
	taken := time.Now()
	sojournObserve(queueName, message, taken)

	promConsumeInflight.WithLabelValues(queueName).Inc()
	defer func() {
		promConsumeInflight.WithLabelValues(queueName).Dec()
		promConsumeTotal.WithLabelValues(queueName).Observe(time.Since(taken).Seconds())
	}()

	err := r.executeConsumeMessage(message, queueName, taken, messageConsume)
	r.ackOrRetry(message, queueName, err)
}

// sojournObserve observes the time between the publish of the message and now (the moment a worker took it) in
// promConsumeSojourn. A delivery that cannot give a reliable value is counted in promConsumeSojournSkipped instead.
func sojournObserve(queueName string, message amqp.Delivery, now time.Time) {
	if message.Redelivered {
		// the original header stays on a redelivery, so the value would contain the time of the failed delivery.
		promConsumeSojournSkipped.WithLabelValues(queueName, sojournSkipRedelivery).Inc()
		return
	}

	v, ok := message.Headers[headerPublishedAt]
	if !ok {
		promConsumeSojournSkipped.WithLabelValues(queueName, sojournSkipMissing).Inc()
		return
	}

	publishedAt, ok := v.(int64)
	if !ok {
		promConsumeSojournSkipped.WithLabelValues(queueName, sojournSkipInvalid).Inc()
		return
	}

	sojourn := now.UnixNano() - publishedAt
	if sojourn < 0 {
		// the clock of the publisher host is ahead of this host.
		promConsumeSojournSkipped.WithLabelValues(queueName, sojournSkipFuture).Inc()
		return
	}

	promConsumeSojourn.WithLabelValues(queueName).Observe(float64(sojourn) / float64(time.Second))
}

// ackOrRetry acknowledges a successfully processed event message, or applies
// a bounded-retry policy (see maxEventRetries/retryBackoff) for a failed one.
// See docs/plans/2026-07-12-voip-1233-rabbitmq-ack-after-process-design.md §4.2
// for the full design rationale.
func (r *rabbit) ackOrRetry(message amqp.Delivery, queueName string, processErr error) {
	log := logrus.WithFields(logrus.Fields{"func": "ackOrRetry", "queue": queueName})

	// every return path observes the time once with the kind of the path taken (VOIP-1794).
	kind := ackKindAck
	start := time.Now()
	defer func() {
		promConsumeAckOrRetry.WithLabelValues(queueName, kind).Observe(time.Since(start).Seconds())
	}()

	if processErr == nil {
		if err := message.Ack(false); err != nil {
			log.Errorf("Error acknowledging message: %v", err)
		}
		return
	}

	retryCount := getRetryCount(message.Headers) // 0 if header absent/malformed

	if retryCount >= maxEventRetries {
		kind = ackKindDrop
		log.Errorf("Message processing failed after %d retries, dropping. err: %v", maxEventRetries, processErr)
		promEventDropped.WithLabelValues(queueName).Inc()
		if err := message.Ack(false); err != nil {
			log.Errorf("Error acknowledging (dropping) exhausted message: %v", err)
		}
		return
	}

	// Publish a delayed copy BEFORE acking the original: if the republish
	// fails (e.g. broker hiccup), fall back to an immediate Nack(requeue=true)
	// on the original rather than lose it. Worst case is an immediate untimed
	// retry instead of a backed-off one -- never silent loss.
	headers := cloneHeaders(message.Headers)
	headers[headerRetryCount] = retryCount + 1
	// the retry copy waits on purpose, so it must not carry the publish time of the original (the wait is not a queue sojourn).
	delete(headers, headerPublishedAt)
	delayMs := retryBackoff[retryCount]

	log.Warnf("Message processing failed, scheduling retry %d/%d in %dms. err: %v", retryCount+1, maxEventRetries, delayMs, processErr)

	headers["x-delay"] = delayMs
	// DeliveryMode=Persistent: the retry copy can sit in the delay-exchange's
	// internal wait state for up to 120s (the longest backoff step). Without
	// explicit persistence it would be transient and could be silently lost
	// on a broker restart during that window, defeating the point of this fix.
	publish := r.publishExchange
	if r.publishDelayed != nil {
		publish = r.publishDelayed // test seam
	}
	if errPub := publish(string(commonoutline.QueueNameDelay), queueName, message.Body, headers, amqp.Persistent); errPub != nil {
		// Fall back to an immediate Nack(requeue=true): note this is NOT
		// counted as a scheduled retry (no promEventRetried increment) --
		// it's an untimed immediate requeue, distinct from the backed-off
		// retry this metric is meant to track. Counting it here would
		// over-report scheduled-retry volume during a broker/publish outage
		// (PR review round-1 finding).
		kind = ackKindRequeue
		log.Errorf("Could not schedule delayed retry, falling back to immediate requeue. err: %v", errPub)
		if err := message.Nack(false, true); err != nil {
			log.Errorf("Error nacking (fallback requeue) message: %v", err)
		}
		return
	}
	kind = ackKindRetry
	promEventRetried.WithLabelValues(queueName, strconv.Itoa(retryCount+1)).Inc()

	if err := message.Ack(false); err != nil {
		// Original could not be acked after a successful republish -- broker
		// may redeliver it too, resulting in a duplicate retry copy in
		// flight. Accepted: duplicate processing, never loss.
		log.Errorf("Error acknowledging original after scheduling retry (possible duplicate): %v", err)
	}
}

// getRetryCount reads x-retry-count from delivery headers, defaulting to 0
// for a missing or malformed header (treats it as a first-time failure).
func getRetryCount(headers amqp.Table) int {
	v, ok := headers[headerRetryCount]
	if !ok {
		return 0
	}
	n, ok := v.(int32) // amqp091-go decodes small ints as int32 on the wire
	if !ok {
		return 0
	}
	return int(n)
}

// cloneHeaders returns a shallow copy of h so the original delivery's
// headers are never mutated in place.
func cloneHeaders(h amqp.Table) amqp.Table {
	out := make(amqp.Table, len(h)+1)
	for k, v := range h {
		out[k] = v
	}
	return out
}

// executeConsumeMessage runs the callback with the given amqp message. taken is the moment the worker took the delivery.
func (r *rabbit) executeConsumeMessage(message amqp.Delivery, queueName string, taken time.Time, messageConsume sock.CbMsgConsume) error {
	var event sock.Event

	unmarshalStart := time.Now()
	errUnmarshal := json.Unmarshal(message.Body, &event)
	promConsumeUnmarshal.WithLabelValues(queueName).Observe(time.Since(unmarshalStart).Seconds())
	if errUnmarshal != nil {
		return fmt.Errorf("could out unmarshal the message. err: %w", errUnmarshal)
	}

	promConsumeDeliverToStart.WithLabelValues(queueName).Observe(time.Since(taken).Seconds())
	if err := messageConsume(&event); err != nil {
		return fmt.Errorf("message consumer returns error. err: %w", err)
	}

	return nil
}

// ConsumeRPC consumes RPC message with given options
func (r *rabbit) ConsumeRPC(ctx context.Context, queueName string, consumerName string, exclusive bool, noLocal bool, noWait bool, numWorkers int, cbConsume sock.CbMsgRPC) error {
	reg := &consumerRegistration{
		queueName:    queueName,
		consumerName: consumerName,
		exclusive:    exclusive,
		noLocal:      noLocal,
		noWait:       noWait,
		numWorkers:   numWorkers,
		cType:        consumerTypeRPC,
		cbRPC:        cbConsume,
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

func (r *rabbit) consumeRPCWorker(messages <-chan amqp.Delivery, queueName string, cbConsume sock.CbMsgRPC, replyOnReplier bool) {
	log := logrus.WithFields(logrus.Fields{
		"func": "consumeMessageWorker",
	})

	for message := range messages {
		sojournObserve(queueName, message, time.Now())

		// note: The RPC path intentionally keeps ack-before-process. Unlike
		// the event path, RPC failures are already observable to the caller
		// (a 500 response when ReplyTo != "", or a timeout otherwise), so
		// this is out of scope for VOIP-1233. See design doc §2.
		if err := message.Ack(false); err != nil {
			log.Errorf("Could not ack the message. err: %v", err)
		}

		if err := r.executeConsumeRPC(message, cbConsume, replyOnReplier); err != nil {
			log.Errorf("Could not execute the consumer. err: %v", err)
		}
	}
}

// executeConsumeRPC runs the callback with the given amqp message
//
// replyOnReplier publishes the response on the replier channel (VOIP-1783) instead of a channel
// opened for it. The false value is the original behavior.
func (r *rabbit) executeConsumeRPC(message amqp.Delivery, cbConsume sock.CbMsgRPC, replyOnReplier bool) error {

	// message parse
	var req sock.Request
	if err := json.Unmarshal(message.Body, &req); err != nil {
		// Neither the body nor err goes into the text. The queue is shared, so
		// the body can be another publisher's conversation, and a json error
		// can quote the byte it stopped at. The length is enough to tell a
		// truncated message from a wrong one.
		return fmt.Errorf("could not parse the message. body_len: %d", len(message.Body))
	}

	// execute callback
	res, err := cbConsume(&req)
	if err != nil {
		// Send a 500 error response so the caller does not time out waiting
		// for a reply that will never arrive. Without this, transport-level
		// timeouts accumulate and can trip the circuit breaker.
		if message.ReplyTo != "" {
			r.publishRPCErrorResponse(message, replyOnReplier)
		}
		return fmt.Errorf("message consumer returns error. err: %w", err)
	} else if res == nil {
		// nothing to return
		return nil
	}

	// check reply destination
	if message.ReplyTo == "" {
		// no place to reply send
		return nil
	}

	if replyOnReplier {
		resMsg, err := json.Marshal(res)
		if err != nil {
			// same as below: res and err stay out of the text
			return fmt.Errorf("could not marshal the response")
		}

		if err := r.replyOnReplierChannel(message, resMsg); err != nil {
			return fmt.Errorf("could not reply the message. err: %w", err)
		}
		return nil
	}

	channel, err := r.connection.Channel()
	if err != nil {
		return fmt.Errorf("could not create a channel. err: %w", err)
	}
	defer func() {
		_ = channel.Close()
	}()

	resMsg, err := json.Marshal(res)
	if err != nil {
		// res is the reply to a caller and can hold customer data (the Assistant
		// Builder's draft and prompt). It and err, which can quote it, stay out
		// of the text.
		return fmt.Errorf("could not marshal the response")
	}

	if err := channel.PublishWithContext(
		context.Background(),
		"",              // exchange
		message.ReplyTo, // routing key
		false,           // mandatory
		false,           // immediate
		amqp.Publishing{
			ContentType:   "text/plain",
			CorrelationId: message.CorrelationId,
			Body:          resMsg,
		}); err != nil {
		// res stays out of the text, for the same reason as above. err comes
		// from the broker client, not from the body.
		return fmt.Errorf("could not reply the message. err: %w", err)
	}

	return nil
}

// publishRPCErrorResponse sends a 500 error response back to the RPC caller.
// This prevents the caller from timing out when the handler returns an error
// without a response, which would otherwise be misinterpreted as a transport
// failure and trip the circuit breaker.
func (r *rabbit) publishRPCErrorResponse(message amqp.Delivery, replyOnReplier bool) {
	log := logrus.WithFields(logrus.Fields{
		"func": "publishRPCErrorResponse",
	})

	errRes := &sock.Response{StatusCode: 500}
	resMsg, err := json.Marshal(errRes)
	if err != nil {
		log.Errorf("Could not marshal error response. err: %v", err)
		return
	}

	if replyOnReplier {
		if err := r.replyOnReplierChannel(message, resMsg); err != nil {
			log.Errorf("Could not publish error response. err: %v", err)
		}
		return
	}

	channel, err := r.connection.Channel()
	if err != nil {
		log.Errorf("Could not create channel for error response. err: %v", err)
		return
	}
	defer func() {
		_ = channel.Close()
	}()

	if err := channel.PublishWithContext(
		context.Background(),
		"",              // exchange
		message.ReplyTo, // routing key
		false,           // mandatory
		false,           // immediate
		amqp.Publishing{
			ContentType:   "text/plain",
			CorrelationId: message.CorrelationId,
			Body:          resMsg,
		}); err != nil {
		log.Errorf("Could not publish error response. err: %v", err)
	}
}
