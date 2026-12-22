package servicehandler

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

const (
	poppyServedMajor = 1

	// defaults of the long poll
	poppyPollIntervalDefault = time.Second
	poppyWaitMaxDefault      = 25 * time.Second
	poppyWaitLimitDefault    = 256
)

var rePoppyVersion = regexp.MustCompile(`^([0-9]{1,6})\.([0-9]{1,6})$`)

// poppyVersionSupported returns true if the Poppy-Version header value names a version that is compatible with
// the served document (the same major version, protocol 3.4).
func poppyVersionSupported(v string) bool {
	m := rePoppyVersion.FindStringSubmatch(v)
	if m == nil {
		return false
	}

	major, err := strconv.Atoi(m[1])
	return err == nil && major == poppyServedMajor
}

// poppyAccessToken reads the credential of an Authorization header value. It returns false for a value
// that is not a Bearer or DPoP credential.
func poppyAccessToken(v string) (token string, bearer bool, ok bool) {
	scheme, credential, ok := strings.Cut(v, " ")
	credential = strings.TrimSpace(credential)
	if !ok || credential == "" || (!strings.EqualFold(scheme, "Bearer") && !strings.EqualFold(scheme, "DPoP")) {
		return "", false, false
	}

	return credential, strings.EqualFold(scheme, "Bearer"), true
}

// PoppyConversationAccess decides whether a request of a Personal Agent may use the conversation routes of the slug.
// The order of the checks is: the public state of the slug (an unserved slug is a 404 before any header is read),
// the Session header, the version, the Authorization header, the Session JWT with the block list and the owner shape,
// and the access token. A request without an access token is signed out.
func (h *serviceHandler) PoppyConversationAccess(ctx context.Context, slug string, in *poppy.SessionInput) (*poppy.Access, error) {
	// the calls to other services do not use the request context: a client that goes away must not count
	// as a failure of the called service. Every call has its own timeout.
	rpcCtx := context.WithoutCancel(ctx)

	state, err := h.poppyPublicState(rpcCtx, slug)
	if err != nil {
		return nil, err
	}
	if state.ConversationEndpoint != state.Issuer+poppy.ConversationsURI {
		return nil, serviceerrors.ErrNotFound
	}

	if in.SessionCount != 1 || in.Session == "" {
		return nil, poppy.NewErrorf(poppy.CodeInvalidSession, "the Poppy-Session header is missing or repeated")
	}
	if in.VersionCount != 1 || !poppyVersionSupported(in.Version) {
		return nil, poppy.NewErrorf(poppy.CodeVersionUnsupported, "the Poppy-Version header is missing, repeated or not a version of this endpoint")
	}

	accessToken, bearer := "", false
	if in.AuthorizationCount > 1 {
		return nil, poppy.NewErrorf(poppy.CodeInvalidSession, "the Authorization header is repeated")
	}
	if in.AuthorizationCount == 1 {
		token, isBearer, ok := poppyAccessToken(in.Authorization)
		if !ok {
			return nil, poppy.NewErrorf(poppy.CodeInvalidSession, "the Authorization header is not a Bearer or DPoP credential")
		}
		accessToken, bearer = token, isBearer
	}

	check := func(clientID, userID string) error {
		return poppyCheckClient(state.Poppy.BlockedClientIDs, state.Poppy.ID, state.Poppy.CustomerID, clientID, userID)
	}

	claims, err := h.poppySession.Verify(ctx, &poppysession.VerifyInput{
		Token:       in.Session,
		Audience:    state.Issuer,
		Method:      in.Method,
		HTU:         state.ConversationEndpoint + in.Path,
		AccessToken: accessToken,
		Precheck:    check,
	})
	if err != nil {
		return nil, err
	}
	if errCheck := check(claims.ClientID, claims.UserID); errCheck != nil {
		return nil, errCheck
	}

	res := &poppy.Access{
		CustomerID:    state.Poppy.CustomerID,
		PoppyID:       state.Poppy.ID,
		SessionFlowID: state.Poppy.SessionFlowID,
		MessageFlowID: state.Poppy.MessageFlowID,
		Issuer:        state.Issuer,
		HTU:           state.ConversationEndpoint + in.Path,
		ClientID:      claims.ClientID,
		UserID:        claims.UserID,
		SessionID:     claims.SessionID,
		AgentID:       claims.AgentID,

		DelegationExpiry: claims.DelegationExpiry,

		Slug:       slug,
		ScopeNames: state.Poppy.ScopeNames(),
	}

	if accessToken != "" {
		// the issuer binds no token to a key, so only a Bearer credential can carry one of its tokens.
		if !bearer {
			return nil, poppyInvalidToken(state.Issuer)
		}
		signIn, tokenClaims, errToken := h.poppyVerifySignIn(rpcCtx, state.Poppy, state.Issuer, accessToken, claims.ClientID)
		if errToken != nil {
			return nil, errToken
		}
		res.SignIn, res.GrantID, res.TokenExpiry = signIn, tokenClaims.GrantID, tokenClaims.ExpiresAt
	}

	return res, nil
}

