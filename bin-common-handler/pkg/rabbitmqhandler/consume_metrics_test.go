package rabbitmqhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	amqp "github.com/rabbitmq/amqp091-go"

	"monorepo/bin-common-handler/models/sock"
)

// VOIP-1794: tests of the consume worker metrics and the publish time header.
//
// Every test uses its own queue label value, so the tests do not share a series and the delta of a series is the
// effect of the test alone.

var queueSeq atomic.Int64

// uniqueQueue returns a queue label value that no other test or run (-count, -shuffle) uses, so the series of a test starts empty.
func uniqueQueue(base string) string {
	return fmt.Sprintf("%s-%d", base, queueSeq.Add(1))
}

// fakeAcknowledger records the Ack and Nack calls of a delivery.
type fakeAcknowledger struct {
	mu          sync.Mutex
	acks        int
	nacks       int
	nackRequeue bool
	ackErr      error
}

func (f *fakeAcknowledger) Ack(tag uint64, multiple bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acks++
	return f.ackErr
}

func (f *fakeAcknowledger) Nack(tag uint64, multiple bool, requeue bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nacks++
	f.nackRequeue = requeue
	return nil
}

func (f *fakeAcknowledger) Reject(tag uint64, requeue bool) error { return nil }

// sampleCount returns the sample count of a histogram series.
func sampleCount(t *testing.T, o prometheus.Observer) uint64 {
	t.Helper()

	m, ok := o.(prometheus.Metric)
	if !ok {
		t.Fatalf("The observer is not a metric. type: %T", o)
	}

	var out dto.Metric
	if err := m.Write(&out); err != nil {
		t.Fatalf("Could not write the metric. err: %v", err)
	}

	return out.GetHistogram().GetSampleCount()
}

func gaugeValue(t *testing.T, g prometheus.Gauge) float64 {
	t.Helper()

	var out dto.Metric
	if err := g.Write(&out); err != nil {
		t.Fatalf("Could not write the gauge. err: %v", err)
	}

	return out.GetGauge().GetValue()
}

