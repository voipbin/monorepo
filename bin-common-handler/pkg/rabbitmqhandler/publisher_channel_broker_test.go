package rabbitmqhandler

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Tests against a real broker (VOIP-1782). They run only when VOIPBIN_TEST_RABBITMQ_URI points at
// a disposable broker, for example a local container, and are skipped otherwise (CI has no broker).
func brokerURI(t *testing.T) string {
	uri := os.Getenv("VOIPBIN_TEST_RABBITMQ_URI")
	if uri == "" {
		t.Skip("VOIPBIN_TEST_RABBITMQ_URI is not set. The real broker test of the publisher channel is skipped.")
	}
	return uri
}

type brokerSink struct {
	msgs <-chan amqp.Delivery
	conn *amqp.Connection
}

// newSink declares a fanout exchange with a queue bound to it and consumes the queue.
func newSink(t *testing.T, uri, exchange string) *brokerSink {
	conn, err := amqp.Dial(uri)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.ExchangeDeclare(exchange, "fanout", false, true, false, false, nil); err != nil {
		t.Fatal(err)
	}
	q, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.QueueBind(q.Name, "", exchange, false, nil); err != nil {
		t.Fatal(err)
	}
	msgs, err := ch.Consume(q.Name, "", true, true, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &brokerSink{msgs: msgs, conn: conn}
}

func newBrokerRabbit(t *testing.T, uri string) *rabbit {
	r := NewRabbit(uri).(*rabbit)
	r.Connect()
	// Not r.Close(): it closes errorChannel a second time after a graceful connection close, which
	// panics. That is existing behavior and outside this test.
	t.Cleanup(func() {
		r.closed.Store(true)
		_ = r.connectionGet().Close()
	})
	return r
}

func (s *brokerSink) drain(want int, wait time.Duration) []string {
	var got []string
	deadline := time.After(wait)
	for len(got) < want {
		select {
		case d := <-s.msgs:
			got = append(got, string(d.Body))
		case <-deadline:
			return got
		}
	}
	return got
}

func Test_publisherBroker_reuseAndOrder(t *testing.T) {
	uri := brokerURI(t)
	ex := fmt.Sprintf("voip1782.reuse.%d", time.Now().UnixNano())
	sink := newSink(t, uri, ex)
	r := newBrokerRabbit(t, uri)

	before := counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonInitial))
	const n = 200
	for i := 0; i < n; i++ {
		if err := r.EventPublishOnPublisherChannel(ex, "", pubEvt(strconv.Itoa(i))); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}
	if d := counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonInitial)) - before; d != 1 {
		t.Errorf("channel opens = %v, want 1", d)
	}
	got := sink.drain(n, 5*time.Second)
	if len(got) != n {
		t.Fatalf("received %d, want %d", len(got), n)
	}
	for i, b := range got {
		want := fmt.Sprintf(`{"type":"%d"`, i)
		if len(b) < len(want) || b[:len(want)] != want {
			t.Fatalf("order broken at %d: %s", i, b)
		}
	}
}

func Test_publisherBroker_missingExchangeThenRecover(t *testing.T) {
	uri := brokerURI(t)
	missing := fmt.Sprintf("voip1782.missing.%d", time.Now().UnixNano())
	r := newBrokerRabbit(t, uri)

	errBefore := counterValue(promPublisherChannelError.WithLabelValues("404"))
	reopenBefore := counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonClosed))

	// every call succeeds from the caller's view until the close of the channel is seen
	const n = 200
	for i := 0; i < n; i++ {
		_ = r.EventPublishOnPublisherChannel(missing, "", pubEvt("x"))
	}
	time.Sleep(200 * time.Millisecond)
	if d := counterValue(promPublisherChannelError.WithLabelValues("404")) - errBefore; d < 1 {
		t.Errorf("no 404 channel error was counted")
	}
	if d := counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonClosed)) - reopenBefore; d < 1 {
		t.Errorf("the channel was not reopened after the server closed it")
	}
	t.Logf("missing exchange: %d publishes, channel errors counted: %v, reopens after close: %v",
		n,
		counterValue(promPublisherChannelError.WithLabelValues("404"))-errBefore,
		counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonClosed))-reopenBefore)

	// the existing exchange works on the reopened channel
	ex := fmt.Sprintf("voip1782.exists.%d", time.Now().UnixNano())
	sink := newSink(t, uri, ex)
	// the channel may still be the one the server closed. Publishing until it is observed is the
	// documented behavior, so allow a few attempts, and count what the broker received.
	for i := 0; i < 5; i++ {
		_ = r.EventPublishOnPublisherChannel(ex, "", pubEvt("ok"))
		time.Sleep(20 * time.Millisecond)
	}
	if got := sink.drain(5, 2*time.Second); len(got) == 0 {
		t.Error("nothing was delivered after the recovery")
	} else {
		t.Logf("after recovery: delivered %d of 5", len(got))
	}
}

