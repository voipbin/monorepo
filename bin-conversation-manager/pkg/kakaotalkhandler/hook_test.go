package kakaotalkhandler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
)

var (
	testConversationID = uuid.FromStringOrNil("33333333-0000-4000-8000-000000000003")
	testMessageID      = uuid.FromStringOrNil("44444444-0000-4000-8000-000000000004")
)

func payloadJSON(msgKey, userKey, senderKey, msgType, extra string) []byte {
	return []byte(fmt.Sprintf(`{"msgKey":%q,"userKey":%q,"senderKey":%q,"serviceType":"CSTALK","msgType":%q,"requestType":"message",%s}`,
		msgKey, userKey, senderKey, msgType, extra))
}

func textPayload() []byte {
	return payloadJSON(testMsgKey, testUserKey, testSenderKey, "TEXT", `"contents":[{"comment":"hello"}]`)
}

func testConversation(accountID uuid.UUID) conversation.Conversation {
	return conversation.Conversation{
		Identity:  commonidentity.Identity{ID: testConversationID, CustomerID: testCustomerID},
		AccountID: accountID,
		Type:      conversation.TypeKakaoTalk,
		DialogID:  testUserKey,
		Self:      commonaddress.Address{Type: commonaddress.TypeKakaoTalk, Target: testAccountID.String(), TargetName: "Me"},
		Peer:      commonaddress.Address{Type: commonaddress.TypeKakaoTalk, Target: testUserKey},
	}
}

func expectDuplicateList(mockReq *requesthandler.MockRequestHandler, res []message.Message, err error) {
	mockReq.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(listSize), map[message.Field]any{
		message.FieldCustomerID:    testCustomerID,
		message.FieldDirection:     message.DirectionIncoming,
		message.FieldTransactionID: testMsgKey,
		message.FieldDeleted:       false,
	}).Return(res, err)
}

func expectConversationList(mockReq *requesthandler.MockRequestHandler, res []conversation.Conversation, err error) {
	mockReq.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(listSize), map[conversation.Field]any{
		conversation.FieldCustomerID: testCustomerID,
		conversation.FieldType:       conversation.TypeKakaoTalk,
		conversation.FieldDialogID:   testUserKey,
		conversation.FieldDeleted:    false,
	}).Return(res, err)
}

func expectMessageCreate(mockReq *requesthandler.MockRequestHandler, err error) {
	cv := testConversation(testAccountID)
	mockReq.EXPECT().ConversationV1MessageCreate(
		gomock.Any(), uuid.Nil, testCustomerID, testConversationID,
		message.DirectionIncoming, message.StatusDone, message.ReferenceTypeKakaoTalk,
		uuid.Nil, testMsgKey, "hello", []media.Media{}, cv.Peer, cv.Self,
	).Return(&message.Message{Identity: commonidentity.Identity{ID: testMessageID, CustomerID: testCustomerID}, TransactionID: testMsgKey}, err)
}

func Test_Hook_success_newConversation(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	locker := newFakeLocker()
	h := newTestHandler(t, nil, mockReq, locker)

	expectDuplicateList(mockReq, nil, nil)
	expectConversationList(mockReq, nil, nil)
	cv := testConversation(uuid.Nil)
	mockReq.EXPECT().ConversationV1ConversationCreate(
		gomock.Any(), testCustomerID, "KakaoTalk · "+testUserKey, "KakaoTalk conversation",
		conversation.TypeKakaoTalk, testUserKey, testConversation(testAccountID).Self, testConversation(testAccountID).Peer,
	).Return(&cv, nil)
	updated := testConversation(testAccountID)
	mockReq.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), testConversationID, map[conversation.Field]any{
		conversation.FieldAccountID: testAccountID,
	}).Return(&updated, nil)
	expectMessageCreate(mockReq, nil)

	res, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(res) != 1 || res[0].Conversation.ID != testConversationID || res[0].Message.ID != testMessageID {
		t.Fatalf("Wrong result. got: %+v", res)
	}
	if locker.heldCount() != 0 {
		t.Errorf("The lock must be released.")
	}
}

