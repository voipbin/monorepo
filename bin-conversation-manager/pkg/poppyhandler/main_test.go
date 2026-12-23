package poppyhandler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/conversationhandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

var (
	testCustomerID = uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")
	testPoppyID    = uuid.FromStringOrNil("22222222-0000-0000-0000-000000000001")
	testConvID     = uuid.FromStringOrNil("33333333-0000-0000-0000-000000000001")
	testDirectID   = uuid.FromStringOrNil("33333333-0000-0000-0000-000000000002")
	testFlowID     = uuid.FromStringOrNil("44444444-0000-0000-0000-000000000001")
)

type testEnv struct {
	h      *poppyHandler
	db     *dbhandler.MockDBHandler
	notify *notifyhandler.MockNotifyHandler
	cv     *conversationhandler.MockConversationHandler
	req    *requesthandler.MockRequestHandler
}

func newTestEnv(t *testing.T) *testEnv {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	e := &testEnv{
		db:     dbhandler.NewMockDBHandler(mc),
		notify: notifyhandler.NewMockNotifyHandler(mc),
		cv:     conversationhandler.NewMockConversationHandler(mc),
		req:    requesthandler.NewMockRequestHandler(mc),
	}
	e.h = &poppyHandler{
		utilHandler:         utilhandler.NewUtilHandler(),
		db:                  e.db,
		notifyHandler:       e.notify,
		conversationHandler: e.cv,
		reqHandler:          e.req,
	}
	return e
}

func testOwner() poppy.Owner {
	return poppy.Owner{CustomerID: testCustomerID, PoppyID: testPoppyID, ClientID: "client-a", UserID: "user-a"}
}

func testState(id uuid.UUID) *poppy.State {
	o := testOwner()
	return &poppy.State{
		ConversationID: id, CustomerID: o.CustomerID, PoppyID: o.PoppyID, ClientID: o.ClientID, UserID: o.UserID,
		Handoff: poppy.HandoffNone, Responder: poppy.ResponderAgent,
	}
}

func testConversation(id uuid.UUID) *conversation.Conversation {
	return &conversation.Conversation{
		Identity: commonidentity.Identity{ID: id, CustomerID: testCustomerID},
		Type:     conversation.TypePoppy,
	}
}

// expectHandoffEvent expects the publish of the handoff change of the conversation.
func (e *testEnv) expectHandoffEvent(id uuid.UUID, handoff, responder string, reason conversation.HandoffReason) {
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, conversation.EventTypeConversationHandoffUpdated,
		conversation.NewHandoffEvent(testConversation(id), handoff, responder, reason))
}

// expectOwned makes the state and the conversation of the id readable.
func (e *testEnv) expectOwned(st *poppy.State) {
	e.db.EXPECT().PoppyStateGet(gomock.Any(), st.ConversationID).Return(st, nil).AnyTimes()
	e.db.EXPECT().ConversationGet(gomock.Any(), st.ConversationID).Return(testConversation(st.ConversationID), nil).AnyTimes()
}

func (e *testEnv) expectNewRequest() {
	e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound)
}

// expectWrite captures the write.
func (e *testEnv) expectWrite(out **poppy.Write, ret error) {
	e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *poppy.Write) error {
		*out = w
		return ret
	})
}

// lockOnly tells whether the change only locks the state: a request that changes nothing.
func lockOnly(c *poppy.StateChange) bool {
	return c != nil && c.LockOnly && len(c.Events) == 0 && c.ExpectAccount != nil
}

// expectReplayedState makes the state of the conversation of a replayed request readable.
func (e *testEnv) expectReplayedState() {
	e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil)
}

func assertVoipbinError(t *testing.T, err error, reason string) *cerrors.VoipbinError {
	t.Helper()
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("Wrong match. expect: %s, got: %v", reason, err)
	}
	if ve.Reason != reason {
		t.Errorf("Wrong match. expect: %s, got: %s", reason, ve.Reason)
	}
	return ve
}

