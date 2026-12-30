package conversationhandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
)

const (
	ktSecret    = "SENTINELsecret0123456789"
	ktAccountID = "e8f5795a-e6eb-11ec-bb81-c3cec34bd99c"
)

var (
	ktAccountUUID = uuid.FromStringOrNil(ktAccountID)
	ktCustomerID  = uuid.FromStringOrNil("cccccccc-3333-3333-3333-333333333333")
	ktConvID      = uuid.FromStringOrNil("bbbbbbbb-2222-2222-2222-222222222222")
	ktMsgID       = uuid.FromStringOrNil("dddddddd-4444-4444-4444-444444444444")
)

func ktAccount() *account.Account {
	return &account.Account{
		Identity: commonidentity.Identity{ID: ktAccountUUID, CustomerID: ktCustomerID},
		Type:     account.TypeKakaoTalk,
	}
}

func ktResult(agentOwned bool) *kakaotalkhandler.HookResult {
	cv := &conversation.Conversation{
		Identity:  commonidentity.Identity{ID: ktConvID, CustomerID: ktCustomerID},
		Type:      conversation.TypeKakaoTalk,
		AccountID: ktAccountUUID,
	}
	if agentOwned {
		cv.Owner = commonidentity.Owner{OwnerType: commonidentity.OwnerTypeAgent, OwnerID: uuid.FromStringOrNil("aaaaaaaa-1111-1111-1111-111111111111")}
	}

	return &kakaotalkhandler.HookResult{
		Conversation: cv,
		Message:      &message.Message{Identity: commonidentity.Identity{ID: ktMsgID, CustomerID: ktCustomerID}, ConversationID: ktConvID},
	}
}

func newKakaoTalkHookHandler(mc *gomock.Controller) (*conversationHandler, *accounthandler.MockAccountHandler, *kakaotalkhandler.MockKakaoTalkHandler) {
	mockAccount := accounthandler.NewMockAccountHandler(mc)
	mockKakaoTalk := kakaotalkhandler.NewMockKakaoTalkHandler(mc)
	h := &conversationHandler{
		accountHandler:   mockAccount,
		kakaotalkHandler: mockKakaoTalk,
	}

	return h, mockAccount, mockKakaoTalk
}

func assertKakaoTalkHookError(t *testing.T, err error, status cerrors.Status, reason string) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		t.Fatalf("Expected a typed error, got: %v", err)
	}
	if ve.Status != status || ve.Reason != reason {
		t.Errorf("Wrong error. status: %s, reason: %s", ve.Status, ve.Reason)
	}
}

