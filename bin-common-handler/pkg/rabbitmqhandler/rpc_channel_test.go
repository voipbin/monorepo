package rabbitmqhandler

import (
	"context"
	"encoding/json"
	"errors"
	"monorepo/bin-common-handler/models/sock"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/sirupsen/logrus"
)

// rpcMockChannel is a strict amqpChannel for the RPC channel: only Consume (once, on the direct
// reply-to), PublishWithContext, IsClosed, NotifyClose and Close are allowed. Any other call fails
// the test, which is the "no synchronous call on a shared channel" rule of VOIP-1783.
type rpcMockChannel struct {
	t *testing.T

	mu         sync.Mutex
	closed     bool
	closeCalls int
	consumeN   int
	consumeErr error
	publishErr error
	published  []amqp.Publishing
	keys       []string
	deliveries chan amqp.Delivery
	delivOnce  sync.Once
	notify     chan *amqp.Error

	// onPublish runs for each accepted publish, outside the lock. A test uses it to answer.
	onPublish func(msg amqp.Publishing)

	// keepDeliveries makes Close leave the deliveries open, so that only the code under test can
	// end the waiting RPCs of the channel.
	keepDeliveries bool
}

func newRPCMockChannel(t *testing.T) *rpcMockChannel {
	return &rpcMockChannel{t: t, deliveries: make(chan amqp.Delivery, 64)}
}

func (c *rpcMockChannel) Close() error {
	c.mu.Lock()
	c.closeCalls++
	already := c.closed
	c.closed = true
	n := c.notify
	c.mu.Unlock()
	if !already {
		if !c.keepDeliveries {
			c.delivOnce.Do(func() { close(c.deliveries) })
		}
		if n != nil {
			close(n)
		}
	}
	return nil
}

func (c *rpcMockChannel) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// breakChannel closes the channel the way the broker does: the deliveries and the notify channel close.
func (c *rpcMockChannel) breakChannel() { _ = c.Close() }

// cancelConsumer closes only the deliveries, as a consumer cancel of the broker does.
func (c *rpcMockChannel) cancelConsumer() { c.delivOnce.Do(func() { close(c.deliveries) }) }

func (c *rpcMockChannel) NotifyClose(n chan *amqp.Error) chan *amqp.Error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notify = n
	return n
}

func (c *rpcMockChannel) Consume(queue, consumer string, autoAck, exclusive, noLocal, noWait bool, args amqp.Table) (<-chan amqp.Delivery, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.consumeN++
	if queue != replyToDirect || !autoAck {
		c.t.Errorf("Consume(%q, autoAck=%v) is not the direct reply-to with auto ack", queue, autoAck)
	}
	if c.consumeErr != nil {
		return nil, c.consumeErr
	}
	return c.deliveries, nil
}

func (c *rpcMockChannel) PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error {
	c.mu.Lock()
	if c.publishErr != nil {
		err := c.publishErr
		c.mu.Unlock()
		return err
	}
	c.published = append(c.published, msg)
	c.keys = append(c.keys, exchange+"|"+key)
	fn := c.onPublish
	c.mu.Unlock()

	if fn != nil {
		fn(msg)
	}
	return nil
}

func (c *rpcMockChannel) publishedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.published)
}

func (c *rpcMockChannel) closeCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeCalls
}

// reply delivers a response to the request msg.
func (c *rpcMockChannel) reply(corr string, status int) {
	body, _ := json.Marshal(&sock.Response{StatusCode: status})
	c.deliveries <- amqp.Delivery{CorrelationId: corr, Body: body}
}

func (c *rpcMockChannel) Qos(int, int, bool) error {
	c.t.Error("Qos on the RPC channel")
	return nil
}
func (c *rpcMockChannel) QueueBind(string, string, string, bool, amqp.Table) error {
	c.t.Error("QueueBind on the RPC channel")
	return nil
}
func (c *rpcMockChannel) QueueUnbind(string, string, string, amqp.Table) error {
	c.t.Error("QueueUnbind on the RPC channel")
	return nil
}
func (c *rpcMockChannel) QueueDelete(string, bool, bool, bool) (int, error) {
	c.t.Error("QueueDelete on the RPC channel")
	return 0, nil
}
func (c *rpcMockChannel) ExchangeDeclare(string, string, bool, bool, bool, bool, amqp.Table) error {
	c.t.Error("ExchangeDeclare on the RPC channel")
	return nil
}
func (c *rpcMockChannel) QueueDeclare(string, bool, bool, bool, bool, amqp.Table) (amqp.Queue, error) {
	c.t.Error("QueueDeclare on the RPC channel (a response queue is what VOIP-1783 removes)")
	return amqp.Queue{}, nil
}

type rpcMockConn struct {
	mu       sync.Mutex
	channels []*rpcMockChannel
	opened   int
	openErr  error
}

func (c *rpcMockConn) Channel() (amqpChannel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.openErr != nil {
		return nil, c.openErr
	}
	if c.opened >= len(c.channels) {
		return nil, errors.New("no more channels")
	}
	ch := c.channels[c.opened]
	c.opened++
	return ch, nil
}
func (c *rpcMockConn) Close() error                                    { return nil }
func (c *rpcMockConn) NotifyClose(r chan *amqp.Error) chan *amqp.Error { return r }
func (c *rpcMockConn) openedCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.opened
}