func Test_Create(t *testing.T) {
	main, direct, user := conversationDelta(t, "main"), conversationDelta(t, "direct"), messageDelta(t, "user", "agent")
	defer func() {
		expectCounted(t, main, 1)
		expectCounted(t, direct, 0)
		expectCounted(t, user, 1)
	}()

	e := newTestEnv(t)
	owner := testOwner()
	var w *poppy.Write

	e.expectNewRequest()
	e.expectWrite(&w, nil)
	e.db.EXPECT().ConversationGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*conversation.Conversation, error) {
		return testConversation(id), nil
	})
	e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*message.Message, error) {
		return &message.Message{Identity: commonidentity.Identity{ID: id, CustomerID: testCustomerID}}, nil
	})
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, conversation.EventTypeConversationCreated, gomock.Any())
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, message.EventTypeMessageCreated, gomock.Any())
	e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

	msg := &poppy.Message{ID: "ignored", Role: "company", Text: "hello"}
	res, err := e.h.Create(context.Background(), owner, "req1", "hash1", testFlowID, uuid.Nil, "", msg)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if w.Request.OwnerHash != owner.Hash() || w.Request.RequestID != "req1" || w.Request.RequestHash != "hash1" {
		t.Errorf("Wrong request. got: %+v", w.Request)
	}
	if res.ConversationID != w.NewConversation.ID.String() || w.Request.ConversationID != w.NewConversation.ID {
		t.Errorf("Wrong conversation id. got: %s", res.ConversationID)
	}
	cv := w.NewConversation
	if cv.Type != conversation.TypePoppy || cv.Self.Target != testPoppyID.String() || cv.Peer.Target != "user-a" || cv.CustomerID != testCustomerID {
		t.Errorf("Wrong conversation. got: %+v", cv)
	}
	st := w.NewState
	if st.PendingRequests != 1 || st.TMPending == nil || st.ClientID != "client-a" || st.UserID != "user-a" || st.IsDirect() ||
		st.Handoff != poppy.HandoffNone || st.Responder != poppy.ResponderAgent || st.Closed {
		t.Errorf("Wrong state. got: %+v", st)
	}
	if len(w.Self.Events) != 1 || w.Self.Events[0].Message.ID != "req1" || w.Self.Events[0].Message.Role != poppy.RoleUser {
		t.Errorf("Wrong events. got: %+v", w.Self.Events)
	}
	if w.Message == nil || w.Message.Text != "hello" || w.Message.Direction != message.DirectionIncoming || w.Message.ReferenceType != message.ReferenceTypePoppy {
		t.Errorf("Wrong message. got: %+v", w.Message)
	}
	if w.Parent != nil {
		t.Errorf("Wrong match. expect: no parent change")
	}
}

func Test_Create_longValues(t *testing.T) {
	e := newTestEnv(t)
	owner := testOwner()
	owner.UserID = strings.Repeat("u", poppy.UserIDMaxBytes)
	requestID := strings.Repeat("r", poppy.RequestIDMaxBytes)
	var w *poppy.Write

	e.expectNewRequest()
	e.expectWrite(&w, nil)
	e.db.EXPECT().ConversationGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*conversation.Conversation, error) {
		return testConversation(id), nil
	})
	e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*message.Message, error) {
		return &message.Message{Identity: commonidentity.Identity{ID: id, CustomerID: testCustomerID}}, nil
	})
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, conversation.EventTypeConversationCreated, gomock.Any())
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, message.EventTypeMessageCreated, gomock.Any())
	e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

	if _, err := e.h.Create(context.Background(), owner, requestID, "h", testFlowID, uuid.Nil, "", &poppy.Message{Text: "hello"}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if got := utf8.RuneCountInString(w.NewConversation.Name); got != 255 {
		t.Errorf("Wrong name length. expect: 255, got: %d", got)
	}
	if got := len(w.Message.TransactionID); got != 255 {
		t.Errorf("Wrong transaction id length. expect: 255, got: %d", got)
	}
	if w.Request.RequestID != requestID || w.NewState.UserID != owner.UserID || w.Self.Events[0].Message.ID != requestID {
		t.Errorf("Wrong match. the full request id and user id must be kept. got: %+v", w.Request)
	}
}

func Test_Create_invalid(t *testing.T) {
	owner := testOwner()
	badOwner := owner
	badOwner.ClientID = ""

	tests := []struct {
		name      string
		owner     poppy.Owner
		requestID string
		msg       *poppy.Message
	}{
		{"invalid owner", badOwner, "req1", &poppy.Message{Text: "hi"}},
		{"invalid request id", owner, "bad id", &poppy.Message{Text: "hi"}},
		{"no message", owner, "req1", nil},
		{"empty message", owner, "req1", &poppy.Message{}},
		{"context only first message", owner, "req1", &poppy.Message{Context: []byte(`{"a":1}`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t) // no expectation: nothing is read or written
			_, err := e.h.Create(context.Background(), tt.owner, tt.requestID, "h", testFlowID, uuid.Nil, "", tt.msg)
			assertVoipbinError(t, err, poppy.ReasonInvalidRequest)
		})
	}
}

func Test_Create_replay(t *testing.T) {
	main, user := conversationDelta(t, "main"), messageDelta(t, "user", "agent")
	defer func() {
		expectCounted(t, main, 0)
		expectCounted(t, user, 0)
	}()

	owner := testOwner()

	t.Run("same request replays the first response", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), owner.Hash(), "req1").Return(&poppy.Request{RequestHash: "hash1", ConversationID: testConvID}, nil)
		e.expectReplayedState()

		res, err := e.h.Create(context.Background(), owner, "req1", "hash1", testFlowID, uuid.Nil, "", &poppy.Message{Text: "hi"})
		if err != nil || res.ConversationID != testConvID.String() {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("different request is a conflict", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), owner.Hash(), "req1").Return(&poppy.Request{RequestHash: "other", ConversationID: testConvID}, nil)

		_, err := e.h.Create(context.Background(), owner, "req1", "hash1", testFlowID, uuid.Nil, "", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonRequestIDConflict)
	})

	t.Run("concurrent duplicate replays and runs nothing", func(t *testing.T) {
		e := newTestEnv(t)
		var w *poppy.Write
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, dbhandler.ErrNotFound)
		e.expectWrite(&w, dbhandler.ErrDuplicateRequest)
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(&poppy.Request{RequestHash: "hash1", ConversationID: testConvID}, nil)
		e.expectReplayedState()

		res, err := e.h.Create(context.Background(), owner, "req1", "hash1", testFlowID, uuid.Nil, "", &poppy.Message{Text: "hi"})
		if err != nil || res.ConversationID != testConvID.String() {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})
}

