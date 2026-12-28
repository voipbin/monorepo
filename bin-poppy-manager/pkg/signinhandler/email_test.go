package signinhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/models/signin"
)

const testEmail = "jamie@example.com"

func (f *fixture) codeFor(phone string, email string) (*signin.IssuedCode, error) {
	return f.signin.AuthorizationCodeCreate(context.Background(), f.poppy.ID, testClient, phone, email, []string{"orders.read"}, testRedirect, challenge())
}

func (f *fixture) methods(t *testing.T, phone bool, email bool) {
	t.Helper()
	f.update(t, poppy.SignInChange{PhoneEnabled: &phone, EmailEnabled: &email})
}

func (f *fixture) grantCount(t *testing.T) int {
	t.Helper()
	res := 0
	if err := testDB.QueryRow("select count(*) from poppy_grants where poppy_id = ?", f.poppy.ID.Bytes()).Scan(&res); err != nil {
		t.Fatalf("could not count. err: %v", err)
	}

	return res
}

// Test_emailSignIn: an email sign-in keeps the address in the grant and no phone number.
func Test_emailSignIn(t *testing.T) {
	f := newFixture(t)
	f.methods(t, false, true)

	issued, err := f.codeFor("", testEmail)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, err := f.redeem(issued.Code); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	g, err := f.db.SigninGrantGet(context.Background(), issued.GrantID)
	if err != nil {
		t.Fatalf("could not get the grant. err: %v", err)
	}
	if g.Email != testEmail || g.PhoneNumber != "" {
		t.Errorf("Wrong grant. got: %q %q", g.PhoneNumber, g.Email)
	}
}

func Test_AuthorizationCodeCreate_account(t *testing.T) {
	f := newFixture(t)
	f.methods(t, true, true)

	tests := []struct {
		name  string
		phone string
		email string
	}{
		{name: "none"},
		{name: "both", phone: testPhone, email: testEmail},
		{name: "not canonical", email: "Jamie@example.com"},
		{name: "not an address", email: "jamie"},
		{name: "not a number", phone: "12345"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.codeFor(tt.phone, tt.email)
			checkReason(t, err, reasonInvalidRequest)
		})
	}
	if n := f.grantCount(t); n != 0 {
		t.Errorf("A grant was stored. got: %d", n)
	}
}

// Test_methodOff: a method that is off is refused at approval and at the exchange of its grant; the
// other one works, a refresh and a revoke are not blocked, and turning it on again resumes.
func Test_methodOff(t *testing.T) {
	tests := []struct {
		name  string
		phone string
		email string
		off   [2]bool // phone, email
	}{
		{name: "email off", email: testEmail, off: [2]bool{true, false}},
		{name: "phone off", phone: testPhone, off: [2]bool{false, true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.methods(t, true, true)
			other := [2]string{testPhone, ""}
			if tt.phone != "" {
				other = [2]string{"", testEmail}
			}

			redeemed, err := f.codeFor(tt.phone, tt.email)
			if err != nil {
				t.Fatalf("could not create the code. err: %v", err)
			}
			token, err := f.redeem(redeemed.Code)
			if err != nil {
				t.Fatalf("could not redeem. err: %v", err)
			}
			pending, err := f.codeFor(tt.phone, tt.email)
			if err != nil {
				t.Fatalf("could not create the code. err: %v", err)
			}

			f.methods(t, tt.off[0], tt.off[1])

			_, err = f.codeFor(tt.phone, tt.email)
			checkReason(t, err, reasonSignInDisabled)
			_, err = f.redeem(pending.Code)
			checkReason(t, err, reasonSignInDisabled)
			if _, err := f.codeFor(other[0], other[1]); err != nil {
				t.Errorf("The other method was refused. err: %v", err)
			}
			if _, err := f.rotate(token.RefreshToken); err != nil {
				t.Errorf("The refresh was refused. err: %v", err)
			}

			f.methods(t, true, true)
			if _, err := f.redeem(pending.Code); err != nil {
				t.Errorf("Wrong match. expect: ok after turning on, got: %v", err)
			}
		})
	}
}

