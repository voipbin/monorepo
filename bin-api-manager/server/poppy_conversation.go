package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

const (
	poppyConversationPrefix = "/poppies/"
	poppyConversationsPath  = "/conversations"
)

// RegisterConversationRoutes registers the six conversation routes of the Personal Agent protocol.
// The routes share the one limit middleware value, so a client address has one budget across them.
func (h *PoppyPublicServer) RegisterConversationRoutes(app gin.IRouter, limit gin.HandlerFunc) {
	conversations := app.Group("/poppies")
	conversations.Use(limit)
	conversations.POST("/:slug/conversations", h.PostConversations)
	conversations.POST("/:slug/conversations/:id/messages", h.PostConversationMessages)
	conversations.GET("/:slug/conversations/:id/events", h.GetConversationEvents)
	conversations.POST("/:slug/conversations/:id/handoff", h.PostConversationHandoff)
	conversations.POST("/:slug/conversations/:id/handoff/cancel", h.PostConversationHandoffCancel)
	conversations.POST("/:slug/conversations/:id/close", h.PostConversationClose)
}

// poppyBody is the part of a request body that every POST has. The keys are read with their exact case.
type poppyBody struct {
	ID                   string
	Message              json.RawMessage
	ParentConversationID *string
	UserRequestedEventID string
}

// poppyBodyParse reads the body: a JSON object whose `id` is a string. Other members are read when they are
// present and have the right type.
func poppyBodyParse(raw []byte) (*poppyBody, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New("the body is not a JSON object")
	}

	var res poppyBody
	if err := json.Unmarshal(m["id"], &res.ID); err != nil {
		return nil, errors.New("id is not a string")
	}
	res.Message = m["message"]

	if v, ok := m["parent_conversation_id"]; ok && string(v) != "null" {
		var parent string
		if err := json.Unmarshal(v, &parent); err != nil {
			return nil, errors.New("parent_conversation_id is not a string")
		}
		res.ParentConversationID = &parent
	}
	if v, ok := m["user_requested_event_id"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &res.UserRequestedEventID); err != nil {
			return nil, errors.New("user_requested_event_id is not a string")
		}
	}

	return &res, nil
}

// poppyRequest is a request that passed the Session check and the input checks.
type poppyRequest struct {
	access         *poppy.Access
	conversationID uuid.UUID
	requestID      string
	requestHash    string
	message        *cvpoppy.Message
	parentID       uuid.UUID
	eventID        string
	cursor         string
	wait           time.Duration
	hasWait        bool
}

// PostConversations starts a conversation.
func (h *PoppyPublicServer) PostConversations(c *gin.Context) {
	req, ok := h.poppyPrepare(c, "", true, false)
	if !ok {
		return
	}

	res, err := h.serviceHandler.PoppyConversationCreate(c.Request.Context(), req.access, req.requestID, req.requestHash, req.parentID, req.eventID, req.message)
	if err != nil {
		abortPoppy(c, err)
		return
	}

	h.poppyWritePost(c, req, http.StatusCreated, res)
}

// PostConversationMessages adds a message.
func (h *PoppyPublicServer) PostConversationMessages(c *gin.Context) {
	req, ok := h.poppyPrepare(c, "/messages", false, true)
	if !ok {
		return
	}

	res, err := h.serviceHandler.PoppyConversationMessageCreate(c.Request.Context(), req.access, req.conversationID, req.requestID, req.requestHash, req.message)
	if err != nil {
		abortPoppy(c, err)
		return
	}

	h.poppyWritePost(c, req, http.StatusAccepted, res)
}

// PostConversationHandoff asks for a person.
func (h *PoppyPublicServer) PostConversationHandoff(c *gin.Context) {
	req, ok := h.poppyPrepare(c, "/handoff", false, false)
	if !ok {
		return
	}

	res, err := h.serviceHandler.PoppyConversationHandoff(c.Request.Context(), req.access, req.conversationID, req.requestID, req.requestHash)
	if err != nil {
		abortPoppy(c, err)
		return
	}

	h.poppyWritePost(c, req, http.StatusAccepted, res)
}

