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
)

// pubMockChannel is a strict amqpChannel for the publisher channel: only PublishWithContext,
// IsClosed, NotifyClose and Close are allowed. Any other call fails the test (VOIP-1431: no RPC
// on the publisher channel).
type pubMockChannel struct {
	t *testing.T

	mu         sync.Mutex
	closed     bool
	publishErr error
	published  []amqp.Publishing
	keys       []string
	inPublish  int32
	overlap    atomic.Bool
	closeCalls int
	closeBlock chan struct{} // when set, Close blocks until it is closed
	notify     chan *amqp.Error
	publishFn  func()
}

func newPubMockChannel(t *testing.T) *pubMockChannel { return &pubMockChannel{t: t} }

func (c *pubMockChannel) Close() error {
	c.mu.Lock()
	c.closeCalls++
	blk := c.closeBlock
	c.mu.Unlock()
	if blk != nil {
		<-blk
	}
	return nil
}
func (c *pubMockChannel) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}
func (c *pubMockChannel) setClosed() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
}
func (c *pubMockChannel) NotifyClose(n chan *amqp.Error) chan *amqp.Error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notify = n
	if c.closed {
		close(n)
	}
	return n
}
func (c *pubMockChannel) PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error {
	if atomic.AddInt32(&c.inPublish, 1) > 1 {
		c.overlap.Store(true)
	}
	defer atomic.AddInt32(&c.inPublish, -1)
	if c.publishFn != nil {
		c.publishFn()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.publishErr != nil {
		return c.publishErr
	}
	c.published = append(c.published, msg)
	c.keys = append(c.keys, exchange+"|"+key)
	return nil
}
func (c *pubMockChannel) countPublished() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.published)
}

func (c *pubMockChannel) Consume(string, string, bool, bool, bool, bool, amqp.Table) (<-chan amqp.Delivery, error) {
	c.t.Error("RPC Consume on the publisher channel")
	return nil, nil
}
func (c *pubMockChannel) Qos(int, int, bool) error {
	c.t.Error("RPC Qos on the publisher channel")
	return nil
}
func (c *pubMockChannel) QueueBind(string, string, string, bool, amqp.Table) error {
	c.t.Error("RPC QueueBind on the publisher channel")
	return nil
}
func (c *pubMockChannel) QueueUnbind(string, string, string, amqp.Table) error {
	c.t.Error("RPC QueueUnbind on the publisher channel")
	return nil
}
func (c *pubMockChannel) QueueDelete(string, bool, bool, bool) (int, error) {
	c.t.Error("RPC QueueDelete on the publisher channel")
	return 0, nil
}
func (c *pubMockChannel) ExchangeDeclare(string, string, bool, bool, bool, bool, amqp.Table) error {
	c.t.Error("RPC ExchangeDeclare on the publisher channel")
	return nil
}
func (c *pubMockChannel) QueueDeclare(string, bool, bool, bool, bool, amqp.Table) (amqp.Queue, error) {
	c.t.Error("RPC QueueDeclare on the publisher channel")
	return amqp.Queue{}, nil
}

// pubMockConn hands out the given channels in order. It is a pointer type, as the comparison of
// the publisher requires.
type pubMockConn struct {
	mu       sync.Mutex
	channels []*pubMockChannel
	opened   int
	openErr  error
}

func (c *pubMockConn) Channel() (amqpChannel, error) {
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
func (c *pubMockConn) Close() error                                    { return nil }
func (c *pubMockConn) NotifyClose(r chan *amqp.Error) chan *amqp.Error { return r }
func (c *pubMockConn) openedCount() int                                { c.mu.Lock(); defer c.mu.Unlock(); return c.opened }
func newPubRabbit(conn amqpConnection) *rabbit {
	r := NewRabbit("").(*rabbit)
	r.connection = conn
	return r
}

func pubEvt(n string) *sock.Event {
	return &sock.Event{Type: n, Publisher: "p", DataType: "application/json", Data: json.RawMessage(`{}`)}
}

func counterOpened(reason string) float64 {
	return counterValue(promPublisherChannelOpened.WithLabelValues(reason))
}

func Test_publisher_reuse(t *testing.T) {
	ch := newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch}}
	r := newPubRabbit(conn)

	before := counterOpened(publisherReasonInitial)
	for i := 0; i < 5; i++ {
		if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}
	if conn.openedCount() != 1 {
		t.Errorf("opened = %d, want 1", conn.openedCount())
	}
	if ch.countPublished() != 5 {
		t.Errorf("published = %d, want 5", ch.countPublished())
	}
	if got := counterOpened(publisherReasonInitial) - before; got != 1 {
		t.Errorf("initial opened delta = %v, want 1", got)
	}
	if ch.published[0].DeliveryMode != amqp.Transient || ch.published[0].ContentType != "text/plain" || ch.keys[0] != "ex|k" {
		t.Errorf("wrong publishing: %+v %v", ch.published[0], ch.keys[0])
	}
}