// poppyCheckClient refuses a blocked client id and an owner that the conversation service would not accept.
func poppyCheckClient(blocked []string, poppyID, customerID uuid.UUID, clientID, userID string) error {
	if slices.Contains(blocked, clientID) {
		return poppy.NewErrorf(poppy.CodeInvalidSession, "%s", poppy.AgentNotVerified)
	}

	owner := cvpoppy.Owner{CustomerID: customerID, PoppyID: poppyID, ClientID: clientID, UserID: userID}
	if err := owner.Validate(); err != nil {
		return poppy.NewErrorf(poppy.CodeInvalidSession, "%s", poppy.AgentNotVerified)
	}

	return nil
}

func poppyOwner(a *poppy.Access) cvpoppy.Owner {
	return cvpoppy.Owner{CustomerID: a.CustomerID, PoppyID: a.PoppyID, ClientID: a.ClientID, UserID: a.UserID, SignIn: a.SignIn}
}

// PoppyConversationCreate creates a conversation with its first message. The Session Flow of the configuration
// runs for the first message when there is one, otherwise the Message Flow does.
// A request without a message is the start of a Direct conversation by a user_requested event. No such event exists,
// so after the parent is checked it is always an invalid request.
func (h *serviceHandler) PoppyConversationCreate(
	ctx context.Context,
	a *poppy.Access,
	requestID string,
	requestHash string,
	parentID uuid.UUID,
	userRequestedEventID string,
	msg *cvpoppy.Message,
) (*cvpoppy.Accepted, error) {
	owner := poppyOwner(a)
	rpcCtx := context.WithoutCancel(ctx)

	if msg == nil {
		if parentID == uuid.Nil {
			return nil, poppy.NewErrorf(poppy.CodeInvalidRequest, "a message is required")
		}

		parent, err := h.reqHandler.ConversationV1PoppyConversationEventList(rpcCtx, owner, parentID, "", 1)
		if err != nil {
			return nil, poppyConversationError(a, err)
		}
		if parent.Closed {
			return nil, cvpoppy.ErrClosed()
		}

		return nil, poppy.NewErrorf(poppy.CodeInvalidRequest, "user_requested_event_id does not name a user_requested event of the parent conversation")
	}

	flowID := a.MessageFlowID
	if a.SessionFlowID != uuid.Nil {
		flowID = a.SessionFlowID
	}

	res, err := h.reqHandler.ConversationV1PoppyConversationCreate(rpcCtx, owner, requestID, requestHash, flowID, parentID, userRequestedEventID, msg)
	if err != nil {
		return nil, poppyConversationError(a, err)
	}
	return res, nil
}

// PoppyConversationMessageCreate adds a message of the user to a conversation. The Message Flow runs for it.
func (h *serviceHandler) PoppyConversationMessageCreate(
	ctx context.Context,
	a *poppy.Access,
	conversationID uuid.UUID,
	requestID string,
	requestHash string,
	msg *cvpoppy.Message,
) (*cvpoppy.Accepted, error) {
	res, err := h.reqHandler.ConversationV1PoppyConversationMessageCreate(context.WithoutCancel(ctx), poppyOwner(a), conversationID, requestID, requestHash, a.MessageFlowID, msg)
	if err != nil {
		return nil, poppyConversationError(a, err)
	}
	return res, nil
}

