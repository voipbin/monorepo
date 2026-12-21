package main

import (
	"context"
	"testing"
	"time"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/pkg/poppyhandler"
)

func Test_runDomainCheck(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockPoppy := poppyhandler.NewMockPoppyHandler(mc)

	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{}, 10)
	mockPoppy.EXPECT().DomainCheckRun(gomock.Any()).Do(func(_ context.Context) {
		called <- struct{}{}
	}).MinTimes(2)

	done := make(chan struct{})
	go func() {
		runDomainCheck(ctx, mockPoppy, 10*time.Millisecond)
		close(done)
	}()

	// the job runs on every tick, not before the first one
	for i := 0; i < 2; i++ {
		select {
		case <-called:
		case <-time.After(2 * time.Second):
			t.Fatalf("Wrong match. the periodic check did not run")
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Wrong match. the job did not stop after the cancel")
	}
}

func Test_runDomainCheck_stopsBeforeTheFirstTick(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no DomainCheckRun expectation: a call fails the test
	mockPoppy := poppyhandler.NewMockPoppyHandler(mc)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		runDomainCheck(ctx, mockPoppy, time.Hour)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Wrong match. the job did not stop")
	}
}