func Test_publisher_order(t *testing.T) {
	ch := newPubMockChannel(t)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})
	for _, n := range []string{"a", "b", "c", "d"} {
		if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt(n)); err != nil {
			t.Fatal(err)
		}
	}
	var got string
	for _, p := range ch.published {
		var e sock.Event
		_ = json.Unmarshal(p.Body, &e)
		got += e.Type
	}
	if got != "abcd" {
		t.Errorf("order = %s", got)
	}
}

func Test_publisher_reopenOnClosed(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	ch1.setClosed()
	before := counterOpened(publisherReasonClosed)
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
		t.Fatal(err)
	}
	if ch2.countPublished() != 1 || conn.openedCount() != 2 {
		t.Errorf("reopen failed: ch2=%d opened=%d", ch2.countPublished(), conn.openedCount())
	}
	if counterOpened(publisherReasonClosed)-before != 1 {
		t.Error("closed reason not counted")
	}
	if ch1.closeCalls != 0 {
		t.Error("Close called on an already closed channel")
	}
}

func Test_publisher_reopenOnConnectionChanged(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	conn1 := &pubMockConn{channels: []*pubMockChannel{ch1}}
	conn2 := &pubMockConn{channels: []*pubMockChannel{ch2}}
	r := newPubRabbit(conn1)

	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	r.mu.Lock()
	r.connection = conn2
	r.mu.Unlock()

	// the old channel is not closed, so only the connection check can notice the replacement
	before := counterOpened(publisherReasonConnectionChanged)
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
		t.Fatal(err)
	}
	if ch2.countPublished() != 1 || ch1.countPublished() != 1 {
		t.Errorf("ch1=%d ch2=%d", ch1.countPublished(), ch2.countPublished())
	}
	if counterOpened(publisherReasonConnectionChanged)-before != 1 {
		t.Error("connection_changed not counted")
	}

	// both changed: the reason is connection_changed
	ch3 := newPubMockChannel(t)
	conn3 := &pubMockConn{channels: []*pubMockChannel{ch3}}
	ch2.setClosed()
	r.mu.Lock()
	r.connection = conn3
	r.mu.Unlock()
	before = counterOpened(publisherReasonConnectionChanged)
	closedBefore := counterOpened(publisherReasonClosed)
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	if counterOpened(publisherReasonConnectionChanged)-before != 1 || counterOpened(publisherReasonClosed) != closedBefore {
		t.Error("reason must be connection_changed when both apply")
	}
}

func Test_publisher_publishErrorDiscards(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	ch1.mu.Lock()
	ch1.publishErr = amqp.ErrClosed
	ch1.mu.Unlock()

	errBefore := counterValue(promPublisherPublishError.WithLabelValues(publisherStagePublish))
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); !errors.Is(err, amqp.ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	if counterValue(promPublisherPublishError.WithLabelValues(publisherStagePublish))-errBefore != 1 {
		t.Error("publish error not counted")
	}
	before := counterOpened(publisherReasonPublishError)
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
		t.Fatal(err)
	}
	if ch2.countPublished() != 1 || counterOpened(publisherReasonPublishError)-before != 1 {
		t.Error("channel was not reopened with reason publish_error")
	}
	// the failed channel is open from the mock's view, so it is closed, outside the lock
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		ch1.mu.Lock()
		n := ch1.closeCalls
		ch1.mu.Unlock()
		if n == 1 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Error("the discarded open channel was not closed")
}

