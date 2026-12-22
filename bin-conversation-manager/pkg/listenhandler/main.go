package listenhandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"regexp"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/listenerror"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/conversationhandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/messagehandler"
	"monorepo/bin-conversation-manager/pkg/poppyhandler"
)

// pagination parameters
const (
	PageSize  = "page_size"
	PageToken = "page_token"
)

const (
	constCosumerName = "conversation-manager"
)

// ListenHandler interface
type ListenHandler interface {
	Run(queue, exchangeDelay string) error
}

var (
	regUUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"

	// v1

	// accounts
	regV1AccountsGet = regexp.MustCompile(`/v1/accounts\?`)
	regV1Accounts    = regexp.MustCompile("/v1/accounts$")
	regV1AccountsID  = regexp.MustCompile("/v1/accounts/" + regUUID + "$")

	// conversations
	regV1ConversationsGet                      = regexp.MustCompile(`/v1/conversations\?`)
	regV1Conversations                         = regexp.MustCompile(`/v1/conversations$`)
	regV1ConversationsGetOrCreateBySelfAndPeer = regexp.MustCompile(`/v1/conversations/get_or_create_by_self_and_peer$`)
	regV1ConversationsCreateAndExecuteFlow     = regexp.MustCompile(`/v1/conversations/create_and_execute_flow$`)
	regV1ConversationsID                       = regexp.MustCompile("/v1/conversations/" + regUUID + "$")
	regV1ConversationsIDMetadata               = regexp.MustCompile("/v1/conversations/" + regUUID + "/metadata$")

	// poppy conversations
	regV1PoppyConversations                = regexp.MustCompile(`/v1/poppy_conversations$`)
	regV1PoppyConversationsIDMessages      = regexp.MustCompile("/v1/poppy_conversations/" + regUUID + "/messages$")
	regV1PoppyConversationsIDEvents        = regexp.MustCompile("/v1/poppy_conversations/" + regUUID + "/events$")
	regV1PoppyConversationsIDHandoff       = regexp.MustCompile("/v1/poppy_conversations/" + regUUID + "/handoff$")
	regV1PoppyConversationsIDHandoffCancel = regexp.MustCompile("/v1/poppy_conversations/" + regUUID + "/handoff/cancel$")
	regV1PoppyConversationsIDAuthorization = regexp.MustCompile("/v1/poppy_conversations/" + regUUID + "/authorization$")
	regV1PoppyConversationsIDClose         = regexp.MustCompile("/v1/poppy_conversations/" + regUUID + "/close$")

	// hooks
	regV1Hooks = regexp.MustCompile(`/v1/hooks$`)

	// messages
	regV1MessagesGet    = regexp.MustCompile(`/v1/messages\?`)
	regV1Messages       = regexp.MustCompile(`/v1/messages$`)
	regV1MessagesCreate = regexp.MustCompile(`/v1/messages/create$`)
)

