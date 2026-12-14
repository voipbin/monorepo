package rabbitmqhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"monorepo/bin-common-handler/models/sock"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Tests of the RPC channel, the replier channel and the delayed publish against a real broker
// (VOIP-1783). They run only when VOIPBIN_TEST_RABBITMQ_URI points at a disposable broker and are
// skipped otherwise (CI has no broker). VOIPBIN_TEST_RABBITMQ_CONTAINER, the name of the broker
// container, enables the tests that need rabbitmqctl.

func echoCb(req *sock.Request) (*sock.Response, error) {
	return &sock.Response{StatusCode: 200, DataType: "application/json", Data: req.Data}, nil
}

// startRPCServer registers an RPC consumer on a new queue and returns the queue name.
func startRPCServer(t *testing.T, uri string, reply bool, cb sock.CbMsgRPC) (*rabbit, string) {
	srv := newBrokerRabbit(t, uri)
	queue := fmt.Sprintf("voip1783.rpc.%d", time.Now().UnixNano())
	// QueueDeclare, not QueueCreate: the latter also declares the delay exchange, which needs a plugin
	// that a plain broker container does not have.
	if err := srv.QueueDeclare(queue, true, false, false, false, amqp.Table{"x-expires": int32(600000)}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	started := make(chan error, 1)
	go func() {
		var err error
		if reply {
			err = srv.ConsumeRPCReplyOnReplierChannel(ctx, queue, "", false, false, false, 8, cb)
		} else {
			err = srv.ConsumeRPC(ctx, queue, "", false, false, false, 8, cb)
		}
		started <- err
	}()
	// ConsumeRPC returns on ctx.Done, so only an early return is an error
	select {
	case err := <-started:
		t.Fatalf("consumer ended: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	return srv, queue
}

func brokerRPC(r *rabbit, reuse bool, ctx context.Context, queue string, req *sock.Request) (*sock.Response, error) {
	if reuse {
		return r.RequestPublishOnRPCChannel(ctx, queue, req)
	}
	return r.RequestPublish(ctx, queue, req)
}

// A changed caller with an unchanged server, an unchanged caller with a changed server and both
// changed: every response is matched to its request (VOIP-1783 rollout compatibility).
func Test_rpcBroker_matrix(t *testing.T) {
	uri := brokerURI(t)

	for _, tt := range []struct {
		name        string
		callerReuse bool
		serverReuse bool
	}{
		{"unchanged caller and unchanged server", false, false},
		{"changed caller and unchanged server", true, false},
		{"unchanged caller and changed server", false, true},
		{"changed caller and changed server", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, queue := startRPCServer(t, uri, tt.serverReuse, echoCb)
			caller := newBrokerRabbit(t, uri)

			const total = 600
			const workers = 30
			var next, bad atomic.Int64
			var wg sync.WaitGroup
			start := time.Now()
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						i := int(next.Add(1)) - 1
						if i >= total {
							return
						}
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						res, err := brokerRPC(caller, tt.callerReuse, ctx, queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(jsonInt(i))})
						cancel()
						if err != nil || string(res.Data) != jsonInt(i) {
							bad.Add(1)
						}
					}
				}()
			}
			wg.Wait()
			t.Logf("%d RPCs, concurrency %d: %v (%.0f/s). local single host figure, not a production measure", total, workers, time.Since(start), float64(total)/time.Since(start).Seconds())
			if bad.Load() != 0 {
				t.Errorf("Wrong match. %d of %d RPCs failed or got another response", bad.Load(), total)
			}
		})
	}
}

