package messagehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"

	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"
)

const testKakaoUserKey = "UserKey_aB-9"

func newKakaoTalkSendHandler(mc *gomock.Controller) (*messageHandler, *sendMocks, *kakaotalkhandler.MockKakaoTalkHandler) {
	h, m := newSendErrorHandler(mc)
	kt := kakaotalkhandler.NewMockKakaoTalkHandler(mc)
	h.kakaotalkHandler = kt

	return h, m, kt
}

func newKakaoTalkConversation() *conversation.Conversation {
	cv := newSendTestConversation(conversation.TypeKakaoTalk)
	cv.Self = commonaddress.Address{Type: commonaddress.TypeKakaoTalk, Target: testSendAccountID.String(), TargetName: "Me"}
	cv.Peer = commonaddress.Address{Type: commonaddress.TypeKakaoTalk, Target: testKakaoUserKey}

	return cv
}

const (
	testKakaoToken     = "SENTINEL-token-0123456789"
	testKakaoSecret    = "SENTINEL-secret-0123456789"
	testKakaoSenderKey = "SENTINEL-senderkey-0123456789"
)

func newKakaoTalkAccount() *account.Account {
	return &account.Account{
		Identity:     commonidentity.Identity{ID: testSendAccountID, CustomerID: testSendCustomerID},
		Type:         account.TypeKakaoTalk,
		Token:        testKakaoToken,
		Secret:       testKakaoSecret,
		ProviderData: []byte(`{"sender_key":"` + testKakaoSenderKey + `"}`),
	}
}

func sessionFilter() map[message.Field]any {
	return map[message.Field]any{
		message.FieldConversationID: testSendConvID,
		message.FieldDirection:      message.DirectionIncoming,
		message.FieldDeleted:        false,
	}
}

func assertKakaoTalkError(t *testing.T, err error, status cerrors.Status, reason string) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		t.Fatalf("Expected a typed error, got: %v", err)
	}
	if ve.Status != status || ve.Reason != reason {
		t.Errorf("Wrong error. status: %s, reason: %s", ve.Status, ve.Reason)
	}
	if ve.Domain != string(commonoutline.ServiceNameConversationManager) {
		t.Errorf("Wrong domain. domain: %s", ve.Domain)
	}
}

// expectSessionOpen sets up the session lookup with an incoming message of the given age.
func expectSessionOpen(m *sendMocks, now time.Time, age time.Duration) {
	last := now.Add(-age)
	m.db.EXPECT().MessageList(gomock.Any(), "", uint64(1), sessionFilter()).Return([]*message.Message{{TMCreate: &last}}, nil)
	m.util.EXPECT().TimeNow().Return(&now)
}

func Test_sendKakaoTalk_success(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, m, kt := newKakaoTalkSendHandler(mc)
	cv := newKakaoTalkConversation()
	ac := newKakaoTalkAccount()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
	kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
	expectSessionOpen(m, now, time.Hour)
	m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
	m.db.EXPECT().MessageCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, msg *message.Message) error {
		if msg.ID != testSendMessageID || msg.Status != message.StatusProgressing || msg.ReferenceType != message.ReferenceTypeKakaoTalk ||
			msg.Direction != message.DirectionOutgoing || msg.Text != "hello" || msg.Source != cv.Self || msg.Destination != cv.Peer {
			t.Errorf("Wrong created message. got: %+v", msg)
		}
		return nil
	})
	created := newSendTestMessage()
	m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(created, nil)
	m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testSendCustomerID, message.EventTypeMessageCreated, created)

	// the dealer call carries the id of the stored message as the reference.
	kt.EXPECT().Send(gomock.Any(), ac, testKakaoUserKey, "hello", testSendMessageID.String()).Return("MSGKEY1", nil)

	m.db.EXPECT().MessageUpdate(gomock.Any(), testSendMessageID, map[message.Field]any{
		message.FieldTransactionID: "MSGKEY1",
		message.FieldStatus:        message.StatusDone,
	}).Return(nil)
	done := newSendTestMessage()
	done.Status = message.StatusDone
	done.TransactionID = "MSGKEY1"
	m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(done, nil)
	m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testSendCustomerID, message.EventTypeMessageUpdated, done)

	hook := logtest.Capture(t)
	res, err := h.Send(context.Background(), cv, "hello", nil)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	// the credentials of the account never reach a log line. The dispatcher debug logs of the text and the
	// peer are not part of this check.
	logtest.AssertNoLeak(t, hook, testKakaoToken, testKakaoSecret, testKakaoSenderKey)
	if res != done {
		t.Errorf("Wrong result. got: %+v", res)
	}
}

