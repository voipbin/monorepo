package dbhandler

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"monorepo/bin-conversation-manager/pkg/cachehandler"
)

func Test_HookLock(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCache := cachehandler.NewMockCacheHandler(mc)
	h := &handler{cache: mockCache}
	ctx := context.Background()

	mockCache.EXPECT().LockTry(ctx, "key", "token", time.Minute).Return(true, nil)
	if got, err := h.HookLockTry(ctx, "key", "token", time.Minute); err != nil || !got {
		t.Errorf("Wrong result. got: %v, err: %v", got, err)
	}

	mockCache.EXPECT().LockTry(ctx, "key", "token", time.Minute).Return(false, fmt.Errorf("redis down"))
	if got, err := h.HookLockTry(ctx, "key", "token", time.Minute); err == nil || got {
		t.Errorf("Expected the cache error. got: %v, err: %v", got, err)
	}

	mockCache.EXPECT().LockRelease(ctx, "key", "token").Return(nil)
	if err := h.HookLockRelease(ctx, "key", "token"); err != nil {
		t.Errorf("Wrong result. err: %v", err)
	}
}