func Test_Hook_success_existingConversation(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := newTestHandler(t, nil, mockReq, newFakeLocker())

	expectDuplicateList(mockReq, nil, nil)
	// a row that differs only in case (the database compares case-insensitively) is not the conversation.
	other := testConversation(testAccountID)
	other.ID = uuid.FromStringOrNil("99999999-0000-4000-8000-000000000009")
	other.DialogID = strings.ToLower(testUserKey)
	// a row of another account is not the conversation either.
	otherAccount := testConversation(uuid.FromStringOrNil("88888888-0000-4000-8000-000000000008"))
	otherAccount.ID = uuid.FromStringOrNil("99999999-0000-4000-8000-00000000000a")
	right := testConversation(testAccountID)
	expectConversationList(mockReq, []conversation.Conversation{other, otherAccount, right}, nil)
	expectMessageCreate(mockReq, nil)

	res, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	if err != nil || len(res) != 1 || res[0].Conversation.ID != testConversationID {
		t.Fatalf("Wrong result. res: %+v, err: %v", res, err)
	}
}

func Test_Hook_adoptOrphanConversation(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := newTestHandler(t, nil, mockReq, newFakeLocker())

	expectDuplicateList(mockReq, nil, nil)
	orphan := testConversation(uuid.Nil)
	expectConversationList(mockReq, []conversation.Conversation{orphan}, nil)
	updated := testConversation(testAccountID)
	mockReq.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), testConversationID, map[conversation.Field]any{
		conversation.FieldAccountID: testAccountID,
	}).Return(&updated, nil)
	expectMessageCreate(mockReq, nil)

	res, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	if err != nil || len(res) != 1 {
		t.Fatalf("Wrong result. res: %+v, err: %v", res, err)
	}
}

func Test_Hook_adoptFails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	locker := newFakeLocker()
	h := newTestHandler(t, nil, mockReq, locker)

	expectDuplicateList(mockReq, nil, nil)
	expectConversationList(mockReq, []conversation.Conversation{testConversation(uuid.Nil)}, nil)
	mockReq.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), testConversationID, gomock.Any()).Return(nil, errors.New("rpc timeout"))

	_, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	assertHookError(t, err, cerrors.StatusUnavailable, ReasonWebhookFailed)
	if locker.heldCount() != 0 {
		t.Errorf("The lock must be released after an error.")
	}
}

func Test_Hook_duplicate(t *testing.T) {
	tests := []struct {
		name      string
		existing  []message.Message
		expectNew bool
	}{
		{"same key", []message.Message{{TransactionID: testMsgKey}}, false},
		{"key differing only in case", []message.Message{{TransactionID: strings.ToLower(testMsgKey)}}, true},
		{"none", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			locker := newFakeLocker()
			h := newTestHandler(t, nil, mockReq, locker)

			expectDuplicateList(mockReq, tt.existing, nil)
			if tt.expectNew {
				expectConversationList(mockReq, []conversation.Conversation{testConversation(testAccountID)}, nil)
				expectMessageCreate(mockReq, nil)
			}

			res, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if tt.expectNew != (len(res) == 1) {
				t.Errorf("Wrong result. expectNew: %v, got: %+v", tt.expectNew, res)
			}
			if locker.heldCount() != 0 {
				t.Errorf("The lock must be released.")
			}
		})
	}
}

func assertHookError(t *testing.T, err error, status cerrors.Status, reason string) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("Expected a typed error, got: %v", err)
	}
	if ve.Status != status || ve.Reason != reason {
		t.Errorf("Wrong error. status: %s, reason: %s", ve.Status, ve.Reason)
	}
}