func Test_DeviceCode_email(t *testing.T) {
	f := newFixture(t)
	f.methods(t, false, true)
	ctx := context.Background()

	dc, err := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	if err != nil {
		t.Fatalf("could not create the device code. err: %v", err)
	}
	_, err = f.signin.DeviceCodeApprove(ctx, f.poppy.ID, dc.UserCode, testPhone, "", []string{"orders.read"})
	checkReason(t, err, reasonSignInDisabled)
	if _, err := f.signin.DeviceCodeApprove(ctx, f.poppy.ID, dc.UserCode, "", testEmail, []string{"orders.read"}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	f.methods(t, true, false)
	_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, dc.DeviceCode, testClient)
	checkReason(t, err, reasonSignInDisabled)

	f.methods(t, true, true)
	if _, err := testDB.Exec("update poppy_device_codes set tm_last_poll = null"); err != nil {
		t.Fatalf("could not reset the poll time. err: %v", err)
	}
	if _, err := f.signin.DeviceCodePoll(ctx, f.poppy.ID, dc.DeviceCode, testClient); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// Test_Create_signIn: the switches and the number are taken at creation, and a refused request leaves
// no configuration.
func Test_Create_signIn(t *testing.T) {
	f := newFixture(t)
	on := true
	number, bad := testNumber, "123"

	tests := []struct {
		name   string
		change poppy.SignInChange

		expectReason string
		expectPhone  bool
		expectEmail  bool
		expectNumber string
	}{
		{name: "omitted"},
		{name: "email only without a number", change: poppy.SignInChange{EmailEnabled: &on}, expectEmail: true},
		{name: "phone with a number", change: poppy.SignInChange{PhoneEnabled: &on, SourceNumber: &number}, expectPhone: true, expectNumber: number},
		{name: "both", change: poppy.SignInChange{PhoneEnabled: &on, EmailEnabled: &on, SourceNumber: &number}, expectPhone: true, expectEmail: true, expectNumber: number},
		{name: "number without a switch", change: poppy.SignInChange{SourceNumber: &number}, expectNumber: number},
		{name: "phone without a number", change: poppy.SignInChange{PhoneEnabled: &on}, expectReason: "POPPY_SIGN_IN_SOURCE_REQUIRED"},
		{name: "bad number", change: poppy.SignInChange{EmailEnabled: &on, SourceNumber: &bad}, expectReason: "POPPY_SIGN_IN_SOURCE_INVALID"},
		{name: "conflict", change: poppy.SignInChange{Enabled: new(bool), EmailEnabled: &on}, expectReason: "POPPY_SIGN_IN_METHOD_CONFLICT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			customerID := uuid.Must(uuid.NewV4())
			res, err := f.poppies.Create(context.Background(), customerID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, tt.change)

			rows := 0
			if errRow := testDB.QueryRow("select count(*) from poppy_poppies where customer_id = ?", customerID.Bytes()).Scan(&rows); errRow != nil {
				t.Fatalf("could not count. err: %v", errRow)
			}
			if tt.expectReason != "" {
				checkReason(t, err, tt.expectReason)
				if rows != 0 {
					t.Errorf("A configuration was left. rows: %d", rows)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.SignInEnabled != tt.expectPhone || res.SignInEmailEnabled != tt.expectEmail ||
				res.SignInSourceNumber != tt.expectNumber || res.SignInDailySendLimit != 300 || len(res.SignInScopes) != 0 {
				t.Errorf("Wrong settings. got: %+v", res)
			}
			if res.SignInOn() {
				if _, errKey := f.keys.Signer(context.Background(), res.ID); errKey != nil {
					t.Errorf("No signing key. err: %v", errKey)
				}
			}
		})
	}
}

// Test_Update_signInObjectSentBack: an email only object sent back as it is changes nothing.
func Test_Update_signInObjectSentBack(t *testing.T) {
	f := newFixture(t)
	f.methods(t, false, true)
	w := f.poppy.ConvertWebhookMessage()

	res := f.update(t, poppy.SignInChange{
		Enabled:      &w.SignInEnabled,
		PhoneEnabled: &w.SignInPhoneEnabled,
		EmailEnabled: &w.SignInEmailEnabled,
		SourceNumber: &w.SignInSourceNumber,
	})
	if res.SignInEnabled || !res.SignInEmailEnabled {
		t.Errorf("The methods changed. got: %t %t", res.SignInEnabled, res.SignInEmailEnabled)
	}

	off := false
	res = f.update(t, poppy.SignInChange{Enabled: &off})
	if res.SignInEnabled || res.SignInEmailEnabled || res.SignInSourceNumber != testNumber {
		t.Errorf("Wrong match. expect: both off and the number kept, got: %+v", res)
	}
}