func Test_Hook_kakaotalk(t *testing.T) {
	base := "hook.voipbin.net/v1.0/conversation/accounts/" + ktAccountID

	tests := []struct {
		name string
		uri  string
		data []byte

		expectSecret string
		expectEvent  string
	}{
		{"url as sent by the hook manager", base + "/" + ktSecret + "/cstalk/message", []byte(`{"a":1}`), ktSecret, "message"},
		{"url with a scheme", "https://" + base + "/" + ktSecret + "/cstalk/message", []byte(`{"a":1}`), ktSecret, "message"},
		{"url with a query", base + "/" + ktSecret + "/cstalk/message?x=1", []byte(`{"a":1}`), ktSecret, "message"},
		{"url with a trailing slash", base + "/" + ktSecret + "/cstalk/message/", []byte(`{"a":1}`), ktSecret, "message"},
		{"url with an empty segment", base + "/" + ktSecret + "//cstalk/reference", []byte(`{"a":1}`), ktSecret, "reference"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockAccount, mockKakaoTalk := newKakaoTalkHookHandler(mc)
			ac := ktAccount()

			mockAccount.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ac, nil)
			mockKakaoTalk.EXPECT().Hook(gomock.Any(), ac, tt.expectSecret, tt.expectEvent, tt.data).Return(nil, nil)

			if err := h.Hook(context.Background(), tt.uri, "POST", "", tt.data); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Hook_kakaotalk_flow(t *testing.T) {
	uri := "hook.voipbin.net/v1.0/conversation/accounts/" + ktAccountID + "/" + ktSecret + "/cstalk/message"
	data := []byte(`{"a":1}`)

	tests := []struct {
		name string

		result *kakaotalkhandler.HookResult
		setup  func(mockAccount *accounthandler.MockAccountHandler)
	}{
		{
			name:   "flow mode runs the flow of the account",
			result: ktResult(false),
			setup: func(m *accounthandler.MockAccountHandler) {
				// the account has no flow, so no activeflow is started
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(&account.Account{Identity: commonidentity.Identity{ID: ktAccountUUID, CustomerID: ktCustomerID}}, nil)
			},
		},
		{
			name:   "a failure of the flow start is logged and not returned",
			result: ktResult(false),
			setup: func(m *accounthandler.MockAccountHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, fmt.Errorf("db down"))
			},
		},
		{
			name:   "agent owned conversation does not run the flow",
			result: ktResult(true),
			setup:  func(m *accounthandler.MockAccountHandler) {},
		},
		{
			name:   "an empty result is skipped",
			result: &kakaotalkhandler.HookResult{},
			setup:  func(m *accounthandler.MockAccountHandler) {},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockAccount, mockKakaoTalk := newKakaoTalkHookHandler(mc)
			ac := ktAccount()

			mockAccount.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ac, nil)
			mockKakaoTalk.EXPECT().Hook(gomock.Any(), ac, ktSecret, "message", data).Return([]*kakaotalkhandler.HookResult{tt.result}, nil)
			tt.setup(mockAccount)

			if err := h.Hook(context.Background(), uri, "POST", "", data); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Hook_kakaotalk_errors(t *testing.T) {
	base := "hook.voipbin.net/v1.0/conversation/accounts/" + ktAccountID

	notFound := cerrors.NotFound(commonoutline.ServiceNameConversationManager, "CONVERSATION_ACCOUNT_NOT_FOUND", "x")

	tests := []struct {
		name string
		uri  string

		setup func(mockAccount *accounthandler.MockAccountHandler, mockKakaoTalk *kakaotalkhandler.MockKakaoTalkHandler)

		expectStatus cerrors.Status
		expectReason string
	}{
		{
			name: "account not found",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, notFound)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "account not found as the raw database error",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, dbhandler.ErrNotFound)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "account lookup fails",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, fmt.Errorf("db down"))
			},
			expectStatus: cerrors.StatusUnavailable, expectReason: kakaotalkhandler.ReasonWebhookFailed,
		},
		{
			name: "an account id that is not a uuid",
			uri:  "hook.voipbin.net/v1.0/conversation/accounts/not-a-uuid/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), uuid.Nil).Return(nil, notFound)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "cstalk path of an account of another type",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(&account.Account{Type: account.TypeLine}, nil)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "no cstalk segment on a kakaotalk account",
			uri:  base + "/" + ktSecret,
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "no secret and no cstalk segment",
			uri:  base,
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "no event after cstalk",
			uri:  base + "/" + ktSecret + "/cstalk",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "cstalk in the wrong position",
			uri:  base + "/cstalk/" + ktSecret + "/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "extra path segments",
			uri:  base + "/" + ktSecret + "/cstalk/message/extra",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "the handler rejects the delivery",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := ktAccount()
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ac, nil)
				k.EXPECT().Hook(gomock.Any(), ac, ktSecret, "message", gomock.Any()).Return(nil,
					cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookUnauthenticated, "x"))
			},
			expectStatus: cerrors.StatusUnauthenticated, expectReason: kakaotalkhandler.ReasonWebhookUnauthenticated,
		},
		{
			name: "the handler fails with a typed retryable error",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := ktAccount()
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ac, nil)
				k.EXPECT().Hook(gomock.Any(), ac, ktSecret, "message", gomock.Any()).Return(nil,
					cerrors.Unavailable(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookFailed, "x"))
			},
			expectStatus: cerrors.StatusUnavailable, expectReason: kakaotalkhandler.ReasonWebhookFailed,
		},
		{
			name: "the handler fails with an untyped error",
			uri:  base + "/" + ktSecret + "/cstalk/message",
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				ac := ktAccount()
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ac, nil)
				k.EXPECT().Hook(gomock.Any(), ac, ktSecret, "message", gomock.Any()).Return(nil, fmt.Errorf("boom"))
			},
			expectStatus: cerrors.StatusUnavailable, expectReason: kakaotalkhandler.ReasonWebhookFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockAccount, mockKakaoTalk := newKakaoTalkHookHandler(mc)
			tt.setup(mockAccount, mockKakaoTalk)

			err := h.Hook(context.Background(), tt.uri, "POST", "", []byte(`{}`))
			assertKakaoTalkHookError(t, err, tt.expectStatus, tt.expectReason)
			if strings.Contains(err.Error(), ktSecret) {
				t.Errorf("The error must not carry the secret.")
			}
		})
	}
}

