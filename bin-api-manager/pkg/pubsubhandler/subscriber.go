package pubsubhandler

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// subHandler is a per-WebSocket-connection subscriber.
type subHandler struct {
	broker *broker

	mu     sync.Mutex
	topics []string // subscribed topic prefixes

	// seen holds the event ids already delivered to this subscriber, in delivery order, so that
	// the messages of one logical event are delivered once. It is guarded by mu and bounded by
	// seenCap and seenTTL. now is the clock, replaceable in tests.
	seen    []seenEvent
	seenCap int
	seenTTL time.Duration
	now     func() time.Time

	ch        chan message  // buffered delivery channel; never closed
	done      chan struct{} // closed by Terminate to signal shutdown
	closeOnce sync.Once
}

// deliver forwards the message to this subscriber when one of its subscribed
// prefixes matches one of the topics. Matching is prefix-based and deliver-once:
// even when several prefixes match several topics, the message is enqueued a
// single time. When the buffer is full the message is dropped for this
// subscriber only.
//
// A non-empty eventID names the logical event of the message. The messages of
// one logical event can reach the subscriber as separate calls (a publisher
// that sends one event under several routing keys), so the delivered event ids
// are remembered and a message of an already delivered event id is skipped.
// The whole decision runs under s.mu so that concurrent calls of one event id
// cannot both pass. The memory is bounded by seenCap and seenTTL; a forgotten id
// is delivered again, which is a duplicate and never a loss. A message that did
// not match or was dropped is not remembered.
func (s *subHandler) deliver(topics []string, eventID string, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	matchedTopic := ""
	for _, topic := range topics {
		if s.matchLocked(topic) {
			matchedTopic = topic
			break
		}
	}
	if matchedTopic == "" {
		return
	}

	var now time.Time
	if eventID != "" {
		now = s.now()
		s.evictExpiredLocked(now)
		for _, e := range s.seen {
			if e.id == eventID {
				return
			}
		}
	}

	select {
	case s.ch <- message{topic: matchedTopic, data: msg}:
	default:
		promPubsubDroppedTotal.Inc()
		return
	}

	if eventID == "" {
		return
	}

	s.seen = append(s.seen, seenEvent{id: eventID, at: now})
	if over := len(s.seen) - s.seenCap; over > 0 {
		s.seen = append(s.seen[:0], s.seen[over:]...)
	}
}

// matchLocked returns true when one of the subscribed prefixes matches the topic.
// The caller holds s.mu.
func (s *subHandler) matchLocked(topic string) bool {
	for _, prefix := range s.topics {
		if strings.HasPrefix(topic, prefix) {
			return true
		}
	}

	return false
}

// evictExpiredLocked drops the remembered event ids older than seenTTL. The list is in
// delivery order, so the expired ones are at the front. The caller holds s.mu.
func (s *subHandler) evictExpiredLocked(now time.Time) {
	n := 0
	for n < len(s.seen) && now.Sub(s.seen[n].at) >= s.seenTTL {
		n++
	}
	if n > 0 {
		s.seen = append(s.seen[:0], s.seen[n:]...)
	}
}

// Subscribe subscribes the topic prefix. Re-subscribing the same topic is a
// no-op.
func (s *subHandler) Subscribe(topic string) error {
	log := logrus.WithFields(logrus.Fields{
		"func": "Subscribe",
	})

	s.mu.Lock()
	defer s.mu.Unlock()

	// check already subscribed topic
	if slices.Contains(s.topics, topic) {
		log.Debugf("The topic already subscribed. topic: %s", topic)
		return nil
	}

	s.topics = append(s.topics, topic)
	log.Debugf("Subscribed the topic correctly. topic: %s", topic)

	return nil
}

// Unsubscribe unsubscribes the topic prefix.
func (s *subHandler) Unsubscribe(topic string) error {
	log := logrus.WithFields(logrus.Fields{
		"func": "Unsubscribe",
	})

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := slices.Index(s.topics, topic)
	if idx == -1 {
		// nothing to unsubscribe
		return nil
	}
	s.topics = slices.Delete(s.topics, idx, idx+1)
	log.Debugf("Unsubscribed the topic correctly. topic: %s", topic)

	return nil
}

// Terminate unregisters the subscriber from the broker and signals the Run
// loop to stop. It is idempotent. The data channel is intentionally never
// closed; see broker.unregister for the shutdown-safety rationale.
func (s *subHandler) Terminate() {
	log := logrus.WithFields(logrus.Fields{
		"func": "Terminate",
	})

	s.closeOnce.Do(func() {
		s.broker.unregister(s)
		close(s.done)
		log.Debug("Terminated the subscriber.")
	})
}