func Test_Create_direct(t *testing.T) {
	owner := testOwner()

	t.Run("opens a Direct conversation", func(t *testing.T) {
		main, direct := conversationDelta(t, "main"), conversationDelta(t, "direct")
		defer func() {
			expectCounted(t, main, 0)
			expectCounted(t, direct, 1)
		}()

		e := newTestEnv(t)
		parent := testState(testConvID)
		e.expectOwned(parent)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)
		e.db.EXPECT().ConversationGet(gomock.Any(), gomock.Any()).Return(testConversation(testDirectID), nil)
		e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{Identity: commonidentity.Identity{CustomerID: testCustomerID}}, nil)
		e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(2)
		e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

		if _, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "hi"}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if w.NewState.ParentConversationID != testConvID || !w.NewState.IsDirect() {
			t.Errorf("Wrong state. got: %+v", w.NewState)
		}
		if w.Parent == nil || w.Parent.ConversationID != testConvID || *w.Parent.SetOpenDirectID != w.NewConversation.ID ||
			*w.Parent.ExpectOpenDirectID != uuid.Nil || !w.Parent.RequireOpen ||
			len(w.Parent.Events) != 1 || w.Parent.Events[0].Type != poppy.EventTypeDirectOpened || w.Parent.Events[0].ConversationID != w.NewConversation.ID.String() {
			t.Errorf("Wrong parent change. got: %+v", w.Parent)
		}
	})

	t.Run("a closed parent", func(t *testing.T) {
		e := newTestEnv(t)
		parent := testState(testConvID)
		parent.Closed = true
		e.expectOwned(parent)
		e.expectNewRequest()

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonConversationClosed)
	})

	t.Run("a parent with an open Direct conversation", func(t *testing.T) {
		e := newTestEnv(t)
		parent := testState(testConvID)
		parent.OpenDirectID = testDirectID
		e.expectOwned(parent)
		e.expectNewRequest()

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "hi"})
		ve := assertVoipbinError(t, err, poppy.ReasonDirectConversationOp)
		if len(ve.Details) != 1 || ve.Details[0]["conversation_id"] != testDirectID.String() {
			t.Errorf("Wrong details. got: %v", ve.Details)
		}
	})

	t.Run("a Direct conversation can not be a parent", func(t *testing.T) {
		e := newTestEnv(t)
		parent := testState(testConvID)
		parent.ParentConversationID = testDirectID
		e.expectOwned(parent)
		e.expectNewRequest()

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonInvalidRequest)
	})

	t.Run("a parent of another owner is not found", func(t *testing.T) {
		e := newTestEnv(t)
		parent := testState(testConvID)
		parent.UserID = "someone-else"
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(parent, nil)
		e.expectNewRequest()

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonConversationNotFound)
	})

	t.Run("user requested event of the parent", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		e.db.EXPECT().PoppyEventGetByID(gomock.Any(), "evt_other").Return(testDirectID, int64(3), &poppy.Event{Type: poppy.EventTypeUserRequested}, nil)

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "evt_other", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonInvalidRequest)
	})

	t.Run("user requested event needs a parent", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectNewRequest()

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, uuid.Nil, "evt_x", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonInvalidRequest)
	})

	t.Run("the parent got a Direct conversation while writing", func(t *testing.T) {
		e := newTestEnv(t)
		parent := testState(testConvID)
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(parent, nil)
		e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, dbhandler.ErrConditionFailed)
		// read again after the failed condition
		busy := testState(testConvID)
		busy.OpenDirectID = testDirectID
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(busy, nil)

		_, err := e.h.Create(context.Background(), owner, "d1", "h", testFlowID, testConvID, "", &poppy.Message{Text: "hi"})
		assertVoipbinError(t, err, poppy.ReasonDirectConversationOp)
	})
}