func rpcReq() *sock.Request {
	return &sock.Request{URI: "/v1/test", Method: sock.RequestMethodGet}
}

// echoOnPublish answers every request on ch with the status code 200 and its correlation id.
func echoOnPublish(ch *rpcMockChannel) {
	ch.onPublish = func(msg amqp.Publishing) { ch.reply(msg.CorrelationId, 200) }
}

func rpcResultCount(result string) uint64 {
	return histCount(promRPCDuration, result)
}

func Test_RequestPublishOnRPCChannel_reuseAndWire(t *testing.T) {
	ch := newRPCMockChannel(t)
	echoOnPublish(ch)
	conn := &rpcMockConn{channels: []*rpcMockChannel{ch}}
	r := newPubRabbit(conn)

	openedBefore := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonInitial))
	okBefore := rpcResultCount(rpcResultOK)

	ids := map[string]bool{}
	for i := 0; i < 5; i++ {
		res, err := r.RequestPublishOnRPCChannel(context.Background(), "q.test", rpcReq())
		if err != nil || res == nil || res.StatusCode != 200 {
			t.Fatalf("call %d: res=%v err=%v", i, res, err)
		}
	}

	if conn.openedCount() != 1 || ch.consumeN != 1 {
		t.Errorf("Wrong match. opened=%d consume=%d, want 1 and 1", conn.openedCount(), ch.consumeN)
	}
	if d := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonInitial)) - openedBefore; d != 1 {
		t.Errorf("Wrong match. initial opened delta=%v, want 1", d)
	}
	if d := rpcResultCount(rpcResultOK) - okBefore; d != 5 {
		t.Errorf("Wrong match. ok durations delta=%d, want 5", d)
	}
	for i, m := range ch.published {
		if m.ReplyTo != replyToDirect || m.ContentType != "text/plain" || m.CorrelationId == "" || ch.keys[i] != "|q.test" {
			t.Errorf("Wrong match. publishing %d: %+v key=%s", i, m, ch.keys[i])
		}
		if ids[m.CorrelationId] {
			t.Errorf("Wrong match. correlation id %s was reused", m.CorrelationId)
		}
		ids[m.CorrelationId] = true
	}
}

func Test_RequestPublishOnRPCChannel_concurrentMatching(t *testing.T) {
	ch := newRPCMockChannel(t)
	// Answer out of order: the status code of the response is derived from the request body.
	ch.onPublish = func(msg amqp.Publishing) {
		var req sock.Request
		_ = json.Unmarshal(msg.Body, &req)
		var status int
		_ = json.Unmarshal(req.Data, &status)
		go ch.reply(msg.CorrelationId, status)
	}
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})

	const n = 200
	var wg sync.WaitGroup
	var bad atomic.Int32
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := &sock.Request{URI: "/v1/x", Method: sock.RequestMethodPost, Data: json.RawMessage(jsonInt(1000 + i))}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			res, err := r.RequestPublishOnRPCChannel(ctx, "q", req)
			if err != nil || res.StatusCode != 1000+i {
				bad.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if bad.Load() != 0 {
		t.Errorf("Wrong match. %d of %d responses were not matched to their request", bad.Load(), n)
	}
	if got := len(ch.published); got != n {
		t.Errorf("Wrong match. published=%d, want %d", got, n)
	}
}

func jsonInt(i int) string { b, _ := json.Marshal(i); return string(b) }

func Test_RequestPublishOnRPCChannel_timeoutAndLateReply(t *testing.T) {
	ch := newRPCMockChannel(t)
	var lastCorr atomic.Value
	ch.onPublish = func(msg amqp.Publishing) { lastCorr.Store(msg.CorrelationId) }
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})

	timeoutBefore := rpcResultCount(rpcResultTimeout)
	unmatchedBefore := counterValue(promRPCUnmatchedReply.WithLabelValues())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wrong match. err=%v, want DeadlineExceeded", err)
	}
	if d := rpcResultCount(rpcResultTimeout) - timeoutBefore; d != 1 {
		t.Errorf("Wrong match. timeout delta=%d, want 1", d)
	}

	// pend is empty after the timeout.
	ch2rc := r.rpc.rc
	ch2rc.pendMu.Lock()
	left := len(ch2rc.pend)
	ch2rc.pendMu.Unlock()
	if left != 0 {
		t.Errorf("Wrong match. %d waiting entries remain after the timeout", left)
	}

	// The late response is dropped and counted, and does not reach a later request.
	ch.reply(lastCorr.Load().(string), 200)
	deadline := time.Now().Add(2 * time.Second)
	for counterValue(promRPCUnmatchedReply.WithLabelValues())-unmatchedBefore < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if d := counterValue(promRPCUnmatchedReply.WithLabelValues()) - unmatchedBefore; d != 1 {
		t.Errorf("Wrong match. unmatched delta=%v, want 1", d)
	}

	echoOnPublish(ch)
	res, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq())
	if err != nil || res.StatusCode != 200 {
		t.Errorf("Wrong match. next call res=%v err=%v", res, err)
	}
}

