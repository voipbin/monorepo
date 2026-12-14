package eventhandler

import (
	"context"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"
)

func counterValue(t *testing.T, c prometheus.Counter) float64 {
	t.Helper()

	m := &dto.Metric{}
	if err := c.Write(m); err != nil {
		t.Fatalf("could not read the counter. err: %v", err)
	}

	return m.GetCounter().GetValue()
}

// manualClock is a clock the test moves by hand. The loop reads it right after
// ReadMessage and right after the publish, so moving it inside the publish mock
// and between the events pins where each reading is taken.
type manualClock struct {
	cur time.Time
}

func (c *manualClock) now() time.Time {
	return c.cur
}

func holdOpen(c *websocket.Conn, r *http.Request) {
	for {
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
	}
}

func Test_eventARIReceive_loopMetrics(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }

	mc := gomock.NewController(t)
	defer mc.Finish()

	// the loop reads the clock right after ReadMessage and right after the
	// publish. the publish mock moves the clock: event 1 takes 30 ms, event 2
	// takes 50 ms. the test moves it by 70 ms between the two events.
	clock := &manualClock{cur: ms(100)}
	publishTook := []time.Duration{30 * time.Millisecond, 50 * time.Millisecond}
	var calls int

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishEventRaw(gomock.Any(), "ari_event", "application/json", gomock.Any()).
		Do(func(ctx context.Context, eventType string, dataType string, data []byte) {
			clock.cur = clock.cur.Add(publishTook[calls])
			calls++
		}).Times(2)

	ts := newARIServer(t, func(c *websocket.Conn, r *http.Request) {
		_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"A"}`))
		_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"B"}`))
		holdOpen(c, r)
	})

	h := &eventHandler{
		notifyhandler: mockNotify,
		ariAddr:       hostOf(t, ts),
		nowFunc:       clock.now,
	}
	if err := h.eventARIConnect(); err != nil {
		t.Fatalf("Expected ok, but got an error. err: %v", err)
	}
	defer func() {
		_ = h.ariSock.Close()
	}()

	busy0 := counterValue(t, promLoopBusySeconds)
	wait0 := counterValue(t, promLoopReadWaitSeconds)

	ctx := context.Background()
	if err := h.eventARIReceive(ctx); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the first event of a connection has no previous publish: no read wait.
	if got := counterValue(t, promLoopBusySeconds) - busy0; math.Abs(got-0.030) > 1e-9 {
		t.Errorf("Wrong busy after event 1. expect: 0.030, got: %v", got)
	}
	if got := counterValue(t, promLoopReadWaitSeconds) - wait0; got != 0 {
		t.Errorf("Wrong read wait after event 1. expect: 0, got: %v", got)
	}

	// 70 ms pass between the end of the publish of event 1 and the read of event 2.
	clock.cur = clock.cur.Add(70 * time.Millisecond)

	if err := h.eventARIReceive(ctx); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if got := counterValue(t, promLoopBusySeconds) - busy0; math.Abs(got-0.080) > 1e-9 {
		t.Errorf("Wrong busy after event 2. expect: 0.080, got: %v", got)
	}
	if got := counterValue(t, promLoopReadWaitSeconds) - wait0; math.Abs(got-0.070) > 1e-9 {
		t.Errorf("Wrong read wait after event 2. expect: 0.070, got: %v", got)
	}
}

func Test_eventARIReceive_loopMetrics_readError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// the server closes the socket without a message: nothing is counted and
	// the publish is not called.
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	ts := newARIServer(t, func(c *websocket.Conn, r *http.Request) {})

	h := &eventHandler{notifyhandler: mockNotify, ariAddr: hostOf(t, ts)}
	if err := h.eventARIConnect(); err != nil {
		t.Fatalf("Expected ok, but got an error. err: %v", err)
	}
	defer func() {
		_ = h.ariSock.Close()
	}()

	busy0 := counterValue(t, promLoopBusySeconds)
	wait0 := counterValue(t, promLoopReadWaitSeconds)

	if err := h.eventARIReceive(context.Background()); err == nil {
		t.Fatalf("Expected an error, but got ok")
	}

	if got := counterValue(t, promLoopBusySeconds) - busy0; got != 0 {
		t.Errorf("Wrong busy. expect: 0, got: %v", got)
	}
	if got := counterValue(t, promLoopReadWaitSeconds) - wait0; got != 0 {
		t.Errorf("Wrong read wait. expect: 0, got: %v", got)
	}
}

// Test_eventARIConnect_resetsLastPublishDone checks that the reconnect gap is
// not counted as a read wait of the next connection.
func Test_eventARIConnect_resetsLastPublishDone(t *testing.T) {
	ts := newARIServer(t, holdOpen)

	h := &eventHandler{
		ariAddr:         hostOf(t, ts),
		lastPublishDone: time.Now().Add(-time.Hour),
	}
	if err := h.eventARIConnect(); err != nil {
		t.Fatalf("Expected ok, but got an error. err: %v", err)
	}
	defer func() {
		_ = h.ariSock.Close()
	}()

	if !h.lastPublishDone.IsZero() {
		t.Errorf("Wrong lastPublishDone. expect: zero, got: %v", h.lastPublishDone)
	}
}