// PostConversationHandoffCancel withdraws a handoff request.
func (h *PoppyPublicServer) PostConversationHandoffCancel(c *gin.Context) {
	req, ok := h.poppyPrepare(c, "/handoff/cancel", false, false)
	if !ok {
		return
	}

	res, err := h.serviceHandler.PoppyConversationHandoffCancel(c.Request.Context(), req.access, req.conversationID, req.requestID, req.requestHash)
	if err != nil {
		abortPoppy(c, err)
		return
	}

	h.poppyWritePost(c, req, http.StatusAccepted, res)
}

// PostConversationClose closes a conversation.
func (h *PoppyPublicServer) PostConversationClose(c *gin.Context) {
	req, ok := h.poppyPrepare(c, "/close", false, false)
	if !ok {
		return
	}

	res, err := h.serviceHandler.PoppyConversationClose(c.Request.Context(), req.access, req.conversationID, req.requestID, req.requestHash)
	if err != nil {
		abortPoppy(c, err)
		return
	}

	h.poppyWritePost(c, req, http.StatusAccepted, res)
}

// GetConversationEvents reads the events of a conversation. A request with `Accept: text/event-stream`
// is answered with a stream.
func (h *PoppyPublicServer) GetConversationEvents(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	slug := c.Param("slug")
	idParam := c.Param("id")
	path := "/" + idParam + "/events"

	access, err := h.serviceHandler.PoppyConversationAccess(c.Request.Context(), slug, poppySessionInput(c, http.MethodGet, path))
	if err != nil {
		abortPoppy(c, err)
		return
	}

	conversationID, errID := poppyConversationID(idParam)
	if errID != nil {
		abortPoppy(c, errID)
		return
	}

	cursor, wait, _, errQuery := poppyQuery(c)
	if errQuery != nil {
		abortPoppy(c, errQuery)
		return
	}

	if poppyWantsStream(c.Request.Header.Values("Accept")) {
		streamCursor, errLast := poppyLastEventID(c, cursor)
		if errLast != nil {
			abortPoppy(c, errLast)
			return
		}

		req := &poppyRequest{access: access, conversationID: conversationID, cursor: streamCursor, wait: wait}
		if h.poppyStreamEvents(c, req) {
			return
		}
		cursor, wait = req.cursor, req.wait
	}

	res, err := h.serviceHandler.PoppyConversationEventList(c.Request.Context(), access, conversationID, cursor, wait)
	if err != nil {
		abortPoppy(c, err)
		return
	}

	c.JSON(http.StatusOK, poppyEventsBody(res))
}

// poppyPrepare runs the checks that every POST has: the Session check, the conversation id, the query, the body.
func (h *PoppyPublicServer) poppyPrepare(c *gin.Context, suffix string, create bool, needMessage bool) (*poppyRequest, bool) {
	c.Header("Cache-Control", "no-store")

	slug := c.Param("slug")
	idParam := c.Param("id")

	routeSuffix := suffix
	if !create {
		routeSuffix = "/" + idParam + suffix
	}

	access, err := h.serviceHandler.PoppyConversationAccess(c.Request.Context(), slug, poppySessionInput(c, http.MethodPost, routeSuffix))
	if err != nil {
		abortPoppy(c, err)
		return nil, false
	}

	req := &poppyRequest{access: access}

	hashSuffix := ""
	if !create {
		id, errID := poppyConversationID(idParam)
		if errID != nil {
			abortPoppy(c, errID)
			return nil, false
		}
		req.conversationID = id
		hashSuffix = "/" + id.String() + suffix
	}

	cursor, wait, hasWait, errQuery := poppyQuery(c)
	if errQuery != nil {
		abortPoppy(c, errQuery)
		return nil, false
	}
	req.cursor, req.wait, req.hasWait = cursor, wait, hasWait

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, poppy.BodyMaxBytes)
	raw, errRead := io.ReadAll(c.Request.Body)
	if errRead != nil {
		abortPoppy(c, poppy.NewErrorf(poppy.CodeInvalidRequest, "the body could not be read or is too large"))
		return nil, false
	}

	body, errParse := poppyBodyParse(raw)
	if errParse != nil || !poppy.IsID(body.ID) {
		abortPoppy(c, poppy.NewErrorf(poppy.CodeInvalidRequest, "the body must be a JSON object with an id"))
		return nil, false
	}
	req.requestID = body.ID

	if needMessage || create {
		msg, errMsg := poppyMessageParse(body.Message, needMessage)
		if errMsg != nil {
			abortPoppy(c, errMsg)
			return nil, false
		}
		req.message = msg
	}

	if create {
		if body.ParentConversationID != nil {
			parent, errParent := poppyConversationID(*body.ParentConversationID)
			if errParent != nil {
				abortPoppy(c, errParent)
				return nil, false
			}
			req.parentID = parent
		}
		if body.UserRequestedEventID != "" && !poppy.IsID(body.UserRequestedEventID) {
			abortPoppy(c, poppy.NewErrorf(poppy.CodeInvalidRequest, "user_requested_event_id is not valid"))
			return nil, false
		}
		req.eventID = body.UserRequestedEventID
	}

	hash, errHash := poppy.RequestHash(http.MethodPost, poppyHashPath(slug, hashSuffix), raw)
	if errHash != nil {
		abortPoppy(c, poppy.NewErrorf(poppy.CodeInvalidRequest, "the body is not valid JSON"))
		return nil, false
	}
	req.requestHash = hash

	return req, true
}