func Test_RequestPublishOnRPCChannel_canceled(t *testing.T) {
	ch := newRPCMockChannel(t)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	before := rpcResultCount(rpcResultCanceled)

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wrong match. err=%v, want Canceled", err)
	}
	if d := rpcResultCount(rpcResultCanceled) - before; d != 1 {
		t.Errorf("Wrong match. canceled delta=%d, want 1", d)
	}
}

func Test_RequestPublishOnRPCChannel_unknownCorrelationDropped(t *testing.T) {
	ch := newRPCMockChannel(t)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	before := counterValue(promRPCUnmatchedReply.WithLabelValues())

	ch.onPublish = func(msg amqp.Publishing) {
		ch.reply("not-a-known-id", 500) // must not be taken for the response of the request
		ch.reply("", 500)
		ch.reply(msg.CorrelationId, 200)
	}
	res, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq())
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("Wrong match. res=%v err=%v", res, err)
	}
	if d := counterValue(promRPCUnmatchedReply.WithLabelValues()) - before; d != 2 {
		t.Errorf("Wrong match. unmatched delta=%v, want 2", d)
	}
}

func Test_RequestPublishOnRPCChannel_channelClosedEndsWaiters(t *testing.T) {
	ch := newRPCMockChannel(t)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	abortedBefore := counterValue(promRPCAborted.WithLabelValues())
	errBefore := rpcResultCount(rpcResultError)

	const n = 3
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
			errs <- err
		}()
	}
	for ch.publishedCount() < n {
		time.Sleep(time.Millisecond)
	}

	start := time.Now()
	ch.breakChannel()
	for i := 0; i < n; i++ {
		if err := <-errs; !errors.Is(err, ErrRPCChannelClosed) {
			t.Errorf("Wrong match. err=%v, want ErrRPCChannelClosed", err)
		}
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("Wrong match. the waiters ended after %v, they must not wait for their ctx", time.Since(start))
	}
	if d := counterValue(promRPCAborted.WithLabelValues()) - abortedBefore; d != n {
		t.Errorf("Wrong match. aborted delta=%v, want %d", d, n)
	}
	if d := rpcResultCount(rpcResultError) - errBefore; d != n {
		t.Errorf("Wrong match. error durations delta=%d, want %d", d, n)
	}
}

func Test_RequestPublishOnRPCChannel_reopenAfterClose(t *testing.T) {
	ch1, ch2 := newRPCMockChannel(t), newRPCMockChannel(t)
	echoOnPublish(ch1)
	echoOnPublish(ch2)
	conn := &rpcMockConn{channels: []*rpcMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatal(err)
	}
	before := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonClosed))
	ch1.breakChannel()
	// the dispatcher marks the channel closed asynchronously
	deadline := time.Now().Add(2 * time.Second)
	for !r.rpc.rc.isClosed() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatal(err)
	}
	if ch2.publishedCount() != 1 || conn.openedCount() != 2 {
		t.Errorf("Wrong match. ch2=%d opened=%d", ch2.publishedCount(), conn.openedCount())
	}
	if d := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonClosed)) - before; d != 1 {
		t.Errorf("Wrong match. closed reopen delta=%v, want 1", d)
	}
}

func Test_RequestPublishOnRPCChannel_connectionChanged(t *testing.T) {
	ch1, ch2 := newRPCMockChannel(t), newRPCMockChannel(t)
	echoOnPublish(ch1)
	echoOnPublish(ch2)
	conn1 := &rpcMockConn{channels: []*rpcMockChannel{ch1}}
	conn2 := &rpcMockConn{channels: []*rpcMockChannel{ch2}}
	r := newPubRabbit(conn1)

	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatal(err)
	}
	before := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonConnectionChanged))

	// A reconnect replaces the connection. The channel of the old connection is still open here, so
	// only the comparison of the connections can tell.
	r.mu.Lock()
	r.connection = conn2
	r.mu.Unlock()

	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatal(err)
	}
	if ch2.publishedCount() != 1 || ch1.publishedCount() != 1 {
		t.Errorf("Wrong match. ch1=%d ch2=%d, want 1 and 1", ch1.publishedCount(), ch2.publishedCount())
	}
	if d := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonConnectionChanged)) - before; d != 1 {
		t.Errorf("Wrong match. connection_changed delta=%v, want 1", d)
	}
}