func Test_MessageCreate(t *testing.T) {
	owner := testOwner()

	t.Run("a message that triggers the flow", func(t *testing.T) {
		user := messageDelta(t, "user", "agent")
		defer func() { expectCounted(t, user, 1) }()

		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)
		e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{Identity: commonidentity.Identity{CustomerID: testCustomerID}}, nil)
		e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, message.EventTypeMessageCreated, gomock.Any())
		e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

		res, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "again"})
		if err != nil || res.ConversationID != testConvID.String() {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if w.Self.Pending != poppy.PendingInc || !w.Self.RequireOpen || *w.Self.ExpectOpenDirectID != uuid.Nil || w.Message == nil ||
			w.Self.Events[0].Message.ID != "req2" || w.Self.Events[0].Message.Role != poppy.RoleUser {
			t.Errorf("Wrong write. got: %+v", w.Self)
		}
	})

	t.Run("a context only message is an event only", func(t *testing.T) {
		user := messageDelta(t, "user", "agent")
		defer func() { expectCounted(t, user, 1) }()

		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil) // no message row, no standard event, no flow

		if _, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Context: []byte(`{"page":"x"}`)}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if w.Message != nil || w.Self.Pending != poppy.PendingNone || len(w.Self.Events) != 1 {
			t.Errorf("Wrong write. got: %+v", w)
		}
	})

	t.Run("the flow failure is only logged", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)
		e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{}, nil)
		e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any())
		e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(errors.New("flow failed"))

		if _, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"}); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("a replay runs no flow", func(t *testing.T) {
		user := messageDelta(t, "user", "agent")
		defer func() { expectCounted(t, user, 0) }()

		e := newTestEnv(t)
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), owner.Hash(), "req2").Return(&poppy.Request{RequestHash: "h2", ConversationID: testConvID}, nil)
		e.expectReplayedState()

		res, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"})
		if err != nil || res.ConversationID != testConvID.String() {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("a duplicate found by the write replays and runs no flow", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, dbhandler.ErrDuplicateRequest)
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(&poppy.Request{RequestHash: "h2", ConversationID: testConvID}, nil)

		if _, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"}); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	tests := []struct {
		name   string
		mutate func(st *poppy.State)
		reason string
	}{
		{"closed", func(st *poppy.State) { st.Closed = true }, poppy.ReasonConversationClosed},
		{"open Direct", func(st *poppy.State) { st.OpenDirectID = testDirectID }, poppy.ReasonDirectConversationOp},
		{"another client", func(st *poppy.State) { st.ClientID = "other" }, poppy.ReasonConversationNotFound},
		{"another poppy", func(st *poppy.State) { st.PoppyID = uuid.FromStringOrNil("99999999-0000-0000-0000-000000000001") }, poppy.ReasonConversationNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			st := testState(testConvID)
			tt.mutate(st)
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(st, nil)
			e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()
			e.expectNewRequest()

			_, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"})
			assertVoipbinError(t, err, tt.reason)
		})
	}

	t.Run("closed while writing", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil)
		e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, dbhandler.ErrConditionFailed)
		closed := testState(testConvID)
		closed.Closed = true
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(closed, nil)

		_, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"})
		assertVoipbinError(t, err, poppy.ReasonConversationClosed)
	})

	t.Run("a deleted conversation is not found", func(t *testing.T) {
		e := newTestEnv(t)
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil)
		now := time.Now()
		deleted := testConversation(testConvID)
		deleted.TMDelete = &now
		e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(deleted, nil)
		e.expectNewRequest()

		_, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"})
		assertVoipbinError(t, err, poppy.ReasonConversationNotFound)
	})
}

func Test_EventList(t *testing.T) {
	owner := testOwner()
	events := func(ids ...string) []*poppy.Event {
		res := []*poppy.Event{}
		for _, id := range ids {
			res = append(res, &poppy.Event{ID: id, Type: poppy.EventTypeMessage})
		}
		return res
	}

	t.Run("the first page", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.db.EXPECT().PoppyEventList(gomock.Any(), testConvID, int64(0), 3).Return(events("a", "b", "c"), nil)

		res, err := e.h.EventList(context.Background(), owner, testConvID, "", 2)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if len(res.Events) != 2 || !res.HasMore || res.Cursor != "b" || res.ConversationID != testConvID.String() ||
			res.Handoff != poppy.HandoffNone || res.Responder != poppy.ResponderAgent || res.Closed || res.Working {
			t.Errorf("Wrong match. got: %+v", res)
		}
	})

	t.Run("after a cursor", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.db.EXPECT().PoppyEventGetByID(gomock.Any(), "b").Return(testConvID, int64(2), &poppy.Event{ID: "b"}, nil)
		e.db.EXPECT().PoppyEventList(gomock.Any(), testConvID, int64(2), poppy.EventListSizeMax+1).Return(events("c"), nil)

		res, err := e.h.EventList(context.Background(), owner, testConvID, "b", 1000)
		if err != nil || len(res.Events) != 1 || res.HasMore || res.Cursor != "c" {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("no more events keeps the cursor and an empty list", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		now := time.Now().UTC()
		st.PendingRequests = 1
		st.TMPending = &now
		e.expectOwned(st)
		e.db.EXPECT().PoppyEventGetByID(gomock.Any(), "c").Return(testConvID, int64(3), &poppy.Event{ID: "c"}, nil)
		e.db.EXPECT().PoppyEventList(gomock.Any(), testConvID, int64(3), poppy.EventListSizeDefault+1).Return(nil, nil)

		res, err := e.h.EventList(context.Background(), owner, testConvID, "c", 0)
		if err != nil || res.Events == nil || len(res.Events) != 0 || res.Cursor != "c" || res.HasMore || !res.Working {
			t.Errorf("Wrong match. got: %+v, %v", res, err)
		}
	})

	t.Run("invalid cursors", func(t *testing.T) {
		for name, ret := range map[string]func(e *testEnv){
			"unknown": func(e *testEnv) {
				e.db.EXPECT().PoppyEventGetByID(gomock.Any(), "x").Return(uuid.Nil, int64(0), nil, dbhandler.ErrNotFound)
			},
			"another conversation": func(e *testEnv) {
				e.db.EXPECT().PoppyEventGetByID(gomock.Any(), "x").Return(testDirectID, int64(1), &poppy.Event{}, nil)
			},
		} {
			t.Run(name, func(t *testing.T) {
				e := newTestEnv(t)
				e.expectOwned(testState(testConvID))
				ret(e)

				_, err := e.h.EventList(context.Background(), owner, testConvID, "x", 10)
				assertVoipbinError(t, err, poppy.ReasonInvalidCursor)
			})
		}
	})

	t.Run("another owner", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.UserID = "other"
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(st, nil)

		_, err := e.h.EventList(context.Background(), owner, testConvID, "", 10)
		assertVoipbinError(t, err, poppy.ReasonConversationNotFound)
	})
}

