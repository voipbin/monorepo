package dbhandler

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/cachehandler"
)

func Test_VerificationEmail(t *testing.T) {
	mc := gomock.NewController(t)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	h := &handler{cache: mockCache}
	ctx := context.Background()
	id := uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	mockCache.EXPECT().VerificationEmailAttempt(ctx, id, "1234", 2, now).Return(&verification.EmailVerified{Email: "a@example.com"}, nil)
	mockCache.EXPECT().VerificationEmailProgressGet(ctx, id, now).Return(&verification.EmailProgress{ConversationIssues: 3}, nil)
	mockCache.EXPECT().VerificationEmailFail(ctx, id, "internal", true).Return(true, nil)
	mockCache.EXPECT().VerificationEmailFailureGet(ctx, id).Return("daily_cap", nil)

	if res, err := h.VerificationEmailAttempt(ctx, id, "1234", 2, now); err != nil || res.Email != "a@example.com" {
		t.Errorf("Wrong match. got: %+v, %v", res, err)
	}
	if res, err := h.VerificationEmailProgressGet(ctx, id, now); err != nil || res.ConversationIssues != 3 {
		t.Errorf("Wrong match. got: %+v, %v", res, err)
	}
	if res, err := h.VerificationEmailFail(ctx, id, "internal", true); err != nil || !res {
		t.Errorf("Wrong match. got: %v, %v", res, err)
	}
	if res, err := h.VerificationEmailFailureGet(ctx, id); err != nil || res != "daily_cap" {
		t.Errorf("Wrong match. got: %q, %v", res, err)
	}
}