func Test_RequestPublishOnRPCChannel_publishError(t *testing.T) {
	ch1, ch2 := newRPCMockChannel(t), newRPCMockChannel(t)
	echoOnPublish(ch2)
	conn := &rpcMockConn{channels: []*rpcMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	// one waiter on ch1 that must end when the channel is discarded
	waiter := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
		waiter <- err
	}()
	for ch1.publishedCount() < 1 {
		time.Sleep(time.Millisecond)
	}

	ch1.mu.Lock()
	ch1.publishErr = errors.New("write failed")
	ch1.mu.Unlock()

	errBefore := counterValue(promRPCError.WithLabelValues(publisherStagePublish))
	reopenBefore := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonPublishError))

	_, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq())
	if err == nil || errors.Is(err, ErrRPCChannelClosed) {
		t.Fatalf("Wrong match. err=%v, want the publish error", err)
	}
	if err := <-waiter; !errors.Is(err, ErrRPCChannelClosed) {
		t.Errorf("Wrong match. the other waiter err=%v, want ErrRPCChannelClosed", err)
	}
	if d := counterValue(promRPCError.WithLabelValues(publisherStagePublish)) - errBefore; d != 1 {
		t.Errorf("Wrong match. publish error delta=%v, want 1", d)
	}
	// the failed channel is closed outside the lock
	deadline := time.Now().Add(2 * time.Second)
	for ch1.closeCount() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if ch1.closeCount() < 1 {
		t.Error("Wrong match. the failed channel was not closed")
	}

	// the next call opens a new channel with the reason publish_error and is not retried before
	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatalf("Wrong match. call after the failure: %v", err)
	}
	if d := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonPublishError)) - reopenBefore; d != 1 {
		t.Errorf("Wrong match. publish_error reopen delta=%v, want 1", d)
	}
	if ch2.publishedCount() != 1 {
		t.Errorf("Wrong match. ch2 published=%d, want 1", ch2.publishedCount())
	}
}

func Test_RequestPublishOnRPCChannel_openErrors(t *testing.T) {
	// the channel open fails
	conn := &rpcMockConn{openErr: errors.New("no channel")}
	r := newPubRabbit(conn)
	before := counterValue(promRPCError.WithLabelValues(publisherStageOpen))
	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err == nil {
		t.Fatal("Wrong match. the open error was not returned")
	}
	if d := counterValue(promRPCError.WithLabelValues(publisherStageOpen)) - before; d != 1 {
		t.Errorf("Wrong match. open error delta=%v, want 1", d)
	}

	// the open recovers, and the reason of the failed open is kept
	ch := newRPCMockChannel(t)
	echoOnPublish(ch)
	conn.mu.Lock()
	conn.openErr = nil
	conn.channels = []*rpcMockChannel{ch}
	conn.mu.Unlock()
	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatal(err)
	}

	// Consume fails: the new channel is closed and the error is returned
	chBad := newRPCMockChannel(t)
	chBad.consumeErr = errors.New("access refused")
	chGood := newRPCMockChannel(t)
	echoOnPublish(chGood)
	r2 := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{chBad, chGood}})
	_, err := r2.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq())
	if err == nil {
		t.Fatal("Wrong match. the consume error was not returned")
	}
	deadline := time.Now().Add(2 * time.Second)
	for chBad.closeCount() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if chBad.closeCount() < 1 {
		t.Error("Wrong match. the channel of the failed Consume was not closed")
	}
	if chBad.publishedCount() != 0 {
		t.Errorf("Wrong match. a request was published on a channel without a consumer")
	}
	if _, err := r2.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Errorf("Wrong match. the next call after a failed consume: %v", err)
	}
}

func Test_RequestPublishOnRPCChannel_consumerCanceledClosesChannel(t *testing.T) {
	ch := newRPCMockChannel(t)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
		done <- err
	}()
	for ch.publishedCount() < 1 {
		time.Sleep(time.Millisecond)
	}

	// only the deliveries close, the channel stays open
	ch.cancelConsumer()
	if err := <-done; !errors.Is(err, ErrRPCChannelClosed) {
		t.Fatalf("Wrong match. err=%v, want ErrRPCChannelClosed", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for ch.closeCount() < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if ch.closeCount() < 1 {
		t.Error("Wrong match. the channel with a canceled consumer was not closed (leak)")
	}
}

func Test_RequestPublishOnRPCChannel_lockWaitEndsWithCtx(t *testing.T) {
	ch := newRPCMockChannel(t)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	r.rpc.init()

	// hold the lock as a call blocked in a socket write does
	r.rpc.sem <- struct{}{}
	defer func() { <-r.rpc.sem }()
	waitBefore := histCountNoLabel(promRPCLockWait)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wrong match. err=%v, want DeadlineExceeded", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("Wrong match. the lock wait lasted %v", time.Since(start))
	}
	if ch.publishedCount() != 0 {
		t.Error("Wrong match. a request was published without the lock")
	}
	if d := histCountNoLabel(promRPCLockWait) - waitBefore; d != 1 {
		t.Errorf("Wrong match. the abandoned lock wait was not observed: delta=%d, want 1", d)
	}
}

func histCountNoLabel(h *prometheus.HistogramVec) uint64 {
	var m dto.Metric
	if err := h.WithLabelValues().(prometheus.Metric).Write(&m); err != nil {
		return 0
	}
	return m.GetHistogram().GetSampleCount()
}

