package rabbitmqhandler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"monorepo/bin-common-handler/models/sock"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/sirupsen/logrus"
)

// replyToDirect is the pseudo queue of the RabbitMQ direct reply-to. A consumer on it receives the
// responses to the requests that the same channel published with this ReplyTo.
const replyToDirect = "amq.rabbitmq.reply-to"

// ErrRPCChannelClosed ends a waiting RPC when the RPC channel closes before the response arrives
// (channel error, lost connection, close of the handler or a cancel of the consumer by the broker).
var ErrRPCChannelClosed = errors.New("the rpc channel was closed before the response arrived")

const (
	rpcResultOK       = "ok"
	rpcResultTimeout  = "timeout"
	rpcResultCanceled = "canceled"
	rpcResultError    = "error"
)

// rpcResult is the end of one waiting RPC: the response body or an error.
type rpcResult struct {
	body []byte
	err  error
}

// rpcChannel is one channel of the RPC caller with the RPCs that wait for a response on it.
type rpcChannel struct {
	ch amqpChannel

	pendMu sync.Mutex
	pend   map[string]chan rpcResult
	closed bool
}

// register adds a waiting RPC. It returns false when the channel is already closed, so that a
// request is never registered on a channel whose dispatcher has ended.
func (rc *rpcChannel) register(id string, res chan rpcResult) bool {
	rc.pendMu.Lock()
	defer rc.pendMu.Unlock()

	if rc.closed {
		return false
	}
	rc.pend[id] = res
	return true
}

// unregister removes a waiting RPC, for a timeout or a failed publish.
func (rc *rpcChannel) unregister(id string) {
	rc.pendMu.Lock()
	delete(rc.pend, id)
	rc.pendMu.Unlock()
}

// deliver hands a response to the RPC that waits for it. A response with no waiting RPC is dropped
// and counted.
func (rc *rpcChannel) deliver(id string, body []byte) {
	rc.pendMu.Lock()
	res, ok := rc.pend[id]
	delete(rc.pend, id)
	rc.pendMu.Unlock()

	if !ok {
		promRPCUnmatchedReply.WithLabelValues().Inc()
		return
	}

	// The buffer of res is 1 and an entry is removed before it is sent to, so this never blocks.
	res <- rpcResult{body: body}
}

// fail marks the channel closed and ends every waiting RPC with ErrRPCChannelClosed. It is safe to
// call more than once.
func (rc *rpcChannel) fail() {
	rc.pendMu.Lock()
	rc.closed = true
	pend := rc.pend
	rc.pend = make(map[string]chan rpcResult)
	rc.pendMu.Unlock()

	for _, res := range pend {
		promRPCAborted.WithLabelValues().Inc()
		res <- rpcResult{err: ErrRPCChannelClosed}
	}
}

func (rc *rpcChannel) isClosed() bool {
	rc.pendMu.Lock()
	defer rc.pendMu.Unlock()
	return rc.closed
}

// rpcState is the state of the RPC channel (VOIP-1783). The zero value is usable.
//
// The sem is a lock with capacity 1. It makes the channel acquire, the registration of the waiting
// RPC and the publish of the request one critical section, and a waiting caller leaves it when its
// ctx ends. Lock order: sem then rabbit.mu (through connectionGet) and never the reverse.
type rpcState struct {
	once   sync.Once
	sem    chan struct{}
	prefix string // random prefix of the correlation ids of this process
	seq    atomic.Uint64

	conn          amqpConnection // connection that rc was opened on. Compared by identity.
	rc            *rpcChannel
	pendingReason string // reason of the next open, set when a channel was discarded

	now func() time.Time // test hook, nil means time.Now
}

func (s *rpcState) init() {
	s.once.Do(func() {
		s.sem = make(chan struct{}, 1)

		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			// The prefix only keeps the ids of two processes apart on a shared reply queue, and a direct
			// reply-to is private to the channel, so a fixed prefix is still correct.
			logrus.Warnf("Could not read random bytes for the rpc correlation prefix. err: %v", err)
		}
		s.prefix = hex.EncodeToString(b)
	})
}

func (s *rpcState) timeNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *rpcState) nextID() string {
	return s.prefix + "-" + strconv.FormatUint(s.seq.Add(1), 10)
}

