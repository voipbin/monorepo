package main

import (
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/sockhandler"

	"monorepo/bin-conversation-manager/internal/config"
	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/pkg/cachehandler"
)

// Test_run_hookPublicBaseURL checks that the configured webhook address reaches the LINE handler.
func Test_run_hookPublicBaseURL(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	seamGlobals(t)
	seamRegistry(t)
	logs := logtest.Capture(t)

	mockSock, cfg := newSeamSock(mc, seamSock{})
	t.Cleanup(sockhandler.SetRabbitFactory(func(string) sockhandler.SockHandler { return mockSock }))

	conf := *config.Get()
	conf.HookPublicBaseURL = "https://hook.example.com"
	if err := run(newSeamDB(t), cachehandler.NewMockCacheHandler(mc), &conf); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	waitStarted(t, cfg.rpcStarted, "rpc")
	waitStarted(t, cfg.msgStarted, "event")

	const expect = "Using the LINE webhook base URL. base_url: https://hook.example.com"
	for _, e := range logs.AllEntries() {
		if e.Message == expect {
			return
		}
	}
	t.Errorf("Wrong match. expect the log: %s", expect)
}
