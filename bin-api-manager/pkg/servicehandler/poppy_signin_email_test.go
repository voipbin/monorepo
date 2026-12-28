package servicehandler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/poppy"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	ememail "monorepo/bin-email-manager/models/email"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmsignin "monorepo/bin-poppy-manager/models/signin"
)

const siEmail = "jamie.rivera@example.com"

var regSIEmailCode = regexp.MustCompile(`^([0-9]{6}) is your sign-in code for Harbor Outfitters\.\n`)

// siMail records the emails of a fixture. Nothing is sent.
type siMail struct {
	mu  sync.Mutex
	to  []string
	err error
}

// emailFixture is a fixture with the given methods whose email codes are recorded with the text codes.
func emailFixture(t *testing.T, phone bool, email bool) (*siFixture, *siMail) {
	t.Helper()
	f := newSIFixture(t)
	f.poppy.SignInEnabled = phone
	f.poppy.SignInEmailEnabled = email
	mail := &siMail{}

	f.req.EXPECT().EmailV1EmailSendRedacted(gomock.Any(), f.poppy.CustomerID, uuid.Nil, gomock.Any(), "Your sign-in code", gomock.Any()).
		DoAndReturn(func(_ context.Context, _ uuid.UUID, _ uuid.UUID, to []commonaddress.Address, _ string, content string) (*ememail.Email, error) {
			mail.mu.Lock()
			defer mail.mu.Unlock()
			if mail.err != nil {
				return nil, mail.err
			}
			m := regSIEmailCode.FindStringSubmatch(content)
			if m == nil || len(to) != 1 || to[0].Type != commonaddress.TypeEmail {
				t.Errorf("Wrong email. to: %v, content: %q", to, content)
				return &ememail.Email{}, nil
			}
			mail.to = append(mail.to, to[0].Target)
			f.mu.Lock()
			f.codes = append(f.codes, m[1])
			f.mu.Unlock()
			return &ememail.Email{}, nil
		}).AnyTimes()

	return f, mail
}

func (f *siFixture) setMethods(phone bool, email bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.poppy.SignInEnabled = phone
	f.poppy.SignInEmailEnabled = email
}

// toEmailCode starts a Direct flow of an email only configuration and sends a code.
func (f *siFixture) toEmailCode() *poppy.Page {
	f.t.Helper()
	res := f.start()
	f.screen(res, poppy.ScreenEmail)
	res = f.step(res, poppy.ActionSend, "  Jamie.Rivera@Example.com ")
	f.screen(res, poppy.ScreenCode)

	return res
}

func Test_PoppySignIn_emailDirect(t *testing.T) {
	f, mail := emailFixture(t, true, true)

	res := f.start()
	f.screen(res, poppy.ScreenChoose)
	res = f.step(res, poppy.ActionUseEmail, "")
	f.screen(res, poppy.ScreenEmail)
	if !res.Switch || res.Method != "email" {
		t.Errorf("Wrong page. got: %+v", res)
	}
	res = f.step(res, poppy.ActionSend, "  Jamie.Rivera@Example.com ")
	f.screen(res, poppy.ScreenCode)
	if res.Email != siEmail || res.Phone != "" || res.Method != "email" {
		t.Errorf("Wrong page. got: %+v", res)
	}
	if len(mail.to) != 1 || mail.to[0] != siEmail {
		t.Errorf("Wrong destination. got: %v", mail.to)
	}
	res = f.step(res, poppy.ActionVerify, f.lastCode())
	f.screen(res, poppy.ScreenApprove)

	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), f.poppy.ID, siClient, "", siEmail,
		[]string{"orders:read", "orders:cancel"}, siRedirect, siChallenge).Return(&pmsignin.IssuedCode{Code: "auth-code"}, nil)
	res = f.step(res, poppy.ActionApprove, "")
	f.screen(res, poppy.ScreenDone)
	if returnValues(t, res.ReturnURL).Get("code") != "auth-code" {
		t.Errorf("Wrong return URL. got: %s", res.ReturnURL)
	}
	if f.sent() != 1 || len(f.phones) != 0 {
		t.Errorf("Wrong sends. codes: %d, texts: %d", f.sent(), len(f.phones))
	}
}

