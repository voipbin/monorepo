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

// eventRoute decodes the data of one event type and calls its handler.
type eventRoute func(ctx context.Context, m *sock.Event) error

// route builds the route of an event whose data is a T.
func route[T any](fn func(context.Context, *T) error) eventRoute {
	return func(ctx context.Context, m *sock.Event) error {
		return handle(m, func(v *T) error { return fn(ctx, v) })
	}
}

// routeKey is the key of the route of an event.
func routeKey(publisher string, eventType string) string {
	return publisher + "|" + eventType
}

// routes returns the events that the service handles.
func (h *subscribeHandler) routes() map[string]eventRoute {
	cm := string(commonoutline.ServiceNameCallManager)
	tm := string(commonoutline.ServiceNameTranscribeManager)
	cu := string(commonoutline.ServiceNameCustomerManager)

	return map[string]eventRoute{
		routeKey(cm, cmcall.EventTypeCallProgressing):            route(h.interpretHandler.EventCMCallProgressing),
		routeKey(cm, cmcall.EventTypeCallHangup):                 route(h.interpretHandler.EventCMCallHangup),
		routeKey(cm, cmconfbridge.EventTypeConfbridgeJoined):     route(h.interpretHandler.EventCMConfbridgeJoined),
		routeKey(cm, cmconfbridge.EventTypeConfbridgeLeaved):     route(h.interpretHandler.EventCMConfbridgeLeaved),
		routeKey(cm, cmconfbridge.EventTypeConfbridgeTerminated): route(h.interpretHandler.EventCMConfbridgeTerminated),
		routeKey(tm, tmtranscript.EventTypeTranscriptCreated):    route(h.interpretHandler.EventTMTranscriptCreated),
		routeKey(tm, tmstreaming.EventTypeSpeechStarted):         route(h.interpretHandler.EventTMSpeechStarted),
		routeKey(tm, tmstreaming.EventTypeSpeechEnded):           route(h.interpretHandler.EventTMSpeechEnded),
		routeKey(tm, tmtranscribe.EventTypeTranscribeDone):       route(h.interpretHandler.EventTMTranscribeDone),
		routeKey(tm, tmstreaming.EventTypeStreamingStopped):      route(h.interpretHandler.EventTMStreamingStopped),
		routeKey(cu, cucustomer.EventTypeCustomerDeleted):        route(h.interpretHandler.EventCUCustomerDeleted),
	}
}

// processEvent dispatches the event.
func (h *subscribeHandler) processEvent(m *sock.Event) error {
	fn, ok := h.routes()[routeKey(m.Publisher, m.Type)]
	if !ok {
		// ignore the event
		return nil
	}

	start := time.Now()
	err := fn(context.Background(), m)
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
