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
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/pkg/activeflowhandler"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/flowhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// pagination parameters
const (
	PageSize  = "page_size"
	PageToken = "page_token"
)

// ConsumerWorkers is the number of workers that consume the request queue in one instance.
// The prefetch of the queue follows the same value, so an instance holds at most this many
// requests in process and this many received but not yet started. See
// docs/plans/2026-12-16-voip-1790-rpc-worker-count-design.md for the sizing and the revert signals.
const ConsumerWorkers = 20

// ListenHandler interface
type ListenHandler interface {
	Run(queue, exchangeDelay string) error
}

type listenHandler struct {
	utilHandler utilhandler.UtilHandler
	sockHandler sockhandler.SockHandler

	flowHandler       flowhandler.FlowHandler
	activeflowHandler activeflowhandler.ActiveflowHandler
	variableHandler   variablehandler.VariableHandler
}

var (
	regUUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
	regAny  = ".*"

	// activeflows
	regV1ActiveflowsGet               = regexp.MustCompile(`/v1/activeflows\?`)
	regV1Activeflows                  = regexp.MustCompile("/v1/activeflows$")
	regV1ActiveflowsID                = regexp.MustCompile("/v1/activeflows/" + regUUID + "$")
	regV1ActiveflowsIDContinue        = regexp.MustCompile("/v1/activeflows/" + regUUID + "/continue$")
	regV1ActiveflowsIDExecute         = regexp.MustCompile("/v1/activeflows/" + regUUID + "/execute$")
	regV1ActiveflowsIDNext            = regexp.MustCompile("/v1/activeflows/" + regUUID + "/next$")
	regV1ActiveflowsIDForwardActionID = regexp.MustCompile("/v1/activeflows/" + regUUID + "/forward_action_id$")
	regV1ActiveflowsIDStop            = regexp.MustCompile("/v1/activeflows/" + regUUID + "/stop$")
	regV1ActiveflowsIDAddActions      = regexp.MustCompile("/v1/activeflows/" + regUUID + "/add_actions$")
	regV1ActiveflowsIDPushActions     = regexp.MustCompile("/v1/activeflows/" + regUUID + "/push_actions$")
	regV1ActiveflowsIDServiceStop     = regexp.MustCompile("/v1/activeflows/" + regUUID + "/service_stop$")

	// flows
	regV1FlowsCountByCustomer        = regexp.MustCompile("/v1/flows/count_by_customer$")
	regV1FlowsGet                    = regexp.MustCompile(`/v1/flows\?`)
	regV1Flows                       = regexp.MustCompile("/v1/flows$")
	regV1FlowsID                     = regexp.MustCompile("/v1/flows/" + regUUID + "$")
	regV1FlowsIDActions              = regexp.MustCompile("/v1/flows/" + regUUID + "/actions$")
	regV1FlowsIDActionsID            = regexp.MustCompile("/v1/flows/" + regUUID + "/actions/" + regUUID + "$")
	regV1FlowsIDDirectHashRegenerate = regexp.MustCompile("/v1/flows/" + regUUID + "/direct-hash-regenerate$")

	// variables
	regV1VariablesID             = regexp.MustCompile("/v1/variables/" + regUUID + "$")
	regV1VariablesIDSubstitute   = regexp.MustCompile("/v1/variables/" + regUUID + "/substitute$")
	regV1VariablesIDVariables    = regexp.MustCompile("/v1/variables/" + regUUID + "/variables$")
	regV1VariablesIDVariablesKey = regexp.MustCompile("/v1/variables/" + regUUID + "/variables/" + regAny + "$")
)

var (
	metricsNamespace = "flow_manager"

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

	promFlowCRUDTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "flow_crud_total",
			Help:      "Total number of flow template CRUD operations",
		},
		[]string{"operation"},
	)
)

func init() {
	prometheus.MustRegister(
		promReceivedRequestProcessTime,
		promFlowCRUDTotal,
	)
}

// simpleResponse returns simple rabbitmq response
func simpleResponse(code int) *sock.Response {
	return &sock.Response{
		StatusCode: code,
	}
}

// errorResponse maps a business-handler error to the appropriate sock.Response.
// Resolution order:
//  1. Typed *cerrors.VoipbinError → encoded via cerrors.ToResponse so the
//     api-manager edge recovers domain/reason/message via errors.As over RPC.
//  2. Legacy dbhandler.ErrNotFound (wrapped via pkg/errors) → simpleResponse(404)
//     so resource-not-found behavior is preserved for not-yet-migrated paths.
//  3. Anything else → simpleResponse(500). Plain DB/marshal errors become
//     INTERNAL via the api-manager translator's default branch.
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
	flowHandler flowhandler.FlowHandler,
	activeflowHandler activeflowhandler.ActiveflowHandler,
	variableHandler variablehandler.VariableHandler,
) ListenHandler {
	h := &listenHandler{
		utilHandler:       utilhandler.NewUtilHandler(),
		sockHandler:       sockHandler,
		flowHandler:       flowHandler,
		activeflowHandler: activeflowHandler,
		variableHandler:   variableHandler,
	}

	return h
}

func (h *listenHandler) Run(queue, exchangeDelay string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":           "Run",
		"queue":          queue,
		"exchange_delay": exchangeDelay,
	})
	log.Info("Creating rabbitmq queue for listen.")

	if err := h.sockHandler.QueueCreate(queue, "normal"); err != nil {
		return fmt.Errorf("could not declare the queue for listenHandler. err: %w", err)
	}

	// process the received request
	go func() {
		if errConsume := h.sockHandler.ConsumeRPC(context.Background(), queue, "flow-manager", false, false, false, ConsumerWorkers, h.processRequest); errConsume != nil {
			log.Errorf("Could not consume the request message correctly. err: %v", errConsume)
		}
	}()

	return nil
}