// A response that arrives after the timeout is dropped and does not reach the next request.
func Test_rpcBroker_lateReplyDropped(t *testing.T) {
	uri := brokerURI(t)

	var slow atomic.Bool
	slow.Store(true)
	_, queue := startRPCServer(t, uri, true, func(req *sock.Request) (*sock.Response, error) {
		if slow.Load() {
			time.Sleep(300 * time.Millisecond)
		}
		return echoCb(req)
	})
	caller := newBrokerRabbit(t, uri)

	unmatchedBefore := counterValue(promRPCUnmatchedReply.WithLabelValues())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_, err := caller.RequestPublishOnRPCChannel(ctx, queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`1`)})
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wrong match. err=%v, want DeadlineExceeded", err)
	}

	slow.Store(false)
	res, err := caller.RequestPublishOnRPCChannel(context.Background(), queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`2`)})
	if err != nil || string(res.Data) != "2" {
		t.Fatalf("Wrong match. res=%v err=%v: the late response was taken for the next one", res, err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for counterValue(promRPCUnmatchedReply.WithLabelValues())-unmatchedBefore < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if d := counterValue(promRPCUnmatchedReply.WithLabelValues()) - unmatchedBefore; d != 1 {
		t.Errorf("Wrong match. unmatched delta=%v, want 1", d)
	}
}

// A closed replier channel (a malformed ReplyTo can cause it on some broker versions) is reopened by
// the next response, and the responses continue.
func Test_rpcBroker_replierRecoversAfterChannelClose(t *testing.T) {
	uri := brokerURI(t)

	srv, queue := startRPCServer(t, uri, true, echoCb)

	conn, err := amqp.Dial(uri)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}

	count := func() float64 {
		var sum float64
		for _, code := range []string{"541", "404", "406", "405"} {
			sum += counterValue(promReplierChannelError.WithLabelValues(code))
		}
		return sum
	}
	before := count()
	opened := counterValue(promReplierChannelOpened.WithLabelValues(publisherReasonInitial)) + counterValue(promReplierChannelOpened.WithLabelValues(publisherReasonClosed))

	// a good request first, so that the replier channel exists
	caller := newBrokerRabbit(t, uri)
	if _, err := caller.RequestPublishOnRPCChannel(context.Background(), queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`0`)}); err != nil {
		t.Fatal(err)
	}

	// A real token, taken from a request that a plain consumer receives, with its tail damaged.
	tokenQueue, err := ch.QueueDeclare("", false, true, true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	tokenMsgs, err := ch.Consume(tokenQueue.Name, "", true, true, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	replyCh, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := replyCh.Consume(replyToDirect, "", true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := replyCh.PublishWithContext(context.Background(), "", tokenQueue.Name, false, false, amqp.Publishing{ReplyTo: replyToDirect, Body: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	var token string
	select {
	case d := <-tokenMsgs:
		token = d.ReplyTo
	case <-time.After(3 * time.Second):
		t.Fatal("no token")
	}
	if !strings.HasPrefix(token, replyToDirect+".") {
		t.Fatalf("unexpected direct reply-to token shape: %d bytes", len(token))
	}
	broken := token[:len(token)-4] + "AAAA"

	body, _ := json.Marshal(&sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`0`)})
	if err := ch.PublishWithContext(context.Background(), "", queue, false, false, amqp.Publishing{
		ContentType: "text/plain", ReplyTo: broken, CorrelationId: "x", Body: body,
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)

	closed := count() - before
	t.Logf("replier channel close notifications after the damaged ReplyTo: %v (a broker version may close the channel with 541 or accept the publish)", closed)

	// Whatever the broker did, close the replier channel the way a channel exception does, and check
	// that the responses continue on a reopened channel.
	srv.replier.mu.Lock()
	pc := srv.replier.pc
	srv.replier.mu.Unlock()
	if pc == nil {
		t.Fatal("Wrong match. the replier channel does not exist after a response")
	}
	_ = pc.ch.Close()

	good := 0
	for i := 0; i < 10; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if _, err := caller.RequestPublishOnRPCChannel(ctx, queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`1`)}); err == nil {
			good++
		}
		cancel()
	}
	if good < 9 {
		t.Errorf("Wrong match. %d of 10 RPCs answered after the replier channel closed", good)
	}
	now := counterValue(promReplierChannelOpened.WithLabelValues(publisherReasonInitial)) + counterValue(promReplierChannelOpened.WithLabelValues(publisherReasonClosed))
	if now-opened < 1 {
		t.Errorf("Wrong match. the replier channel was closed but not reopened")
	}
}

// The delayed publish needs the delay exchange plugin, so this checks the wire on a plain exchange:
// the x-delay header and the transient mode reach the broker.
func Test_publisherBroker_delayedHeaders(t *testing.T) {
	uri := brokerURI(t)
	ex := fmt.Sprintf("voip1783.delay.%d", time.Now().UnixNano())
	sink := newSink(t, uri, ex)
	r := newBrokerRabbit(t, uri)

	if err := r.EventPublishWithDelayOnPublisherChannel(ex, "", pubEvt("d"), 1234); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-sink.msgs:
		if d.Headers["x-delay"] != int32(1234) || d.DeliveryMode != amqp.Transient {
			t.Errorf("Wrong match. headers=%v mode=%d", d.Headers, d.DeliveryMode)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Wrong match. the delayed message did not arrive")
	}
}

func brokerContainer(t *testing.T) string {
	c := os.Getenv("VOIPBIN_TEST_RABBITMQ_CONTAINER")
	if c == "" {
		t.Skip("VOIPBIN_TEST_RABBITMQ_CONTAINER is not set. The test needs rabbitmqctl.")
	}
	return c
}

