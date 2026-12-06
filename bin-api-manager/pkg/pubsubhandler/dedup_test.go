package pubsubhandler

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestSub creates a subscriber with its own small buffer and a controllable clock.
func newTestSub(t *testing.T, bufSize int, prefixes ...string) (*broker, *subHandler, *time.Time) {
	t.Helper()

	b := NewBrokerHandler().(*broker)
	sub := b.NewSubHandler().(*subHandler)
	t.Cleanup(sub.Terminate)

	sub.ch = make(chan message, bufSize)
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sub.now = func() time.Time { return clock }

	for _, p := range prefixes {
		if errSub := sub.Subscribe(p); errSub != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", errSub)
		}
	}

	return b, sub, &clock
}

func drain(sub *subHandler) int {
	n := 0
	for {
		select {
		case <-sub.ch:
			n++
		default:
			return n
		}
	}
}

func Test_Publish_eventID_dedup(t *testing.T) {
	topics := []string{"customer_id:c:call:1"}

	tests := []struct {
		name string

		publishes []string // event ids, in order
		expect    int
	}{
		{"same event id is delivered once", []string{"e1", "e1", "e1"}, 1},
		{"different event ids are all delivered", []string{"e1", "e2", "e3"}, 3},
		{"empty event id is never deduplicated", []string{"", "", ""}, 3},
		{"event id too long is treated as no id", []string{strings.Repeat("x", eventIDMaxLen+1), strings.Repeat("x", eventIDMaxLen+1)}, 2},
		{"event id of the max length is deduplicated", []string{strings.Repeat("x", eventIDMaxLen), strings.Repeat("x", eventIDMaxLen)}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sub, _ := newTestSub(t, 100, "customer_id:c:")

			for _, id := range tt.publishes {
				if errPub := b.Publish(topics, "m", id); errPub != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", errPub)
				}
			}

			if got := drain(sub); got != tt.expect {
				t.Errorf("Wrong delivered count. expect: %d, got: %d", tt.expect, got)
			}
		})
	}
}

func Test_Publish_oneCallDeliversOnceOnManyTopicsAndPrefixes(t *testing.T) {
	b, sub, _ := newTestSub(t, 100, "customer_id:c:", "customer_id:c:call", "agent_id:o:")

	topics := []string{
		"customer_id:c:call:1",
		"agent_id:o:call:1",
		"customer_id:c:call:call_created:1",
		"agent_id:o:call:call_created:1",
	}
	if errPub := b.Publish(topics, "m", ""); errPub != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errPub)
	}

	if got := drain(sub); got != 1 {
		t.Errorf("Wrong delivered count. expect: 1, got: %d", got)
	}
}

func Test_Publish_nonMatchIsNotRecorded(t *testing.T) {
	b, sub, _ := newTestSub(t, 100, "agent_id:o:")

	if errPub := b.Publish([]string{"customer_id:c:call:1"}, "m", "e1"); errPub != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errPub)
	}
	if got := drain(sub); got != 0 {
		t.Fatalf("Wrong delivered count. expect: 0, got: %d", got)
	}

	// a later message of the same event whose topics match must still be delivered.
	if errPub := b.Publish([]string{"agent_id:o:call:1"}, "m", "e1"); errPub != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errPub)
	}
	if got := drain(sub); got != 1 {
		t.Errorf("Wrong delivered count. expect: 1, got: %d", got)
	}
}

func Test_Publish_dropIsNotRecorded(t *testing.T) {
	b, sub, _ := newTestSub(t, 1, "customer_id:c:")
	topics := []string{"customer_id:c:call:1"}

	_ = b.Publish(topics, "first", "e1")  // fills the buffer
	_ = b.Publish(topics, "second", "e2") // dropped, must not be recorded
	if got := drain(sub); got != 1 {
		t.Fatalf("Wrong delivered count. expect: 1, got: %d", got)
	}

	_ = b.Publish(topics, "second", "e2")
	if got := drain(sub); got != 1 {
		t.Errorf("A dropped event must be deliverable later. expect: 1, got: %d", got)
	}
}

