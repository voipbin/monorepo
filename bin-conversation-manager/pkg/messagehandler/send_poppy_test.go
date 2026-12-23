package messagehandler

import (
	"context"
	stderrors "errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/poppymetrics/metricstest"
)

func newPoppyConversation() *conversation.Conversation {
	cv := newSendTestConversation(conversation.TypePoppy)
	cv.Self = commonaddress.Address{Type: commonaddress.TypePoppy, Target: "22222222-0000-0000-0000-000000000001"}
	cv.Peer = commonaddress.Address{Type: commonaddress.TypePoppy, Target: "user-a"}
	return cv
}

const testPoppyAgentID = "a1111111-0000-0000-0000-000000000001"

func Test_sendPoppy(t *testing.T) {
	agentID := uuid.FromStringOrNil(testPoppyAgentID)
	pending := poppy.HandoffPending
	agent := poppy.ResponderAgent

	tests := []struct {
		name    string
		agentID uuid.UUID
		state   poppy.State

		expectAuthor  string
		expectPending poppy.PendingOp
		expectAssign  bool
		expectConds   bool // the read handoff and responder are conditions
	}{
		{"a message without a person is from an agent", uuid.Nil, poppy.State{Handoff: poppy.HandoffNone, Responder: poppy.ResponderHuman}, poppy.AuthorTypeAgent, poppy.PendingDec, false, false},
		{"a message without a person keeps the request pending", uuid.Nil, poppy.State{Handoff: pending, Responder: agent}, poppy.AuthorTypeAgent, poppy.PendingDec, false, false},
		{"a message of a person is from a human", agentID, poppy.State{Handoff: poppy.HandoffNone, Responder: poppy.ResponderHuman}, poppy.AuthorTypeHuman, poppy.PendingReset, false, true},
		{"a message of a person without a request assigns nobody", agentID, poppy.State{Handoff: poppy.HandoffNone, Responder: agent}, poppy.AuthorTypeHuman, poppy.PendingReset, false, true},
		{"a message of a person joins the pending request", agentID, poppy.State{Handoff: pending, Responder: agent}, poppy.AuthorTypeHuman, poppy.PendingReset, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newSendErrorHandler(mc)
			cv := newPoppyConversation()
			st := tt.state
			counted := metricstest.Delta(t, "conversation_manager_poppy_message_total", map[string]string{"role": "company", "author": tt.expectAuthor})
			defer func() {
				if got := counted(); got != 1 {
					t.Errorf("Wrong match. metric: %v", got)
				}
			}()

			m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&st, nil)
			m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
			var w *poppy.Write
			m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got *poppy.Write) error { w = got; return nil })
			m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(&message.Message{Text: "answer"}, nil)
			m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), message.EventTypeMessageCreated, gomock.Any())
			if tt.expectAssign {
				m.db.EXPECT().ConversationGet(gomock.Any(), cv.ID).Return(cv, nil)
				m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), conversation.EventTypeConversationUpdated, cv)
				m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), conversation.EventTypeConversationHandoffUpdated,
					conversation.NewHandoffEvent(cv, "none", "human", conversation.HandoffReasonAssigned))
			}

			res, err := h.sendPoppy(context.Background(), cv, "answer", tt.agentID)
			if err != nil || res.Text != "answer" {
				t.Fatalf("Wrong match. got: %v, %v", res, err)
			}

			events := w.Self.Events
			if tt.expectAssign {
				if len(events) != 2 || events[0].Type != poppy.EventTypeState || events[0].Handoff != poppy.HandoffNone || events[0].Responder != poppy.ResponderHuman {
					t.Fatalf("Wrong events. got: %+v", events)
				}
				if w.Self.SetResponder == nil || *w.Self.SetResponder != poppy.ResponderHuman || w.Self.SetHandoff == nil || *w.Self.SetHandoff != poppy.HandoffNone ||
					w.ConversationUpdate == nil || w.ConversationUpdate.Fields[conversation.FieldOwnerID] != tt.agentID ||
					w.ConversationUpdate.Fields[conversation.FieldOwnerType] != commonidentity.OwnerTypeAgent {
					t.Errorf("Wrong assignment. got: %+v, %+v", w.Self, w.ConversationUpdate)
				}
				events = events[1:]
			} else if w.ConversationUpdate != nil || w.Self.SetResponder != nil || w.Self.SetHandoff != nil {
				t.Errorf("Wrong match. expect: no assignment, got: %+v", w.Self)
			}

			if len(events) != 1 || events[0].Type != poppy.EventTypeMessage || events[0].Message.Role != poppy.RoleCompany ||
				events[0].Message.Text != "answer" || events[0].Message.Author == nil || events[0].Message.Author.Type != tt.expectAuthor ||
				events[0].Message.ID != "msg_c4d2e5f3123411f0dddddddddddddddd" {
				t.Errorf("Wrong event. got: %+v", events)
			}
			if !w.Self.RequireOpen || w.Self.Pending != tt.expectPending {
				t.Errorf("Wrong write. got: %+v", w.Self)
			}
			hasConds := w.Self.ExpectHandoff != nil && w.Self.ExpectResponder != nil
			if hasConds != tt.expectConds || (hasConds && (*w.Self.ExpectHandoff != tt.state.Handoff || *w.Self.ExpectResponder != tt.state.Responder)) {
				t.Errorf("Wrong conditions. got: %+v", w.Self)
			}
			if w.Message.Direction != message.DirectionOutgoing || w.Message.ReferenceType != message.ReferenceTypePoppy || w.Message.ID != testSendMessageID || w.Message.Status != message.StatusDone ||
				w.Message.Text != "answer" || w.Message.ConversationID != cv.ID {
				t.Errorf("Wrong message row. got: %+v", w.Message)
			}
		})
	}

	t.Run("a request made while the person answers is joined", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newSendErrorHandler(mc)
		cv := newPoppyConversation()

		m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
		gomock.InOrder(
			m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{Handoff: poppy.HandoffNone, Responder: agent}, nil),
			m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(dbhandler.ErrConditionFailed),
			m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{Handoff: pending, Responder: agent}, nil),
			m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got *poppy.Write) error {
				if got.ConversationUpdate == nil {
					t.Errorf("Wrong match. expect: assignment, got: %+v", got.Self)
				}
				return nil
			}),
		)
		m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(&message.Message{}, nil)
		m.db.EXPECT().ConversationGet(gomock.Any(), cv.ID).Return(cv, nil)
		m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(3)

		if _, err := h.sendPoppy(context.Background(), cv, "answer", agentID); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("Send dispatches a poppy conversation to sendPoppy without a person", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newSendErrorHandler(mc)
		cv := newPoppyConversation()

		m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{Responder: agent}, nil)
		m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
		m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got *poppy.Write) error {
			if got.Self.Events[0].Message.Author.Type != poppy.AuthorTypeAgent {
				t.Errorf("Wrong author. got: %+v", got.Self.Events[0].Message.Author)
			}
			return nil
		})
		m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(&message.Message{Text: "answer"}, nil)
		m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), message.EventTypeMessageCreated, gomock.Any())

		res, err := h.Send(context.Background(), cv, "answer", nil)
		if err != nil || res.Text != "answer" {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("SendByAgent dispatches a poppy conversation with the person", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newSendErrorHandler(mc)
		cv := newPoppyConversation()

		m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{Responder: poppy.ResponderHuman}, nil)
		m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
		m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got *poppy.Write) error {
			if got.Self.Events[0].Message.Author.Type != poppy.AuthorTypeHuman {
				t.Errorf("Wrong author. got: %+v", got.Self.Events[0].Message.Author)
			}
			return nil
		})
		m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(&message.Message{}, nil)
		m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), message.EventTypeMessageCreated, gomock.Any())

		if _, err := h.SendByAgent(context.Background(), cv, "answer", nil, agentID); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	})

	errorTests := []struct {
		name   string
		text   string
		reads  []*poppy.State
		errGet error
		write  error
		reason string
	}{
		{"empty text", "", nil, nil, nil, poppy.ReasonTextRequired},
		{"closed conversation", "answer", []*poppy.State{{Closed: true}}, nil, nil, poppy.ReasonConversationClosed},
		{"closed while writing", "answer", []*poppy.State{{}, {Closed: true}}, nil, dbhandler.ErrConditionFailed, poppy.ReasonConversationClosed},
		{"no state", "answer", nil, dbhandler.ErrNotFound, nil, poppy.ReasonConversationNotFound},
		{"the state keeps changing", "answer", []*poppy.State{{}, {}, {}}, nil, dbhandler.ErrConditionFailed, "POPPY_INTERNAL"},
	}
	for _, tt := range errorTests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newSendErrorHandler(mc)
			cv := newPoppyConversation()

			if tt.text != "" {
				m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
			}
			if tt.errGet != nil {
				m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(nil, tt.errGet)
			}
			var prev *gomock.Call
			for _, st := range tt.reads {
				c := m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(st, nil)
				if prev != nil {
					c.After(prev)
				}
				prev = c
				if !st.Closed {
					m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(tt.write)
				}
			}

			_, err := h.sendPoppy(context.Background(), cv, tt.text, uuid.Nil)
			var ve *cerrors.VoipbinError
			if !stderrors.As(err, &ve) || ve.Reason != tt.reason {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.reason, err)
			}
		})
	}

	t.Run("a write error is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newSendErrorHandler(mc)
		cv := newPoppyConversation()

		m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{}, nil)
		m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
		m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(stderrors.New("db down"))

		if _, err := h.sendPoppy(context.Background(), cv, "answer", uuid.Nil); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})
}