func eventBody(t *testing.T) []byte {
	t.Helper()

	b, err := json.Marshal(&sock.Event{Type: "t", Publisher: "p", DataType: "application/json", Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// workerCounts is the sample count of every histogram of the event worker for one queue.
type workerCounts struct {
	deliverToStart uint64
	unmarshal      uint64
	total          uint64
	sojourn        uint64
	ack            uint64
	retry          uint64
	drop           uint64
	requeue        uint64
}

func readWorkerCounts(t *testing.T, queue string) workerCounts {
	t.Helper()

	return workerCounts{
		deliverToStart: sampleCount(t, promConsumeDeliverToStart.WithLabelValues(queue)),
		unmarshal:      sampleCount(t, promConsumeUnmarshal.WithLabelValues(queue)),
		total:          sampleCount(t, promConsumeTotal.WithLabelValues(queue)),
		sojourn:        sampleCount(t, promConsumeSojourn.WithLabelValues(queue)),
		ack:            sampleCount(t, promConsumeAckOrRetry.WithLabelValues(queue, ackKindAck)),
		retry:          sampleCount(t, promConsumeAckOrRetry.WithLabelValues(queue, ackKindRetry)),
		drop:           sampleCount(t, promConsumeAckOrRetry.WithLabelValues(queue, ackKindDrop)),
		requeue:        sampleCount(t, promConsumeAckOrRetry.WithLabelValues(queue, ackKindRequeue)),
	}
}

func Test_consumeOne(t *testing.T) {
	type publishCall struct {
		exchange string
		key      string
		headers  amqp.Table
	}

	tests := []struct {
		name string

		headers    amqp.Table
		body       []byte // nil is a valid event
		cbErr      error
		publishErr error
		ackErr     error

		expectCallback bool
		expectRetry    bool // the delayed copy is published
		expect         workerCounts
		expectAcks     int
		expectNacks    int
	}{
		{
			name:           "success is acked once and observed once everywhere",
			headers:        amqp.Table{headerPublishedAt: time.Now().Add(-5 * time.Millisecond).UnixNano()},
			expectCallback: true,
			expect:         workerCounts{deliverToStart: 1, unmarshal: 1, total: 1, sojourn: 1, ack: 1},
			expectAcks:     1,
		},
		{
			name:           "callback error schedules one retry and the copy has no publish time",
			headers:        amqp.Table{headerPublishedAt: time.Now().Add(-5 * time.Millisecond).UnixNano()},
			cbErr:          errors.New("fail"),
			expectCallback: true,
			expectRetry:    true,
			expect:         workerCounts{deliverToStart: 1, unmarshal: 1, total: 1, sojourn: 1, retry: 1},
			expectAcks:     1,
		},
		{
			name:           "retries exhausted is dropped",
			headers:        amqp.Table{headerRetryCount: int32(maxEventRetries)},
			cbErr:          errors.New("fail"),
			expectCallback: true,
			expect:         workerCounts{deliverToStart: 1, unmarshal: 1, total: 1, drop: 1},
			expectAcks:     1,
		},
		{
			name:           "republish failure falls back to a requeue",
			cbErr:          errors.New("fail"),
			publishErr:     errors.New("broker"),
			expectCallback: true,
			expectRetry:    true,
			expect:         workerCounts{deliverToStart: 1, unmarshal: 1, total: 1, requeue: 1},
			expectNacks:    1,
		},
		{
			name:           "ack failure after a successful republish is observed once as a retry",
			cbErr:          errors.New("fail"),
			ackErr:         errors.New("ack"),
			expectCallback: true,
			expectRetry:    true,
			expect:         workerCounts{deliverToStart: 1, unmarshal: 1, total: 1, retry: 1},
			expectAcks:     1,
		},
		{
			name:        "unmarshal error never starts the callback and goes through the retry path",
			body:        []byte("not json"),
			expectRetry: true,
			expect:      workerCounts{unmarshal: 1, total: 1, retry: 1},
			expectAcks:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := uniqueQueue("q-consume-one")

			ack := &fakeAcknowledger{ackErr: tt.ackErr}
			var published []publishCall
			r := &rabbit{
				publishDelayed: func(exchange, key string, message []byte, headers amqp.Table, mode uint8) error {
					published = append(published, publishCall{exchange, key, headers})
					return tt.publishErr
				},
			}

			body := tt.body
			if body == nil {
				body = eventBody(t)
			}
			message := amqp.Delivery{Acknowledger: ack, Headers: tt.headers, Body: body}

			callbackCalled := 0
			inflightInside := float64(-1)
			cb := func(*sock.Event) error {
				callbackCalled++
				inflightInside = gaugeValue(t, promConsumeInflight.WithLabelValues(queue))
				return tt.cbErr
			}

			r.consumeOne(message, queue, cb)

			if got := readWorkerCounts(t, queue); got != tt.expect {
				t.Errorf("Wrong match.\nexpect: %+v\ngot:    %+v", tt.expect, got)
			}
			if tt.expectCallback != (callbackCalled == 1) || callbackCalled > 1 {
				t.Errorf("Wrong match. callback calls: %d, expect callback: %v", callbackCalled, tt.expectCallback)
			}
			if tt.expectCallback && inflightInside != 1 {
				t.Errorf("Wrong match. inflight inside the callback: %v, expect: 1", inflightInside)
			}
			if got := gaugeValue(t, promConsumeInflight.WithLabelValues(queue)); got != 0 {
				t.Errorf("Wrong match. inflight after the message: %v, expect: 0", got)
			}
			if ack.acks != tt.expectAcks || ack.nacks != tt.expectNacks {
				t.Errorf("Wrong match. acks: %d, nacks: %d, expect: %d and %d", ack.acks, ack.nacks, tt.expectAcks, tt.expectNacks)
			}
			if tt.expectNacks > 0 && !ack.nackRequeue {
				t.Errorf("Wrong match. the nack is not a requeue")
			}

			if !tt.expectRetry {
				if len(published) != 0 {
					t.Errorf("Wrong match. unexpected republish: %+v", published)
				}
				return
			}
			if len(published) != 1 {
				t.Fatalf("Wrong match. republish count: %d, expect: 1", len(published))
			}
			if _, ok := published[0].headers[headerPublishedAt]; ok {
				t.Errorf("Wrong match. the retry copy carries the publish time header")
			}
			if published[0].headers[headerRetryCount] != 1 {
				t.Errorf("Wrong match. retry count header: %v, expect: 1", published[0].headers[headerRetryCount])
			}
		})
	}
}

// Test_consumeOne_originalHeadersKept pins that removing the publish time from the retry copy does not touch the
// headers of the original delivery.
func Test_consumeOne_originalHeadersKept(t *testing.T) {
	r := &rabbit{publishDelayed: func(string, string, []byte, amqp.Table, uint8) error { return nil }}
	headers := amqp.Table{headerPublishedAt: int64(1)}
	message := amqp.Delivery{Acknowledger: &fakeAcknowledger{}, Headers: headers, Body: eventBody(t)}

	r.consumeOne(message, uniqueQueue("q-orig-headers"), func(*sock.Event) error { return errors.New("fail") })

	if _, ok := headers[headerPublishedAt]; !ok {
		t.Errorf("Wrong match. the header of the original delivery was removed")
	}
}

func Test_sojournObserve(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name string

		message amqp.Delivery

		expectSojourn uint64
		expectReason  string
	}{
		{"valid", amqp.Delivery{Headers: amqp.Table{headerPublishedAt: now.Add(-10 * time.Millisecond).UnixNano()}}, 1, ""},
		{"missing header", amqp.Delivery{}, 0, sojournSkipMissing},
		{"header without the key", amqp.Delivery{Headers: amqp.Table{"x-other": 1}}, 0, sojournSkipMissing},
		{"not an int64", amqp.Delivery{Headers: amqp.Table{headerPublishedAt: int32(5)}}, 0, sojournSkipInvalid},
		{"string", amqp.Delivery{Headers: amqp.Table{headerPublishedAt: "5"}}, 0, sojournSkipInvalid},
		{"future", amqp.Delivery{Headers: amqp.Table{headerPublishedAt: now.Add(time.Hour).UnixNano()}}, 0, sojournSkipFuture},
		{"redelivered", amqp.Delivery{Redelivered: true, Headers: amqp.Table{headerPublishedAt: now.Add(-time.Second).UnixNano()}}, 0, sojournSkipRedelivery},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := uniqueQueue("q-sojourn")

			sojournObserve(queue, tt.message, now)

			if got := sampleCount(t, promConsumeSojourn.WithLabelValues(queue)); got != tt.expectSojourn {
				t.Errorf("Wrong match. sojourn count: %d, expect: %d", got, tt.expectSojourn)
			}
			for _, reason := range []string{sojournSkipMissing, sojournSkipInvalid, sojournSkipFuture, sojournSkipRedelivery} {
				want := float64(0)
				if reason == tt.expectReason {
					want = 1
				}
				if got := counterValue(promConsumeSojournSkipped.WithLabelValues(queue, reason)); got != want {
					t.Errorf("Wrong match. skipped %s: %v, expect: %v", reason, got, want)
				}
			}
		})
	}
}

