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

	"github.com/prometheus/client_golang/prometheus"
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

// publisherAtRiskWindow is the tumbling window of the publishes that a channel exception can still
// destroy (VOIP-1783). A publish is a socket write. When the broker closes the channel with an
// error, the close notification reaches the client after a round trip, and the messages written
// in between are discarded by the broker without any error to their callers.
const publisherAtRiskWindow = time.Second

// publisherChannel is one channel of the publisher with the number of messages published on it.
type publisherChannel struct {
	ch        amqpChannel
	published atomic.Int64

	// The publishes of the current and the previous at-risk window. They are written with the publisher lock held
	// and read by the close watcher, so the count is an estimate, not an exact figure.
	winStart  atomic.Int64 // unix nano of the first publish of the window
	winCount  atomic.Int64
	prevCount atomic.Int64 // publishes of the window before, 0 when that window is not the one right before
	lastPub   atomic.Int64 // unix nano of the last publish
}

// record counts a publish of the channel. The publisher lock must be held.
func (pc *publisherChannel) record(nowNano int64) {
	pc.published.Add(1)
	if since := nowNano - pc.winStart.Load(); since >= int64(publisherAtRiskWindow) {
		if since < 2*int64(publisherAtRiskWindow) {
			pc.prevCount.Store(pc.winCount.Load())
		} else {
			pc.prevCount.Store(0)
		}
		pc.winStart.Store(nowNano)
		pc.winCount.Store(1)
	} else {
		pc.winCount.Add(1)
	}
	pc.lastPub.Store(nowNano)
}

// atRisk returns the number of publishes of the current and the previous window, which is an upper
// bound of the publishes of the last window length. It is 0 when the last publish is older than
// the window.
func (pc *publisherChannel) atRisk(nowNano int64) int64 {
	if nowNano-pc.lastPub.Load() >= int64(publisherAtRiskWindow) {
		return 0
	}
	return pc.winCount.Load() + pc.prevCount.Load()
}

// publisherMetrics is the set of metrics and the log names of one publisherState instance. The
// publisher (events) and the replier (RPC responses, VOIP-1783) run the same code with their own set.
type publisherMetrics struct {
	name         string // used in log texts
	publishTime  *prometheus.HistogramVec
	openTime     *prometheus.HistogramVec
	opened       *prometheus.CounterVec
	channelError *prometheus.CounterVec
	publishError *prometheus.CounterVec
	atRisk       *prometheus.CounterVec // no label
}

var publisherMetricSet = &publisherMetrics{
	name:         "publisher",
	publishTime:  promPublisherPublishDuration,
	openTime:     promPublisherChannelOpenDuration,
	opened:       promPublisherChannelOpened,
	channelError: promPublisherChannelError,
	publishError: promPublisherPublishError,
	atRisk:       promPublisherPublishAtRisk,
}

var replierMetricSet = &publisherMetrics{
	name:         "replier",
	publishTime:  promReplierPublishDuration,
	openTime:     promReplierChannelOpenDuration,
	opened:       promReplierChannelOpened,
	channelError: promReplierChannelError,
	publishError: promReplierPublishError,
	atRisk:       promReplierPublishAtRisk,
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

	// the publish time is taken before the channel lock and a channel open, so the sojourn contains them (VOIP-1794).
	return r.publishTimed(&r.publisher, publisherMetricSet, exchange, key, amqp.Publishing{
		ContentType:  "text/plain",
		Body:         message,
		Headers:      publishedAtHeaders(time.Now().UnixNano()),
		DeliveryMode: amqp.Transient,
	})
}

// publishTimed publishes on the channel of p and records the duration and the errors of m.
func (r *rabbit) publishTimed(p *publisherState, m *publisherMetrics, exchange, key string, pub amqp.Publishing) error {
	start := p.timeNow()
	stage, err := r.publishOn(p, m, exchange, key, pub)
	elapsed := p.timeNow().Sub(start).Seconds()
	if err != nil {
		m.publishError.WithLabelValues(stage).Inc()
		m.publishTime.WithLabelValues(publisherResultError).Observe(elapsed)
		return err
	}
	m.publishTime.WithLabelValues(publisherResultOK).Observe(elapsed)

	return nil
}