func Test_PoppySignIn_emailDevice(t *testing.T) {
	f, _ := emailFixture(t, false, true)

	f.req.EXPECT().PoppyV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, siUserCode).Return(&pmsignin.DeviceRequest{
		ClientID: siClient, Scopes: []string{"orders:read"}, Status: pmsignin.DeviceCodeStatusPending,
	}, nil)
	f.req.EXPECT().PoppyV1PoppyDeviceCodeApprove(gomock.Any(), f.poppy.ID, siUserCode, "", siEmail, []string{"orders:read"}).
		Return(&pmsignin.DeviceRequest{ClientID: siClient}, nil)

	start, err := f.h.PoppyDeviceStart(context.Background(), siPoppyPathID, f.caller, siUserCode)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res := f.step(start, poppy.ActionLookup, siUserCode)
	f.screen(res, poppy.ScreenReview)
	res = f.step(res, poppy.ActionContinue, "")
	f.screen(res, poppy.ScreenEmail)
	res = f.step(res, poppy.ActionSend, siEmail)
	f.screen(res, poppy.ScreenCode)
	res = f.step(res, poppy.ActionVerify, f.lastCode())
	f.screen(res, poppy.ScreenDone)
}

func Test_PoppySignIn_emailInput(t *testing.T) {
	f, mail := emailFixture(t, false, true)

	res := f.step(f.start(), poppy.ActionSend, "jamie@example")
	f.screen(res, poppy.ScreenEmail)
	if res.Error != poppy.PageErrorInvalidEmail || res.EmailValue != "jamie@example" {
		t.Errorf("Wrong page. got: %+v", res)
	}

	mail.err = cerrors.InvalidArgument(commonoutline.ServiceNameEmailManager, "EMAIL_DESTINATION_INVALID", "no")
	res = f.step(res, poppy.ActionSend, siEmail)
	f.screen(res, poppy.ScreenEmail)
	if res.Error != poppy.PageErrorEmailNotSupported {
		t.Errorf("Wrong error. got: %s", res.Error)
	}

	mail.err = errors.New("email service is down")
	res = f.step(res, poppy.ActionSend, "other@example.com")
	f.screen(res, poppy.ScreenCantSend)
	if res.Method != "email" {
		t.Errorf("Wrong method. got: %s", res.Method)
	}
}

// Test_PoppySignIn_emailResend: a new code replaces the old one, and changing the address or the method
// does not reset the count of codes of the flow.
func Test_PoppySignIn_emailResend(t *testing.T) {
	f, _ := emailFixture(t, true, true)

	res := f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)
	f.advance(31 * time.Second)
	res = f.step(res, poppy.ActionResend, "")
	f.screen(res, poppy.ScreenCode)
	if res.Note != poppy.PageNoteResent || res.Email != siEmail {
		t.Errorf("Wrong page. got: %+v", res)
	}

	res = f.step(res, poppy.ActionChange, "")
	f.screen(res, poppy.ScreenEmail)
	res = f.step(res, poppy.ActionUsePhone, "")
	f.screen(res, poppy.ScreenPhone)
	res = f.step(res, poppy.ActionSend, "+1 (202) 555-0123")
	f.screen(res, poppy.ScreenCode)
	if res.Method != "phone" || res.Email != "" {
		t.Errorf("Wrong page. got: %+v", res)
	}

	res = f.step(res, poppy.ActionChange, "")
	res = f.step(res, poppy.ActionUseEmail, "")
	res = f.step(res, poppy.ActionSend, "another@example.com")
	if res.Screen == poppy.ScreenCode || f.sent() != 3 {
		t.Errorf("A fourth code was sent. screen: %s, sent: %d", res.Screen, f.sent())
	}
}