func Test_publisher_discardCloseDoesNotBlock(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	ch1.closeBlock = make(chan struct{})
	defer close(ch1.closeBlock)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch1, ch2}})

	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	ch1.mu.Lock()
	ch1.publishErr = errors.New("boom")
	ch1.mu.Unlock()
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))

	done := make(chan error, 1)
	go func() { done <- r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked on the Close of the discarded channel")
	}
}

func Test_publisher_openFailureKeepsReason(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	conn := &pubMockConn{channels: []*pubMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	ch1.setClosed()

	conn.mu.Lock()
	conn.openErr = errors.New("down")
	conn.mu.Unlock()
	openErrBefore := counterValue(promPublisherPublishError.WithLabelValues(publisherStageOpen))
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err == nil {
		t.Fatal("expected an open error")
	}
	if counterValue(promPublisherPublishError.WithLabelValues(publisherStageOpen))-openErrBefore != 1 {
		t.Error("open error not counted")
	}
	conn.mu.Lock()
	conn.openErr = nil
	conn.mu.Unlock()
	before := counterOpened(publisherReasonClosed)
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
		t.Fatal(err)
	}
	if counterOpened(publisherReasonClosed)-before != 1 {
		t.Error("the reason closed was lost over a failed open")
	}
}

func Test_publisher_noConnection(t *testing.T) {
	r := NewRabbit("").(*rabbit)
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err == nil {
		t.Error("expected an error without a connection")
	}
}

func Test_publisher_concurrentSerialized(t *testing.T) {
	ch := newPubMockChannel(t)
	ch.publishFn = func() { time.Sleep(50 * time.Microsecond) }
	conn := &pubMockConn{channels: []*pubMockChannel{ch}}
	r := newPubRabbit(conn)

	const n = 50
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if conn.openedCount() != 1 || ch.countPublished() != n {
		t.Errorf("opened=%d published=%d", conn.openedCount(), ch.countPublished())
	}
	if ch.overlap.Load() {
		t.Error("publishes overlapped on the channel")
	}
}

func Test_publisher_watchDrainsAndExits(t *testing.T) {
	r := NewRabbit("").(*rabbit)
	pc := &publisherChannel{}
	notify := make(chan *amqp.Error) // unbuffered: a sender blocks until the watcher reads
	done := make(chan struct{})
	go func() { r.publisherChannelWatch(pc, notify); close(done) }()

	before := counterValue(promPublisherChannelError.WithLabelValues("404"))
	select {
	case notify <- &amqp.Error{Code: 404, Reason: "NOT_FOUND"}:
	case <-time.After(time.Second):
		t.Fatal("the notification was not consumed")
	}
	close(notify)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watcher did not exit when the notify channel closed")
	}
	if counterValue(promPublisherChannelError.WithLabelValues("404"))-before != 1 {
		t.Error("error code not counted")
	}
}

func Test_publisher_closeBeforeNotifyRegistered(t *testing.T) {
	// A channel that is closed before NotifyClose is registered closes the notify channel at once:
	// the watcher ends, no error is counted, and the next publish reopens the channel.
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	ch1.closed = true
	conn := &pubMockConn{channels: []*pubMockChannel{ch1, ch2}}
	r := newPubRabbit(conn)

	before := counterValue(promPublisherChannelError.WithLabelValues("404"))
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
		t.Fatal(err)
	}
	if conn.openedCount() != 2 || ch2.countPublished() != 1 {
		t.Errorf("opened=%d ch2=%d", conn.openedCount(), ch2.countPublished())
	}
	if counterValue(promPublisherChannelError.WithLabelValues("404")) != before {
		t.Error("an error was counted without a notification")
	}
}

func Test_publisher_warnRateLimit(t *testing.T) {
	r := NewRabbit("").(*rabbit)
	var cur atomic.Int64
	base := time.Unix(1000, 0)
	r.publisher.now = func() time.Time { return base.Add(time.Duration(cur.Load())) }
	pc := &publisherChannel{}
	pc.published.Store(7)

	hook := newLogHook(t)
	defer hook.restore()

	notify := make(chan *amqp.Error, 10)
	before := counterValue(promPublisherChannelError.WithLabelValues("405"))
	for i := 0; i < 5; i++ {
		notify <- &amqp.Error{Code: 405, Reason: "x"}
	}
	close(notify)
	r.publisherChannelWatch(pc, notify)
	if counterValue(promPublisherChannelError.WithLabelValues("405"))-before != 5 {
		t.Error("the counter must not be limited")
	}
	if hook.warns() != 1 {
		t.Errorf("warns in the same second = %d, want 1", hook.warns())
	}
	if !hook.sawField("published", int64(7)) {
		t.Error("the published count is not in the log")
	}

	cur.Store(int64(1100 * time.Millisecond))
	notify = make(chan *amqp.Error, 1)
	notify <- &amqp.Error{Code: 405}
	close(notify)
	r.publisherChannelWatch(pc, notify)
	if hook.warns() != 2 {
		t.Errorf("warns after one second = %d, want 2", hook.warns())
	}
}