// publishOn publishes pub on the channel of p, opening the channel when needed.
func (r *rabbit) publishOn(p *publisherState, m *publisherMetrics, exchange, key string, pub amqp.Publishing) (string, error) {
	p.mu.Lock()
	pc, err := r.channelGetLocked(p, m)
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
		pub,
	)
	if err != nil {
		p.discardLocked(publisherReasonPublishError)
		p.mu.Unlock()

		// Close may wait for the broker, so it runs outside the lock and the caller. A channel that
		// is already closed needs no Close.
		if !pc.ch.IsClosed() {
			go func() { _ = pc.ch.Close() }()
		}
		return publisherStagePublish, fmt.Errorf("could not send a message on the %s channel. err: %w", m.name, err)
	}
	pc.record(p.timeNow().UnixNano())
	p.mu.Unlock()

	return "", nil
}

// discardLocked drops the current channel and keeps the reason of the next open. p.mu must be held.
func (p *publisherState) discardLocked(reason string) {
	p.pc = nil
	p.conn = nil
	p.pendingReason = reason
}

// channelGetLocked returns the open publisher channel, opening a new one when there is
// none, it was closed or the connection was replaced. p.mu must be held.
func (r *rabbit) channelGetLocked(p *publisherState, m *publisherMetrics) (*publisherChannel, error) {
	conn := r.connectionGet()
	if conn == nil {
		return nil, fmt.Errorf("no rabbitmq connection for the %s channel", m.name)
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
		return nil, fmt.Errorf("could not create a channel for the %s. err: %w", m.name, err)
	}

	pc := &publisherChannel{ch: ch}
	// The notify channel must always be drained: amqp091 v1.10.0 blocks the channel shutdown on an
	// unread notify channel and v1.14.0 delays the notification.
	notify := ch.NotifyClose(make(chan *amqp.Error, 1))
	// The log of each instance names its own watcher function.
	if m == replierMetricSet {
		go r.replierChannelWatch(pc, notify)
	} else {
		go r.publisherChannelWatch(pc, notify)
	}

	m.openTime.WithLabelValues(reason).Observe(p.timeNow().Sub(start).Seconds())
	m.opened.WithLabelValues(reason).Inc()

	p.conn = conn
	p.pc = pc
	p.pendingReason = ""

	return pc, nil
}

// publisherChannelWatch drains the close notifications of a publisher channel until the notify
// channel is closed. A close with an error is counted and logged.
func (r *rabbit) publisherChannelWatch(pc *publisherChannel, notify <-chan *amqp.Error) {
	r.channelWatch(&r.publisher, publisherMetricSet, "publisherChannelWatch", pc, notify)
}

// replierChannelWatch is publisherChannelWatch of the replier channel.
func (r *rabbit) replierChannelWatch(pc *publisherChannel, notify <-chan *amqp.Error) {
	r.channelWatch(&r.replier, replierMetricSet, "replierChannelWatch", pc, notify)
}

func (r *rabbit) channelWatch(p *publisherState, m *publisherMetrics, funcName string, pc *publisherChannel, notify <-chan *amqp.Error) {
	for e := range notify {
		if e == nil {
			continue
		}

		m.channelError.WithLabelValues(strconv.Itoa(e.Code)).Inc()

		now := p.timeNow().UnixNano()
		atRisk := pc.atRisk(now)

		log := logrus.WithFields(logrus.Fields{
			"func":      funcName,
			"code":      e.Code,
			"reason":    e.Reason,
			"server":    e.Server,
			"recover":   e.Recover,
			"published": pc.published.Load(),
		})

		last := p.lastWarn.Load()
		if now-last >= int64(publisherWarnInterval) && p.lastWarn.CompareAndSwap(last, now) {
			log.Warnf("The %s channel was closed with an error.", m.name)
		} else {
			log.Debugf("The %s channel was closed with an error.", m.name)
		}

		// The messages written to this channel just before the close can be discarded by the broker
		// without an error to their callers (VOIP-1783). This is the one record of that loss, so it
		// is not rate limited and it is an error.
		if atRisk > 0 {
			m.atRisk.WithLabelValues().Add(float64(atRisk))
			log.WithField("at_risk", atRisk).Errorf("The %s channel was closed with an error and about %d recent publishes on it can be lost.", m.name, atRisk)
		}
	}
}