// Every authentication failure is rejected before anything is stored: the request handler mock has
// no expectation, so any call to it fails the test.
func Test_Hook_authFailures(t *testing.T) {
	tests := []struct {
		name string

		secret string
		event  string
		data   []byte
		mutate func(ac *testAccountPtr)
	}{
		{name: "wrong secret", secret: "Wrong_secret_0123456789", event: "message", data: textPayload()},
		{name: "empty secret", secret: "", event: "message", data: textPayload()},
		{name: "wrong secret on another event", secret: "Wrong_secret_0123456789", event: "reference", data: []byte(`{}`)},
		{name: "wrong secret on an unknown event", secret: "x", event: "other", data: nil},
		{name: "wrong sender key", secret: testSecret, event: "message", data: payloadJSON(testMsgKey, testUserKey, "other-sender-key", "TEXT", `"contents":[{"comment":"hello"}]`)},
		{name: "missing sender key in payload", secret: testSecret, event: "message", data: payloadJSON(testMsgKey, testUserKey, "", "TEXT", `"contents":[{"comment":"hello"}]`)},
		{name: "stored secret weak", secret: strings.Repeat("a", 32), event: "message", data: textPayload(), mutate: func(a *testAccountPtr) { a.ac.Secret = strings.Repeat("a", 32) }},
		{name: "stored secret empty and path secret empty", secret: "", event: "message", data: textPayload(), mutate: func(a *testAccountPtr) { a.ac.Secret = "" }},
		{name: "stored sender key empty", secret: testSecret, event: "message", data: payloadJSON(testMsgKey, testUserKey, "", "TEXT", `"contents":[{"comment":"hello"}]`), mutate: func(a *testAccountPtr) { a.ac.ProviderData = []byte(`{"sender_key":""}`) }},
		{name: "stored provider data broken", secret: testSecret, event: "message", data: textPayload(), mutate: func(a *testAccountPtr) { a.ac.ProviderData = []byte(`xx`) }},
		{name: "deleted account", secret: testSecret, event: "message", data: textPayload(), mutate: func(a *testAccountPtr) {
			now := time.Now()
			a.ac.TMDelete = &now
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			locker := newFakeLocker()
			h := newTestHandler(t, nil, mockReq, locker)

			a := &testAccountPtr{ac: testAccount()}
			if tt.mutate != nil {
				tt.mutate(a)
			}

			res, err := h.Hook(context.Background(), a.ac, tt.secret, tt.event, tt.data)
			assertHookError(t, err, cerrors.StatusUnauthenticated, ReasonWebhookUnauthenticated)
			if res != nil {
				t.Errorf("Nothing must be returned. got: %+v", res)
			}
			if locker.tryCount != 0 {
				t.Errorf("The lock must not be taken before the checks pass.")
			}
		})
	}
}

type testAccountPtr struct {
	ac *account.Account
}

func Test_Hook_ignored(t *testing.T) {
	tests := []struct {
		name  string
		event string
		data  []byte
	}{
		{"reference event", "reference", []byte(`{"anything":true}`)},
		{"expired session event", "expired_session", nil},
		{"seen info event", "seen_info", []byte(`not json`)},
		{"image message", "message", payloadJSON(testMsgKey, testUserKey, testSenderKey, "IMAGE", `"contents":[{"url":"https://example.com/a.png"}]`)},
		{"empty text", "message", payloadJSON(testMsgKey, testUserKey, testSenderKey, "TEXT", `"contents":[{"comment":""}]`)},
		{"no text at all", "message", payloadJSON(testMsgKey, testUserKey, testSenderKey, "TEXT", `"extra":"x"`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			locker := newFakeLocker()
			h := newTestHandler(t, nil, mockReq, locker)

			res, err := h.Hook(context.Background(), testAccount(), testSecret, tt.event, tt.data)
			if err != nil || res != nil {
				t.Errorf("Wrong result. res: %+v, err: %v", res, err)
			}
			if locker.tryCount != 0 {
				t.Errorf("Nothing is stored, so the lock must not be taken.")
			}
		})
	}
}

func Test_Hook_payloadErrors(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"not json", []byte(`not json`)},
		{"empty msg key", payloadJSON("", testUserKey, testSenderKey, "TEXT", `"contents":[{"comment":"hello"}]`)},
		{"empty user key", payloadJSON(testMsgKey, "", testSenderKey, "TEXT", `"contents":[{"comment":"hello"}]`)},
		{"user key over 64", payloadJSON(testMsgKey, strings.Repeat("u", 65), testSenderKey, "TEXT", `"contents":[{"comment":"hello"}]`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := newTestHandler(t, nil, mockReq, newFakeLocker())

			_, err := h.Hook(context.Background(), testAccount(), testSecret, "message", tt.data)
			assertHookError(t, err, cerrors.StatusUnavailable, ReasonWebhookFailed)
		})
	}
}

func Test_Hook_text(t *testing.T) {
	tests := []struct {
		name   string
		extra  string
		expect string
	}{
		{"one content", `"contents":[{"comment":"hello"}]`, "hello"},
		{"joined contents", `"contents":[{"comment":"line 1"},{"comment":"line 2"}]`, "line 1\nline 2"},
		{"deprecated content", `"content":"old style"`, "old style"},
		{"contents win over content", `"content":"old style","contents":[{"comment":"new"}]`, "new"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := newTestHandler(t, nil, mockReq, newFakeLocker())

			expectDuplicateList(mockReq, nil, nil)
			expectConversationList(mockReq, []conversation.Conversation{testConversation(testAccountID)}, nil)
			cv := testConversation(testAccountID)
			mockReq.EXPECT().ConversationV1MessageCreate(
				gomock.Any(), uuid.Nil, testCustomerID, testConversationID,
				message.DirectionIncoming, message.StatusDone, message.ReferenceTypeKakaoTalk,
				uuid.Nil, testMsgKey, tt.expect, []media.Media{}, cv.Peer, cv.Self,
			).Return(&message.Message{Identity: commonidentity.Identity{ID: testMessageID}}, nil)

			res, err := h.Hook(context.Background(), testAccount(), testSecret, "message",
				payloadJSON(testMsgKey, testUserKey, testSenderKey, "TEXT", tt.extra))
			if err != nil || len(res) != 1 {
				t.Fatalf("Wrong result. res: %+v, err: %v", res, err)
			}
		})
	}
}

