package listenhandler

//go:generate mockgen -package listenhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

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

	"monorepo/bin-route-manager/pkg/dbhandler"
	"monorepo/bin-route-manager/pkg/diagnosishandler"
	"monorepo/bin-route-manager/pkg/providercallhandler"
	"monorepo/bin-route-manager/pkg/providerhandler"
	"monorepo/bin-route-manager/pkg/routehandler"
)

// pagination parameters
const (
	PageSize  = "page_size"
	PageToken = "page_token"
)

// ListenHandler interface
type ListenHandler interface {
	Run(queue, exchangeDelay string) error
}

type listenHandler struct {
	sockHandler sockhandler.SockHandler

	providerHandler     providerhandler.ProviderHandler
	providerCallHandler providercallhandler.ProviderCallHandler
	routeHandler        routehandler.RouteHandler
	diagnosisHandler    diagnosishandler.DiagnosisHandler
}

var (
	regUUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

	// providers
	regV1ProvidersSetup = regexp.MustCompile("/v1/providers/setup$")
	regV1Providers      = regexp.MustCompile("/v1/providers$")
	regV1ProvidersGet   = regexp.MustCompile(`/v1/providers\?`)
	regV1ProvidersID    = regexp.MustCompile("/v1/providers/" + regUUID + "$")

	// provider diagnoses
	regV1ProvidersIDDiagnoses       = regexp.MustCompile("/v1/providers/" + regUUID + "/diagnoses$")
	regV1ProvidersIDDiagnosesLatest = regexp.MustCompile("/v1/providers/" + regUUID + "/diagnoses/latest$")
	regV1ProvidersIDDiagnosesID     = regexp.MustCompile("/v1/providers/" + regUUID + "/diagnoses/" + regUUID + "$")

	// providercalls
	regV1ProviderCalls    = regexp.MustCompile(`/v1/providercalls$`)
	regV1ProviderCallsGet = regexp.MustCompile(`/v1/providercalls(\?.*)?$`)
	regV1ProviderCallsID  = regexp.MustCompile("/v1/providercalls/" + regUUID + "$")

	// routes
	regV1Routes    = regexp.MustCompile("/v1/routes$")
	regV1RoutesGet = regexp.MustCompile(`/v1/routes(\?.*)?$`)
	regV1RoutesID  = regexp.MustCompile("/v1/routes/" + regUUID + "$")

	// dialroutes
	regV1DialroutesGet = regexp.MustCompile(`/v1/dialroutes(\?.*)?$`)
)

var (
	metricsNamespace = "route_manager"

	promReceivedRequestProcessTime = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "receive_request_process_time",
			Help:      "Process time of received request",
			Buckets: []float64{
				50, 100, 500, 1000, 3000,
			},
		},
		[]string{"type", "method"},
	)
)

func init() {
	prometheus.MustRegister(
		promReceivedRequestProcessTime,
	)
}

// simpleResponse returns simple rabbitmq response
func simpleResponse(code int) *sock.Response {
	return &sock.Response{
		StatusCode: code,
	}
}

// errorResponse maps a business-handler error to the appropriate sock.Response.
// Resolution order: typed *cerrors.VoipbinError → ToResponse; legacy
// dbhandler.ErrNotFound → 404; else → 500.
func errorResponse(err error) *sock.Response {
	if err == nil {
		logrus.WithField("func", "errorResponse").Warn("errorResponse called with nil error — likely a caller bug; returning 500")
		return simpleResponse(http.StatusInternalServerError)
	}

	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) {
		resp, e := cerrors.ToResponse(ve)
		if e == nil {
			return resp
		}
		logrus.WithField("func", "errorResponse").Errorf("cerrors.ToResponse failed for typed VoipbinError: %v", e)
		return simpleResponse(http.StatusInternalServerError)
	}

	if stderrors.Is(err, dbhandler.ErrNotFound) {
		return simpleResponse(http.StatusNotFound)
	}

	return simpleResponse(http.StatusInternalServerError)
}

// NewListenHandler return ListenHandler interface
func NewListenHandler(
	sockHandler sockhandler.SockHandler,

	providerHandler providerhandler.ProviderHandler,
	providerCallHandler providercallhandler.ProviderCallHandler,
	routeHandler routehandler.RouteHandler,
	diagnosisHandler diagnosishandler.DiagnosisHandler,
) ListenHandler {
	h := &listenHandler{
		sockHandler: sockHandler,

		providerHandler:     providerHandler,
		providerCallHandler: providerCallHandler,
		routeHandler:        routeHandler,
		diagnosisHandler:    diagnosisHandler,
	}

	return h
}

func (h *listenHandler) Run(queue, exchangeDelay string) error {
	logrus.WithFields(logrus.Fields{
		"queue": queue,
	}).Info("Creating rabbitmq queue for listen.")

	if err := h.sockHandler.QueueCreate(queue, "normal"); err != nil {
		return fmt.Errorf("could not declare the queue for listenHandler. err: %w", err)
	}

	// process the received request
	go func() {
		if errConsume := h.sockHandler.ConsumeRPC(context.Background(), queue, "route-manager", false, false, false, 10, h.processRequest); errConsume != nil {
			logrus.Errorf("Could not consume the request message correctly. err: %v", errConsume)
		}
	}()

	return nil
}

