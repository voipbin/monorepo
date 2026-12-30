package conversationhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
)

// Test_Hook_URIForms pins which uri shapes Hook accepts. hook-manager sends the path and query only.
func Test_Hook_URIForms(t *testing.T) {
	accountID := uuid.FromStringOrNil("e8f5795a-e6eb-11ec-bb81-c3cec34bd99c")
	data := []byte(`{}`)

	tests := []struct {
		name string
		uri  string

		expectHook  bool
		expectError bool
	}{
		{"path only accounts", "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c", true, false},
		{"path only accounts with query", "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c?k=v", true, false},
		{"path only customers shape", "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c/line", true, false},
		// An older hook-manager joined the Host in front of the path (remove these two cases when that window is over). This shape still fails when the
		// Host carries an IP with a port; it is kept as the compatibility window evidence.
		{"legacy host with port is unparsable", "10.0.0.5:8080/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c", false, true},
		{"legacy plain host", "hook.voipbin.net/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c", true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockAccount := accounthandler.NewMockAccountHandler(mc)
			mockLine := linehandler.NewMockLineHandler(mc)
			h := &conversationHandler{
				accountHandler: mockAccount,
				lineHandler:    mockLine,
			}
			ctx := context.Background()

			ac := &account.Account{
				Identity: commonidentity.Identity{ID: accountID},
				Type:     account.TypeLine,
			}
			if tt.expectHook {
				mockAccount.EXPECT().Get(ctx, accountID).Return(ac, nil)
				mockLine.EXPECT().Hook(ctx, ac, data, "line-signature").Return([]*linehandler.HookResult{}, nil)
			}

			err := h.Hook(ctx, tt.uri, "POST", "line-signature", data)
			if tt.expectError != (err != nil) {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectError, err)
			}
		})
	}
}

func Test_HookVerify_PathOnlyURI(t *testing.T) {
	accountID := uuid.FromStringOrNil("e8f5795a-e6eb-11ec-bb81-c3cec34bd99c")
	uri := "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c?hub.mode=subscribe&hub.verify_token=t&hub.challenge=c1"

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockAccount := accounthandler.NewMockAccountHandler(mc)
	h := &conversationHandler{accountHandler: mockAccount}
	ctx := context.Background()

	// A non-WhatsApp account is rejected after the account id was read from the path, which proves
	// the path-only uri was parsed down to the account id.
	ac := &account.Account{
		Identity: commonidentity.Identity{ID: accountID},
		Type:     account.TypeLine,
	}
	mockAccount.EXPECT().Get(ctx, accountID).Return(ac, nil)

	if _, err := h.HookVerify(ctx, uri, "subscribe", "t", "c1"); err == nil {
		t.Errorf("Wrong match. expect: unsupported account type error, got: nil")
	}
}
