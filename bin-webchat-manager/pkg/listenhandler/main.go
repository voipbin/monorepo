package listenhandler

//go:generate mockgen -package listenhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	stderrors "errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/listenerror"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/messagehandler"
	"monorepo/bin-webchat-manager/pkg/poppyhandler"
	"monorepo/bin-webchat-manager/pkg/sessionhandler"
	"monorepo/bin-webchat-manager/pkg/signinhandler"
	"monorepo/bin-webchat-manager/pkg/widgethandler"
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
	utilHanlder utilhandler.UtilHandler
	sockHandler sockhandler.SockHandler

	widgetHandler  widgethandler.WidgetHandler
	sessionHandler sessionhandler.SessionHandler
	messageHandler messagehandler.MessageHandler
	poppyHandler   poppyhandler.PoppyHandler
	signinHandler  signinhandler.SigninHandler
}

var (
	regUUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}" //nolint:deadcode,unused,varcheck // this is ok
	regAny  = "(.*)"                                                         //nolint:deadcode,unused,varcheck // this is ok

	// v1
	// widgets
	regV1WidgetsGet                    = regexp.MustCompile(`/v1/widgets\?` + regAny + "$")
	regV1Widgets                       = regexp.MustCompile("/v1/widgets$")
	reqV1WidgetsID                     = regexp.MustCompile("/v1/widgets/" + regUUID + "$")
	reqV1WidgetsIDDirectHashRegenerate = regexp.MustCompile("/v1/widgets/" + regUUID + "/direct-hash-regenerate$")

	// poppies
	regV1PoppiesGet  = regexp.MustCompile(`^/v1/poppies\?` + regAny + "$")
	regV1Poppies     = regexp.MustCompile("^/v1/poppies$")
	regV1PoppiesSlug = regexp.MustCompile("^/v1/poppies/slug/([a-z0-9-]{1,63})$")
	reqV1PoppiesID   = regexp.MustCompile("^/v1/poppies/" + regUUID + "$")

	regV1PoppiesSlugPublicState   = regexp.MustCompile("^/v1/poppies/slug/([a-z0-9-]{1,63})/public-state$")
	reqV1PoppiesIDDocuments       = regexp.MustCompile("^/v1/poppies/" + regUUID + "/documents$")
	reqV1PoppiesIDPublicDocuments = regexp.MustCompile("^/v1/poppies/" + regUUID + "/public-documents$")
	reqV1PoppiesIDDomainCheck     = regexp.MustCompile("^/v1/poppies/" + regUUID + "/domain-check$")

	// poppy sign-in
	reqV1PoppiesIDKeys                     = regexp.MustCompile("^/v1/poppies/" + regUUID + "/keys$")
	reqV1PoppiesIDTokens                   = regexp.MustCompile("^/v1/poppies/" + regUUID + "/tokens$")
	reqV1PoppiesIDAuthorizationCodes       = regexp.MustCompile("^/v1/poppies/" + regUUID + "/authorization-codes$")
	reqV1PoppiesIDAuthorizationCodesRedeem = regexp.MustCompile("^/v1/poppies/" + regUUID + "/authorization-codes/redeem$")
	reqV1PoppiesIDDeviceCodes              = regexp.MustCompile("^/v1/poppies/" + regUUID + "/device-codes$")
	reqV1PoppiesIDDeviceCodesUserCode      = regexp.MustCompile("^/v1/poppies/" + regUUID + "/device-codes/(lookup|approve|deny)$")
	reqV1PoppiesIDDeviceCodesPoll          = regexp.MustCompile("^/v1/poppies/" + regUUID + "/device-codes/poll$")
	reqV1PoppiesIDRefreshTokensRotate      = regexp.MustCompile("^/v1/poppies/" + regUUID + "/refresh-tokens/rotate$")
	reqV1PoppiesIDRefreshTokensRevoke      = regexp.MustCompile("^/v1/poppies/" + regUUID + "/refresh-tokens/revoke$")
	reqV1PoppiesIDSigningKeysRotate        = regexp.MustCompile("^/v1/poppies/" + regUUID + "/signing-keys/rotate$")
	reqV1PoppiesIDGrantsRevoke             = regexp.MustCompile("^/v1/poppies/" + regUUID + "/grants/revoke$")
	reqV1PoppiesIDGrantsID                 = regexp.MustCompile("^/v1/poppies/" + regUUID + "/grants/" + regUUID + "$")

	// sessions
	regV1SessionsGet   = regexp.MustCompile(`/v1/sessions\?` + regAny + "$")
	regV1Sessions      = regexp.MustCompile("/v1/sessions$")
	reqV1SessionsID    = regexp.MustCompile("/v1/sessions/" + regUUID + "$")
	reqV1SessionsIDEnd = regexp.MustCompile("/v1/sessions/" + regUUID + "/end$")

	// messages
	regV1MessagesGet = regexp.MustCompile(`/v1/messages\?` + regAny + "$")
	regV1Messages    = regexp.MustCompile("/v1/messages$")
	reqV1MessagesID  = regexp.MustCompile("/v1/messages/" + regUUID + "$")
)