func Test_RequestPublishOnRPCChannel_registeredAndPublishedOnSameChannel(t *testing.T) {
	// The first channel is broken (deliveries closed) without the connection or IsClosed telling, as
	// when the close arrives between the check and the registration. The call must not publish on
	// a channel it did not register on.
	ch1, ch2 := newRPCMockChannel(t), newRPCMockChannel(t)
	echoOnPublish(ch2)
	conn := &rpcMockConn{channels: []*rpcMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	ch1.cancelConsumer() // dispatcher of ch1 ends and marks rc closed (and closes ch1)
	// Open ch1 through a first call that fails, then check the second call goes to ch2.
	_, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq())
	if err == nil || !errors.Is(err, ErrRPCChannelClosed) {
		// depending on timing the first call may already see the closed channel and reopen
		t.Logf("first call err=%v", err)
	}
	res, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq())
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("Wrong match. res=%v err=%v", res, err)
	}
	if ch1.publishedCount() > 1 || ch2.publishedCount() < 1 {
		t.Errorf("Wrong match. ch1=%d ch2=%d", ch1.publishedCount(), ch2.publishedCount())
	}
}

func Test_RequestPublishOnRPCChannel_marshalAndUnmarshalErrors(t *testing.T) {
	ch := newRPCMockChannel(t)
	ch.onPublish = func(msg amqp.Publishing) {
		ch.deliveries <- amqp.Delivery{CorrelationId: msg.CorrelationId, Body: []byte("not json")}
	}
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	before := rpcResultCount(rpcResultError)
	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err == nil {
		t.Error("Wrong match. an unparsable response was accepted")
	}
	if d := rpcResultCount(rpcResultError) - before; d != 1 {
		t.Errorf("Wrong match. error durations delta=%d, want 1", d)
	}
}

func Test_rpcCorrelationIDs_unique(t *testing.T) {
	var s rpcState
	s.init()
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := s.nextID()
		if seen[id] {
			t.Fatalf("Wrong match. duplicate id %s", id)
		}
		seen[id] = true
	}
}

// ---- replier and delayed publish ----

func Test_executeConsumeRPC_replyOnReplier(t *testing.T) {
	ch := newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch}}
	r := newPubRabbit(conn)

	msg := amqp.Delivery{ReplyTo: "amq.rabbitmq.reply-to.token", CorrelationId: "c-1", Body: []byte(`{"uri":"/v1/x","method":"get"}`)}
	cb := func(*sock.Request) (*sock.Response, error) { return &sock.Response{StatusCode: 200}, nil }

	for i := 0; i < 3; i++ {
		if err := r.executeConsumeRPC(msg, cb, true); err != nil {
			t.Fatal(err)
		}
	}
	if conn.openedCount() != 1 || ch.countPublished() != 3 {
		t.Errorf("Wrong match. opened=%d published=%d, want 1 and 3", conn.openedCount(), ch.countPublished())
	}
	if ch.keys[0] != "|amq.rabbitmq.reply-to.token" || ch.published[0].CorrelationId != "c-1" || ch.published[0].ContentType != "text/plain" {
		t.Errorf("Wrong match. response publishing %+v key=%s", ch.published[0], ch.keys[0])
	}
	// the replier is its own instance: the publisher channel stays unused
	if r.publisher.pc != nil {
		t.Error("Wrong match. the response was published on the publisher channel")
	}
	var res sock.Response
	if err := json.Unmarshal(ch.published[0].Body, &res); err != nil || res.StatusCode != 200 {
		t.Errorf("Wrong match. body=%s err=%v", ch.published[0].Body, err)
	}

	// no response when the handler returns nil
	cbNil := func(*sock.Request) (*sock.Response, error) { return nil, nil }
	if err := r.executeConsumeRPC(msg, cbNil, true); err != nil || ch.countPublished() != 3 {
		t.Errorf("Wrong match. nil response published: err=%v published=%d", err, ch.countPublished())
	}

	// no response without ReplyTo
	msgNoReply := msg
	msgNoReply.ReplyTo = ""
	if err := r.executeConsumeRPC(msgNoReply, cb, true); err != nil || ch.countPublished() != 3 {
		t.Errorf("Wrong match. response without ReplyTo: err=%v published=%d", err, ch.countPublished())
	}

	// 500 response when the handler fails
	cbErr := func(*sock.Request) (*sock.Response, error) { return nil, errors.New("boom") }
	if err := r.executeConsumeRPC(msg, cbErr, true); err == nil {
		t.Error("Wrong match. the handler error was not returned")
	}
	if ch.countPublished() != 4 {
		t.Fatalf("Wrong match. published=%d, want 4 (the 500 response)", ch.countPublished())
	}
	if err := json.Unmarshal(ch.published[3].Body, &res); err != nil || res.StatusCode != 500 || ch.published[3].CorrelationId != "c-1" {
		t.Errorf("Wrong match. error response %+v err=%v", res, err)
	}
}

func Test_executeConsumeRPC_defaultStillOpensAChannelPerResponse(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	msg := amqp.Delivery{ReplyTo: "tmp-queue", Body: []byte(`{"uri":"/v1/x","method":"get"}`)}
	cb := func(*sock.Request) (*sock.Response, error) { return &sock.Response{StatusCode: 200}, nil }
	for i := 0; i < 2; i++ {
		if err := r.executeConsumeRPC(msg, cb, false); err != nil {
			t.Fatal(err)
		}
	}
	if conn.openedCount() != 2 || ch1.closeCalls != 1 || ch2.closeCalls != 1 {
		t.Errorf("Wrong match. opened=%d close1=%d close2=%d, want the original per response channel", conn.openedCount(), ch1.closeCalls, ch2.closeCalls)
	}
	if r.replier.pc != nil {
		t.Error("Wrong match. the default response used the replier channel")
	}
}

