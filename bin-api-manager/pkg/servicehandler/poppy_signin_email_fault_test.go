package servicehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-api-manager/models/poppy"
)

func Test_poppyUnanswered(t *testing.T) {
	for _, tt := range []struct {
		device bool
		email  string
		expect poppy.FlowStep
	}{
		{device: true, email: siEmail, expect: poppy.FlowStepEmailCode},
		{device: true, expect: poppy.FlowStepCode},
		{email: siEmail, expect: poppy.FlowStepEmailVerified},
		{expect: poppy.FlowStepVerified},
	} {
		flow := &poppy.Flow{Device: tt.device, Email: tt.email, Step: poppy.FlowStepApproving}
		poppyUnanswered(flow)
		if flow.Step != tt.expect || !flow.ApproveUnanswered {
			t.Errorf("Wrong match. device: %t, expect: %s, got: %s", tt.device, tt.expect, flow.Step)
		}
	}
}

func Test_poppyAccountLost(t *testing.T) {
	for _, tt := range []struct {
		step   poppy.FlowStep
		phone  string
		email  string
		expect bool
	}{
		{step: poppy.FlowStepCode, phone: siPhone},
		{step: poppy.FlowStepCode, email: siEmail, expect: true},
		{step: poppy.FlowStepVerified, phone: siPhone, email: siEmail, expect: true},
		{step: poppy.FlowStepEmailCode, email: siEmail},
		{step: poppy.FlowStepEmailVerified, phone: siPhone, expect: true},
		{step: poppy.FlowStepApproving, phone: siPhone},
		{step: poppy.FlowStepApproving, email: siEmail},
		{step: poppy.FlowStepApproving, expect: true},
		{step: poppy.FlowStepApproving, phone: siPhone, email: siEmail, expect: true},
		{step: poppy.FlowStepPhone},
	} {
		if res := poppyAccountLost(&poppy.Flow{Step: tt.step, Phone: tt.phone, Email: tt.email}); res != tt.expect {
			t.Errorf("Wrong match. step: %s, expect: %t, got: %t", tt.step, tt.expect, res)
		}
	}
}

func Test_poppyStillSignedIn_signedOut(t *testing.T) {
	f := newSIFixture(t)
	if f.h.poppyStillSignedIn(context.Background(), &poppy.Access{PoppyID: uuid.FromStringOrNil(siPoppyPathID)}) {
		t.Errorf("Wrong match. a signed out request holds no sign-in")
	}
}

// Test_PoppySignIn_emailStorageFailures: a failure of the cache refuses the request or the send.
func Test_PoppySignIn_emailStorageFailures(t *testing.T) {
	broken := errors.New("cache is down")
	// the send takes the lease with the first write of the flow and releases it with the second
	failRelease := func(c *faultyCache) {
		writes := 0
		c.swapErr = func() error {
			writes++
			if writes > 1 {
				return broken
			}
			return nil
		}
	}

	tests := []struct {
		name  string
		fault func(c *faultyCache, mail *siMail)

		expect poppy.Screen
	}{
		{name: "the limits can not be read", fault: func(c *faultyCache, _ *siMail) { c.reserveErr = broken }, expect: poppy.ScreenCantSend},
		{name: "the limits can not be read, nor the flow written", fault: func(c *faultyCache, _ *siMail) { c.reserveErr = broken; failRelease(c) }, expect: poppy.ScreenTryAgain},
		{name: "refused by a limit, the flow not written", fault: func(c *faultyCache, _ *siMail) { c.refused = poppyLimitPhoneDay; failRelease(c) }, expect: poppy.ScreenTryAgain},
		{name: "not sent, the flow not written", fault: func(c *faultyCache, mail *siMail) { mail.err = broken; failRelease(c) }, expect: poppy.ScreenTryAgain},
		{name: "sent, the flow not written", fault: func(c *faultyCache, _ *siMail) { failRelease(c) }, expect: poppy.ScreenTryAgain},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, mail := emailFixture(t, false, true)
			start := f.start()
			tt.fault(f.faulty(), mail)

			f.screen(f.step(start, poppy.ActionSend, siEmail), tt.expect)
		})
	}
}

// Test_poppyMoveStep_refused: a flow that is sending a code is not moved, and a move that can not be
// stored is refused.
func Test_poppyMoveStep_refused(t *testing.T) {
	f, _ := emailFixture(t, true, true)

	sending := &poppySignInFlow{id: "x", flow: &poppy.Flow{Step: poppy.FlowStepEmail, SendingUntil: f.now.Add(time.Minute)}}
	if _, err := f.h.poppyMoveStep(context.Background(), sending, poppy.FlowStepPhone); !errors.Is(err, errPoppyFlowLost) {
		t.Errorf("Wrong match. expect: %v, got: %v", errPoppyFlowLost, err)
	}

	page := f.step(f.start(), poppy.ActionUseEmail, "")
	f.faulty().swapErr = func() error { return errors.New("cache is down") }
	f.screen(f.step(page, poppy.ActionUsePhone, ""), poppy.ScreenTryAgain)
}