// Test_PoppySignIn_emailDailyLimit: both methods count against one daily limit, and the address limit
// counts "+" addresses together.
func Test_PoppySignIn_emailDailyLimit(t *testing.T) {
	f, _ := emailFixture(t, true, true)
	f.poppy.SignInDailySendLimit = 2

	f.screen(f.step(f.step(f.start(), poppy.ActionUsePhone, ""), poppy.ActionSend, "+1 (202) 555-0123"), poppy.ScreenCode)
	f.screen(f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail), poppy.ScreenCode)

	res := f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, "third@example.com")
	f.screen(res, poppy.ScreenDailyLimit)
	res = f.step(f.step(f.start(), poppy.ActionUsePhone, ""), poppy.ActionSend, "+1 (202) 555-0199")
	f.screen(res, poppy.ScreenDailyLimit)
	if f.sent() != 2 {
		t.Errorf("Wrong sends. got: %d", f.sent())
	}
}

func Test_PoppySignIn_emailPlusLimit(t *testing.T) {
	f, _ := emailFixture(t, false, true)

	f.screen(f.step(f.start(), poppy.ActionSend, "jamie+1@example.com"), poppy.ScreenCode)
	res := f.step(f.start(), poppy.ActionSend, "jamie+2@example.com")
	f.screen(res, poppy.ScreenEmail)
	if res.Error != poppy.PageErrorTooManyRequests || f.sent() != 1 {
		t.Errorf("Wrong match. got: %s, sent: %d", res.Error, f.sent())
	}
}

// Test_PoppySignIn_deviceReviewMethod: the request shown before sign-in names the accounts that may be
// shared.
func Test_PoppySignIn_deviceReviewMethod(t *testing.T) {
	for _, tt := range []struct {
		phone  bool
		email  bool
		expect string
	}{
		{phone: true, expect: "phone"},
		{email: true, expect: "email"},
		{phone: true, email: true, expect: poppy.PageMethodEither},
	} {
		f, _ := emailFixture(t, tt.phone, tt.email)
		f.req.EXPECT().PoppyV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, siUserCode).Return(&pmsignin.DeviceRequest{
			ClientID: siClient, Scopes: []string{"orders:read"}, Status: pmsignin.DeviceCodeStatusPending,
		}, nil)

		start, err := f.h.PoppyDeviceStart(context.Background(), siPoppyPathID, f.caller, siUserCode)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		res := f.step(start, poppy.ActionLookup, siUserCode)
		f.screen(res, poppy.ScreenReview)
		if res.Method != tt.expect {
			t.Errorf("Wrong method. phone: %t, email: %t, expect: %s, got: %s", tt.phone, tt.email, tt.expect, res.Method)
		}
	}
}

// Test_PoppySignIn_emailParallel: parallel submits of one flow send one email.
func Test_PoppySignIn_emailParallel(t *testing.T) {
	f, _ := emailFixture(t, false, true)
	start := f.start()

	wg := sync.WaitGroup{}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := f.h.PoppyAuthorizeStep(context.Background(), siPoppyPathID, f.caller, f.input(start, poppy.ActionSend, siEmail))
			if err != nil || res.Screen != poppy.ScreenCode {
				t.Errorf("Wrong match. got: %+v, %v", res, err)
			}
		}()
	}
	wg.Wait()

	if f.sent() != 1 {
		t.Errorf("Wrong sends. expect: 1, got: %d", f.sent())
	}
}

// Test_PoppySignIn_emailParallelLimit: parallel sends of separate flows do not pass the daily limit.
func Test_PoppySignIn_emailParallelLimit(t *testing.T) {
	f, _ := emailFixture(t, false, true)
	f.poppy.SignInDailySendLimit = 2
	pages := []*poppy.Page{}
	for range 6 {
		pages = append(pages, f.start())
	}

	wg := sync.WaitGroup{}
	for i, page := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			address := "parallel" + strconv.Itoa(i) + "@example.com"
			if _, err := f.h.PoppyAuthorizeStep(context.Background(), siPoppyPathID, f.caller, f.input(page, poppy.ActionSend, address)); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		}()
	}
	wg.Wait()

	if f.sent() != 2 {
		t.Errorf("Wrong sends. expect: 2, got: %d", f.sent())
	}
}

