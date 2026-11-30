package listenhandler

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"net/url"
	"strings"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"

	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"
	"monorepo/bin-conversation-manager/pkg/listenhandler/models/request"
)

// processV1HooksGet handles GET /v1/hooks (Meta hub challenge verification).
func (h *listenHandler) processV1HooksGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processV1HooksGet",
		"uri":    m.URI,
		"method": m.Method,
	})

	// V1DataHooksPost is shared for both GET and POST: the hook-manager packs all hook
	// metadata (received_uri, received_method, etc.) into the same struct regardless of
	// the original HTTP method. There is no separate V1DataHooksGet type.
	var req request.V1DataHooksPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal data. err: %v", err)
		return simpleResponse(400), nil
	}

	// hub.* params are in req.ReceivedURI (the forwarded request path and query),
	// NOT in m.URI (the internal RPC path "/v1/hooks").
	u, err := url.Parse(req.ReceivedURI)
	if err != nil {
		// the url.Error carries the whole uri (hub.verify_token included), so only its type is logged.
		log.Debugf("Could not parse ReceivedURI. err_type: %T", err)
		return simpleResponse(400), nil
	}

	q := u.Query()
	mode := q.Get("hub.mode")
	token := q.Get("hub.verify_token")
	challenge := q.Get("hub.challenge")

	result, err := h.conversationHandler.HookVerify(ctx, req.ReceivedURI, mode, token, challenge)
	if err != nil {
		log.Errorf("HookVerify failed. err: %v", err)
		return simpleResponse(403), nil
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "text/plain",
		Data:       []byte(result),
	}, nil
}

// processV1HooksPost handles
// POST /v1/hooks request
func (h *listenHandler) processV1HooksPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processV1HooksPost",
		"uri":    m.URI,
		"method": m.Method,
	})

	var req request.V1DataHooksPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}
	log.WithField("received_method", req.ReceivedMethod).Debugf("Received hook request. received_path: %s", uriPath(req.ReceivedURI))

	// Respond 200 to the caller regardless of Hook() outcome. Meta (and other
	// platforms) interpret non-200 as "not delivered" and will retry. On HMAC or
	// signature failure, Hook() discards the payload without persisting any data —
	// returning 200 simply tells Meta not to retry a forged or replayed request.
	//
	// The one exception is the typed error of the KakaoTalk hook (reason prefix KAKAOTALK_ and the
	// status unauthenticated or unavailable): the dealer must be told to retry a processing failure
	// and to stop on a rejected one, so that error is answered as such.
	if errHook := h.conversationHandler.Hook(ctx, req.ReceivedURI, req.ReceivedMethod, req.ReceivedSignature, req.ReceivedData); errHook != nil {
		log.Errorf("Could not hook the message correctly. err: %v", errHook)

		var ve *cerrors.VoipbinError
		if stderrors.As(errHook, &ve) && strings.HasPrefix(ve.Reason, kakaotalkhandler.ReasonPrefix) &&
			(ve.Status == cerrors.StatusUnauthenticated || ve.Status == cerrors.StatusUnavailable) {
			return errorResponse(errHook), nil
		}
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
	}

	return res, nil
}

// uriPath returns the path of the given uri, cut after the account id.
// The query of a hook uri can carry hub.verify_token and the path of a KakaoTalk hook carries
// the webhook secret after the account id, so neither is logged.
func uriPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}

	// /v1.0/conversation/accounts/<account_id>/... (an older hook-manager put the host in front)
	tmpVals := strings.Split(u.Path, "/")
	if len(tmpVals) > 5 {
		tmpVals = tmpVals[:5]
	}

	return strings.Join(tmpVals, "/")
}
