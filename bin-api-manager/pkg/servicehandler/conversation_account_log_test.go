package servicehandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/logtest"
	"monorepo/bin-common-handler/pkg/requesthandler"

	cvaccount "monorepo/bin-conversation-manager/models/account"
)

func Test_conversationAccountGet_logHasIDOnly(t *testing.T) {
	mc := gomock.NewController(t)
	logs := logtest.New(t)

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}

	ctx := context.Background()
	id := uuid.FromStringOrNil("e7c38e4c-0048-11ee-b366-4bc7a645f6fb")
	mockReq.EXPECT().ConversationV1AccountGet(ctx, id).Return(&cvaccount.Account{
		Identity:     commonidentity.Identity{ID: id},
		Name:         "sentinel-account-name",
		Secret:       "sentinel-secret",
		Token:        "sentinel-token",
		ProviderData: []byte(`{"app_secret":"sentinel-app-secret"}`),
	}, nil)

	if _, err := h.conversationAccountGet(ctx, id); err != nil {
		t.Fatalf("Wrong error. expect: ok, got: %v", err)
	}

	if logs.Len() != 1 {
		t.Fatalf("Wrong log count. expect: 1, got: %d", logs.Len())
	}
	logs.AssertField(t, "conversation_account_id")
	logs.AssertAbsent(t, "sentinel-account-name", "sentinel-secret", "sentinel-token", "sentinel-app-secret")
}