// A path without the cstalk segment keeps today's behavior for the other channels: the account error is
// returned as is, and the typed KakaoTalk errors are not produced.
func Test_Hook_otherChannelsUnchanged(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockAccount := accounthandler.NewMockAccountHandler(mc)
	mockLine := linehandler.NewMockLineHandler(mc)
	h := &conversationHandler{accountHandler: mockAccount, lineHandler: mockLine}

	uri := "hook.voipbin.net/v1.0/conversation/accounts/" + ktAccountID

	mockAccount.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, dbhandler.ErrNotFound)
	err := h.Hook(context.Background(), uri, "POST", "", []byte(`{}`))
	var ve *cerrors.VoipbinError
	if err == nil || stderrors.As(err, &ve) {
		t.Errorf("Expected a plain error, got: %v", err)
	}

	ac := &account.Account{Type: account.TypeLine}
	mockAccount.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ac, nil)
	mockLine.EXPECT().Hook(gomock.Any(), ac, gomock.Any(), "line-signature").Return([]*linehandler.HookResult{}, nil)
	if err := h.Hook(context.Background(), uri, "POST", "line-signature", []byte(`{}`)); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_isKakaoTalkPath(t *testing.T) {
	tests := []struct {
		path   string
		expect bool
	}{
		{"host/v1.0/conversation/accounts/id/secret/cstalk/message", true},
		{"/v1.0/conversation/accounts/id/secret/cstalk/message", true},
		{"host/v1.0/conversation/accounts/id/secret/cstalk", true},
		{"host/v1.0/conversation/accounts/id/cstalk/secret/message", true},
		{"host/v1.0/conversation/accounts/id", false},
		{"host/v1.0/conversation/accounts/id/secret", false},
		{"host/v1.0/conversation/accounts/id/secret/cstalkfoo/message", false},
		{"host/v1.0/conversation/accounts/id/secret/CSTALK/message", false},
		{"host/v1.0/conversation/accounts/cstalk", false},
		{"host/cstalk/conversation/accounts/id/secret/message", false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := isKakaoTalkPath(strings.Split(tt.path, "/")); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

// The webhook secret is in the path of a KakaoTalk hook, so no log line and no returned error may carry it,
// and the body of a hook (customer messages) is not logged either.
func Test_Hook_kakaotalk_noSecretInLogs(t *testing.T) {
	const bodySentinel = "SENTINELbody"
	base := "hook.voipbin.net/v1.0/conversation/accounts/" + ktAccountID

	tests := []struct {
		name  string
		call  func(h *conversationHandler) error
		setup func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler)
	}{
		{
			name: "delivery succeeds",
			call: func(h *conversationHandler) error {
				return h.Hook(context.Background(), base+"/"+ktSecret+"/cstalk/message", "POST", "", []byte(bodySentinel))
			},
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
				k.EXPECT().Hook(gomock.Any(), gomock.Any(), ktSecret, "message", gomock.Any()).Return(nil, nil)
			},
		},
		{
			name: "delivery fails",
			call: func(h *conversationHandler) error {
				return h.Hook(context.Background(), base+"/"+ktSecret+"/cstalk/message", "POST", "", []byte(bodySentinel))
			},
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(ktAccount(), nil)
				k.EXPECT().Hook(gomock.Any(), gomock.Any(), ktSecret, "message", gomock.Any()).Return(nil, fmt.Errorf("boom"))
			},
		},
		{
			name: "account lookup fails",
			call: func(h *conversationHandler) error {
				return h.Hook(context.Background(), base+"/"+ktSecret+"/cstalk/message", "POST", "", []byte(bodySentinel))
			},
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, fmt.Errorf("db down"))
			},
		},
		{
			name: "wrong account type",
			call: func(h *conversationHandler) error {
				return h.Hook(context.Background(), base+"/"+ktSecret+"/cstalk/message", "POST", "", []byte(bodySentinel))
			},
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(&account.Account{Type: account.TypeLine}, nil)
			},
		},
		{
			name: "verify request of a kakaotalk path",
			call: func(h *conversationHandler) error {
				_, err := h.HookVerify(context.Background(), base+"/"+ktSecret+"/cstalk/message", "subscribe", "t", "c")
				return err
			},
			setup: func(m *accounthandler.MockAccountHandler, k *kakaotalkhandler.MockKakaoTalkHandler) {
				m.EXPECT().Get(gomock.Any(), ktAccountUUID).Return(nil, fmt.Errorf("db down"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			hook := logtest.Capture(t)
			h, mockAccount, mockKakaoTalk := newKakaoTalkHookHandler(mc)
			tt.setup(mockAccount, mockKakaoTalk)

			err := tt.call(h)
			if err != nil && strings.Contains(err.Error(), ktSecret) {
				t.Errorf("The returned error carries the secret: %v", err)
			}

			logtest.AssertNoLeak(t, hook, ktSecret, bodySentinel)
		})
	}
}
