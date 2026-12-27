package emailhandler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"

	"monorepo/bin-email-manager/models/email"
	"monorepo/bin-email-manager/pkg/dbhandler"
)

const (
	redactedTestAddress = "visitor@example.com"
	redactedTestSubject = "Code 482913"
	redactedTestContent = "Your verification code is 482913."
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func redactedTestDestinations() []commonaddress.Address {
	return []commonaddress.Address{{Type: commonaddress.TypeEmail, Target: redactedTestAddress}}
}

func Test_CreateRedacted(t *testing.T) {
	mc := gomock.NewController(t)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockSendgrid := NewMockEngineSendgrid(mc)
	mockMailgun := NewMockEngineMailgun(mc)
	h := &emailHandler{db: mockDB, reqHandler: mockReq, notifyHandler: mockNotify, utilHandler: mockUtil, engineSendgrid: mockSendgrid, engineMailgun: mockMailgun}

	logs := &lockedBuffer{}
	logrus.SetOutput(logs)
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetOutput(os.Stderr)
		logrus.SetLevel(logrus.InfoLevel)
	})

	customerID := uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001")
	id := uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000002")

	mockReq.EXPECT().CustomerV1CustomerGet(gomock.Any(), customerID).Return(&cucustomer.Customer{ID: customerID, IdentityVerificationStatus: cucustomer.IdentityVerificationStatusVerified}, nil)
	mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), customerID, gomock.Any(), "", 1).Return(true, nil)
	mockUtil.EXPECT().UUIDCreate().Return(id)

	var stored email.Email
	mockDB.EXPECT().EmailCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e *email.Email) error {
		stored = *e
		return nil
	})
	mockDB.EXPECT().EmailGet(gomock.Any(), id).DoAndReturn(func(context.Context, uuid.UUID) (*email.Email, error) {
		res := stored
		return &res, nil
	})
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), customerID, email.EventTypeCreated, gomock.Any()).Do(
		func(_ context.Context, _ uuid.UUID, _ string, e *email.Email) {
			if e.Subject != email.SubjectRedacted || e.Content != email.ContentRedacted {
				t.Errorf("Wrong match. the event holds the text: %+v", e)
			}
		}).AnyTimes()

	// the providers get the real text. Both fail and repeat what they got.
	echo := func(_ context.Context, e *email.Email) (string, error) {
		if e.Subject != redactedTestSubject || e.Content != redactedTestContent {
			t.Errorf("Wrong match. got: %q, %q", e.Subject, e.Content)
		}
		return "", fmt.Errorf("rejected %s: %s / %s / 482913", e.Destinations[0].Target, e.Subject, e.Content)
	}
	done := make(chan struct{})
	mockSendgrid.EXPECT().Send(gomock.Any(), gomock.Any()).DoAndReturn(echo)
	mockMailgun.EXPECT().Send(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, e *email.Email) (string, error) {
		defer close(done)
		return echo(ctx, e)
	})
	mockDB.EXPECT().EmailUpdateStatus(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	res, err := h.CreateRedacted(context.Background(), customerID, uuid.Nil, redactedTestDestinations(), redactedTestSubject, redactedTestContent)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Subject != email.SubjectRedacted || res.Content != email.ContentRedacted || stored.Subject != email.SubjectRedacted || stored.Content != email.ContentRedacted {
		t.Errorf("Wrong match. the record holds the text. res: %+v, stored: %+v", res, stored)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. not sent")
	}
	time.Sleep(100 * time.Millisecond)

	for _, secret := range []string{"482913", redactedTestAddress} {
		for _, line := range strings.Split(logs.String(), "\n") {
			if strings.Contains(line, "Could not send") && strings.Contains(line, secret) {
				t.Errorf("Wrong match. the log holds %q: %s", secret, line)
			}
		}
	}
}

func Test_CreateRedacted_errors(t *testing.T) {
	customerID := uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001")

	tests := []struct {
		name         string
		destinations []commonaddress.Address
		verified     bool
		balance      bool
		balanceErr   error
		status       cerrors.Status
	}{
		{"destination", []commonaddress.Address{{Type: commonaddress.TypeEmail, Target: "x"}}, true, true, nil, cerrors.StatusInvalidArgument},
		{"identity", redactedTestDestinations(), false, true, nil, cerrors.StatusFailedPrecondition},
		{"balance", redactedTestDestinations(), true, false, nil, cerrors.StatusPaymentRequired},
		{"balance check failed", redactedTestDestinations(), true, false, errors.New("down"), cerrors.StatusInternal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &emailHandler{reqHandler: mockReq}

			status := cucustomer.IdentityVerificationStatusVerified
			if !tt.verified {
				status = ""
			}
			mockReq.EXPECT().CustomerV1CustomerGet(gomock.Any(), customerID).Return(&cucustomer.Customer{ID: customerID, IdentityVerificationStatus: status}, nil).AnyTimes()
			mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), customerID, gomock.Any(), "", 1).Return(tt.balance, tt.balanceErr).AnyTimes()

			_, err := h.CreateRedacted(context.Background(), customerID, uuid.Nil, tt.destinations, redactedTestSubject, redactedTestContent)
			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Status != tt.status {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.status, err)
			}
		})
	}
}

func Test_scrub(t *testing.T) {
	e := &email.Email{Destinations: redactedTestDestinations(), Subject: redactedTestSubject, Content: redactedTestContent}

	got := scrubAddresses(`{"to":"visitor@example.com","cc":"Other <other@example.org>","status":400}`, e)
	if strings.Contains(got, "@") || !strings.Contains(got, "400") {
		t.Errorf("Wrong match. got: %s", got)
	}
	got = scrubContent("Your verification code is 482913. and 1234 of Code 482913", e)
	if strings.Contains(got, "482913") || strings.Contains(got, "1234") {
		t.Errorf("Wrong match. got: %s", got)
	}
}

func Test_Hook_sendgridEventIsNotLogged(t *testing.T) {
	logs := &lockedBuffer{}
	logrus.SetOutput(logs)
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetOutput(os.Stderr)
		logrus.SetLevel(logrus.InfoLevel)
	})

	h := &emailHandler{}
	_ = h.hookSendgrid(context.Background(), []byte(`[{"email":"visitor@example.com","event":"delivered","voipbin_message_id":"x"}]`))
	_ = h.hookSendgrid(context.Background(), []byte(`{"email":"visitor@example.com"`))
	if strings.Contains(logs.String(), "visitor@example.com") {
		t.Errorf("Wrong match. got: %s", logs.String())
	}
}

func Test_CreateRedacted_recordError(t *testing.T) {
	mc := gomock.NewController(t)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &emailHandler{db: mockDB, reqHandler: mockReq, utilHandler: mockUtil}

	mockReq.EXPECT().CustomerV1CustomerGet(gomock.Any(), gomock.Any()).Return(&cucustomer.Customer{IdentityVerificationStatus: cucustomer.IdentityVerificationStatusVerified}, nil)
	mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), gomock.Any(), gomock.Any(), "", 1).Return(true, nil)
	mockUtil.EXPECT().UUIDCreate().Return(uuid.Nil)
	mockDB.EXPECT().EmailCreate(gomock.Any(), gomock.Any()).Return(errors.New("down"))

	_, err := h.CreateRedacted(context.Background(), uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000001"), uuid.Nil, redactedTestDestinations(), "s", "c")
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Status != cerrors.StatusInternal {
		t.Errorf("Wrong match. got: %v", err)
	}

	refused := &sendRefusal{cause: errors.New("cause")}
	if refused.Error() != "cause" {
		t.Errorf("Wrong match. got: %s", refused.Error())
	}
}