// discardLocked drops the current channel and keeps the reason of the next open. The sem must be held.
func (s *rpcState) discardLocked(reason string) {
	s.rc = nil
	s.conn = nil
	s.pendingReason = reason
}

// RequestPublishOnRPCChannel publishes the request like RequestPublish and returns the response,
// but on one long-lived channel and with the RabbitMQ direct reply-to, instead of a channel and a
// response queue for each call.
//
// Differences from RequestPublish: the response is matched by CorrelationId, a channel that closes
// before the response arrives ends the call with ErrRPCChannelClosed, and a failed publish or open
// is not retried. The ctx limits the wait for the channel lock and the wait for the response, not
// the channel open and the publish itself, as RequestPublish does not limit them either.
func (r *rabbit) RequestPublishOnRPCChannel(ctx context.Context, queueName string, req *sock.Request) (*sock.Response, error) {
	reqMsg, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("could not marshal the message. err: %w", err)
	}

	s := &r.rpc
	s.init()

	publishedAt := time.Now().UnixNano() // taken before the semaphore wait and a channel open, so the sojourn contains them (VOIP-1794)
	start := s.timeNow()
	body, err := r.rpcRoundTrip(ctx, queueName, reqMsg, publishedAt)
	if err == nil {
		var response sock.Response
		if errUnmarshal := json.Unmarshal(body, &response); errUnmarshal != nil {
			err = errUnmarshal
		} else {
			promRPCDuration.WithLabelValues(rpcResultOK).Observe(s.timeNow().Sub(start).Seconds())
			return &response, nil
		}
	}

	result := rpcResultError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		result = rpcResultTimeout
	case errors.Is(err, context.Canceled):
		result = rpcResultCanceled
	}
	promRPCDuration.WithLabelValues(result).Observe(s.timeNow().Sub(start).Seconds())

	return nil, err
}

// rpcRoundTrip publishes the request on the RPC channel and waits for the response body.
func (r *rabbit) rpcRoundTrip(ctx context.Context, queueName string, reqMsg []byte, publishedAt int64) ([]byte, error) {
	s := &r.rpc

	// select picks at random when both are ready, so a canceled ctx is checked first.
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	waitStart := s.timeNow()
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		// the wait that ended the call is the one the metric must not miss
		promRPCLockWait.WithLabelValues().Observe(s.timeNow().Sub(waitStart).Seconds())
		return nil, ctx.Err()
	}
	promRPCLockWait.WithLabelValues().Observe(s.timeNow().Sub(waitStart).Seconds())

	id := s.nextID()
	res := make(chan rpcResult, 1)

	rc, err := r.rpcRegisterAndPublishLocked(queueName, reqMsg, id, publishedAt, res) //nolint:contextcheck // the publish intentionally ignores ctx, which bounds the lock wait and the response wait
	<-s.sem
	if err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		// A response that arrives later finds no waiting RPC and is dropped.
		rc.unregister(id)
		return nil, ctx.Err()
	case result := <-res:
		if result.err != nil {
			return nil, result.err
		}
		return result.body, nil
	}
}

// rpcRegisterAndPublishLocked gets the channel, registers the waiting RPC on it and publishes the
// request on the same channel. The sem must be held.
func (r *rabbit) rpcRegisterAndPublishLocked(queueName string, reqMsg []byte, id string, publishedAt int64, res chan rpcResult) (*rpcChannel, error) {
	s := &r.rpc

	rc, err := r.rpcChannelGetLocked()
	if err != nil {
		promRPCError.WithLabelValues(publisherStageOpen).Inc()
		return nil, err
	}

	if !rc.register(id, res) {
		// The channel closed after it was checked. Open another one, once.
		if s.rc == rc {
			s.discardLocked(publisherReasonClosed)
		}
		rc, err = r.rpcChannelGetLocked()
		if err != nil {
			promRPCError.WithLabelValues(publisherStageOpen).Inc()
			return nil, err
		}
		if !rc.register(id, res) {
			promRPCError.WithLabelValues(publisherStageOpen).Inc()
			return nil, ErrRPCChannelClosed
		}
	}

	// context.Background() is intentional, same as RequestPublish: the publish is a socket write
	// and the ctx of the caller bounds the wait for the response.
	err = rc.ch.PublishWithContext( //nolint:contextcheck // see above
		context.Background(),
		"",
		queueName,
		false,
		false,
		amqp.Publishing{
			ContentType:   "text/plain",
			ReplyTo:       replyToDirect,
			CorrelationId: id,
			Body:          reqMsg,
			Headers:       publishedAtHeaders(publishedAt),
		},
	)
	if err != nil {
		promRPCError.WithLabelValues(publisherStagePublish).Inc()
		rc.unregister(id)
		if s.rc == rc {
			s.discardLocked(publisherReasonPublishError)
		}

		// The other RPCs that wait on this channel end now instead of when the close arrives.
		rc.fail()
		// Close may wait for the broker, so it runs outside the lock and the caller. A channel that
		// is already closed needs no Close.
		if !rc.ch.IsClosed() {
			go func() { _ = rc.ch.Close() }()
		}
		return nil, fmt.Errorf("could not send a message on the rpc channel. err: %w", err)
	}

	return rc, nil
}

