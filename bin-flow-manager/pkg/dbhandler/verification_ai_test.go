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

func Test_VerificationAI_forwards(t *testing.T) {
	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	h := NewHandler(nil, cache)
	ctx := context.Background()
	id := uuid.Must(uuid.NewV4())
	call := verification.ReferenceTypeCall
	now := time.Now()
	s := &verification.AISession{}

	cache.EXPECT().VerificationAISessionGet(ctx, call, id).Return(s, nil)
	cache.EXPECT().VerificationAISessionSet(ctx, call, id, s).Return(nil)
	cache.EXPECT().VerificationAIDigitAdd(ctx, call, id, int64(1), "1", now).Return(verification.DigitResultAdded, nil)
	cache.EXPECT().VerificationAIDigitClaim(ctx, call, id, int64(1)).Return("1", nil)

	if res, err := h.VerificationAISessionGet(ctx, call, id); err != nil || res != s {
		t.Errorf("get: %v, %v", res, err)
	}
	if err := h.VerificationAISessionSet(ctx, call, id, s); err != nil {
		t.Errorf("set: %v", err)
	}
	if res, err := h.VerificationAIDigitAdd(ctx, call, id, 1, "1", now); err != nil || res != verification.DigitResultAdded {
		t.Errorf("add: %v, %v", res, err)
	}
	if res, err := h.VerificationAIDigitClaim(ctx, call, id, 1); err != nil || res != "1" {
		t.Errorf("claim: %v, %v", res, err)
	}
}