func Test_Publish_ttl(t *testing.T) {
	b, sub, clock := newTestSub(t, 100, "customer_id:c:")
	topics := []string{"customer_id:c:call:1"}

	_ = b.Publish(topics, "m", "e1")
	*clock = clock.Add(sub.seenTTL - time.Second)
	_ = b.Publish(topics, "m", "e1") // inside the ttl
	if got := drain(sub); got != 1 {
		t.Fatalf("Wrong delivered count inside the ttl. expect: 1, got: %d", got)
	}

	*clock = clock.Add(2 * time.Second) // 31s after the first delivery
	_ = b.Publish(topics, "m", "e1")
	if got := drain(sub); got != 1 {
		t.Errorf("Wrong delivered count after the ttl. expect: 1, got: %d", got)
	}
}

// an id exactly ttl old is forgotten: the boundary belongs to expiry.
func Test_Publish_ttlBoundary(t *testing.T) {
	b, sub, clock := newTestSub(t, 100, "customer_id:c:")
	topics := []string{"customer_id:c:call:1"}

	_ = b.Publish(topics, "m", "e1")
	*clock = clock.Add(sub.seenTTL)
	_ = b.Publish(topics, "m", "e1")
	if got := drain(sub); got != 2 {
		t.Errorf("Wrong delivered count at the ttl boundary. expect: 2, got: %d", got)
	}
}

func Test_Publish_capEvictsOldest(t *testing.T) {
	b, sub, _ := newTestSub(t, 100, "customer_id:c:")
	sub.seenCap = 2
	topics := []string{"customer_id:c:call:1"}

	for _, id := range []string{"e1", "e2", "e3"} { // e1 is evicted by e3
		_ = b.Publish(topics, "m", id)
	}
	if got := drain(sub); got != 3 {
		t.Fatalf("Wrong delivered count. expect: 3, got: %d", got)
	}

	_ = b.Publish(topics, "m", "e3") // still remembered
	if got := drain(sub); got != 0 {
		t.Errorf("e3 must be suppressed. got: %d", got)
	}
	_ = b.Publish(topics, "m", "e1") // forgotten, delivered again (a duplicate is allowed, a loss is not)
	if got := drain(sub); got != 1 {
		t.Errorf("e1 must be delivered. got: %d", got)
	}

	if len(sub.seen) > sub.seenCap {
		t.Errorf("The seen list exceeds the cap. cap: %d, len: %d", sub.seenCap, len(sub.seen))
	}
}

func Test_Publish_separateSubscribersAreIndependent(t *testing.T) {
	b := NewBrokerHandler().(*broker)
	a := b.NewSubHandler().(*subHandler)
	c := b.NewSubHandler().(*subHandler)
	defer a.Terminate()
	defer c.Terminate()
	_ = a.Subscribe("customer_id:c:")
	_ = c.Subscribe("agent_id:o:")

	_ = b.Publish([]string{"customer_id:c:call:1"}, "m", "e1")
	_ = b.Publish([]string{"agent_id:o:call:1"}, "m", "e1")

	if len(a.ch) != 1 || len(c.ch) != 1 {
		t.Errorf("Wrong delivered count. expect: 1 and 1, got: %d and %d", len(a.ch), len(c.ch))
	}
}

func Test_Terminate_unregisters(t *testing.T) {
	b, sub, _ := newTestSub(t, 100, "customer_id:c:")
	sub.Terminate()

	b.mu.RLock()
	_, ok := b.subs[sub]
	b.mu.RUnlock()
	if ok {
		t.Errorf("The terminated subscriber is still registered.")
	}
}

// the messages of one event arrive concurrently (one goroutine per message); each
// subscriber still gets one. Run with -race.
func Test_Publish_concurrentSameEventID(t *testing.T) {
	for i := 0; i < 50; i++ {
		b, sub, _ := newTestSub(t, 1000, "customer_id:c:")

		var wg sync.WaitGroup
		for n := 0; n < 16; n++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = b.Publish([]string{"customer_id:c:call:1", "customer_id:c:call:call_created:1"}, "m", fmt.Sprintf("event-%d", i))
			}()
		}
		wg.Wait()

		if got := drain(sub); got != 1 {
			t.Fatalf("Wrong delivered count. expect: 1, got: %d", got)
		}
	}
}