func Test_ConsumeRPCReplyOnReplierChannel_registration(t *testing.T) {
	r := NewRabbit("").(*rabbit)
	// the queue does not exist, so startConsumers fails after the registration was stored
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := r.ConsumeRPCReplyOnReplierChannel(ctx, "q.none", "c", false, false, false, 1, func(*sock.Request) (*sock.Response, error) { return nil, nil })
	if err == nil {
		t.Fatal("Wrong match. a missing queue was accepted")
	}
	if len(r.consumers) != 1 || !r.consumers[0].replyOnReplier || r.consumers[0].cType != consumerTypeRPC {
		t.Fatalf("Wrong match. registration %+v", r.consumers)
	}

	// ConsumeRPC keeps the original reply mode
	r2 := NewRabbit("").(*rabbit)
	_ = r2.ConsumeRPC(ctx, "q.none", "c", false, false, false, 1, func(*sock.Request) (*sock.Response, error) { return nil, nil })
	if len(r2.consumers) != 1 || r2.consumers[0].replyOnReplier {
		t.Errorf("Wrong match. ConsumeRPC registration %+v", r2.consumers)
	}
}

func Test_delayedPublishOnPublisherChannel(t *testing.T) {
	ch := newPubMockChannel(t)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})

	if err := r.EventPublishWithDelayOnPublisherChannel("ex.event", "k1", pubEvt("e"), 3000); err != nil {
		t.Fatal(err)
	}
	if err := r.RequestPublishWithDelayOnPublisherChannel("queue.x", rpcReq(), 500); err != nil {
		t.Fatal(err)
	}

	if ch.countPublished() != 2 {
		t.Fatalf("Wrong match. published=%d, want 2", ch.countPublished())
	}
	if ch.keys[0] != "ex.event|k1" || ch.keys[1] != "bin-manager.delay|queue.x" {
		t.Errorf("Wrong match. keys=%v", ch.keys)
	}
	for i, want := range []int{3000, 500} {
		m := ch.published[i]
		if m.Headers["x-delay"] != want || m.DeliveryMode != amqp.Transient || m.ContentType != "text/plain" {
			t.Errorf("Wrong match. publishing %d: %+v", i, m)
		}
	}
}

// ---- loss record of a channel exception (the confirmation of VOIP-1783) ----

type errorHook struct {
	mu      sync.Mutex
	entries []*logrus.Entry
}

func (h *errorHook) Levels() []logrus.Level { return []logrus.Level{logrus.ErrorLevel} }
func (h *errorHook) Fire(e *logrus.Entry) error {
	h.mu.Lock()
	h.entries = append(h.entries, e)
	h.mu.Unlock()
	return nil
}

func (h *errorHook) withFunc(f string) []*logrus.Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []*logrus.Entry
	for _, e := range h.entries {
		if e.Data["func"] == f {
			out = append(out, e)
		}
	}
	return out
}

func installErrorHook(t *testing.T) *errorHook {
	h := &errorHook{}
	logrus.AddHook(h)
	t.Cleanup(func() {
		std := logrus.StandardLogger()
		kept := make(logrus.LevelHooks)
		for lvl, hooks := range std.Hooks {
			for _, other := range hooks {
				if other != logrus.Hook(h) {
					kept[lvl] = append(kept[lvl], other)
				}
			}
		}
		std.ReplaceHooks(kept)
	})
	return h
}

