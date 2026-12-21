package messagehandler

import (
	"context"
	stderrors "errors"
	"testing"

	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

func newPoppyConversation() *conversation.Conversation {
	cv := newSendTestConversation(conversation.TypePoppy)
	cv.Self = commonaddress.Address{Type: commonaddress.TypePoppy, Target: "22222222-0000-0000-0000-000000000001"}
	cv.Peer = commonaddress.Address{Type: commonaddress.TypePoppy, Target: "user-a"}
	return cv
}

func Test_sendPoppy(t *testing.T) {
	t.Run("the company message is recorded as an event of the conversation", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newSendErrorHandler(mc)
		cv := newPoppyConversation()

		m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{ConversationID: cv.ID, Responder: poppy.ResponderHuman}, nil)
		m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
		var w *poppy.Write
		m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got *poppy.Write) error { w = got; return nil })
		m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(&message.Message{Text: "answer"}, nil)
		m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), message.EventTypeMessageCreated, gomock.Any())

		res, err := h.sendPoppy(context.Background(), cv, "answer")
		if err != nil || res.Text != "answer" {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}

		ev := w.Self.Events
		if !w.Self.RequireOpen || w.Self.Pending != poppy.PendingDec || len(ev) != 1 ||
			ev[0].Type != poppy.EventTypeMessage || ev[0].Message.Role != poppy.RoleCompany ||
			ev[0].Message.Text != "answer" || ev[0].Message.Author == nil || ev[0].Message.Author.Type != poppy.AuthorTypeHuman || ev[0].Message.ID != "msg_c4d2e5f3123411f0dddddddddddddddd" {
			t.Errorf("Wrong write. got: %+v", w.Self)
		}
		if w.Message.Direction != message.DirectionOutgoing || w.Message.ReferenceType != message.ReferenceTypePoppy || w.Message.ID != testSendMessageID || w.Message.Status != message.StatusDone ||
			w.Message.Text != "answer" || w.Message.ConversationID != cv.ID {
			t.Errorf("Wrong message row. got: %+v", w.Message)
		}
	})

	t.Run("Send dispatches a poppy conversation to sendPoppy", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, m := newSendErrorHandler(mc)
		cv := newPoppyConversation()

		m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(&poppy.State{ConversationID: cv.ID, Responder: poppy.ResponderAgent}, nil)
		m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
		m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(nil)
		m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(&message.Message{Text: "answer"}, nil)
		m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), message.EventTypeMessageCreated, gomock.Any())

		res, err := h.Send(context.Background(), cv, "answer", nil)
		if err != nil || res.Text != "answer" {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
	})

	tests := []struct {
		name   string
		state  func() (*poppy.State, error)
		write  error
		reason string
	}{
		{"closed conversation", func() (*poppy.State, error) { return &poppy.State{Closed: true}, nil }, nil, poppy.ReasonConversationClosed},
		{"closed while writing", func() (*poppy.State, error) { return &poppy.State{}, nil }, dbhandler.ErrConditionFailed, poppy.ReasonConversationClosed},
		{"no state", func() (*poppy.State, error) { return nil, dbhandler.ErrNotFound }, nil, poppy.ReasonConversationNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, m := newSendErrorHandler(mc)
			cv := newPoppyConversation()

			st, errState := tt.state()
			m.db.EXPECT().PoppyStateGet(gomock.Any(), cv.ID).Return(st, errState)
			if errState == nil && !st.Closed {
				m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
				m.db.EXPECT().PoppyWrite(gomock.Any(), gomock.Any()).Return(tt.write)
			}

			_, err := h.sendPoppy(context.Background(), cv, "answer")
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

		if _, err := h.sendPoppy(context.Background(), cv, "answer"); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})
}