// The RPCs of a long run use a fixed small number of channels on the broker.
func Test_rpcBroker_noChannelChurn(t *testing.T) {
	uri := brokerURI(t)
	container := brokerContainer(t)

	_, queue := startRPCServer(t, uri, true, echoCb)
	caller := newBrokerRabbit(t, uri)

	channels := func() int {
		out, err := exec.Command("docker", "exec", container, "rabbitmqctl", "list_channels", "--quiet", "pid").CombinedOutput()
		if err != nil {
			t.Fatalf("list_channels: %v: %s", err, out)
		}
		n := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "<") {
				n++
			}
		}
		return n
	}

	if _, err := caller.RequestPublishOnRPCChannel(context.Background(), queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`0`)}); err != nil {
		t.Fatal(err)
	}
	base := channels()
	for i := 0; i < 500; i++ {
		if _, err := caller.RequestPublishOnRPCChannel(context.Background(), queue, &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`1`)}); err != nil {
			t.Fatal(err)
		}
	}
	after := channels()
	t.Logf("broker channels before=%d after 500 RPCs=%d", base, after)
	if after > base+1 {
		t.Errorf("Wrong match. channels grew from %d to %d", base, after)
	}
}

// A drop of all connections by the broker: both sides reconnect and the RPCs resume.
func Test_rpcBroker_reconnect(t *testing.T) {
	uri := brokerURI(t)
	container := brokerContainer(t)

	_, queue := startRPCServer(t, uri, true, echoCb)
	caller := newBrokerRabbit(t, uri)
	req := func() *sock.Request {
		return &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`7`)}
	}
	if _, err := caller.RequestPublishOnRPCChannel(context.Background(), queue, req()); err != nil {
		t.Fatal(err)
	}

	reopenBefore := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonConnectionChanged)) +
		counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonClosed))

	if out, err := exec.Command("docker", "exec", container, "rabbitmqctl", "close_all_connections", "voip1783 test").CombinedOutput(); err != nil {
		t.Fatalf("close_all_connections: %v: %s", err, out)
	}

	deadline := time.Now().Add(30 * time.Second)
	var ok bool
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := caller.RequestPublishOnRPCChannel(ctx, queue, req())
		cancel()
		if err == nil {
			ok = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ok {
		t.Fatal("Wrong match. the RPCs did not resume after the broker closed all connections")
	}
	reopened := counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonConnectionChanged)) +
		counterValue(promRPCChannelOpened.WithLabelValues(publisherReasonClosed)) - reopenBefore
	if reopened < 1 {
		t.Errorf("Wrong match. reopen delta=%v, want >= 1", reopened)
	}
}

// A restart of the broker container.
func Test_rpcBroker_brokerRestart(t *testing.T) {
	uri := brokerURI(t)
	container := brokerContainer(t)

	_, queue := startRPCServer(t, uri, true, echoCb)
	caller := newBrokerRabbit(t, uri)
	req := func() *sock.Request {
		return &sock.Request{URI: "/v1/echo", Method: sock.RequestMethodPost, Data: json.RawMessage(`9`)}
	}
	if _, err := caller.RequestPublishOnRPCChannel(context.Background(), queue, req()); err != nil {
		t.Fatal(err)
	}

	// A request that waits while the broker stops ends with ErrRPCChannelClosed long before its ctx
	// ends (the queue has no consumer, so nobody answers).
	waiting := make(chan error, 1)
	waitStart := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_, err := caller.RequestPublishOnRPCChannel(ctx, queue+".nobody", req())
		waiting <- err
	}()
	time.Sleep(200 * time.Millisecond)

	if out, err := exec.Command("docker", "restart", "-t", "2", container).CombinedOutput(); err != nil {
		t.Fatalf("restart: %v: %s", err, out)
	}
	err := <-waiting
	if !errors.Is(err, ErrRPCChannelClosed) {
		t.Errorf("Wrong match. the waiting RPC ended with %v, want ErrRPCChannelClosed", err)
	}
	if time.Since(waitStart) > 40*time.Second {
		t.Errorf("Wrong match. the waiting RPC ended after %v, it must not wait for its ctx", time.Since(waitStart))
	}

	// the volatile queue and the exchange state are redeclared by the reconnector, and the RPCs resume
	deadline := time.Now().Add(90 * time.Second)
	var ok bool
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := caller.RequestPublishOnRPCChannel(ctx, queue, req())
		cancel()
		if err == nil {
			ok = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !ok {
		t.Fatal("Wrong match. the RPCs did not resume after the broker restart")
	}
}