func Test_channelException_isRecordedAsMetricAndErrorLog(t *testing.T) {
	tests := []struct {
		name     string
		funcName string
		publish  func(r *rabbit) error
		watch    func(r *rabbit, pc *publisherChannel, n <-chan *amqp.Error)
		state    func(r *rabbit) *publisherState
		atRisk   func() float64
		chanErr  func() float64
	}{
		{
			name:     "publisher",
			funcName: "publisherChannelWatch",
			publish:  func(r *rabbit) error { return r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")) },
			watch:    (*rabbit).publisherChannelWatch,
			state:    func(r *rabbit) *publisherState { return &r.publisher },
			atRisk:   func() float64 { return counterValue(promPublisherPublishAtRisk.WithLabelValues()) },
			chanErr:  func() float64 { return counterValue(promPublisherChannelError.WithLabelValues("404")) },
		},
		{
			name:     "replier",
			funcName: "replierChannelWatch",
			publish: func(r *rabbit) error {
				return r.replyOnReplierChannel(amqp.Delivery{ReplyTo: "tok"}, []byte("{}"))
			},
			watch:   (*rabbit).replierChannelWatch,
			state:   func(r *rabbit) *publisherState { return &r.replier },
			atRisk:  func() float64 { return counterValue(promReplierPublishAtRisk.WithLabelValues()) },
			chanErr: func() float64 { return counterValue(promReplierChannelError.WithLabelValues("404")) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := installErrorHook(t)
			ch := newPubMockChannel(t)
			r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})

			atRiskBefore, errBefore := tt.atRisk(), tt.chanErr()

			for i := 0; i < 3; i++ {
				if err := tt.publish(r); err != nil {
					t.Fatal(err)
				}
			}
			pc := tt.state(r).pc

			notify := make(chan *amqp.Error, 2)
			done := make(chan struct{})
			go func() { tt.watch(r, pc, notify); close(done) }()
			// two exceptions in a row: the Warn log is limited to one a second, the loss record is not
			notify <- &amqp.Error{Code: 404, Reason: "NOT_FOUND", Server: true}
			notify <- &amqp.Error{Code: 404, Reason: "NOT_FOUND", Server: true}
			close(notify)
			<-done

			if d := tt.chanErr() - errBefore; d != 2 {
				t.Errorf("Wrong match. channel error delta=%v, want 2", d)
			}
			if d := tt.atRisk() - atRiskBefore; d != 6 {
				t.Errorf("Wrong match. at risk delta=%v, want 6 (3 publishes seen by 2 exceptions)", d)
			}
			entries := h.withFunc(tt.funcName)
			if len(entries) != 2 {
				t.Fatalf("Wrong match. %d error logs, want 2", len(entries))
			}
			if entries[0].Data["at_risk"] != int64(3) || entries[0].Data["code"] != 404 {
				t.Errorf("Wrong match. error log fields %v", entries[0].Data)
			}
		})
	}
}

func Test_channelException_withoutRecentPublishIsNotALoss(t *testing.T) {
	h := installErrorHook(t)
	ch := newPubMockChannel(t)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})
	base := time.Now()
	var cur atomic.Int64
	r.publisher.now = func() time.Time { return base.Add(time.Duration(cur.Load())) }

	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
		t.Fatal(err)
	}
	// the exception comes long after the last publish
	cur.Store(int64(10 * time.Second))
	before := counterValue(promPublisherPublishAtRisk.WithLabelValues())

	notify := make(chan *amqp.Error, 1)
	notify <- &amqp.Error{Code: 404}
	close(notify)
	r.publisherChannelWatch(r.publisher.pc, notify)

	if d := counterValue(promPublisherPublishAtRisk.WithLabelValues()) - before; d != 0 {
		t.Errorf("Wrong match. at risk delta=%v, want 0", d)
	}
	if n := len(h.withFunc("publisherChannelWatch")); n != 0 {
		t.Errorf("Wrong match. %d error logs, want 0", n)
	}
}

// queueMockChannel is the consuming channel of a queue: Qos and Consume are allowed and the
// deliveries are chosen by the test.
type queueMockChannel struct {
	*rpcMockChannel
	next chan amqp.Delivery
}

func (c *queueMockChannel) Qos(int, int, bool) error { return nil }
func (c *queueMockChannel) Consume(string, string, bool, bool, bool, bool, amqp.Table) (<-chan amqp.Delivery, error) {
	return c.next, nil
}

// The reply mode is part of the registration, so a re-registration after a reconnect
// (reconsumerAll calls startConsumers again) keeps answering on the replier channel.
func Test_startConsumers_replyOnReplierSurvivesReRegistration(t *testing.T) {
	ch := newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch}}
	r := newPubRabbit(conn)

	qch := &queueMockChannel{rpcMockChannel: newRPCMockChannel(t), next: make(chan amqp.Delivery, 4)}
	r.queues["q"] = &queue{name: "q", channel: qch}

	reg := &consumerRegistration{
		queueName: "q", numWorkers: 1, cType: consumerTypeRPC, replyOnReplier: true,
		cbRPC: func(*sock.Request) (*sock.Response, error) { return &sock.Response{StatusCode: 200}, nil },
	}

	for round := 1; round <= 2; round++ {
		qch.next = make(chan amqp.Delivery, 4)
		if err := r.startConsumers(reg); err != nil {
			t.Fatal(err)
		}
		qch.next <- amqp.Delivery{ReplyTo: "tok", CorrelationId: "c", Body: []byte(`{"uri":"/v1/x","method":"get"}`)}

		deadline := time.Now().Add(2 * time.Second)
		for ch.countPublished() < round && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if ch.countPublished() != round {
			t.Fatalf("Wrong match. round %d: replier published=%d", round, ch.countPublished())
		}
		close(qch.next)
	}
	if conn.openedCount() != 1 {
		t.Errorf("Wrong match. opened=%d, want 1 replier channel for both rounds", conn.openedCount())
	}
}

// The close notifications of the RPC channel are always drained (amqp091 v1.10.0 blocks the channel
// shutdown on an unread notify channel).
func Test_RequestPublishOnRPCChannel_notifyChannelIsDrained(t *testing.T) {
	ch := newRPCMockChannel(t)
	echoOnPublish(ch)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err != nil {
		t.Fatal(err)
	}

	ch.mu.Lock()
	n := ch.notify
	ch.mu.Unlock()
	// the buffer is 1, so the third send only goes through when somebody reads
	for i := 0; i < 3; i++ {
		select {
		case n <- &amqp.Error{Code: 504}:
		case <-time.After(2 * time.Second):
			t.Fatalf("Wrong match. the notify channel was not drained (send %d blocked)", i)
		}
	}
}