var (
	metricsNamespace = "message_manager"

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

// errorResponse maps a business-handler error to the appropriate sock.Response.
// The resolution order is described in listenerror.Response.
func errorResponse(err error) *sock.Response {
	return listenerror.Response(err, dbhandler.ErrNotFound)
}

func simpleResponse(code int) *sock.Response {
	return &sock.Response{
		StatusCode: code,
	}
}

type listenHandler struct {
	sockHandler sockhandler.SockHandler

	utilHandler         utilhandler.UtilHandler
	accountHandler      accounthandler.AccountHandler
	conversationHandler conversationhandler.ConversationHandler
	messageHandler      messagehandler.MessageHandler
	poppyHandler        poppyhandler.PoppyHandler
}

// NewListenHandler return ListenHandler interface
func NewListenHandler(
	sockHandler sockhandler.SockHandler,
	accountHandler accounthandler.AccountHandler,
	conversationHandler conversationhandler.ConversationHandler,
	messageHandler messagehandler.MessageHandler,
	poppyHandler poppyhandler.PoppyHandler,
) ListenHandler {
	h := &listenHandler{
		sockHandler: sockHandler,

		utilHandler:         utilhandler.NewUtilHandler(),
		accountHandler:      accountHandler,
		conversationHandler: conversationHandler,
		messageHandler:      messageHandler,
		poppyHandler:        poppyHandler,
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

	// receive requests
	go func() {
		if errConsume := h.sockHandler.ConsumeRPC(context.Background(), queue, constCosumerName, false, false, false, 10, h.processRequest); errConsume != nil {
			logrus.Errorf("Could not consume the request message correctly. err: %v", errConsume)
		}
	}()

	return nil
}

// processRequest handles all of requests of the listen queue.
func (h *listenHandler) processRequest(m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processRequest",
		"uri":    m.URI,
		"method": m.Method,
	})

	var requestType string
	var err error
	var response *sock.Response

	ctx := context.Background()

	start := time.Now()
	switch {
	/////////////////////////////////////////////////////////////////////////////////////////////////
	// v1
	/////////////////////////////////////////////////////////////////////////////////////////////////

	////////////////////
	// accounts
	////////////////////
	// GET /accounts
	case regV1AccountsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1AccountsGet(ctx, m)
		requestType = "/v1/accounts"

	// POST /accounts
	case regV1Accounts.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1AccountsPost(ctx, m)
		requestType = "/v1/accounts"

	// GET /accounts/<account-id>
	case regV1AccountsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1AccountsIDGet(ctx, m)
		requestType = "/v1/accounts/<account-id>"

	// PUT /accounts/<account-id>
	case regV1AccountsID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		response, err = h.processV1AccountsIDPut(ctx, m)
		requestType = "/v1/accounts/<account-id>"

	// DELETE /accounts/<account-id>
	case regV1AccountsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		response, err = h.processV1AccountsIDDelete(ctx, m)
		requestType = "/v1/accounts/<account-id>"

	////////////////////
	// conversations
	////////////////////
	// GET /conversations
	case regV1ConversationsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1ConversationsGet(ctx, m)
		requestType = "/v1/conversations"

	// POST /conversations
	case regV1Conversations.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1ConversationsPost(ctx, m)
		requestType = "/v1/conversations"

	// POST /conversations/get_or_create_by_self_and_peer
	case regV1ConversationsGetOrCreateBySelfAndPeer.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1ConversationsGetOrCreateBySelfAndPeerPost(ctx, m)
		requestType = "/v1/conversations/get_or_create_by_self_and_peer"

	// POST /conversations/create_and_execute_flow
	case regV1ConversationsCreateAndExecuteFlow.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1ConversationsCreateAndExecuteFlowPost(ctx, m)
		requestType = "/v1/conversations/create_and_execute_flow"

	// PUT /conversations/<conversation-id>/metadata (must be checked before
	// the generic regV1ConversationsID PUT route below, since it's a more
	// specific match on the same URI prefix)
	case regV1ConversationsIDMetadata.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		response, err = h.processV1ConversationsIDMetadataPut(ctx, m)
		requestType = "/v1/conversations/<conversation-id>/metadata"

	// GET /conversations/<conversation-id>
	case regV1ConversationsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1ConversationsIDGet(ctx, m)
		requestType = "/v1/conversations/<conversation-id>"

	// PUT /conversations/<conversation-id>
	case regV1ConversationsID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		response, err = h.processV1ConversationsIDPut(ctx, m)
		requestType = "/v1/conversations/<conversation-id>"

	////////////////////
	// poppy conversations
	////////////////////
	// POST /poppy_conversations
	case regV1PoppyConversations.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppyConversationsPost(ctx, m)
		requestType = "/v1/poppy_conversations"

	// POST /poppy_conversations/<conversation-id>/messages
	case regV1PoppyConversationsIDMessages.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppyConversationsIDMessagesPost(ctx, m)
		requestType = "/v1/poppy_conversations/<conversation-id>/messages"

	// GET /poppy_conversations/<conversation-id>/events
	case regV1PoppyConversationsIDEvents.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppyConversationsIDEventsGet(ctx, m)
		requestType = "/v1/poppy_conversations/<conversation-id>/events"

	// POST /poppy_conversations/<conversation-id>/handoff
	case regV1PoppyConversationsIDHandoff.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppyConversationsIDAction(ctx, m, h.poppyHandler.Handoff)
		requestType = "/v1/poppy_conversations/<conversation-id>/handoff"

	// POST /poppy_conversations/<conversation-id>/handoff/cancel
	case regV1PoppyConversationsIDHandoffCancel.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppyConversationsIDAction(ctx, m, h.poppyHandler.HandoffCancel)
		requestType = "/v1/poppy_conversations/<conversation-id>/handoff/cancel"

	// POST /poppy_conversations/<conversation-id>/authorization
	case regV1PoppyConversationsIDAuthorization.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppyConversationsIDAuthorizationPost(ctx, m)
		requestType = "/v1/poppy_conversations/<conversation-id>/authorization"

	// POST /poppy_conversations/<conversation-id>/close
	case regV1PoppyConversationsIDClose.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppyConversationsIDAction(ctx, m, h.poppyHandler.Close)
		requestType = "/v1/poppy_conversations/<conversation-id>/close"

	////////////////////
	// hooks
	////////////////////
	// GET /hooks (Meta hub challenge)
	case regV1Hooks.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1HooksGet(ctx, m)
		requestType = "/v1/hooks-get"

	// POST /hooks
	case regV1Hooks.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1HooksPost(ctx, m)
		requestType = "/v1/hooks"

	////////////////////
	// messages
	////////////////////
	// GET /messages
	case regV1MessagesGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1MessagesGet(ctx, m)
		requestType = "/messages"

	// POST /messages
	case regV1Messages.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1MessagesPost(ctx, m)
		requestType = "/messages"

	// POST /messages/create
	case regV1MessagesCreate.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1MessagesCreatePost(ctx, m)
		requestType = "/messages/create"

	/////////////////////////////////////////////////////////////////////////////////////////////////
	// No handler found
	/////////////////////////////////////////////////////////////////////////////////////////////////
	default:
		log.WithFields(
			logrus.Fields{
				"uri":    m.URI,
				"method": m.Method,
			}).Errorf("Could not find corresponded message handler.")
		response = simpleResponse(404)
		err = nil
		requestType = "notfound"
	}
	elapsed := time.Since(start)
	promReceivedRequestProcessTime.WithLabelValues(requestType, string(m.Method)).Observe(float64(elapsed.Milliseconds()))

	// default error handler — typed *VoipbinError and dbhandler.ErrNotFound
	// flow through errorResponse so the api-manager edge sees the right
	// envelope or 404. Other errors keep the legacy 400.
	if err != nil {
		log.WithFields(
			logrus.Fields{
				"uri":    m.URI,
				"method": m.Method,
				"error":  err,
			}).Errorf("Could not process the request correctly.")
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