func Test_publisher_metricsLabels(t *testing.T) {
	ch := newPubMockChannel(t)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})
	okBefore := histCount(promPublisherPublishDuration, publisherResultOK)
	errBefore := histCount(promPublisherPublishDuration, publisherResultError)

	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	if histCount(promPublisherPublishDuration, publisherResultOK)-okBefore != 1 {
		t.Error("ok observation missing")
	}
	if histCount(promPublisherPublishDuration, publisherResultError) != errBefore {
		t.Error("ok publish observed as error")
	}

	ch.mu.Lock()
	ch.publishErr = errors.New("x")
	ch.mu.Unlock()
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	if histCount(promPublisherPublishDuration, publisherResultError)-errBefore != 1 {
		t.Error("error observation missing")
	}
	if histCount(promPublisherPublishDuration, publisherResultOK)-okBefore != 1 {
		t.Error("failed publish observed as ok")
	}
}

func counterValue(c prometheus.Counter) float64 {
	var m dto.Metric
	if err := c.Write(&m); err != nil {
		panic(err)
	}
	return m.GetCounter().GetValue()
}

func histCount(h *prometheus.HistogramVec, label string) uint64 {
	var m dto.Metric
	if err := h.WithLabelValues(label).(prometheus.Metric).Write(&m); err != nil {
		panic(err)
	}
	return m.GetHistogram().GetSampleCount()
}

// The open path must start the watcher: an error injected on the notify channel of the opened
// channel is consumed, counted, and logged with the number of publishes on that channel.
func Test_publisher_openStartsWatcher(t *testing.T) {
	ch := newPubMockChannel(t)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})
	hook := newLogHook(t)
	defer hook.restore()

	const n = 3
	for i := 0; i < n; i++ {
		if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
			t.Fatal(err)
		}
	}

	before := counterValue(promPublisherChannelError.WithLabelValues("406"))
	ch.mu.Lock()
	notify := ch.notify
	ch.mu.Unlock()
	if notify == nil {
		t.Fatal("NotifyClose was not registered on the opened channel")
	}
	// the notify channel has capacity 1, so the second send only succeeds when the watcher drains it
	for i := 0; i < 2; i++ {
		select {
		case notify <- &amqp.Error{Code: 406, Reason: "PRECONDITION_FAILED"}:
		case <-time.After(time.Second):
			t.Fatal("the notify channel is not drained")
		}
	}
	deadline := time.Now().Add(time.Second)
	for counterValue(promPublisherChannelError.WithLabelValues("406"))-before < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if d := counterValue(promPublisherChannelError.WithLabelValues("406")) - before; d != 2 {
		t.Errorf("counted = %v, want 2", d)
	}
	if !hook.sawField("published", int64(n)) {
		t.Errorf("the log does not carry the %d publishes of the channel", n)
	}
	close(notify)
}

func Test_publisher_openDurationReason(t *testing.T) {
	ch1, ch2 := newPubMockChannel(t), newPubMockChannel(t)
	r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch1, ch2}})
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	ch1.setClosed()

	before := openHistCount(publisherReasonClosed)
	initial := openHistCount(publisherReasonInitial)
	_ = r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e"))
	if openHistCount(publisherReasonClosed)-before != 1 {
		t.Error("the open duration of the reason closed was not observed")
	}
	if openHistCount(publisherReasonInitial) != initial {
		t.Error("the open duration was observed under the wrong reason")
	}
}

func openHistCount(reason string) uint64 {
	var m dto.Metric
	if err := promPublisherChannelOpenDuration.WithLabelValues(reason).(prometheus.Metric).Write(&m); err != nil {
		panic(err)
	}
	return m.GetHistogram().GetSampleCount()
}