func Test_Hook_rpcFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(mockReq *requesthandler.MockRequestHandler)
	}{
		{"duplicate list fails", func(m *requesthandler.MockRequestHandler) {
			expectDuplicateList(m, nil, errors.New("rpc timeout"))
		}},
		{"conversation list fails", func(m *requesthandler.MockRequestHandler) {
			expectDuplicateList(m, nil, nil)
			expectConversationList(m, nil, errors.New("rpc timeout"))
		}},
		{"conversation create fails", func(m *requesthandler.MockRequestHandler) {
			expectDuplicateList(m, nil, nil)
			expectConversationList(m, nil, nil)
			m.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("rpc timeout"))
		}},
		{"conversation account update fails", func(m *requesthandler.MockRequestHandler) {
			expectDuplicateList(m, nil, nil)
			expectConversationList(m, nil, nil)
			cv := testConversation(uuid.Nil)
			m.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&cv, nil)
			m.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("rpc timeout"))
		}},
		{"message create fails", func(m *requesthandler.MockRequestHandler) {
			expectDuplicateList(m, nil, nil)
			expectConversationList(m, []conversation.Conversation{testConversation(testAccountID)}, nil)
			expectMessageCreate(m, errors.New("rpc timeout"))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			locker := newFakeLocker()
			h := newTestHandler(t, nil, mockReq, locker)
			tt.setup(mockReq)

			_, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
			assertHookError(t, err, cerrors.StatusUnavailable, ReasonWebhookFailed)
			if locker.heldCount() != 0 {
				t.Errorf("The lock must be released after an error.")
			}
			if strings.Contains(err.Error(), "rpc timeout") {
				t.Errorf("The cause must not leak into the answer.")
			}
		})
	}
}

func Test_Hook_lockBusy(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc) // no expectation: nothing may be called
	locker := newFakeLocker()
	h := newTestHandler(t, nil, mockReq, locker)

	// somebody else holds the lock of this user
	key := "conversation:kakaotalk:" + testAccountID.String() + ":" + testUserKey
	locker.held[key] = "other-owner"

	_, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	assertHookError(t, err, cerrors.StatusUnavailable, ReasonWebhookFailed)
	if locker.held[key] != "other-owner" {
		t.Errorf("The lock of the other owner must stay.")
	}
	if locker.tryCount < 2 {
		t.Errorf("The handler must wait for the lock and try again. tries: %d", locker.tryCount)
	}
}

func Test_Hook_lockError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	locker := newFakeLocker()
	locker.tryErr = errors.New("redis down")
	h := newTestHandler(t, nil, mockReq, locker)

	_, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	assertHookError(t, err, cerrors.StatusUnavailable, ReasonWebhookFailed)
}

func Test_Hook_lockWaitsForRelease(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	locker := newFakeLocker()
	h := newTestHandler(t, nil, mockReq, locker)
	h.lockWait = 500 * time.Millisecond

	key := "conversation:kakaotalk:" + testAccountID.String() + ":" + testUserKey
	locker.held[key] = "other-owner"
	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = locker.HookLockRelease(context.Background(), key, "other-owner")
	}()

	expectDuplicateList(mockReq, []message.Message{{TransactionID: testMsgKey}}, nil)

	res, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	if err != nil || res != nil {
		t.Errorf("The handler must take the lock after the other owner released it and skip the duplicate. res: %+v, err: %v", res, err)
	}
}