func (h *listenHandler) processRequest(m *sock.Request) (*sock.Response, error) {

	var requestType string
	var err error
	var response *sock.Response

	ctx := context.Background()

	// Redact request body for routes that carry credentials.
	logData := m.Data
	if regV1ProvidersSetup.MatchString(m.URI) {
		logData = []byte("[redacted]")
	}
	// A diagnosis request and its report hold the numbers the operator typed: they are not logged.
	isDiagnosis := isDiagnosisURI(m.URI)
	if isDiagnosis {
		logData = []byte("[redacted]")
	}
	logrus.WithFields(
		logrus.Fields{
			"uri":       m.URI,
			"method":    m.Method,
			"data_type": m.DataType,
			"data":      logData,
		}).Debugf("Received request. method: %s, uri: %s", m.Method, m.URI)

	start := time.Now()
	switch {

	// v1
	// routes
	case regV1RoutesGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/routes"
		response, err = h.v1RoutesGet(ctx, m)

	case regV1Routes.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/routes"
		response, err = h.v1RoutesPost(ctx, m)

	// routes/<route-id>
	case regV1RoutesID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/routes/<route-id>"
		response, err = h.v1RoutesIDGet(ctx, m)

	case regV1RoutesID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		requestType = "/routes/<route-id>"
		response, err = h.v1RoutesIDPut(ctx, m)

	case regV1RoutesID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		requestType = "/routes/<route-id>"
		response, err = h.v1RoutesIDDelete(ctx, m)

	// providers/<provider-id>/diagnoses
	case regV1ProvidersIDDiagnoses.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/providers/<provider-id>/diagnoses"
		response, err = h.v1ProvidersIDDiagnosesPost(ctx, m)

	case regV1ProvidersIDDiagnosesLatest.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/providers/<provider-id>/diagnoses/latest"
		response, err = h.v1ProvidersIDDiagnosesLatestGet(ctx, m)

	case regV1ProvidersIDDiagnosesID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/providers/<provider-id>/diagnoses/<diagnosis-id>"
		response, err = h.v1ProvidersIDDiagnosesIDGet(ctx, m)

	// providers/setup (must be before /providers to avoid wrong match)
	case regV1ProvidersSetup.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/providers/setup"
		response, err = h.v1ProvidersSetupPost(ctx, m)

	// providers
	case regV1ProvidersGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/providers"
		response, err = h.v1ProvidersGet(ctx, m)

	case regV1Providers.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/providers"
		response, err = h.v1ProvidersPost(ctx, m)

	// providers/<provider-id>
	case regV1ProvidersID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/providers/<provider-id>"
		response, err = h.v1ProvidersIDGet(ctx, m)

	case regV1ProvidersID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		requestType = "/providers/<provider-id>"
		response, err = h.v1ProvidersIDPut(ctx, m)

	case regV1ProvidersID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		requestType = "/providers/<provider-id>"
		response, err = h.v1ProvidersIDDelete(ctx, m)

	// providercalls
	case regV1ProviderCallsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/providercalls"
		response, err = h.v1ProviderCallsGet(ctx, m)

	case regV1ProviderCalls.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/providercalls"
		response, err = h.v1ProviderCallsPost(ctx, m)

	// providercalls/<providercall-id>
	case regV1ProviderCallsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/providercalls/<providercall-id>"
		response, err = h.v1ProviderCallsIDGet(ctx, m)

	case regV1ProviderCallsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		requestType = "/providercalls/<providercall-id>"
		response, err = h.v1ProviderCallsIDDelete(ctx, m)

	// dialroute
	case regV1DialroutesGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/dialroutes"
		response, err = h.v1DialroutesGet(ctx, m)

	default:
		logrus.WithFields(
			logrus.Fields{
				"uri":    m.URI,
				"method": m.Method,
			}).Errorf("Could not find corresponded message handler. data: %s", logData)
		response = simpleResponse(404)
		err = nil
		requestType = "notfound"
	}
	elapsed := time.Since(start)
	promReceivedRequestProcessTime.WithLabelValues(requestType, string(m.Method)).Observe(float64(elapsed.Milliseconds()))

	// default error handler — typed errors and ErrNotFound flow through
	// errorResponse; other errors keep legacy 400.
	if err != nil {
		logrus.WithFields(
			logrus.Fields{
				"uri":    m.URI,
				"method": m.Method,
				"error":  err,
			}).Errorf("Could not process the request correctly. data: %s", logData)
		var ve *cerrors.VoipbinError
		switch {
		case stderrors.As(err, &ve):
			response = errorResponse(err)
		case stderrors.Is(err, dbhandler.ErrNotFound):
			response = errorResponse(err)
		default:
			response = simpleResponse(400)
		}
		err = nil
	}

	logResponse := response
	if isDiagnosis && response != nil {
		logResponse = &sock.Response{StatusCode: response.StatusCode, DataType: response.DataType}
	}
	logrus.WithFields(
		logrus.Fields{
			"response": logResponse,
			"err":      err,
		}).Debugf("Sending response. method: %s, uri: %s", m.Method, m.URI)

	return response, err
}

// isDiagnosisURI returns true for the diagnosis routes of a provider.
func isDiagnosisURI(uri string) bool {
	return regV1ProvidersIDDiagnoses.MatchString(uri) ||
		regV1ProvidersIDDiagnosesLatest.MatchString(uri) ||
		regV1ProvidersIDDiagnosesID.MatchString(uri)
}
