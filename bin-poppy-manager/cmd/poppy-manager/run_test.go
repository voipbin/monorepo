package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-poppy-manager/pkg/keyhandler"
	"monorepo/bin-poppy-manager/pkg/poppyhandler"
	"monorepo/bin-poppy-manager/pkg/signinhandler"
)

// Test_runListen_queueCreateFails records the current behavior: the queue
// error is logged by the listen handler and runListen still returns nil.
func Test_runListen_queueCreateFails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	// no ConsumeRPC expectation: consuming after a failed queue creation fails the test
	mockSock.EXPECT().QueueCreate("bin-manager.poppy-manager.request", "normal").Return(errors.New("queue failure"))

	err := runListen(
		mockSock,
		poppyhandler.NewMockPoppyHandler(mc),
		signinhandler.NewMockSigninHandler(mc),
	)
	if err != nil {
		t.Errorf("Wrong match. expect: nil, got: %v", err)
	}
}

func Test_runListen_consumeStarted(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)

	// ConsumeRPC runs in a goroutine started by the listen handler; the
	// buffered channel makes the test wait for it before the controller finishes.
	called := make(chan sock.CbMsgRPC, 1)
	mockSock.EXPECT().QueueCreate("bin-manager.poppy-manager.request", "normal").Return(nil)
	mockSock.EXPECT().ConsumeRPC(gomock.Any(), "bin-manager.poppy-manager.request", "poppy-manager", false, false, false, 10, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ string, _ bool, _ bool, _ bool, _ int, cb sock.CbMsgRPC) error {
			called <- cb
			return nil
		}).Times(1)

	err := runListen(
		mockSock,
		poppyhandler.NewMockPoppyHandler(mc),
		signinhandler.NewMockSigninHandler(mc),
	)
	if err != nil {
		t.Fatalf("Wrong match. expect: nil, got: %v", err)
	}

	select {
	case cb := <-called:
		if cb == nil {
			t.Errorf("The consume callback must not be nil.")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("ConsumeRPC was not called.")
	}
}

// Test_initSignal drives the handler through the package channel instead of a
// real process signal. initSignal is called once per test run and the channel
// is drained before the signal registration is removed.
func Test_initSignal(t *testing.T) {
	t.Cleanup(func() { signal.Stop(chSigs) })

	initSignal()
	chSigs <- syscall.SIGTERM

	select {
	case done := <-chDone:
		if !done {
			t.Errorf("Wrong value. expect: true, got: false")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("chDone was not signalled.")
	}
}

// Test_checkSigningKeys: the line is the only sign of a wrong encryption key, so each outcome has its own.
func Test_checkSigningKeys(t *testing.T) {
	tests := []struct {
		name string

		checked int
		failed  int
		err     error

		expectLevel   logrus.Level
		expectMessage string
	}{
		{"all usable", 2, 0, nil, logrus.InfoLevel, "Checked the signing keys."},
		{"some not usable", 2, 1, nil, logrus.ErrorLevel, "Some signing keys can not be used."},
		{"not checked", 0, 0, keyhandler.ErrNotUsable, logrus.ErrorLevel, "Could not check the signing keys."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			keys := keyhandler.NewMockKeyHandler(mc)
			keys.EXPECT().Check(gomock.Any()).Return(tt.checked, tt.failed, tt.err)

			hook := logrustest.NewGlobal()
			defer hook.Reset()

			checkSigningKeys(context.Background(), keys)

			got := hook.LastEntry()
			if got == nil || got.Level != tt.expectLevel || !strings.HasPrefix(got.Message, tt.expectMessage) {
				t.Errorf("Wrong match. expect: %s %q, got: %+v", tt.expectLevel, tt.expectMessage, got)
			}
		})
	}
}

// Test_run_startsTheJobs: run needs a broker, so the start of the jobs is checked on the source. Without
// them no domain is checked, nothing ended is removed and a wrong encryption key stays unnoticed.
func Test_run_startsTheJobs(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("could not read main.go. err: %v", err)
	}

	for _, call := range []string{
		"go checkSigningKeys(ctx, keyHandler)",
		"go runSigninCleanup(ctx, signinHandler, signin.CleanupInterval)",
		"go runDomainCheck(ctx, poppyHandler, domainCheckTick)",
	} {
		if !strings.Contains(string(src), "\t"+call+"\n") {
			t.Errorf("Wrong match. main.go does not start: %s", call)
		}
	}
}

func Test_runSigninCleanup(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSignin := signinhandler.NewMockSigninHandler(mc)

	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{}, 10)
	mockSignin.EXPECT().CleanupRun(gomock.Any()).Do(func(_ context.Context) {
		called <- struct{}{}
	}).MinTimes(1)

	done := make(chan struct{})
	go func() {
		runSigninCleanup(ctx, mockSignin, 10*time.Millisecond)
		close(done)
	}()

	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatalf("Wrong match. the cleanup did not run")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Wrong match. the job did not stop after the cancel")
	}
}