func Test_sojournObserve_value(t *testing.T) {
	now := time.Now()
	queue := uniqueQueue("q-sojourn-value")

	sojournObserve(queue, amqp.Delivery{Headers: amqp.Table{headerPublishedAt: now.Add(-250 * time.Millisecond).UnixNano()}}, now)

	m := promConsumeSojourn.WithLabelValues(queue).(prometheus.Metric)
	var out dto.Metric
	if err := m.Write(&out); err != nil {
		t.Fatal(err)
	}
	if sum := out.GetHistogram().GetSampleSum(); sum < 0.249 || sum > 0.251 {
		t.Errorf("Wrong match. sojourn in seconds: %v, expect: 0.25", sum)
	}
}

func Test_consumeRPCWorker_sojourn(t *testing.T) {
	queue := uniqueQueue("q-rpc-worker-sojourn")
	ack := &fakeAcknowledger{}

	messages := make(chan amqp.Delivery, 2)
	messages <- amqp.Delivery{Acknowledger: ack, Headers: amqp.Table{headerPublishedAt: time.Now().Add(-time.Millisecond).UnixNano()}, Body: []byte(`{"uri":"/x","method":"GET"}`)}
	messages <- amqp.Delivery{Acknowledger: ack, Body: []byte(`{"uri":"/x","method":"GET"}`)}
	close(messages)

	r := &rabbit{}
	r.consumeRPCWorker(messages, queue, func(*sock.Request) (*sock.Response, error) { return nil, nil }, false)

	if got := sampleCount(t, promConsumeSojourn.WithLabelValues(queue)); got != 1 {
		t.Errorf("Wrong match. sojourn count: %d, expect: 1", got)
	}
	if got := counterValue(promConsumeSojournSkipped.WithLabelValues(queue, sojournSkipMissing)); got != 1 {
		t.Errorf("Wrong match. missing count: %v, expect: 1", got)
	}
	if ack.acks != 2 {
		t.Errorf("Wrong match. acks: %d, expect: 2", ack.acks)
	}
	// the RPC worker has no event worker metrics.
	if got := sampleCount(t, promConsumeTotal.WithLabelValues(queue)); got != 0 {
		t.Errorf("Wrong match. total count: %d, expect: 0", got)
	}
}

// stampChannel is a channel that records what is published on it.
type stampChannel struct {
	*mockChannel

	mu        sync.Mutex
	published []amqp.Publishing
}

func (c *stampChannel) PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.published = append(c.published, msg)
	return nil
}

func assertStamp(t *testing.T, msg amqp.Publishing, before, after time.Time) {
	t.Helper()

	v, ok := msg.Headers[headerPublishedAt]
	if !ok {
		t.Fatalf("Wrong match. the publish time header is missing. headers: %v", msg.Headers)
	}
	ns, ok := v.(int64)
	if !ok {
		t.Fatalf("Wrong match. the header type is %T, expect: int64", v)
	}
	if ns < before.UnixNano() || ns > after.UnixNano() {
		t.Errorf("Wrong match. the stamp %d is not between %d and %d", ns, before.UnixNano(), after.UnixNano())
	}
}

