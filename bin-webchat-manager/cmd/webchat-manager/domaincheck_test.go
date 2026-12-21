package main

import (
	"context"
	"sync/atomic"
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

// Test_runDomainCheck_neverOverlaps: a pass that is slower than the tick does not run next to the next pass.
func Test_runDomainCheck_neverOverlaps(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockPoppy := poppyhandler.NewMockPoppyHandler(mc)

	var running, maxRunning, passes int32
	mockPoppy.EXPECT().DomainCheckRun(gomock.Any()).Do(func(_ context.Context) {
		n := atomic.AddInt32(&running, 1)
		for {
			m := atomic.LoadInt32(&maxRunning)
			if n <= m || atomic.CompareAndSwapInt32(&maxRunning, m, n) {
				break
			}
		}
		time.Sleep(60 * time.Millisecond) // six ticks
		atomic.AddInt32(&running, -1)
		atomic.AddInt32(&passes, 1)
	}).AnyTimes()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runDomainCheck(ctx, mockPoppy, 10*time.Millisecond)
		close(done)
	}()

	time.Sleep(400 * time.Millisecond)
	cancel()
	<-done

	if got := atomic.LoadInt32(&passes); got < 2 {
		t.Errorf("Wrong match. expect: at least 2 passes, got: %d", got)
	}
	if got := atomic.LoadInt32(&maxRunning); got != 1 {
		t.Errorf("Wrong match. expect: at most 1 running pass, got: %d", got)
	}
}
