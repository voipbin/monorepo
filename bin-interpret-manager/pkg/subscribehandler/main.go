package subscribehandler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-common-handler/models/eventtopic"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmstreaming "monorepo/bin-transcribe-manager/models/streaming"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/pkg/interprethandler"
)

const constConsumerName = "interpret-manager"

// topicPatterns is the bind set on the global topic exchange: one pattern per (publisher, event type).
var topicPatterns = []string{
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmcall.EventTypeCallProgressing),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmcall.EventTypeCallHangup),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmconfbridge.EventTypeConfbridgeJoined),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmconfbridge.EventTypeConfbridgeLeaved),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCallManager), cmconfbridge.EventTypeConfbridgeTerminated),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameTranscribeManager), tmtranscript.EventTypeTranscriptCreated),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameTranscribeManager), tmstreaming.EventTypeSpeechStarted),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameTranscribeManager), tmstreaming.EventTypeSpeechEnded),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameTranscribeManager), tmtranscribe.EventTypeTranscribeDone),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameTranscribeManager), tmstreaming.EventTypeStreamingStopped),
	eventtopic.PatternForEventType(string(commonoutline.ServiceNameCustomerManager), cucustomer.EventTypeCustomerDeleted),
}

// SubscribeHandler is the interface of the event subscriber.
type SubscribeHandler interface {
	Run() error
}

type subscribeHandler struct {
	sockHandler      sockhandler.SockHandler
	subscribeQueue   commonoutline.QueueName
	interpretHandler interprethandler.InterpretHandler
}

var (
	metricsNamespace = commonoutline.GetMetricNameSpace(commonoutline.ServiceNameInterpretManager)

	promSubscribeProcessTime = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "subscribe_event_process_time",
			Help:      "Process time of subscribed events",
			Buckets:   []float64{50, 100, 500, 1000, 3000},
		},
		[]string{"publisher", "type"},
	)
)

func init() {
	prometheus.MustRegister(promSubscribeProcessTime)
}

// NewSubscribeHandler creates the SubscribeHandler.
func NewSubscribeHandler(sock sockhandler.SockHandler, subscribeQueue commonoutline.QueueName, interpretHandler interprethandler.InterpretHandler) SubscribeHandler {
	return &subscribeHandler{
		sockHandler:      sock,
		subscribeQueue:   subscribeQueue,
		interpretHandler: interpretHandler,
	}
}

// Run binds the subscribe queue to the topic exchange and starts to consume it.
func (h *subscribeHandler) Run() error {
	logrus.Info("Creating rabbitmq queue for subscribed event receiving.")

	if err := h.sockHandler.QueueCreate(string(h.subscribeQueue), "normal"); err != nil {
		return fmt.Errorf("could not declare the queue for subscribeHandler. err: %w", err)
	}

	// the bindings are made synchronously, before the consumer starts: they share the amqp channel
	if err := h.sockHandler.TopicCreateWithKind(string(commonoutline.QueueNameEvent), "topic"); err != nil {
		return fmt.Errorf("could not declare the global topic exchange. err: %w", err)
	}
	for _, pattern := range topicPatterns {
		if err := h.sockHandler.QueueBind(string(h.subscribeQueue), pattern, string(commonoutline.QueueNameEvent), false, nil); err != nil {
			return fmt.Errorf("could not bind the topic pattern. pattern: %s, err: %w", pattern, err)
		}
	}

	go func() {
		if errConsume := h.sockHandler.ConsumeMessage(context.Background(), string(h.subscribeQueue), constConsumerName, false, false, false, 10, h.processEventRun); errConsume != nil {
			logrus.Errorf("Could not consume the subscribed event message correctly. err: %v", errConsume)
		}
	}()

	return nil
}

// processEventRun runs the event process handler. A failed event is logged, it is not retried.
func (h *subscribeHandler) processEventRun(m *sock.Event) error {
	if err := h.processEvent(m); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":      "processEventRun",
			"publisher": m.Publisher,
			"type":      m.Type,
		}).Errorf("Could not handle the subscribed event. err: %v", err)
	}

	return nil
}

// decode unmarshals the event data into a new T.
func decode[T any](m *sock.Event) (*T, error) {
	res := new(T)
	if err := json.Unmarshal([]byte(m.Data), res); err != nil {
		return nil, fmt.Errorf("could not unmarshal the event data: %w", err)
	}

	return res, nil
}

// processEvent dispatches the event.
func (h *subscribeHandler) processEvent(m *sock.Event) error {
	ctx := context.Background()
	start := time.Now()

	var err error
	switch {
	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmcall.EventTypeCallProgressing:
		err = handle(m, func(v *cmcall.Call) error { return h.interpretHandler.EventCMCallProgressing(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmcall.EventTypeCallHangup:
		err = handle(m, func(v *cmcall.Call) error { return h.interpretHandler.EventCMCallHangup(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmconfbridge.EventTypeConfbridgeJoined:
		err = handle(m, func(v *cmconfbridge.EventConfbridgeJoined) error {
			return h.interpretHandler.EventCMConfbridgeJoined(ctx, v)
		})

	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmconfbridge.EventTypeConfbridgeLeaved:
		err = handle(m, func(v *cmconfbridge.EventConfbridgeLeaved) error {
			return h.interpretHandler.EventCMConfbridgeLeaved(ctx, v)
		})

	case m.Publisher == string(commonoutline.ServiceNameCallManager) && m.Type == cmconfbridge.EventTypeConfbridgeTerminated:
		err = handle(m, func(v *cmconfbridge.Confbridge) error { return h.interpretHandler.EventCMConfbridgeTerminated(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameTranscribeManager) && m.Type == tmtranscript.EventTypeTranscriptCreated:
		err = handle(m, func(v *tmtranscript.Transcript) error { return h.interpretHandler.EventTMTranscriptCreated(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameTranscribeManager) && m.Type == tmstreaming.EventTypeSpeechStarted:
		err = handle(m, func(v *tmstreaming.Speech) error { return h.interpretHandler.EventTMSpeechStarted(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameTranscribeManager) && m.Type == tmstreaming.EventTypeSpeechEnded:
		err = handle(m, func(v *tmstreaming.Speech) error { return h.interpretHandler.EventTMSpeechEnded(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameTranscribeManager) && m.Type == tmtranscribe.EventTypeTranscribeDone:
		err = handle(m, func(v *tmtranscribe.Transcribe) error { return h.interpretHandler.EventTMTranscribeDone(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameTranscribeManager) && m.Type == tmstreaming.EventTypeStreamingStopped:
		err = handle(m, func(v *tmstreaming.Streaming) error { return h.interpretHandler.EventTMStreamingStopped(ctx, v) })

	case m.Publisher == string(commonoutline.ServiceNameCustomerManager) && m.Type == cucustomer.EventTypeCustomerDeleted:
		err = handle(m, func(v *cucustomer.Customer) error { return h.interpretHandler.EventCUCustomerDeleted(ctx, v) })

	default:
		// ignore the event
		return nil
	}

	promSubscribeProcessTime.WithLabelValues(m.Publisher, m.Type).Observe(float64(time.Since(start).Milliseconds()))

	return err
}

// handle decodes the event data and calls the handler.
func handle[T any](m *sock.Event, fn func(*T) error) error {
	v, err := decode[T](m)
	if err != nil {
		return err
	}

	return fn(v)
}