// Test_PoppySignIn_methodOff: a form of a method that was turned off is not acted on, and the flow goes on
// with the other method. With none left the flow ends.
func Test_PoppySignIn_methodOff(t *testing.T) {
	steps := []struct {
		name   string
		reach  func(f *siFixture) *poppy.Page
		action string
	}{
		{name: "verify", reach: func(f *siFixture) *poppy.Page {
			return f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)
		}, action: poppy.ActionVerify},
		{name: "resend", reach: func(f *siFixture) *poppy.Page {
			return f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)
		}, action: poppy.ActionResend},
		{name: "approve", reach: func(f *siFixture) *poppy.Page {
			res := f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)
			return f.step(res, poppy.ActionVerify, f.lastCode())
		}, action: poppy.ActionApprove},
		{name: "send", reach: func(f *siFixture) *poppy.Page { return f.step(f.start(), poppy.ActionUseEmail, "") }, action: poppy.ActionSend},
	}

	for _, tt := range steps {
		t.Run(tt.name, func(t *testing.T) {
			f, _ := emailFixture(t, true, true)
			page := tt.reach(f)
			sent := f.sent()

			f.setMethods(true, false)
			f.advance(31 * time.Second)
			res := f.step(page, tt.action, siEmail)
			f.screen(res, poppy.ScreenPhone)
			if res.Email != "" || res.Switch || f.sent() != sent {
				t.Errorf("Wrong page. got: %+v", res)
			}

			f.setMethods(false, false)
			f.screen(f.step(res, poppy.ActionSend, "+1 (202) 555-0123"), poppy.ScreenSignInOff)
		})
	}
}

// Test_PoppySignIn_accountLost: a flow that another version wrote back without the address ends.
func Test_PoppySignIn_accountLost(t *testing.T) {
	f, _ := emailFixture(t, true, true)
	res := f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)

	key := ""
	for _, k := range f.redis.Keys() {
		v, err := f.redis.Get(k)
		if err == nil && strings.Contains(v, siEmail) {
			key = k
			if errSet := f.redis.Set(k, strings.ReplaceAll(v, `,"email":"`+siEmail+`"`, "")); errSet != nil {
				t.Fatalf("could not set. err: %v", errSet)
			}
		}
	}
	if key == "" {
		t.Fatalf("could not find the flow")
	}

	res = f.step(res, poppy.ActionVerify, f.lastCode())
	f.screen(res, poppy.ScreenRequestExpired)
}

// Test_PoppySignIn_emailApprovalFailed: the flow goes back to the step before the approval.
func Test_PoppySignIn_emailApprovalFailed(t *testing.T) {
	f, _ := emailFixture(t, false, true)
	res := f.step(f.toEmailCode(), poppy.ActionVerify, f.lastCode())

	f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), gomock.Any(), gomock.Any(), "", siEmail, gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, errors.New("timeout"))
	res = f.step(res, poppy.ActionApprove, "")
	f.screen(res, poppy.ScreenApprove)
	if res.Note != poppy.PageNoteTryAgain || res.Email != siEmail {
		t.Errorf("Wrong page. got: %+v", res)
	}
}

// Test_PoppySignIn_emailDecline: the user can decline from every step of an email sign-in.
func Test_PoppySignIn_emailDecline(t *testing.T) {
	for _, reach := range []func(f *siFixture) *poppy.Page{
		func(f *siFixture) *poppy.Page { return f.start() },
		func(f *siFixture) *poppy.Page { return f.step(f.start(), poppy.ActionUseEmail, "") },
		func(f *siFixture) *poppy.Page {
			return f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)
		},
		func(f *siFixture) *poppy.Page {
			res := f.step(f.step(f.start(), poppy.ActionUseEmail, ""), poppy.ActionSend, siEmail)
			return f.step(res, poppy.ActionVerify, f.lastCode())
		},
	} {
		f, _ := emailFixture(t, true, true)
		f.screen(f.step(reach(f), poppy.ActionDecline, ""), poppy.ScreenDeclined)
	}
}