// Needs VOIPBIN_TEST_RABBITMQ_CONTAINER, the name of the broker container: the connection is closed
// by the server with rabbitmqctl, which is what a broker side drop looks like (a graceful client
// side Close does not start the reconnector).
func Test_publisherBroker_reconnect(t *testing.T) {
	uri := brokerURI(t)
	container := os.Getenv("VOIPBIN_TEST_RABBITMQ_CONTAINER")
	if container == "" {
		t.Skip("VOIPBIN_TEST_RABBITMQ_CONTAINER is not set. The reconnect test needs it.")
	}
	ex := fmt.Sprintf("voip1782.reconnect.%d", time.Now().UnixNano())
	sink := newSink(t, uri, ex)
	r := newBrokerRabbit(t, uri)

	if err := r.EventPublishOnPublisherChannel(ex, "", pubEvt("before")); err != nil {
		t.Fatal(err)
	}
	if got := sink.drain(1, 2*time.Second); len(got) != 1 {
		t.Fatalf("before: %d", len(got))
	}

	before := counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonConnectionChanged))
	errBefore := counterValue(promPublisherPublishError.WithLabelValues(publisherStageOpen)) +
		counterValue(promPublisherPublishError.WithLabelValues(publisherStagePublish))
	if out, err := exec.Command("docker", "exec", container, "rabbitmqctl", "close_all_connections", "voip1782 test").CombinedOutput(); err != nil {
		t.Fatalf("close_all_connections: %v: %s", err, out)
	}

	// the sink connection was closed too, so a new sink on a new exchange receives the proof
	ex2 := ex + ".after"
	deadline := time.Now().Add(20 * time.Second)
	var ok bool
	var sink2 *brokerSink
	for time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		if sink2 == nil {
			c, err := amqp.Dial(uri)
			if err != nil {
				continue
			}
			ch, _ := c.Channel()
			_ = ch.ExchangeDeclare(ex2, "fanout", false, true, false, false, nil)
			q, _ := ch.QueueDeclare("", false, true, true, false, nil)
			_ = ch.QueueBind(q.Name, "", ex2, false, nil)
			msgs, _ := ch.Consume(q.Name, "", true, true, false, false, nil)
			t.Cleanup(func() { _ = c.Close() })
			sink2 = &brokerSink{msgs: msgs, conn: c}
		}
		if err := r.EventPublishOnPublisherChannel(ex2, "", pubEvt("after")); err == nil {
			if got := sink2.drain(1, time.Second); len(got) == 1 {
				ok = true
				break
			}
		}
	}
	if !ok {
		t.Fatal("publishing did not resume after the reconnect")
	}
	if d := counterValue(promPublisherChannelOpened.WithLabelValues(publisherReasonConnectionChanged)) - before; d < 1 {
		t.Errorf("connection_changed reopen = %v, want >= 1", d)
	}
	t.Logf("publish errors during the outage: %v", counterValue(promPublisherPublishError.WithLabelValues(publisherStageOpen))+
		counterValue(promPublisherPublishError.WithLabelValues(publisherStagePublish))-errBefore)
}