// PoppyConversationHandoff asks for a person to join the conversation.
func (h *serviceHandler) PoppyConversationHandoff(ctx context.Context, a *poppy.Access, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error) {
	res, err := h.reqHandler.ConversationV1PoppyConversationHandoff(context.WithoutCancel(ctx), poppyOwner(a), conversationID, requestID, requestHash)
	if err != nil {
		return nil, poppyConversationError(a, err)
	}
	return res, nil
}

// PoppyConversationHandoffCancel withdraws a handoff request.
func (h *serviceHandler) PoppyConversationHandoffCancel(ctx context.Context, a *poppy.Access, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error) {
	res, err := h.reqHandler.ConversationV1PoppyConversationHandoffCancel(context.WithoutCancel(ctx), poppyOwner(a), conversationID, requestID, requestHash)
	if err != nil {
		return nil, poppyConversationError(a, err)
	}
	return res, nil
}

// PoppyConversationClose closes the conversation.
func (h *serviceHandler) PoppyConversationClose(ctx context.Context, a *poppy.Access, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error) {
	res, err := h.reqHandler.ConversationV1PoppyConversationClose(context.WithoutCancel(ctx), poppyOwner(a), conversationID, requestID, requestHash)
	if err != nil {
		return nil, poppyConversationError(a, err)
	}
	return res, nil
}

func (h *serviceHandler) pollInterval() time.Duration {
	if h.poppyPollInterval > 0 {
		return h.poppyPollInterval
	}

	return poppyPollIntervalDefault
}

func (h *serviceHandler) waitMax() time.Duration {
	if h.poppyWaitMax > 0 {
		return h.poppyWaitMax
	}

	return poppyWaitMaxDefault
}

func (h *serviceHandler) waitLimit() int64 {
	if h.poppyWaitLimit > 0 {
		return h.poppyWaitLimit
	}

	return poppyWaitLimitDefault
}

// poppyReadReady returns true if a read ends the hold of a request that waits:
// there are more events than one page, the conversation is closed, an event that is not a message of the user
// exists, only messages of the user exist and the conversation is not working, or working ended.
func poppyReadReady(res *cvpoppy.EventList, wasWorking bool) bool {
	if res.HasMore || res.Closed {
		return true
	}
	if wasWorking && !res.Working {
		return true
	}

	own := 0
	for _, ev := range res.Events {
		if ev.Type != cvpoppy.EventTypeMessage || ev.Message == nil || ev.Message.Role != cvpoppy.RoleUser {
			return true
		}
		own++
	}

	return own > 0 && !res.Working
}

// PoppyConversationEventList reads the events of a conversation from the cursor. With a wait it holds the request for
// at most the wait (and the cap), polling the conversation service, until the read is ready (poppyReadReady).
func (h *serviceHandler) PoppyConversationEventList(
	ctx context.Context,
	a *poppy.Access,
	conversationID uuid.UUID,
	cursor string,
	wait time.Duration,
) (*cvpoppy.EventList, error) {
	log := logrus.WithFields(logrus.Fields{"func": "PoppyConversationEventList", "conversation_id": conversationID})
	owner := poppyOwner(a)

	read := func() (*cvpoppy.EventList, error) {
		res, err := h.reqHandler.ConversationV1PoppyConversationEventList(context.WithoutCancel(ctx), owner, conversationID, cursor, cvpoppy.EventListSizeMax)
		if err != nil {
			return nil, poppyConversationError(a, err)
		}
		return res, nil
	}

	last, err := read()
	if err != nil {
		return nil, err
	}
	if wait <= 0 || poppyReadReady(last, false) {
		return last, nil
	}

	if h.poppyWaiting.Add(1) > h.waitLimit() {
		h.poppyWaiting.Add(-1)
		log.Debugf("The limit of waiting requests is reached, answering at once.")
		return last, nil
	}
	defer h.poppyWaiting.Add(-1)

	if wait > h.waitMax() {
		wait = h.waitMax()
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	ticker := time.NewTicker(h.pollInterval())
	defer ticker.Stop()

	wasWorking := last.Working
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return last, nil
		case <-ticker.C:
		}

		cur, errRead := read()
		if errRead != nil {
			return nil, errRead
		}
		last = cur

		if poppyReadReady(cur, wasWorking) {
			return cur, nil
		}
		wasWorking = wasWorking || cur.Working
	}
}