// poppyMessageParse decodes the message object of a request. It returns nil without an error for an absent message
// when the message is not required.
func poppyMessageParse(raw json.RawMessage, required bool) (*cvpoppy.Message, *poppy.Error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		if required {
			return nil, poppy.NewErrorf(poppy.CodeInvalidRequest, "a message is required")
		}
		return nil, nil
	}

	var msg cvpoppy.Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, poppy.NewErrorf(poppy.CodeInvalidRequest, "the message must be a JSON object")
	}
	if msg.Author == nil || msg.Author.Type == "" {
		return nil, poppy.NewErrorf(poppy.CodeInvalidRequest, "the message needs an author with a type")
	}

	return &msg, nil
}

// poppyWritePost writes the answer of an accepted POST: the accepted body, or with `wait` the read of the events.
// A read that fails answers the accepted body.
func (h *PoppyPublicServer) poppyWritePost(c *gin.Context, req *poppyRequest, status int, accepted *cvpoppy.Accepted) {
	if !req.hasWait || accepted == nil {
		c.JSON(status, accepted)
		return
	}

	conversationID := uuid.FromStringOrNil(accepted.ConversationID)
	if conversationID == uuid.Nil {
		c.JSON(status, accepted)
		return
	}

	events, err := h.serviceHandler.PoppyConversationEventList(c.Request.Context(), req.access, conversationID, req.cursor, req.wait)
	if err != nil {
		logrus.WithField("func", "poppyWritePost").Debugf("Could not read the events after an accepted request. err: %v", err)
		c.JSON(status, accepted)
		return
	}

	c.JSON(status, poppyEventsBody(events))
}

// poppyEventsBody makes sure that an empty event list is written as an empty list.
func poppyEventsBody(res *cvpoppy.EventList) *cvpoppy.EventList {
	if res != nil && res.Events == nil {
		cp := *res
		cp.Events = []*cvpoppy.Event{}
		return &cp
	}

	return res
}

// poppySessionInput collects the headers of the Session check. The values are never logged.
func poppySessionInput(c *gin.Context, method string, suffix string) *poppy.SessionInput {
	session := c.Request.Header.Values(poppy.HeaderSession)
	version := c.Request.Header.Values(poppy.HeaderVersion)
	authorization := c.Request.Header.Values(poppy.HeaderAuthorize)

	res := &poppy.SessionInput{
		SessionCount:       len(session),
		VersionCount:       len(version),
		AuthorizationCount: len(authorization),
		Method:             method,
		Path:               suffix,
	}
	if len(session) == 1 {
		res.Session = session[0]
	}
	if len(version) == 1 {
		res.Version = version[0]
	}
	if len(authorization) == 1 {
		res.Authorization = authorization[0]
	}

	return res
}

// poppyHashPath returns the full path of a conversation route that the request hash is made from.
func poppyHashPath(slug, suffix string) string {
	return poppyConversationPrefix + slug + poppyConversationsPath + suffix
}

// poppyConversationID reads a conversation id of the protocol. A character outside the alphabet, or a length
// outside 1 to 256, is invalid_request; any other value that is not a conversation id is conversation_not_found.
func poppyConversationID(raw string) (uuid.UUID, *poppy.Error) {
	if !poppy.IsID(raw) {
		return uuid.Nil, poppy.NewErrorf(poppy.CodeInvalidRequest, "a conversation id has a character that is not allowed")
	}

	id, err := uuid.FromString(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, poppy.NewError(poppy.CodeConversationNotFound)
	}

	return id, nil
}