// Test_PoppySignIn_emailExposure: at debug level neither the address nor a code reaches a log line or a
// metric label.
func Test_PoppySignIn_emailExposure(t *testing.T) {
	buf := &bytes.Buffer{}
	level, out := logrus.GetLevel(), logrus.StandardLogger().Out
	logrus.SetLevel(logrus.DebugLevel)
	logrus.SetOutput(buf)
	defer func() { logrus.SetLevel(level); logrus.SetOutput(out) }()

	f, mail := emailFixture(t, false, true)
	res := f.toEmailCode()
	f.screen(f.step(res, poppy.ActionVerify, f.wrongCode()), poppy.ScreenCode)
	f.screen(f.step(res, poppy.ActionVerify, f.lastCode()), poppy.ScreenApprove)
	mail.err = errors.New("email service is down")
	f.step(f.start(), poppy.ActionSend, "other.person@example.com")

	secrets := []string{siEmail, "Jamie.Rivera", "other.person", f.codes[0]}
	logged := buf.String()
	if logged == "" {
		t.Errorf("Wrong match. expect: log lines")
	}
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("could not gather. err: %v", err)
	}
	labels := &strings.Builder{}
	for _, family := range families {
		for _, m := range family.GetMetric() {
			for _, l := range m.GetLabel() {
				_, _ = io.WriteString(labels, l.GetValue()+"\n")
			}
		}
	}
	for _, secret := range secrets {
		if strings.Contains(logged, secret) || strings.Contains(labels.String(), secret) {
			t.Errorf("Exposed: %q", secret)
		}
	}
}

func Test_poppyEmailText(t *testing.T) {
	const tail = "\n\nIt expires in 5 minutes. Do not share it.\nIf you did not ask for this code, you can ignore this email."
	nameless := poppySMSText("482913")

	tests := []struct {
		name         string
		organization string

		expect string
	}{
		{name: "a name", organization: "Example Dental", expect: "482913 is your sign-in code for Example Dental." + tail},
		{name: "an abbreviation", organization: "Example Inc.", expect: "482913 is your sign-in code for Example Inc." + tail},
		{name: "an exclamation mark", organization: "Example!", expect: "482913 is your sign-in code for Example!." + tail},
		{name: "several periods", organization: "Example...", expect: "482913 is your sign-in code for Example..." + tail},
		{name: "a space after a period", organization: "Example Inc. ", expect: "482913 is your sign-in code for Example Inc." + tail},
		{name: "a direction character after a period", organization: "Example Inc.\u202e", expect: "482913 is your sign-in code for Example Inc." + tail},
		{name: "line breaks and direction characters", organization: "Example\r\n\u202eDental\u2028Group", expect: "482913 is your sign-in code for Example Dental Group." + tail},
		{name: "a scheme", organization: "see https://x", expect: nameless},
		{name: "www", organization: "WWW.example", expect: nameless},
		{name: "a domain", organization: "pay at evil.example now", expect: nameless},
		{name: "a domain split by a direction character", organization: "evil.\u202ecom", expect: nameless},
		{name: "a decomposed letter in the domain", organization: "cafe\u0301.com", expect: nameless},
		{name: "a top level domain with marks", organization: "example.\u092d\u093e\u0930\u0924", expect: nameless},
		{name: "a full width dot", organization: "evil\uff0ecom", expect: nameless},
		{name: "an ideographic dot", organization: "evil\u3002com", expect: nameless},
		{name: "an address by numbers", organization: "192.0.2.10/login", expect: nameless},
		{name: "a telephone link", organization: "Call tel:+15550100100", expect: nameless},
		{name: "a colon after a word", organization: "Example Hotel: Downtown", expect: "482913 is your sign-in code for Example Hotel: Downtown." + tail},
		{name: "long", organization: strings.Repeat("a", 70), expect: "482913 is your sign-in code for " + strings.Repeat("a", 63) + "…." + tail},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := poppyEmailText(&pmpoppy.Poppy{OrganizationName: tt.organization, Name: "config"}, "482913")
			if res != tt.expect {
				t.Errorf("Wrong match.\nexpect: %q\ngot: %q", tt.expect, res)
			}
		})
	}
}
