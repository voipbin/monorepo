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
		func(context.Context) bool { return true },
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
		func(context.Context) bool { return true },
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

// Test_run_startsTheJobs: run needs a broker, so that it starts the jobs and hands the gate to the listen
// handler is checked on the source. What the jobs do is checked on startJobs.
func Test_run_startsTheJobs(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("could not read main.go. err: %v", err)
	}

	for _, line := range []string{
		"go startJobs(ctx, gate, keyHandler, poppyHandler, signinHandler)",
		"go runSigninCleanup(ctx, signins, signin.CleanupInterval)",
		"runDomainCheck(ctx, poppies, domainCheckTick)",
		"if err := runListen(sockHandler, poppyHandler, signinHandler, gate.Ready); err != nil {",
	} {
		if !strings.Contains(string(src), "\t"+line+"\n") {
			t.Errorf("Wrong match. main.go does not have: %s", line)
		}
	}
}

// fakeImporter is the data copy of a test: it returns when release is closed or the context is done.
type fakeImporter struct {
	release chan struct{}
	copied  bool
}

func (f *fakeImporter) Run(ctx context.Context, _ time.Duration) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-f.release:
		return f.copied, nil
	}
}

// Test_startJobs_waitsForTheData: before the data is in place no job touches it.
func Test_startJobs_waitsForTheData(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no expectation: any job call fails the test
	keys := keyhandler.NewMockKeyHandler(mc)
	poppies := poppyhandler.NewMockPoppyHandler(mc)
	signins := signinhandler.NewMockSigninHandler(mc)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		startJobs(ctx, &fakeImporter{release: make(chan struct{})}, keys, poppies, signins)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Wrong match. the jobs did not stop")
	}
}

// Test_startJobs_afterTheData: the keys are reported, and only the instance that copied the data checks the
// domains right away.
func Test_startJobs_afterTheData(t *testing.T) {
	tests := []struct {
		name string

		copied       bool
		expectChecks int
	}{
		{"this instance copied", true, 1},
		{"copied before", false, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			keys := keyhandler.NewMockKeyHandler(mc)
			poppies := poppyhandler.NewMockPoppyHandler(mc)
			signins := signinhandler.NewMockSigninHandler(mc)

			checked := make(chan struct{})
			keys.EXPECT().Check(gomock.Any()).Do(func(context.Context) { close(checked) }).Return(1, 0, nil)
			poppies.EXPECT().DomainCheckRunAfterImport(gomock.Any()).Times(tt.expectChecks)

			ctx, cancel := context.WithCancel(context.Background())
			data := &fakeImporter{release: make(chan struct{}), copied: tt.copied}
			done := make(chan struct{})
			go func() {
				startJobs(ctx, data, keys, poppies, signins)
				close(done)
			}()
			close(data.release)

			select {
			case <-checked:
			case <-time.After(2 * time.Second):
				t.Fatalf("Wrong match. the signing keys were not checked")
			}
			time.Sleep(50 * time.Millisecond)
			cancel()

			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatalf("Wrong match. the jobs did not stop")
			}
		})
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