func Test_Handoff(t *testing.T) {
	owner := testOwner()

	t.Run("the request stays pending until a person joins", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)
		e.expectHandoffEvent(testConvID, "pending", "agent", conversation.HandoffReasonRequested)

		if _, err := e.h.Handoff(context.Background(), owner, testConvID, "h1", "hh"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		s := w.Self
		if !s.RequireOpen || s.ExpectOpenDirectID == nil || *s.ExpectOpenDirectID != uuid.Nil ||
			s.ExpectHandoff == nil || *s.ExpectHandoff != poppy.HandoffNone || s.ExpectResponder == nil || *s.ExpectResponder != poppy.ResponderAgent ||
			s.SetHandoff == nil || *s.SetHandoff != poppy.HandoffPending || !s.SetHandoffTime || s.SetResponder != nil {
			t.Errorf("Wrong write. got: %+v", s)
		}
		if len(s.Events) != 1 || s.Events[0].Type != poppy.EventTypeState || s.Events[0].Handoff != poppy.HandoffPending || s.Events[0].Responder != poppy.ResponderAgent {
			t.Errorf("Wrong events. got: %+v", s.Events)
		}
		if w.Message != nil || s.Pending != poppy.PendingNone {
			t.Errorf("Wrong write. expect: no message row and no pending change, got: %+v", w)
		}
	})

	t.Run("a replayed write publishes nothing", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, dbhandler.ErrDuplicateRequest)
		e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(&poppy.Request{RequestHash: "hh", ConversationID: testConvID}, nil)

		if _, err := e.h.Handoff(context.Background(), owner, testConvID, "h1", "hh"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("a pending handoff changes nothing", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Handoff = poppy.HandoffPending
		e.expectOwned(st)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)

		if _, err := e.h.Handoff(context.Background(), owner, testConvID, "h1", "hh"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if !lockOnly(w.Self) || w.Request == nil {
			t.Errorf("Wrong write. expect: the request only, got: %+v", w)
		}
	})

	t.Run("a human responder changes nothing", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Responder = poppy.ResponderHuman
		e.expectOwned(st)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)

		if _, err := e.h.Handoff(context.Background(), owner, testConvID, "h1", "hh"); err != nil || !lockOnly(w.Self) {
			t.Errorf("Wrong match. got: %v, %+v", err, w)
		}
	})

	t.Run("closed, then open Direct", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Closed = true
		st.OpenDirectID = testDirectID
		e.expectOwned(st)
		e.expectNewRequest()

		_, err := e.h.Handoff(context.Background(), owner, testConvID, "h1", "hh")
		assertVoipbinError(t, err, poppy.ReasonConversationClosed)
	})

	t.Run("the state changed while writing: read again and accept", func(t *testing.T) {
		e := newTestEnv(t)
		fresh := testState(testConvID)
		pending := testState(testConvID)
		pending.Handoff = poppy.HandoffPending
		e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()
		gomock.InOrder(
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(fresh, nil),
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(pending, nil),
		)
		e.expectNewRequest()
		var first, second *poppy.Write
		gomock.InOrder(
			e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *poppy.Write) error { first = w; return dbhandler.ErrConditionFailed }),
			e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *poppy.Write) error { second = w; return nil }),
		)

		if _, err := e.h.Handoff(context.Background(), owner, testConvID, "h1", "hh"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if first.Self == nil || !lockOnly(second.Self) {
			t.Errorf("Wrong match. first: %+v, second: %+v", first, second)
		}
	})
}

