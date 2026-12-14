package rabbitmqhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"monorepo/bin-common-handler/models/sock"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/sirupsen/logrus"
)

// Reasons of a publisher channel open.
const (
	publisherReasonInitial           = "initial"
	publisherReasonClosed            = "closed"
	publisherReasonConnectionChanged = "connection_changed"
	publisherReasonPublishError      = "publish_error"
)

const (
	publisherResultOK    = "ok"
	publisherResultError = "error"

	publisherStageOpen    = "open"
	publisherStagePublish = "publish"

	// publisherWarnInterval limits the Warn log of a channel close notification, so that a
	// permanent error (for example a missing exchange) that closes the channel for every event
	// does not flood the log. The counter is not limited.
	publisherWarnInterval = time.Second
)

// publisherChannel is one channel of the publisher with the number of messages published on it.
type publisherChannel struct {
	ch        amqpChannel
	published atomic.Int64
}

// publisherState is the state of the publish-only channel (VOIP-1782). The zero value is usable.
//
// mu serializes the channel acquire and the publish. Lock order: mu then rabbit.mu (through
// connectionGet) and never the reverse.
type publisherState struct {
	mu            sync.Mutex
	conn          amqpConnection // connection that pc was opened on. Compared by identity, so it must be a pointer type.
	pc            *publisherChannel
	pendingReason string // reason of the next open, set when a channel was discarded

	lastWarn atomic.Int64     // unix nano of the last Warn log of a close notification
	now      func() time.Time // test hook, nil means time.Now
}

func (p *publisherState) timeNow() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// EventPublishOnPublisherChannel publishes the event with the same exchange, key, body and
// properties as EventPublish, but on one long-lived publish-only channel instead of a channel
// opened and closed for each call.
//
// Differences from EventPublish: the call returns when the message is written to the socket, not
// after the broker handled the channel close, and a server side channel error (for example a
// missing exchange) is not seen by the caller. The channel is reopened by the next call after it
// is closed, the connection is replaced or a publish fails. A failed publish is not retried.
func (r *rabbit) EventPublishOnPublisherChannel(exchange string, key string, evt *sock.Event) error {
	message, err := json.Marshal(evt)
	if err != nil {
		return err
	}

	p := &r.publisher
	start := p.timeNow()
	stage, err := r.publishOnPublisherChannel(exchange, key, message)
	elapsed := p.timeNow().Sub(start).Seconds()
	if err != nil {
		promPublisherPublishError.WithLabelValues(stage).Inc()
		promPublisherPublishDuration.WithLabelValues(publisherResultError).Observe(elapsed)
		return err
	}
	promPublisherPublishDuration.WithLabelValues(publisherResultOK).Observe(elapsed)

	return nil
}

func (r *rabbit) publishOnPublisherChannel(exchange, key string, message []byte) (string, error) {
	p := &r.publisher

	p.mu.Lock()
	pc, err := r.publisherChannelGetLocked()
	if err != nil {
		p.mu.Unlock()
		return publisherStageOpen, err
	}

	// context.Background() is intentional, same as publishExchange: the publish is a socket write.
	err = pc.ch.PublishWithContext(
		context.Background(),
		exchange,
		key,
		false,
		false,
		amqp.Publishing{
			ContentType:  "text/plain",
			Body:         message,
			DeliveryMode: amqp.Transient,
		},
	)
	if err != nil {
		p.discardLocked(publisherReasonPublishError)
		p.mu.Unlock()

		// Close may wait for the broker, so it runs outside the lock and the caller. A channel that
		// is already closed needs no Close.
		if !pc.ch.IsClosed() {
			go func() { _ = pc.ch.Close() }()
		}
		return publisherStagePublish, fmt.Errorf("could not send a message on the publisher channel. err: %w", err)
	}
	pc.published.Add(1)
	p.mu.Unlock()

	return "", nil
}

// discardLocked drops the current channel and keeps the reason of the next open. p.mu must be held.
func (p *publisherState) discardLocked(reason string) {
	p.pc = nil
	p.conn = nil
	p.pendingReason = reason
}

// publisherChannelGetLocked returns the open publisher channel, opening a new one when there is
// none, it was closed or the connection was replaced. p.mu must be held.
func (r *rabbit) publisherChannelGetLocked() (*publisherChannel, error) {
	p := &r.publisher

	conn := r.connectionGet()
	if conn == nil {
		return nil, fmt.Errorf("no rabbitmq connection for the publisher channel")
	}

	if p.pc != nil {
		switch {
		case p.conn != conn:
			// The old connection is gone, so is its channel. Close is not needed.
			p.discardLocked(publisherReasonConnectionChanged)
		case p.pc.ch.IsClosed():
			p.discardLocked(publisherReasonClosed)
		default:
			return p.pc, nil
		}
	}

	reason := p.pendingReason
	if reason == "" {
		reason = publisherReasonInitial
	}

	start := p.timeNow()
	ch, err := conn.Channel()
	if err != nil {
		// keep the reason for the open that succeeds
		p.pendingReason = reason
		return nil, fmt.Errorf("could not create a channel for the publisher. err: %w", err)
	}

	pc := &publisherChannel{ch: ch}
	// The notify channel must always be drained: amqp091 v1.10.0 blocks the channel shutdown on an
	// unread notify channel and v1.14.0 delays the notification.
	notify := ch.NotifyClose(make(chan *amqp.Error, 1))
	go r.publisherChannelWatch(pc, notify)

	promPublisherChannelOpenDuration.WithLabelValues(reason).Observe(p.timeNow().Sub(start).Seconds())
	promPublisherChannelOpened.WithLabelValues(reason).Inc()

	p.conn = conn
	p.pc = pc
	p.pendingReason = ""

	return pc, nil
}

// publisherChannelWatch drains the close notifications of a publisher channel until the notify
// channel is closed. A close with an error is counted and logged.
func (r *rabbit) publisherChannelWatch(pc *publisherChannel, notify <-chan *amqp.Error) {
	p := &r.publisher
	for e := range notify {
		if e == nil {
			continue
		}

		promPublisherChannelError.WithLabelValues(strconv.Itoa(e.Code)).Inc()

		log := logrus.WithFields(logrus.Fields{
			"func":      "publisherChannelWatch",
			"code":      e.Code,
			"reason":    e.Reason,
			"server":    e.Server,
			"recover":   e.Recover,
			"published": pc.published.Load(),
		})

		now := p.timeNow().UnixNano()
		last := p.lastWarn.Load()
		if now-last >= int64(publisherWarnInterval) && p.lastWarn.CompareAndSwap(last, now) {
			log.Warn("The publisher channel was closed with an error.")
		} else {
			log.Debug("The publisher channel was closed with an error.")
		}
	}
}