// poppyQuery reads the cursor and the wait of a request. A wait is decimal digits only; one that does not fit
// in 63 bits is read as the cap.
func poppyQuery(c *gin.Context) (cursor string, wait time.Duration, hasWait bool, err *poppy.Error) {
	query := c.Request.URL.Query()

	if values, ok := query["cursor"]; ok {
		if len(values) != 1 || len(values[0]) > poppy.CursorMaxBytes {
			return "", 0, false, poppy.NewErrorf(poppy.CodeInvalidCursor, "cursor is not valid")
		}
		cursor = values[0]
	}

	if values, ok := query["wait"]; ok {
		if len(values) != 1 || !isDigits(values[0]) {
			return "", 0, false, poppy.NewErrorf(poppy.CodeInvalidRequest, "wait must be a whole number of seconds")
		}

		// the service caps the hold; this bound only keeps the Duration conversion from overflowing
		seconds, errParse := strconv.ParseInt(values[0], 10, 64)
		if errParse != nil || seconds > 3600 {
			seconds = 3600
		}
		return cursor, time.Duration(seconds) * time.Second, true, nil
	}

	return cursor, 0, false, nil
}

func isDigits(v string) bool {
	if v == "" {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// abortPoppy writes an error of a conversation route.
func abortPoppy(c *gin.Context, err error) {
	var pe *poppy.Error
	if errors.As(err, &pe) {
		writePoppyError(c, pe)
		return
	}

	if errors.Is(err, poppy.ErrBusy) {
		c.Header("Retry-After", "1")
		abortWithError(c, cerrors.Unavailable(commonoutline.ServiceNameAPIManager, "SERVICE_BUSY", "The service is busy. Please retry later."))
		return
	}

	if c.Request.Context().Err() != nil {
		logrus.WithField("func", "abortPoppy").Debugf("The request was cancelled. err: %v", err)
		c.Abort()
		return
	}

	var ve *cerrors.VoipbinError
	if errors.As(err, &ve) {
		if mapped := poppyConversationError(ve); mapped != nil {
			writePoppyError(c, mapped)
			return
		}
	}

	abortWithServiceError(c, err)
}

// poppyConversationError maps an error of the conversation service to the error of the protocol.
// It returns nil for an error that is not one of its conversation reasons.
func poppyConversationError(ve *cerrors.VoipbinError) *poppy.Error {
	var res *poppy.Error

	switch ve.Reason {
	case cvpoppy.ReasonConversationNotFound:
		res = poppy.NewError(poppy.CodeConversationNotFound)
	case cvpoppy.ReasonConversationClosed:
		res = poppy.NewError(poppy.CodeConversationClosed)
	case cvpoppy.ReasonDirectConversationOp:
		res = poppy.NewError(poppy.CodeDirectConversationOpn)
		if len(ve.Details) > 0 {
			if id, ok := ve.Details[0]["conversation_id"].(string); ok {
				res.ConversationID = id
			}
		}
	case cvpoppy.ReasonRequestIDConflict:
		res = poppy.NewError(poppy.CodeRequestIDConflict)
	case cvpoppy.ReasonInvalidCursor:
		res = poppy.NewError(poppy.CodeInvalidCursor)
	case cvpoppy.ReasonInvalidRequest:
		res = poppy.NewError(poppy.CodeInvalidRequest)
		res.Description = ve.Message
	default:
		return nil
	}

	return res
}

// writePoppyError writes an error of the protocol: `{"error": "<code>"}` with the optional fields.
func writePoppyError(c *gin.Context, pe *poppy.Error) {
	// a challenge without an error code (RFC 6750 section 3.1) has no body.
	if pe.Code == "" {
		c.Header("WWW-Authenticate", pe.Challenge)
		c.AbortWithStatus(pe.Status)
		return
	}

	body := gin.H{"error": pe.Code}
	if pe.Description != "" {
		body["error_description"] = pe.Description
	}
	if pe.ConversationID != "" {
		body["conversation_id"] = pe.ConversationID
	}
	if pe.Challenge != "" {
		c.Header("WWW-Authenticate", pe.Challenge)
	}

	c.AbortWithStatusJSON(pe.Status, body)
}
