package listenhandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/pkg/dbhandler"
	"monorepo/bin-interpret-manager/pkg/interprethandler"
)

// pagination parameters
const (
	PageSize  = "page_size"
	PageToken = "page_token"
)

const constConsumerName = "interpret-manager"

// ListenHandler is the interface of the request listener.
type ListenHandler interface {
	Run(queue string) error
}

type listenHandler struct {
	sockHandler      sockhandler.SockHandler
	interpretHandler interprethandler.InterpretHandler
}

var (
	regUUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

	// v1
	regV1Interprets                  = regexp.MustCompile(`/v1/interprets$`)
	regV1InterpretsConfbridge        = regexp.MustCompile(`/v1/interprets/confbridge$`)
	regV1InterpretsStop              = regexp.MustCompile(`/v1/interprets/stop$`)
	regV1InterpretsGet               = regexp.MustCompile(`/v1/interprets\?`)
	regV1InterpretsID                = regexp.MustCompile("/v1/interprets/" + regUUID + "$")
	regV1InterpretsIDStop            = regexp.MustCompile("/v1/interprets/" + regUUID + "/stop$")
	regV1InterpretsIDUtterancesGet   = regexp.MustCompile("/v1/interprets/" + regUUID + "/utterances\\?")
	regV1InterpretsIDUtterancesGetNo = regexp.MustCompile("/v1/interprets/" + regUUID + "/utterances$")
)

var (
	metricsNamespace = "interpret_manager"

	promReceivedRequestProcessTime = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "receive_request_process_time",
			Help:      "Process time of received request",
			Buckets:   []float64{50, 100, 500, 1000, 3000},
		},
		[]string{"type", "method"},
	)
)

func init() {
	prometheus.MustRegister(promReceivedRequestProcessTime)
}

// simpleResponse returns a response that has a status code only.
func simpleResponse(code int) *sock.Response {
	return &sock.Response{StatusCode: code}
}

// errorResponse maps a handler error to the response: a typed error keeps its status, a not found
// database error is a 404, anything else is a 500.
func errorResponse(err error) *sock.Response {
	if err == nil {
		return simpleResponse(http.StatusInternalServerError)
	}

	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) {
		resp, e := cerrors.ToResponse(ve)
		if e == nil {
			return resp
		}
		logrus.WithField("func", "errorResponse").Errorf("Could not convert the typed error. err: %v", e)
		return simpleResponse(http.StatusInternalServerError)
	}

	if stderrors.Is(err, dbhandler.ErrNotFound) {
		return simpleResponse(http.StatusNotFound)
	}

	return simpleResponse(http.StatusInternalServerError)
}

// NewListenHandler creates the ListenHandler.
func NewListenHandler(sockHandler sockhandler.SockHandler, interpretHandler interprethandler.InterpretHandler) ListenHandler {
	return &listenHandler{
		sockHandler:      sockHandler,
		interpretHandler: interpretHandler,
	}
}

// Run starts to receive the requests of the queue.
func (h *listenHandler) Run(queue string) error {
	logrus.WithField("queue", queue).Info("Creating rabbitmq queue for listen.")

	if err := h.sockHandler.QueueCreate(queue, "normal"); err != nil {
		return fmt.Errorf("could not declare the queue for listenHandler. err: %w", err)
	}

	go func() {
		if errConsume := h.sockHandler.ConsumeRPC(context.Background(), queue, constConsumerName, false, false, false, 10, h.processRequest); errConsume != nil {
			logrus.Errorf("Could not consume the request message correctly. err: %v", errConsume)
		}
	}()

	return nil
}

// processRequest handles the requests of the listen queue.
func (h *listenHandler) processRequest(m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processRequest",
		"uri":    m.URI,
		"method": m.Method,
	})
	ctx := context.Background()

	var requestType string
	var response *sock.Response
	var err error

	start := time.Now()
	switch {
	// POST /interprets
	case regV1Interprets.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1InterpretsPost(ctx, m)
		requestType = "/v1/interprets"

	// POST /interprets/confbridge
	case regV1InterpretsConfbridge.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1InterpretsConfbridgePost(ctx, m)
		requestType = "/v1/interprets/confbridge"

	// POST /interprets/stop
	case regV1InterpretsStop.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1InterpretsStopPost(ctx, m)
		requestType = "/v1/interprets/stop"

	// GET /interprets
	case regV1InterpretsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1InterpretsGet(ctx, m)
		requestType = "/v1/interprets"

	// GET /interprets/<id>
	case regV1InterpretsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1InterpretsIDGet(ctx, m)
		requestType = "/v1/interprets/<interpret-id>"

	// DELETE /interprets/<id>
	case regV1InterpretsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		response, err = h.processV1InterpretsIDDelete(ctx, m)
		requestType = "/v1/interprets/<interpret-id>"

	// POST /interprets/<id>/stop
	case regV1InterpretsIDStop.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1InterpretsIDStopPost(ctx, m)
		requestType = "/v1/interprets/<interpret-id>/stop"

	// GET /interprets/<id>/utterances
	case (regV1InterpretsIDUtterancesGet.MatchString(m.URI) || regV1InterpretsIDUtterancesGetNo.MatchString(m.URI)) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1InterpretsIDUtterancesGet(ctx, m)
		requestType = "/v1/interprets/<interpret-id>/utterances"

	default:
		log.Errorf("Could not find corresponded message handler. data: %s", m.Data)
		response = simpleResponse(http.StatusNotFound)
		err = nil
		requestType = "notfound"
	}
	promReceivedRequestProcessTime.WithLabelValues(requestType, string(m.Method)).Observe(float64(time.Since(start).Milliseconds()))

	if err != nil {
		log.Errorf("Could not process the request correctly. err: %v", err)
		response = simpleResponse(http.StatusBadRequest)
		err = nil
	}

	return response, err
}