func (h *listenHandler) processRequest(m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "processRequest",
		"request": m,
	})

	ctx := context.Background()

	var requestType string
	var err error
	var response *sock.Response

	start := time.Now()
	defer func() {
		elapsed := time.Since(start)
		promReceivedRequestProcessTime.WithLabelValues(requestType, string(m.Method)).Observe(float64(elapsed.Milliseconds()))
	}()

	switch {

	// v1
	// activeflows
	case regV1ActiveflowsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/activeflows"
		response, err = h.v1ActiveflowsGet(ctx, m)

	// activeflows
	case regV1Activeflows.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows"
		response, err = h.v1ActiveflowsPost(ctx, m)

	// activeflows/<activeflow-id>
	case regV1ActiveflowsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		requestType = "/activeflows/<activeflow-id>"
		response, err = h.v1ActiveflowsIDDelete(ctx, m)

	// activeflows/<activeflow-id>
	case regV1ActiveflowsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/activeflows/<activeflow-id>"
		response, err = h.v1ActiveflowsIDGet(ctx, m)

	// activeflows/<activeflow-id>/next
	case regV1ActiveflowsIDNext.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/activeflows/<activeflow-id>/next"
		response, err = h.v1ActiveflowsIDNextGet(ctx, m)

	// activeflows/<activeflow-id>/forward_action_id
	case regV1ActiveflowsIDForwardActionID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		requestType = "/activeflows/<activeflow-id>/forward_action_id"
		response, err = h.v1ActiveflowsIDForwardActionIDPut(ctx, m)

	// activeflows/<activeflow-id>/continue
	case regV1ActiveflowsIDContinue.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows/<activeflow-id>/continue"
		response, err = h.v1ActiveflowsIDContinuePost(ctx, m)

	// activeflows/<activeflow-id>/execute
	case regV1ActiveflowsIDExecute.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows/<activeflow-id>/execute"
		response, err = h.v1ActiveflowsIDExecutePost(ctx, m)

	// activeflows/<activeflow-id>/stop
	case regV1ActiveflowsIDStop.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows/<activeflow-id>/stop"
		response, err = h.v1ActiveflowsIDStopPost(ctx, m)

	// activeflows/<activeflow-id>/add_actions
	case regV1ActiveflowsIDAddActions.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows/<activeflow-id>/add_actions"
		response, err = h.v1ActiveflowsIDAddActionsPost(ctx, m)

	// activeflows/<activeflow-id>/push_actions
	case regV1ActiveflowsIDPushActions.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows/<activeflow-id>/push_actions"
		response, err = h.v1ActiveflowsIDPushActionsPost(ctx, m)

	// activeflows/<activeflow-id>/service_stop
	case regV1ActiveflowsIDServiceStop.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/activeflows/<activeflow-id>/service_stop"
		response, err = h.v1ActiveflowsIDServiceStopPost(ctx, m)

	// flows
	// GET /flows/count_by_customer
	case regV1FlowsCountByCustomer.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/flows/count_by_customer"
		response, err = h.processV1FlowsCountByCustomerGet(ctx, m)

	case regV1Flows.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/flows"
		response, err = h.v1FlowsPost(ctx, m)

	case regV1FlowsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/flows"
		response, err = h.v1FlowsGet(ctx, m)

	// flows/<flow-id>
	case regV1FlowsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/flows/<flow-id>"
		response, err = h.v1FlowsIDGet(ctx, m)

	case regV1FlowsID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		requestType = "/flows/<flow-id>"
		response, err = h.v1FlowsIDPut(ctx, m)

	case regV1FlowsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		requestType = "/flows/<flow-id>"
		response, err = h.v1FlowsIDDelete(ctx, m)

	// flows/<flow-id>/direct-hash-regenerate
	case regV1FlowsIDDirectHashRegenerate.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/flows/<flow-id>/direct-hash-regenerate"
		response, err = h.processV1FlowsIDDirectHashRegeneratePost(ctx, m)

	// flows/<flow-id>/actions
	case regV1FlowsIDActions.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		requestType = "/flows/<flow-id>/actions"
		response, err = h.v1FlowsIDActionsPut(ctx, m)

	case regV1FlowsIDActionsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/flows/<flow-id>/actions/<action-id>"
		response, err = h.v1FlowsIDActionsIDGet(ctx, m)

	// variables/<variable-id>
	case regV1VariablesID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		requestType = "/variables/<variable-id>"
		response, err = h.v1VariablesIDGet(ctx, m)

	// variables/<variable-id>/variables
	case regV1VariablesIDVariables.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/variables/<variable-id>/variables"
		response, err = h.v1VariablesIDVariablesPost(ctx, m)

	// variables/<variable-id>/variables/key
	case regV1VariablesIDVariablesKey.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		requestType = "/variables/<variable-id>/variables/key"
		response, err = h.v1VariablesIDVariablesKeyDelete(ctx, m)

	// variables/<variable-id>/substitute
	case regV1VariablesIDSubstitute.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		requestType = "/variables/<variable-id>/substitute"
		response, err = h.v1VariablesIDSubstitutePost(ctx, m)

	default:
		log.Errorf("Could not find corresponded request handler. data: %s", m.Data)
		response = simpleResponse(404)
		err = nil
		requestType = "notfound"
	}

	// default error handler — endpoint handlers that return (nil, err) flow
	// through here. Typed *VoipbinError and dbhandler.ErrNotFound get routed
	// through errorResponse so the api-manager edge sees the correct envelope
	// or 404. Other errors keep the legacy 400 — most call sites that hit
	// this path are JSON unmarshal failures, which are 400-class.
	if err != nil {
		log.Errorf("Could not process the request correctly. data: %s", m.Data)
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

	return response, err
}
