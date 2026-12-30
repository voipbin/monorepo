// Package subscribehandler consumes the events of other services that tts-manager acts on.
package subscribehandler

import (
	"context"
	"fmt"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-common-handler/models/eventtopic"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-tts-manager/pkg/speakinghandler"

	"github.com/sirupsen/logrus"
)

// topicPatterns is the bind set on the global topic exchange: one pattern per dispatched
// (publisher, event type) pair.
var topicPatterns = []string{
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmcall.EventTypeCallHangup),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmconfbridge.EventTypeConfbridgeTerminated),
}

// SubscribeHandler consumes the subscribed events.
type SubscribeHandler interface {
	Run() error
}

type subscribeHandler struct {
	sockHandler     sockhandler.SockHandler
	subscribeQueue  commonoutline.QueueName
	speakingHandler speakinghandler.SpeakingHandler
}

// NewSubscribeHandler creates a new SubscribeHandler.
func NewSubscribeHandler(
	sockHandler sockhandler.SockHandler,
	subscribeQueue commonoutline.QueueName,
	speakingHandler speakinghandler.SpeakingHandler,
) SubscribeHandler {
	return &subscribeHandler{
		sockHandler:     sockHandler,
		subscribeQueue:  subscribeQueue,
		speakingHandler: speakingHandler,
	}
}

// Run declares and binds the subscribe queue and starts to consume it.
func (h *subscribeHandler) Run() error {
	log := logrus.WithFields(logrus.Fields{
		"func": "Run",
	})

	if err := h.sockHandler.QueueCreate(string(h.subscribeQueue), "normal"); err != nil {
		return fmt.Errorf("could not declare the queue for subscribeHandler. err: %w", err)
	}

	// The binding must be done before the consume starts: both use the channel of the queue, and
	// running them at the same time makes the broker close it.
	if err := h.sockHandler.TopicCreateWithKind(string(commonoutline.QueueNameEvent), "topic"); err != nil {
		return fmt.Errorf("could not declare the global topic exchange. err: %w", err)
	}

	for _, pattern := range topicPatterns {
		if err := h.sockHandler.QueueBind(string(h.subscribeQueue), pattern, string(commonoutline.QueueNameEvent), false, nil); err != nil {
			return fmt.Errorf("could not bind the topic pattern. pattern: %s, err: %w", pattern, err)
		}
	}

	go func() {
		if errConsume := h.sockHandler.ConsumeMessage(context.Background(), string(h.subscribeQueue), string(commonoutline.ServiceNameTTSManager), false, false, false, 10, h.processEvent); errConsume != nil {
			log.Errorf("Could not consume the subscribed event. err: %v", errConsume)
		}
	}()

	return nil
}

// processEvent dispatches a subscribed event. An error is returned so that the event is retried.
func (h *subscribeHandler) processEvent(m *sock.Event) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "processEvent",
		"publisher": m.Publisher,
		"type":      m.Type,
	})
	ctx := context.Background()

	var err error
	switch {
	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmcall.EventTypeCallHangup:
		err = h.processEventCMCallHangup(ctx, m)

	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmconfbridge.EventTypeConfbridgeTerminated:
		err = h.processEventCMConfbridgeTerminated(ctx, m)

	default:
		return nil
	}

	if err != nil {
		log.Errorf("Could not handle the subscribed event. err: %v", err)
		return fmt.Errorf("could not process the event. type: %s, err: %w", m.Type, err)
	}

	return nil
}