// rpcChannelGetLocked returns the open RPC channel, opening a new one when there is none, it was
// closed or the connection was replaced. The sem must be held.
func (r *rabbit) rpcChannelGetLocked() (*rpcChannel, error) {
	s := &r.rpc

	conn := r.connectionGet()
	if conn == nil {
		return nil, fmt.Errorf("no rabbitmq connection for the rpc channel")
	}

	if s.rc != nil {
		switch {
		case s.conn != conn:
			// The old connection is gone, so is its channel. Its dispatcher ends the waiting RPCs.
			s.discardLocked(publisherReasonConnectionChanged)
		case s.rc.isClosed() || s.rc.ch.IsClosed():
			s.discardLocked(publisherReasonClosed)
		default:
			return s.rc, nil
		}
	}

	reason := s.pendingReason
	if reason == "" {
		reason = publisherReasonInitial
	}

	start := s.timeNow()
	ch, err := conn.Channel()
	if err != nil {
		// keep the reason for the open that succeeds
		s.pendingReason = reason
		return nil, fmt.Errorf("could not create a channel for the rpc. err: %w", err)
	}

	// The notify channel must always be drained: amqp091 v1.10.0 blocks the channel shutdown on an
	// unread notify channel and v1.14.0 delays the notification.
	notify := ch.NotifyClose(make(chan *amqp.Error, 1))
	go rpcChannelWatch(notify)

	// Consume is the only synchronous call on this channel after it is shared. amqp091 does not lock
	// between the send and the receive of a synchronous call, so none may run concurrently.
	deliveries, err := ch.Consume(replyToDirect, "", true, false, false, false, nil)
	if err != nil {
		s.pendingReason = reason
		if !ch.IsClosed() {
			go func() { _ = ch.Close() }()
		}
		return nil, fmt.Errorf("could not consume the direct reply-to. err: %w", err)
	}

	rc := &rpcChannel{ch: ch, pend: make(map[string]chan rpcResult)}
	go rpcDispatch(rc, deliveries)

	promRPCChannelOpenDuration.WithLabelValues(reason).Observe(s.timeNow().Sub(start).Seconds())
	promRPCChannelOpened.WithLabelValues(reason).Inc()

	s.conn = conn
	s.rc = rc
	s.pendingReason = ""

	return rc, nil
}

// rpcDispatch hands the responses of a channel to the waiting RPCs. When the deliveries close (the
// channel or the connection closed, or the broker canceled the consumer) it ends the waiting RPCs
// and closes the channel when it is still open.
func rpcDispatch(rc *rpcChannel, deliveries <-chan amqp.Delivery) {
	for d := range deliveries {
		rc.deliver(d.CorrelationId, d.Body)
	}

	rc.fail()
	if !rc.ch.IsClosed() {
		_ = rc.ch.Close()
	}
}

// rpcChannelWatch drains the close notifications of an RPC channel, counts a close with an error by
// its code and logs it as an error. The waiting RPCs are ended by rpcDispatch, so no request is lost
// without an error to its caller.
func rpcChannelWatch(notify <-chan *amqp.Error) {
	for e := range notify {
		if e == nil {
			continue
		}

		promRPCChannelError.WithLabelValues(strconv.Itoa(e.Code)).Inc()

		logrus.WithFields(logrus.Fields{
			"func":    "rpcChannelWatch",
			"code":    e.Code,
			"reason":  e.Reason,
			"server":  e.Server,
			"recover": e.Recover,
		}).Error("The rpc channel was closed with an error.")
	}
}
