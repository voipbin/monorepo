package main

import (
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/internal/config"
	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/pkg/cachehandler"
)

// Test_initConversationHandlers_hookPublicBaseURL checks that the configured webhook address
// reaches the LINE handler.
func Test_initConversationHandlers_hookPublicBaseURL(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	resetState(t)
	logs := logtest.Capture(t)
	config.Get().HookPublicBaseURL = "https://hook.example.com"

	if _, _, _, err := initConversationHandlers(nil, cachehandler.NewMockCacheHandler(mc), requesthandler.NewMockRequestHandler(mc), notifyhandler.NewMockNotifyHandler(mc)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	const expect = "Using the LINE webhook base URL. base_url: https://hook.example.com"
	for _, e := range logs.AllEntries() {
		if e.Message == expect {
			return
		}
	}
	t.Errorf("Wrong match. expect the log: %s", expect)
}