func Test_HandoffCancel(t *testing.T) {
	owner := testOwner()

	t.Run("a pending handoff goes back to none", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Handoff = poppy.HandoffPending
		e.expectOwned(st)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)

		e.expectHandoffEvent(testConvID, "none", "agent", conversation.HandoffReasonCanceled)

		if _, err := e.h.HandoffCancel(context.Background(), owner, testConvID, "c1", "hc"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if w.Self.ExpectResponder == nil || *w.Self.ExpectResponder != poppy.ResponderAgent {
			t.Errorf("Wrong conditions. got: %+v", w.Self)
		}
		if *w.Self.ExpectHandoff != poppy.HandoffPending || *w.Self.SetHandoff != poppy.HandoffNone ||
			len(w.Self.Events) != 1 || w.Self.Events[0].Handoff != poppy.HandoffNone || *w.Self.Events[0].Closed {
			t.Errorf("Wrong write. got: %+v", w.Self)
		}
	})

	t.Run("no pending handoff changes nothing", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)

		if _, err := e.h.HandoffCancel(context.Background(), owner, testConvID, "c1", "hc"); err != nil || !lockOnly(w.Self) {
			t.Errorf("Wrong match. got: %v, %+v", err, w)
		}
	})

	t.Run("closed", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Closed = true
		e.expectOwned(st)
		e.expectNewRequest()

		_, err := e.h.HandoffCancel(context.Background(), owner, testConvID, "c1", "hc")
		assertVoipbinError(t, err, poppy.ReasonConversationClosed)
	})
}

func Test_Close(t *testing.T) {
	owner := testOwner()

	t.Run("closes the conversation", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Handoff = poppy.HandoffPending
		e.expectOwned(st)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)
		e.expectHandoffEvent(testConvID, "none", "agent", conversation.HandoffReasonClosed)

		if _, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		s := w.Self
		if s.ExpectHandoff == nil || *s.ExpectHandoff != poppy.HandoffPending || s.ExpectResponder == nil || *s.ExpectResponder != poppy.ResponderAgent {
			t.Errorf("Wrong conditions. got: %+v", s)
		}
		if !*s.SetClosed || *s.SetHandoff != poppy.HandoffNone || s.Pending != poppy.PendingReset || !s.RequireOpen ||
			len(s.Events) != 1 || s.Events[0].Closed == nil || !*s.Events[0].Closed || s.Events[0].Handoff != poppy.HandoffNone {
			t.Errorf("Wrong write. got: %+v", s)
		}
		if w.Child != nil || w.Parent != nil {
			t.Errorf("Wrong write. expect: no Direct conversation involved")
		}
	})

	t.Run("an already closed conversation is accepted without an event", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.Closed = true
		e.expectOwned(st)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)

		if _, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx"); err != nil || !lockOnly(w.Self) || w.Request == nil {
			t.Errorf("Wrong match. got: %v, %+v", err, w)
		}
	})

	t.Run("closes the open Direct conversation with it", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.OpenDirectID = testDirectID
		e.expectOwned(st)
		direct := testState(testDirectID)
		direct.ParentConversationID = testConvID
		direct.Handoff = poppy.HandoffPending
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testDirectID).Return(direct, nil)
		e.db.EXPECT().ConversationGet(gomock.Any(), testDirectID).Return(testConversation(testDirectID), nil)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)
		e.expectHandoffEvent(testDirectID, "none", "agent", conversation.HandoffReasonClosed)

		if _, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		s := w.Self
		if *s.ExpectOpenDirectID != testDirectID || *s.SetOpenDirectID != uuid.Nil || len(s.Events) != 2 ||
			s.Events[0].Type != poppy.EventTypeState || s.Events[1].Type != poppy.EventTypeDirectClosed || s.Events[1].ConversationID != testDirectID.String() {
			t.Errorf("Wrong parent write. got: %+v", s)
		}
		c := w.Child
		if c == nil || c.ExpectHandoff == nil || *c.ExpectHandoff != poppy.HandoffPending || c.ExpectResponder == nil || c.ConversationID != testDirectID || !*c.SetClosed || !c.RequireOpen || len(c.Events) != 1 || !*c.Events[0].Closed {
			t.Errorf("Wrong child write. got: %+v", c)
		}
	})

	t.Run("a Direct conversation closes itself and releases its parent", func(t *testing.T) {
		e := newTestEnv(t)
		direct := testState(testDirectID)
		direct.ParentConversationID = testConvID
		e.expectOwned(direct)
		e.expectNewRequest()
		var w *poppy.Write
		e.expectWrite(&w, nil)

		if _, err := e.h.Close(context.Background(), owner, testDirectID, "x1", "hx"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		p := w.Parent
		if p == nil || p.ConversationID != testConvID || *p.ExpectOpenDirectID != testDirectID || *p.SetOpenDirectID != uuid.Nil ||
			len(p.Events) != 1 || p.Events[0].Type != poppy.EventTypeDirectClosed || p.Events[0].ConversationID != testDirectID.String() {
			t.Errorf("Wrong parent write. got: %+v", p)
		}
		if !*w.Self.SetClosed || w.Self.ConversationID != testDirectID {
			t.Errorf("Wrong self write. got: %+v", w.Self)
		}
	})

	t.Run("a Direct conversation closed together with its parent while writing is accepted", func(t *testing.T) {
		e := newTestEnv(t)
		open := testState(testDirectID)
		open.ParentConversationID = testConvID
		closed := testState(testDirectID)
		closed.ParentConversationID = testConvID
		closed.Closed = true
		e.db.EXPECT().ConversationGet(gomock.Any(), testDirectID).Return(testConversation(testDirectID), nil).AnyTimes()
		gomock.InOrder(
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testDirectID).Return(open, nil),
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testDirectID).Return(closed, nil),
		)
		e.expectNewRequest()
		var first, second *poppy.Write
		gomock.InOrder(
			e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *poppy.Write) error { first = w; return dbhandler.ErrConditionFailed }),
			e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *poppy.Write) error { second = w; return nil }),
		)

		if _, err := e.h.Close(context.Background(), owner, testDirectID, "x1", "hx"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if first.Self == nil || !lockOnly(second.Self) {
			t.Errorf("Wrong match. first: %+v, second: %+v", first, second)
		}
	})

	t.Run("gives up after the state kept changing", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(dbhandler.ErrConditionFailed).Times(maxCloseAttempts)

		_, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx")
		assertVoipbinError(t, err, "POPPY_INTERNAL")
	})

	t.Run("another owner", func(t *testing.T) {
		e := newTestEnv(t)
		st := testState(testConvID)
		st.ClientID = "other"
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(st, nil)
		e.expectNewRequest()

		_, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx")
		assertVoipbinError(t, err, poppy.ReasonConversationNotFound)
	})

	t.Run("a write error is returned", func(t *testing.T) {
		e := newTestEnv(t)
		e.expectOwned(testState(testConvID))
		e.expectNewRequest()
		e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(errors.New("db down"))

		if _, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx"); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})
}

func Test_EventList_readsStateFirst(t *testing.T) {
	e := newTestEnv(t)
	owner := testOwner()

	// the state must be read before the events: a newer state than the events could report the
	// work as done while the answer is missing from the list.
	gomock.InOrder(
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil),
		e.db.EXPECT().PoppyEventList(gomock.Any(), testConvID, int64(0), poppy.EventListSizeDefault+1).Return(nil, nil),
		// a conversation without an account is read again after the events.
		e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil),
	)
	e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()

	if _, err := e.h.EventList(context.Background(), owner, testConvID, "", 0); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_Create_afterCommitFailureIsLogged(t *testing.T) {
	e := newTestEnv(t)
	var w *poppy.Write
	e.expectNewRequest()
	e.expectWrite(&w, nil)
	e.db.EXPECT().ConversationGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("db down"))
	e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{Identity: commonidentity.Identity{CustomerID: testCustomerID}}, nil)
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(2)
	e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

	res, err := e.h.Create(context.Background(), testOwner(), "req1", "hash1", testFlowID, uuid.Nil, "", &poppy.Message{Text: "hi"})
	if err != nil || res == nil || res.ConversationID != w.NewConversation.ID.String() {
		t.Errorf("Wrong match. expect: accepted, got: %v, %v", res, err)
	}
}