// Two deliveries of the same message key that overlap in time store the message once: the second one
// waits for the lock and then sees the stored message.
func Test_Hook_concurrentSameKey(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	locker := newFakeLocker()
	h := newTestHandler(t, nil, mockReq, locker)
	h.lockWait = 2 * time.Second

	var mu sync.Mutex
	var stored []message.Message
	creates := 0

	mockReq.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(listSize), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, _ map[message.Field]any) ([]message.Message, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]message.Message(nil), stored...), nil
		}).AnyTimes()
	mockReq.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(listSize), gomock.Any()).Return([]conversation.Conversation{testConversation(testAccountID)}, nil).AnyTimes()
	mockReq.EXPECT().ConversationV1MessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ uuid.UUID, _ message.Direction, _ message.Status, _ message.ReferenceType, _ uuid.UUID, txID string, _ string, _ []media.Media, _ commonaddress.Address, _ commonaddress.Address) (*message.Message, error) {
			time.Sleep(30 * time.Millisecond) // a slow first run
			mu.Lock()
			defer mu.Unlock()
			creates++
			stored = append(stored, message.Message{TransactionID: txID})
			return &message.Message{Identity: commonidentity.Identity{ID: testMessageID}, TransactionID: txID}, nil
		}).AnyTimes()

	var wg sync.WaitGroup
	results := make([][]*HookResult, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			results[i] = res
		}(i)
	}
	wg.Wait()

	if creates != 1 {
		t.Errorf("The message must be stored once. creates: %d", creates)
	}
	if got := len(results[0]) + len(results[1]); got != 1 {
		t.Errorf("Exactly one delivery must return a result. got: %d", got)
	}
	if locker.heldCount() != 0 {
		t.Errorf("The lock must be released.")
	}
}

// Two different messages of one new user store one conversation.
func Test_Hook_concurrentNewUser(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	locker := newFakeLocker()
	h := newTestHandler(t, nil, mockReq, locker)
	h.lockWait = 2 * time.Second

	var mu sync.Mutex
	var cvs []conversation.Conversation
	creates := 0

	mockReq.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(listSize), gomock.Any()).Return(nil, nil).AnyTimes()
	mockReq.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(listSize), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, _ map[conversation.Field]any) ([]conversation.Conversation, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]conversation.Conversation(nil), cvs...), nil
		}).AnyTimes()
	mockReq.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ string, _ string, _ conversation.Type, _ string, _ commonaddress.Address, _ commonaddress.Address) (*conversation.Conversation, error) {
			time.Sleep(30 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			creates++
			cv := testConversation(uuid.Nil)
			cvs = append(cvs, cv)
			return &cv, nil
		}).AnyTimes()
	mockReq.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, _ map[conversation.Field]any) (*conversation.Conversation, error) {
			mu.Lock()
			defer mu.Unlock()
			for i := range cvs {
				cvs[i].AccountID = testAccountID
			}
			cv := testConversation(testAccountID)
			return &cv, nil
		}).AnyTimes()
	mockReq.EXPECT().ConversationV1MessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&message.Message{Identity: commonidentity.Identity{ID: testMessageID}}, nil).AnyTimes()

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data := payloadJSON(fmt.Sprintf("%s%d", testMsgKey, i), testUserKey, testSenderKey, "TEXT", `"contents":[{"comment":"hello"}]`)
			if _, err := h.Hook(context.Background(), testAccount(), testSecret, "message", data); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if creates != 1 {
		t.Errorf("One conversation must be created. creates: %d", creates)
	}
}

// The token, the secret, the sender key, the user key and the text never reach a log line of this package.
func Test_Hook_noSecretInLogs(t *testing.T) {
	var buf bytes.Buffer
	logrus.SetOutput(&buf)
	logrus.SetLevel(logrus.DebugLevel)
	defer logrus.SetOutput(logrus.StandardLogger().Out)

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := newTestHandler(t, nil, mockReq, newFakeLocker())

	expectDuplicateList(mockReq, []message.Message{{TransactionID: testMsgKey}}, nil)
	_, _ = h.Hook(context.Background(), testAccount(), testSecret, "message", textPayload())
	_, _ = h.Hook(context.Background(), testAccount(), "Wrong_secret_0123456789", "message", textPayload())
	_, _ = h.Hook(context.Background(), testAccount(), testSecret, "reference", []byte(`{}`))
	_, _ = h.Hook(context.Background(), testAccount(), testSecret, "message", payloadJSON(testMsgKey, testUserKey, testSenderKey, "IMAGE", `"contents":[{"url":"u"}]`))

	logs := buf.String()
	for _, v := range []string{testSecret, testSenderKey, testToken, testUserKey, "hello", "Wrong_secret_0123456789"} {
		if strings.Contains(logs, v) {
			t.Errorf("A log line holds a value that must not be logged: %q", v)
		}
	}
}

func Test_secretEqual(t *testing.T) {
	if !secretEqual("a", "a") || secretEqual("a", "b") || secretEqual("a", "ab") || secretEqual("", "a") {
		t.Errorf("Wrong comparison.")
	}
}