func Test_publish_stamp(t *testing.T) {
	t.Run("EventPublish stamps", func(t *testing.T) {
		ch := &stampChannel{mockChannel: newMockChannel()}
		conn := newMockConnection()
		conn.channelFunc = func() (amqpChannel, error) { return ch, nil }
		r := &rabbit{connection: conn}

		before := time.Now()
		if err := r.EventPublish("ex", "k", pubEvt("e")); err != nil {
			t.Fatal(err)
		}
		assertStamp(t, ch.published[0], before, time.Now())
	})

	t.Run("RequestPublish stamps", func(t *testing.T) {
		ch := &stampChannel{mockChannel: newMockChannel()}
		conn := newMockConnection()
		conn.channelFunc = func() (amqpChannel, error) { return ch, nil }
		r := &rabbit{connection: conn}

		// no response arrives, so the call ends with the context; the request is published before that.
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		before := time.Now()
		_, _ = r.RequestPublish(ctx, "q.test", rpcReq())
		if len(ch.published) != 1 {
			t.Fatalf("Wrong match. published: %d, expect: 1", len(ch.published))
		}
		assertStamp(t, ch.published[0], before, time.Now())
	})

	t.Run("EventPublishOnPublisherChannel stamps", func(t *testing.T) {
		ch := newPubMockChannel(t)
		r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})

		before := time.Now()
		if err := r.EventPublishOnPublisherChannel("ex", "k", pubEvt("e")); err != nil {
			t.Fatal(err)
		}
		assertStamp(t, ch.published[0], before, time.Now())
	})

	t.Run("RequestPublishOnRPCChannel stamps", func(t *testing.T) {
		ch := newRPCMockChannel(t)
		echoOnPublish(ch)
		r := newPubRabbit(&rpcMockConn{channels: []*rpcMockChannel{ch}})

		before := time.Now()
		if _, err := r.RequestPublishOnRPCChannel(context.Background(), "q.test", rpcReq()); err != nil {
			t.Fatal(err)
		}
		assertStamp(t, ch.published[0], before, time.Now())
	})

	t.Run("delayed publishes carry no stamp", func(t *testing.T) {
		ch := newPubMockChannel(t)
		r := newPubRabbit(&pubMockConn{channels: []*pubMockChannel{ch}})

		if err := r.EventPublishWithDelayOnPublisherChannel("ex", "k", pubEvt("e"), 1000); err != nil {
			t.Fatal(err)
		}
		if err := r.RequestPublishWithDelayOnPublisherChannel("k", rpcReq(), 1000); err != nil {
			t.Fatal(err)
		}
		for i, msg := range ch.published {
			if _, ok := msg.Headers[headerPublishedAt]; ok {
				t.Errorf("Wrong match. publish %d carries the stamp", i)
			}
		}
	})

	t.Run("EventPublishWithDelay carries no stamp", func(t *testing.T) {
		ch := &stampChannel{mockChannel: newMockChannel()}
		conn := newMockConnection()
		conn.channelFunc = func() (amqpChannel, error) { return ch, nil }
		r := &rabbit{connection: conn}

		if err := r.EventPublishWithDelay("ex", "k", pubEvt("e"), 1000); err != nil {
			t.Fatal(err)
		}
		if _, ok := ch.published[0].Headers[headerPublishedAt]; ok {
			t.Errorf("Wrong match. the delayed publish carries the stamp")
		}
	})
}

// fakeAcknowledgerNoop acknowledges without recording, for the benchmark.
type fakeAcknowledgerNoop struct{}

func (fakeAcknowledgerNoop) Ack(uint64, bool) error        { return nil }
func (fakeAcknowledgerNoop) Nack(uint64, bool, bool) error { return nil }
func (fakeAcknowledgerNoop) Reject(uint64, bool) error     { return nil }

// Benchmark_consumeOne measures one successful message of an event worker with an empty callback, so the result is
// the cost of the worker side work (the metrics, the unmarshal and the ack) per message.
func Benchmark_consumeOne(b *testing.B) {
	body, _ := json.Marshal(&sock.Event{Type: "t", Publisher: "p", DataType: "application/json", Data: json.RawMessage(`{}`)})
	r := &rabbit{}
	cb := func(*sock.Event) error { return nil }

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		message := amqp.Delivery{
			Acknowledger: fakeAcknowledgerNoop{},
			Headers:      amqp.Table{headerPublishedAt: time.Now().UnixNano()},
			Body:         body,
		}
		r.consumeOne(message, "q-bench", cb)
	}
}