func Test_sendKakaoTalk_checksBeforeCreate(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tooOld := now.Add(-kakaotalkSessionDuration)

	tests := []struct {
		name string

		text  string
		cvMod func(cv *conversation.Conversation)
		setup func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler)

		expectStatus cerrors.Status
		expectReason string
		expectPlain  bool
	}{
		{
			name: "empty text", text: "",
			setup:        func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {},
			expectStatus: cerrors.StatusInvalidArgument, expectReason: kakaotalkhandler.ReasonTextInvalid,
		},
		{
			name: "text of 1001 characters", text: strings.Repeat("a", 1001),
			setup:        func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {},
			expectStatus: cerrors.StatusInvalidArgument, expectReason: kakaotalkhandler.ReasonTextInvalid,
		},
		{
			name: "text of 1001 multibyte characters", text: strings.Repeat("가", 1001),
			setup:        func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {},
			expectStatus: cerrors.StatusInvalidArgument, expectReason: kakaotalkhandler.ReasonTextInvalid,
		},
		{
			name: "no account id", text: "hello",
			cvMod:        func(cv *conversation.Conversation) { cv.AccountID = uuid.Nil },
			setup:        func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonAccountMissing,
		},
		{
			name: "account not found", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(nil, cerrors.NotFound(commonoutline.ServiceNameConversationManager, "CONVERSATION_ACCOUNT_NOT_FOUND", "x"))
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonAccountInvalid,
		},
		{
			name: "account lookup fails", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(nil, fmt.Errorf("db down"))
			},
			expectPlain: true,
		},
		{
			name: "deleted account", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				ts := now
				ac.TMDelete = &ts
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonAccountInvalid,
		},
		{
			name: "account of another type", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				ac.Type = account.TypeLine
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonAccountInvalid,
		},
		{
			name: "account fails the validation", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
				kt.EXPECT().Setup(gomock.Any(), ac).Return(fmt.Errorf("empty token"))
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonAccountInvalid,
		},
		{
			name: "no incoming message", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
				kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
				m.db.EXPECT().MessageList(gomock.Any(), "", uint64(1), sessionFilter()).Return([]*message.Message{}, nil)
				m.util.EXPECT().TimeNow().Return(&now)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonSessionNotOpen,
		},
		{
			name: "incoming message without a time", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
				kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
				m.db.EXPECT().MessageList(gomock.Any(), "", uint64(1), sessionFilter()).Return([]*message.Message{{}}, nil)
				m.util.EXPECT().TimeNow().Return(&now)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonSessionNotOpen,
		},
		{
			name: "last incoming message exactly 30 days old", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
				kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
				m.db.EXPECT().MessageList(gomock.Any(), "", uint64(1), sessionFilter()).Return([]*message.Message{{TMCreate: &tooOld}}, nil)
				m.util.EXPECT().TimeNow().Return(&now)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: kakaotalkhandler.ReasonSessionNotOpen,
		},
		{
			name: "session lookup fails", text: "hello",
			setup: func(m *sendMocks, kt *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := newKakaoTalkAccount()
				m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
				kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
				m.db.EXPECT().MessageList(gomock.Any(), "", uint64(1), sessionFilter()).Return(nil, fmt.Errorf("db down"))
			},
			expectPlain: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// no expectation for MessageCreate, Send or any event: a call to them fails the test.
			h, m, kt := newKakaoTalkSendHandler(mc)
			cv := newKakaoTalkConversation()
			if tt.cvMod != nil {
				tt.cvMod(cv)
			}
			tt.setup(m, kt)

			res, err := h.Send(context.Background(), cv, tt.text, nil)
			if res != nil || err == nil {
				t.Fatalf("Expected an error and no result, got: %v, %v", res, err)
			}
			if tt.expectPlain {
				var ve *cerrors.VoipbinError
				if stderrors.As(err, &ve) {
					t.Errorf("A lookup failure must not become a typed rejection. err: %v", err)
				}
				return
			}
			assertKakaoTalkError(t, err, tt.expectStatus, tt.expectReason)
		})
	}
}