func Test_MessageCreate_retriesAfterStateChange(t *testing.T) {
	e := newTestEnv(t)
	owner := testOwner()
	e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(testConversation(testConvID), nil).AnyTimes()
	e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(testState(testConvID), nil).Times(2)
	e.expectNewRequest()
	gomock.InOrder(
		e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(dbhandler.ErrConditionFailed),
		e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(nil),
	)
	e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{}, nil)
	e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any())
	e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).Return(nil)

	if _, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_Close_replayedWritePublishesNothing(t *testing.T) {
	e := newTestEnv(t)
	owner := testOwner()
	st := testState(testConvID)
	st.Handoff = poppy.HandoffPending
	e.expectOwned(st)
	e.expectNewRequest()
	var w *poppy.Write
	e.expectWrite(&w, dbhandler.ErrDuplicateRequest)
	e.db.EXPECT().PoppyRequestGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(&poppy.Request{RequestHash: "hx", ConversationID: testConvID}, nil)

	if _, err := e.h.Close(context.Background(), owner, testConvID, "x1", "hx"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_MessageCreate_responder(t *testing.T) {
	owner := testOwner()
	owned := commonidentity.Owner{OwnerType: commonidentity.OwnerTypeAgent, OwnerID: uuid.FromStringOrNil("77777777-0000-0000-0000-000000000001")}

	tests := []struct {
		name      string
		responder poppy.Responder
		expectRun bool
	}{
		{"a person answers: no flow", poppy.ResponderHuman, false},
		{"the agent answers: the flow runs even if the cached conversation still has an owner", poppy.ResponderAgent, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			st := testState(testConvID)
			st.Responder = tt.responder
			cv := testConversation(testConvID)
			cv.Owner = owned
			e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(st, nil)
			e.db.EXPECT().ConversationGet(gomock.Any(), testConvID).Return(cv, nil)
			e.expectNewRequest()
			var w *poppy.Write
			e.expectWrite(&w, nil)
			e.db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(&message.Message{}, nil)
			e.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), message.EventTypeMessageCreated, gomock.Any())
			if tt.expectRun {
				e.cv.EXPECT().ExecuteFlow(gomock.Any(), gomock.Any(), gomock.Any(), testFlowID, gomock.Any()).DoAndReturn(
					func(_ context.Context, got *conversation.Conversation, _ *message.Message, _ uuid.UUID, _ map[string]string) error {
						if got.OwnerID != uuid.Nil || got.OwnerType != commonidentity.OwnerTypeNone {
							t.Errorf("Wrong owner. got: %+v", got.Owner)
						}
						return nil
					})
			}

			if _, err := e.h.MessageCreate(context.Background(), owner, testConvID, "req2", "h2", testFlowID, &poppy.Message{Text: "x"}); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if w.Self.ExpectResponder == nil || *w.Self.ExpectResponder != tt.responder {
				t.Errorf("Wrong conditions. got: %+v", w.Self)
			}
			if cv.OwnerID != owned.OwnerID {
				t.Errorf("Wrong match. expect: the read conversation unchanged, got: %+v", cv.Owner)
			}
		})
	}
}