var (
	metricsNamespace = "webchat_manager"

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
// The resolution order is described in listenerror.Response.
func errorResponse(err error) *sock.Response {
	return listenerror.Response(err, dbhandler.ErrNotFound)
}

// NewListenHandler return ListenHandler interface
func NewListenHandler(
	sockHandler sockhandler.SockHandler,
	widgetHandler widgethandler.WidgetHandler,
	sessionHandler sessionhandler.SessionHandler,
	messageHandler messagehandler.MessageHandler,
	poppyHandler poppyhandler.PoppyHandler,
	signinHandler signinhandler.SigninHandler,
) ListenHandler {
	h := &listenHandler{
		utilHanlder: utilhandler.NewUtilHandler(),
		sockHandler: sockHandler,

		widgetHandler:  widgetHandler,
		sessionHandler: sessionHandler,
		messageHandler: messageHandler,
		poppyHandler:   poppyHandler,
		signinHandler:  signinHandler,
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
		if errConsume := h.sockHandler.ConsumeRPC(context.Background(), queue, "webchat-manager", false, false, false, 10, h.processRequest); errConsume != nil {
			logrus.Errorf("Could not consume the request message correctly. err: %v", errConsume)
		}
	}()

	return nil
}

// processRequest handles received request
func (h *listenHandler) processRequest(m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(
		logrus.Fields{
			"func":    "processRequest",
			"request": m,
		})
	// the poppy requests carry codes, tokens and phone numbers: their bodies are not logged
	isPoppy := strings.HasPrefix(m.URI, "/v1/poppies")
	if isPoppy {
		log = logrus.WithFields(logrus.Fields{
			"func":   "processRequest",
			"method": m.Method,
			"uri":    m.URI,
		})
	}

	var requestType string
	var err error
	var response *sock.Response

	ctx := context.Background()

	start := time.Now()
	switch {
	/////////////////////////////////////////////////////////////////////////////////////////////////
	// v1
	/////////////////////////////////////////////////////////////////////////////////////////////////

	// ////////////
	// // widgets
	// ////////////
	// GET /widgets
	case regV1WidgetsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1WidgetsGet(ctx, m)
		requestType = "/v1/widgets"

	// POST /widgets
	case regV1Widgets.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1WidgetsPost(ctx, m)
		requestType = "/v1/widgets"

	// /widgets/<widget-id>/
	// GET /widgets/<widget-id>
	case reqV1WidgetsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1WidgetsIDGet(ctx, m)
		requestType = "/v1/widgets/<widget-id>/"

	// DELETE /widgets/<widget-id>
	case reqV1WidgetsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		response, err = h.processV1WidgetsIDDelete(ctx, m)
		requestType = "/v1/widgets/<widget-id>/"

	// PUT /widgets/<widget-id>
	case reqV1WidgetsID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		response, err = h.processV1WidgetsIDPut(ctx, m)
		requestType = "/v1/widgets/<widget-id>/"

	// POST /widgets/<widget-id>/direct-hash-regenerate
	case reqV1WidgetsIDDirectHashRegenerate.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1WidgetsIDDirectHashRegeneratePost(ctx, m)
		requestType = "/v1/widgets/<widget-id>/direct-hash-regenerate"

	////////////
	// poppies
	////////////
	// GET /poppies
	case regV1PoppiesGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesGet(ctx, m)
		requestType = "/v1/poppies"

	// POST /poppies
	case regV1Poppies.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesPost(ctx, m)
		requestType = "/v1/poppies"

	// GET /poppies/slug/<slug>/public-state
	case regV1PoppiesSlugPublicState.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesSlugPublicStateGet(ctx, m)
		requestType = "/v1/poppies/slug/<slug>/public-state"

	// GET /poppies/<poppy-id>/documents
	case reqV1PoppiesIDDocuments.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesIDDocumentsGet(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/documents"

	// GET /poppies/<poppy-id>/public-documents
	case reqV1PoppiesIDPublicDocuments.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesIDPublicDocumentsGet(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/public-documents"

	// POST /poppies/<poppy-id>/domain-check
	case reqV1PoppiesIDDomainCheck.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDDomainCheckPost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/domain-check"

	// GET /poppies/slug/<slug>
	case regV1PoppiesSlug.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesSlugGet(ctx, m)
		requestType = "/v1/poppies/slug/<slug>"

	// GET /poppies/<poppy-id>
	case reqV1PoppiesID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesIDGet(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/"

	// PUT /poppies/<poppy-id>
	case reqV1PoppiesID.MatchString(m.URI) && m.Method == sock.RequestMethodPut:
		response, err = h.processV1PoppiesIDPut(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/"

	// DELETE /poppies/<poppy-id>
	case reqV1PoppiesID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		response, err = h.processV1PoppiesIDDelete(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/"

	// GET /poppies/<poppy-id>/keys
	case reqV1PoppiesIDKeys.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesIDKeysGet(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/keys"

	// POST /poppies/<poppy-id>/tokens
	case reqV1PoppiesIDTokens.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDTokensPost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/tokens"

	// POST /poppies/<poppy-id>/authorization-codes
	case reqV1PoppiesIDAuthorizationCodes.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDAuthorizationCodesPost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/authorization-codes"

	// POST /poppies/<poppy-id>/authorization-codes/redeem
	case reqV1PoppiesIDAuthorizationCodesRedeem.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDAuthorizationCodesRedeemPost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/authorization-codes/redeem"

	// POST /poppies/<poppy-id>/device-codes
	case reqV1PoppiesIDDeviceCodes.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDDeviceCodesPost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/device-codes"

	// POST /poppies/<poppy-id>/device-codes/<action>
	case reqV1PoppiesIDDeviceCodesUserCode.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDDeviceCodesUserCodePost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/device-codes/<action>"

	// POST /poppies/<poppy-id>/device-codes/poll
	case reqV1PoppiesIDDeviceCodesPoll.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDDeviceCodesPollPost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/device-codes/poll"

	// POST /poppies/<poppy-id>/refresh-tokens/rotate
	case reqV1PoppiesIDRefreshTokensRotate.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDRefreshTokensRotatePost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/refresh-tokens/rotate"

	// POST /poppies/<poppy-id>/refresh-tokens/revoke
	case reqV1PoppiesIDRefreshTokensRevoke.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDRefreshTokensRevokePost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/refresh-tokens/revoke"

	// POST /poppies/<poppy-id>/signing-keys/rotate
	case reqV1PoppiesIDSigningKeysRotate.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDSigningKeysRotatePost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/signing-keys/rotate"

	// POST /poppies/<poppy-id>/grants/revoke
	case reqV1PoppiesIDGrantsRevoke.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1PoppiesIDGrantsRevokePost(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/grants/revoke"

	// GET /poppies/<poppy-id>/grants/<grant-id>
	case reqV1PoppiesIDGrantsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1PoppiesIDGrantsIDGet(ctx, m)
		requestType = "/v1/poppies/<poppy-id>/grants/<grant-id>"

	/////////////
	// sessions
	/////////////

	// GET /sessions
	case regV1SessionsGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1SessionsGet(ctx, m)
		requestType = "/v1/sessions"

	// POST /sessions
	case regV1Sessions.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1SessionsPost(ctx, m)
		requestType = "/v1/sessions"

	// GET /sessions/<session-id>
	case reqV1SessionsID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1SessionsIDGet(ctx, m)
		requestType = "/v1/sessions/<session-id>/"

	// DELETE /sessions/<session-id>
	case reqV1SessionsID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		response, err = h.processV1SessionsIDDelete(ctx, m)
		requestType = "/v1/sessions/<session-id>/"

	// POST /sessions/<session-id>/end
	case reqV1SessionsIDEnd.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1SessionsIDEndPost(ctx, m)
		requestType = "/v1/sessions/<session-id>/end"

	/////////////
	// messages
	/////////////

	// GET /messages
	case regV1MessagesGet.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1MessagesGet(ctx, m)
		requestType = "/v1/messages"

	// POST /messages
	case regV1Messages.MatchString(m.URI) && m.Method == sock.RequestMethodPost:
		response, err = h.processV1MessagesPost(ctx, m)
		requestType = "/v1/messages"

	// GET /messages/<message-id>
	case reqV1MessagesID.MatchString(m.URI) && m.Method == sock.RequestMethodGet:
		response, err = h.processV1MessagesIDGet(ctx, m)
		requestType = "/v1/messages/<message-id>/"

	// DELETE /messages/<message-id>
	case reqV1MessagesID.MatchString(m.URI) && m.Method == sock.RequestMethodDelete:
		response, err = h.processV1MessagesIDDelete(ctx, m)
		requestType = "/v1/messages/<message-id>/"

	/////////////////////////////////////////////////////////////////////////////////////////////////
	// No handler found
	/////////////////////////////////////////////////////////////////////////////////////////////////
	default:
		log.Errorf("Could not find corresponded message handler. method: %s, uri: %s", m.Method, m.URI)
		response = simpleResponse(404)
		err = nil
		requestType = "notfound"
	}
	elapsed := time.Since(start)
	promReceivedRequestProcessTime.WithLabelValues(requestType, string(m.Method)).Observe(float64(elapsed.Milliseconds()))

	// default error handler — typed errors and ErrNotFound flow through
	// errorResponse; other errors keep legacy 400.
	if err != nil {
		log.Errorf("Could not handle the message correctly. method: %s, uri: %s", m.Method, m.URI)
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

	if isPoppy {
		log.WithField("status_code", response.StatusCode).Debugf("Sending response. method: %s, uri: %s", m.Method, m.URI)
	} else {
		log.WithField("response", response).Debugf("Sending response. method: %s, uri: %s", m.Method, m.URI)
	}

	return response, err
}