// BenchmarkRequestPublishOnRPCChannel measures the cost of the channel lock, the registration, the
// matching and the metrics of one RPC against a mock channel that answers at once. The broker round
// trip is not part of it.
func BenchmarkRequestPublishOnRPCChannel(b *testing.B) {
	ch := &rpcMockChannel{t: &testing.T{}, deliveries: make(chan amqp.Delivery, 1024)}
	body, _ := json.Marshal(&sock.Response{StatusCode: 200})
	ch.onPublish = func(msg amqp.Publishing) {
		ch.deliveries <- amqp.Delivery{CorrelationId: msg.CorrelationId, Body: body}
	}
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	req := rpcReq()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", req); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// A failed publish ends the other RPCs that wait on the same channel at once. Here Close does not
// close the deliveries, so only the discard itself can end them.
func Test_RequestPublishOnRPCChannel_publishErrorEndsOtherWaiters(t *testing.T) {
	ch1, ch2 := newRPCMockChannel(t), newRPCMockChannel(t)
	ch1.keepDeliveries = true
	echoOnPublish(ch2)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch1, ch2}})

	waiter := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq())
		waiter <- err
	}()
	for ch1.publishedCount() < 1 {
		time.Sleep(time.Millisecond)
	}
	ch1.mu.Lock()
	ch1.publishErr = errors.New("write failed")
	ch1.mu.Unlock()

	if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q", rpcReq()); err == nil {
		t.Fatal("Wrong match. the publish error was not returned")
	}
	select {
	case err := <-waiter:
		if !errors.Is(err, ErrRPCChannelClosed) {
			t.Errorf("Wrong match. err=%v, want ErrRPCChannelClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wrong match. the other waiter did not end when the channel was discarded")
	}
}

func Test_rpcChannel_registerRefusedAfterClose(t *testing.T) {
	rc := &rpcChannel{ch: newRPCMockChannel(t), pend: make(map[string]chan rpcResult)}
	res := make(chan rpcResult, 1)
	if !rc.register("a", res) {
		t.Fatal("Wrong match. an open channel refused a registration")
	}
	rc.fail()
	if err := (<-res).err; !errors.Is(err, ErrRPCChannelClosed) {
		t.Errorf("Wrong match. err=%v", err)
	}
	if rc.register("b", make(chan rpcResult, 1)) {
		t.Error("Wrong match. a closed channel accepted a registration")
	}
	rc.fail() // idempotent
}

func Test_RequestPublishOnRPCChannel_canceledCtxDoesNotPublish(t *testing.T) {
	ch := newRPCMockChannel(t)
	r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 50; i++ {
		if _, err := r.RequestPublishOnRPCChannel(ctx, "q", rpcReq()); !errors.Is(err, context.Canceled) {
			t.Fatalf("Wrong match. err=%v", err)
		}
	}
	if ch.publishedCount() != 0 {
		t.Errorf("Wrong match. %d requests were published with a canceled ctx", ch.publishedCount())
	}
}

func Test_rpcChannelWatch_countsErrorCodes(t *testing.T) {
	h := installErrorHook(t)
	before := counterValue(promRPCChannelError.WithLabelValues("504"))
	n := make(chan *amqp.Error, 2)
	n <- &amqp.Error{Code: 504}
	n <- &amqp.Error{Code: 504}
	close(n)
	rpcChannelWatch(n)
	if d := counterValue(promRPCChannelError.WithLabelValues("504")) - before; d != 2 {
		t.Errorf("Wrong match. delta=%v, want 2", d)
	}
	if n := len(h.withFunc("rpcChannelWatch")); n != 2 {
		t.Errorf("Wrong match. %d error logs, want 2", n)
	}
}

// The at-risk count covers the current and the previous window, so a window roll right before the
// close does not hide the publishes just before it.
func Test_publisherChannel_atRiskAcrossWindowRoll(t *testing.T) {
	pc := &publisherChannel{}
	base := time.Now().UnixNano()
	sec := int64(time.Second)

	for i := 0; i < 5; i++ {
		pc.record(base + int64(i))
	}
	for i := 0; i < 3; i++ {
		pc.record(base + sec + sec/5 + int64(i)) // 1.2 s later: the window rolled
	}
	if got := pc.atRisk(base + sec + sec/2); got != 8 {
		t.Errorf("Wrong match. atRisk=%d, want 8", got)
	}
	// a gap of more than two windows drops the older publishes
	pc.record(base + 4*sec)
	if got := pc.atRisk(base + 4*sec + 1); got != 1 {
		t.Errorf("Wrong match. atRisk after a long gap=%d, want 1", got)
	}
	// no recent publish
	if got := pc.atRisk(base + 10*sec); got != 0 {
		t.Errorf("Wrong match. atRisk without a recent publish=%d, want 0", got)
	}
}