func Test_HandoffExpire(t *testing.T) {
	ids := []uuid.UUID{testConvID, testDirectID, uuid.FromStringOrNil("33333333-0000-0000-0000-000000000003"), uuid.FromStringOrNil("33333333-0000-0000-0000-000000000004")}

	// only the expiry that was written is counted
	company := messageDelta(t, "company", "agent")
	defer func() { expectCounted(t, company, 1) }()

	e := newTestEnv(t)
	before := time.Now().UTC().Add(-poppy.HandoffTimeout)
	e.db.EXPECT().PoppyHandoffExpiredList(gomock.Any(), gomock.Any(), poppy.HandoffExpireBatch).DoAndReturn(
		func(_ context.Context, got time.Time, _ int) ([]uuid.UUID, error) {
			if got.Before(before.Add(-time.Second)) || got.After(before.Add(time.Second)) {
				t.Errorf("Wrong cutoff. got: %v", got)
			}
			return ids, nil
		})

	// 1: expired. 2: joined in the meantime (write refused). 3: an error. 4: not pending any more.
	for i, id := range ids {
		st := testState(id)
		st.Handoff = poppy.HandoffPending
		if i == 3 {
			st.Handoff = poppy.HandoffNone
		}
		e.db.EXPECT().PoppyStateGet(gomock.Any(), id).Return(st, nil)
	}
	writes := map[uuid.UUID]*poppy.Write{}
	e.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, w *poppy.Write) error {
		writes[w.Self.ConversationID] = w
		switch w.Self.ConversationID {
		case ids[1]:
			return dbhandler.ErrConditionFailed
		case ids[2]:
			return errors.New("db down")
		}
		return nil
	}).Times(3)
	for _, id := range ids[:3] {
		e.db.EXPECT().ConversationGet(gomock.Any(), id).Return(testConversation(id), nil)
	}
	e.expectHandoffEvent(ids[0], "none", "agent", conversation.HandoffReasonExpired)

	if err := e.h.HandoffExpire(context.Background()); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	s := writes[ids[0]].Self
	if !s.RequireOpen || s.ExpectHandoff == nil || *s.ExpectHandoff != poppy.HandoffPending || s.ExpectResponder == nil || *s.ExpectResponder != poppy.ResponderAgent ||
		s.ExpectHandoffBefore == nil || s.SetHandoff == nil || *s.SetHandoff != poppy.HandoffNone || s.ExpectOpenDirectID != nil || s.Pending != poppy.PendingNone {
		t.Errorf("Wrong write. got: %+v", s)
	}
	ev := s.Events
	if len(ev) != 2 || ev[0].Type != poppy.EventTypeState || ev[0].Handoff != poppy.HandoffNone || ev[1].Type != poppy.EventTypeMessage ||
		ev[1].Message.Role != poppy.RoleCompany || ev[1].Message.Author.Type != poppy.AuthorTypeAgent || ev[1].Message.Text != poppy.HandoffUnavailableText || ev[1].Message.ID == "" {
		t.Errorf("Wrong events. got: %+v", ev)
	}
}

func Test_HandoffExpire_listError(t *testing.T) {
	e := newTestEnv(t)
	e.db.EXPECT().PoppyHandoffExpiredList(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("db down"))

	if err := e.h.HandoffExpire(context.Background()); err == nil {
		t.Errorf("Wrong match. expect: error")
	}
}

func Test_Close_direct(t *testing.T) {
	e := newTestEnv(t)
	owner := testOwner()
	st := testState(testDirectID)
	st.ParentConversationID = testConvID
	st.Handoff = poppy.HandoffPending
	e.expectOwned(st)
	parent := testState(testConvID)
	parent.OpenDirectID = testDirectID
	e.db.EXPECT().PoppyStateGet(gomock.Any(), testConvID).Return(parent, nil).AnyTimes()
	e.expectNewRequest()
	var w *poppy.Write
	e.expectWrite(&w, nil)
	e.expectHandoffEvent(testDirectID, "none", "agent", conversation.HandoffReasonClosed)

	if _, err := e.h.Close(context.Background(), owner, testDirectID, "x1", "hx"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	s := w.Self
	if s.ExpectHandoff == nil || *s.ExpectHandoff != poppy.HandoffPending || s.ExpectResponder == nil || *s.ExpectResponder != poppy.ResponderAgent {
		t.Errorf("Wrong conditions. got: %+v", s)
	}
}