func Test_sendKakaoTalk_boundaries(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		text string
		age  time.Duration
	}{
		{"1000 characters", strings.Repeat("a", 1000), time.Hour},
		{"1000 multibyte characters", strings.Repeat("가", 1000), time.Hour},
		{"one second inside the session", "hello", kakaotalkSessionDuration - time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m, kt := newKakaoTalkSendHandler(mc)
			cv := newKakaoTalkConversation()
			ac := newKakaoTalkAccount()

			m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
			kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
			expectSessionOpen(m, now, tt.age)
			m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
			expectCreateOK(m, testSendMessageID)
			kt.EXPECT().Send(gomock.Any(), ac, testKakaoUserKey, tt.text, testSendMessageID.String()).Return("K", nil)
			m.db.EXPECT().MessageUpdate(gomock.Any(), testSendMessageID, gomock.Any()).Return(nil)
			done := newSendTestMessage()
			m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(done, nil)
			m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testSendCustomerID, message.EventTypeMessageUpdated, done)

			if _, err := h.Send(context.Background(), cv, tt.text, nil); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_sendKakaoTalk_dealerFailure(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	sendErr := cerrors.FailedPrecondition(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonSendRejected, "rejected")

	tests := []struct {
		name         string
		updateStatus error
	}{
		{"status update works", nil},
		{"status update fails and the dealer error still returns", fmt.Errorf("db down")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m, kt := newKakaoTalkSendHandler(mc)
			cv := newKakaoTalkConversation()
			ac := newKakaoTalkAccount()

			m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
			kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
			expectSessionOpen(m, now, time.Hour)
			m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
			expectCreateOK(m, testSendMessageID)
			kt.EXPECT().Send(gomock.Any(), ac, testKakaoUserKey, "hello", testSendMessageID.String()).Return("", sendErr)

			m.db.EXPECT().MessageUpdate(gomock.Any(), testSendMessageID, failedStatus()).Return(tt.updateStatus)
			if tt.updateStatus == nil {
				failed := newSendTestMessage()
				m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(failed, nil)
				m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testSendCustomerID, message.EventTypeMessageUpdated, failed)
			}

			hook := logtest.Capture(t)
			res, err := h.Send(context.Background(), cv, "hello", nil)
			if res != nil {
				t.Errorf("No result is expected. got: %+v", res)
			}
			assertKakaoTalkError(t, err, cerrors.StatusFailedPrecondition, kakaotalkhandler.ReasonSendRejected)
			logtest.AssertNoLeak(t, hook, testKakaoToken, testKakaoSecret, testKakaoSenderKey)
		})
	}
}

// After the dealer accepted the message a failure of the bookkeeping must not become an error,
// because the caller would retry and send the message twice.
func Test_sendKakaoTalk_bookkeepingFailureAfterAccepted(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name  string
		setup func(m *sendMocks)
	}{
		{"the write fails", func(m *sendMocks) {
			m.db.EXPECT().MessageUpdate(gomock.Any(), testSendMessageID, gomock.Any()).Return(fmt.Errorf("db down"))
		}},
		{"the read back fails", func(m *sendMocks) {
			m.db.EXPECT().MessageUpdate(gomock.Any(), testSendMessageID, gomock.Any()).Return(nil)
			m.db.EXPECT().MessageGet(gomock.Any(), testSendMessageID).Return(nil, fmt.Errorf("db down"))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m, kt := newKakaoTalkSendHandler(mc)
			cv := newKakaoTalkConversation()
			ac := newKakaoTalkAccount()

			m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
			kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
			expectSessionOpen(m, now, time.Hour)
			m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
			expectCreateOK(m, testSendMessageID)
			kt.EXPECT().Send(gomock.Any(), ac, testKakaoUserKey, "hello", testSendMessageID.String()).Return("MSGKEY1", nil)
			tt.setup(m)

			res, err := h.Send(context.Background(), cv, "hello", nil)
			if err != nil {
				t.Fatalf("The accepted message must not return an error, got: %v", err)
			}
			if res.Status != message.StatusDone || res.TransactionID != "MSGKEY1" {
				t.Errorf("Wrong result. status: %s, transaction_id: %s", res.Status, res.TransactionID)
			}
		})
	}
}

func Test_sendKakaoTalk_createFails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, m, kt := newKakaoTalkSendHandler(mc)
	cv := newKakaoTalkConversation()
	ac := newKakaoTalkAccount()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	m.account.EXPECT().Get(gomock.Any(), testSendAccountID).Return(ac, nil)
	kt.EXPECT().Setup(gomock.Any(), ac).Return(nil)
	expectSessionOpen(m, now, time.Hour)
	m.util.EXPECT().UUIDCreate().Return(testSendMessageID)
	m.db.EXPECT().MessageCreate(gomock.Any(), gomock.Any()).Return(fmt.Errorf("insert failed"))

	// the dealer is not called when the message could not be stored.
	res, err := h.Send(context.Background(), cv, "hello", nil)
	if err == nil || res != nil {
		t.Errorf("Expected an error and no result, got: %v, %v", res, err)
	}
}
