package logredact

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/variable"
)

const (
	testPhone = "+12025550123"
	testCode  = "987654"
)

func testLogger(t *testing.T) (*logrus.Logger, *bytes.Buffer) {
	t.Helper()
	Reset()
	t.Cleanup(Reset)

	buf := &bytes.Buffer{}
	l := logrus.New()
	l.SetOutput(buf)
	l.SetLevel(logrus.DebugLevel)
	l.SetFormatter(&logrus.JSONFormatter{})
	l.AddHook(New())
	return l, buf
}

func Test_Fire_variables(t *testing.T) {
	tests := []struct {
		name       string
		vars       map[string]string
		wantGone   []string
		wantStay   []string
		useVarType bool
	}{
		{
			name:     "verify phone number key",
			vars:     map[string]string{"verify.phone_number": testPhone, "verify.state": "verified", "other": "keep-me"},
			wantGone: []string{testPhone},
			wantStay: []string{"verified", "keep-me"},
		},
		{
			name:     "collected phone number key",
			vars:     map[string]string{"voipbin.collect.phone_number": testPhone, "other": "keep-me"},
			wantGone: []string{testPhone},
			wantStay: []string{"keep-me"},
		},
		{
			name:     "collected phone number that is a template or empty",
			vars:     map[string]string{"voipbin.collect.phone_number": "${x}"},
			wantStay: []string{"${x}"},
		},
		{
			name:       "variable struct",
			vars:       map[string]string{"verify.phone_number": testPhone, "other": "keep-me"},
			wantGone:   []string{testPhone},
			wantStay:   []string{"keep-me"},
			useVarType: true,
		},
		{
			name:     "message text with a phone shape",
			vars:     map[string]string{"voipbin.conversation_message.text": "+1 202 555 0123", "x": "keep-me"},
			wantGone: []string{"+1 202 555 0123"},
			wantStay: []string{"keep-me"},
		},
		{
			name:     "message text with a code shape",
			vars:     map[string]string{"voipbin.conversation_message.text": " " + testCode},
			wantGone: []string{testCode},
		},
		{
			name:     "other message text is not touched",
			vars:     map[string]string{"voipbin.conversation_message.text": "hello, I need help with my order 12345678"},
			wantStay: []string{"hello, I need help with my order 12345678"},
		},
		{
			name:     "empty and template values are not touched",
			vars:     map[string]string{"verify.phone_number": "", "voipbin.conversation_message.text": "${x}"},
			wantStay: []string{"${x}"},
		},
		{
			name:     "other variables with phone numbers keep their log",
			vars:     map[string]string{"voipbin.call.source.target": "+14155550100"},
			wantStay: []string{"+14155550100"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, buf := testLogger(t)

			if tt.useVarType {
				l.WithField("variable", &variable.Variable{Variables: tt.vars}).Debug("x")
			} else {
				l.WithField("variables", tt.vars).Debug("x")
			}

			out := buf.String()
			for _, s := range tt.wantGone {
				if strings.Contains(out, s) {
					t.Errorf("Wrong match. expect: %q is redacted, got: %s", s, out)
				}
			}
			for _, s := range tt.wantStay {
				if !strings.Contains(out, s) {
					t.Errorf("Wrong match. expect: %q stays, got: %s", s, out)
				}
			}
		})
	}
}

func Test_Fire_variables_originalUnchanged(t *testing.T) {
	l, _ := testLogger(t)

	vars := map[string]string{"verify.phone_number": testPhone}
	l.WithField("variables", vars).Debug("x")

	if vars["verify.phone_number"] != testPhone {
		t.Errorf("Wrong match. expect: the caller map is not changed, got: %v", vars)
	}
}

func Test_Fire_actions(t *testing.T) {
	tests := []struct {
		name     string
		act      action.Action
		wantGone []string
		wantStay []string
	}{
		{
			name:     "issue option",
			act:      action.Action{Type: action.TypeSMSCodeIssue, Option: map[string]any{"phone_number": testPhone, "message": "Acme says hello"}},
			wantGone: []string{testPhone, "Acme says hello"},
			wantStay: []string{"phone_number", "message"},
		},
		{
			name:     "issue message with the code placeholder is masked as a whole",
			act:      action.Action{Type: action.TypeSMSCodeIssue, Option: map[string]any{"message": "Acme code ${verify.code} for +120****0123"}},
			wantGone: []string{"Acme code", "+120****0123"},
		},
		{
			name:     "sms_verification message is masked as a whole, the prompts are templates and stay",
			act:      action.Action{Type: action.TypeSMSVerification, Option: map[string]any{"message": "Acme code ${verify.code}", "prompts": map[string]any{"ask_phone": "Number please"}}},
			wantGone: []string{"Acme code"},
			wantStay: []string{"Number please"},
		},
		{
			name:     "message of another action is not masked",
			act:      action.Action{Type: action.TypeSleep, Option: map[string]any{"message": "plain text of another action"}},
			wantStay: []string{"plain text of another action"},
		},
		{
			name:     "verify option",
			act:      action.Action{Type: action.TypeSMSCodeVerify, Option: map[string]any{"code": testCode}},
			wantGone: []string{testCode},
		},
		{
			name:     "template is not a secret",
			act:      action.Action{Type: action.TypeSMSCodeVerify, Option: map[string]any{"code": "${voipbin.conversation_message.text}"}},
			wantStay: []string{"${voipbin.conversation_message.text}"},
		},
		{
			name:     "other action keeps its option",
			act:      action.Action{Type: action.TypeSleep, Option: map[string]any{"code": testCode, "phone_number": testPhone}},
			wantStay: []string{testCode, testPhone},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, buf := testLogger(t)

			act := tt.act
			l.WithField("action", &act).Debug("x")
			l.WithField("executed", []action.Action{tt.act}).Debug("y")

			out := buf.String()
			for _, s := range tt.wantGone {
				if strings.Contains(out, s) {
					t.Errorf("Wrong match. expect: %q is redacted, got: %s", s, out)
				}
			}
			for _, s := range tt.wantStay {
				if !strings.Contains(out, s) {
					t.Errorf("Wrong match. expect: %q stays, got: %s", s, out)
				}
			}
		})
	}
}

func Test_Fire_registered(t *testing.T) {
	l, buf := testLogger(t)

	Register("+1 202 555 0123", testPhone, testCode, "abc") // "abc" is too short and is ignored

	l.WithField("a", "text "+testPhone+" end").
		WithField("err", errors.New("failed for "+testCode)).
		WithField("n", 5).
		WithField("act", &action.Action{Type: action.TypeSleep, Option: map[string]any{"text": "Your number is " + testPhone + "."}}).
		Debugf("message with %s and +1 202 555 0123 and abc", testCode)

	out := buf.String()
	for _, s := range []string{testPhone, testCode, "+1 202 555 0123"} {
		if strings.Contains(out, s) {
			t.Errorf("Wrong match. expect: %q is redacted, got: %s", s, out)
		}
	}
	if !strings.Contains(out, "and abc") {
		t.Errorf("Wrong match. expect: short values are not registered, got: %s", out)
	}
}

func Test_Fire_bytesKeysAndNumbers(t *testing.T) {
	l, buf := testLogger(t)
	Register(testPhone, testCode)

	l.WithField("raw", []byte("code "+testCode+" ok")).
		WithField("by_key", map[string]int{testPhone: 1}).
		WithField("nested", map[string]any{"big": int64(9007199254740993), "text": testPhone}).
		Debug("x")

	out := buf.String()
	for _, s := range []string{testPhone, testCode} {
		if strings.Contains(out, s) {
			t.Errorf("Wrong match. expect: %q is redacted, got: %s", s, out)
		}
	}
	if !strings.Contains(out, "9007199254740993") {
		t.Errorf("Wrong match. expect: the digits of a number are kept, got: %s", out)
	}
}

func Test_Fire_nothingToRedact(t *testing.T) {
	l, buf := testLogger(t)
	Register(testCode)

	type plain struct {
		Name string `json:"name"`
		N    int64  `json:"n"`
	}
	l.WithField("v", &plain{Name: "a", N: 9007199254740993}).Debug("x")

	if !strings.Contains(buf.String(), "9007199254740993") {
		t.Errorf("Wrong match. expect: the value is logged as it is, got: %s", buf.String())
	}
}

func Test_Register_evictKeepsNewestAndIgnoresLong(t *testing.T) {
	Reset()
	t.Cleanup(func() {
		Reset()
		nowFunc = time.Now
	})

	base := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	step := 0
	nowFunc = func() time.Time { step++; return base.Add(time.Duration(step) * time.Millisecond) }

	Register(strings.Repeat("9", maxLiteralLen+1))
	if len(literals()) != 0 {
		t.Errorf("Wrong match. expect: a long value is ignored")
	}

	for i := 0; i < registryMaxSize; i++ {
		Register("value-" + time.Duration(i).String())
	}
	if len(literals()) != registryMaxSize {
		t.Fatalf("Wrong match. expect: %d, got: %d", registryMaxSize, len(literals()))
	}

	Register("newest-value")
	got := map[string]bool{}
	for _, l := range literals() {
		got[l] = true
	}
	if !got["newest-value"] {
		t.Errorf("Wrong match. expect: the newest value is kept")
	}
	if got["value-"+time.Duration(0).String()] {
		t.Errorf("Wrong match. expect: the value that expires first is dropped")
	}
	if !got["value-"+time.Duration(registryMaxSize-1).String()] {
		t.Errorf("Wrong match. expect: the recent values are kept")
	}
}

func Test_replace_boundary(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	Register(testCode, testPhone)

	tests := []struct {
		name   string
		in     string
		expect string
	}{
		{"code alone", testCode, Redacted},
		{"code in a sentence", "code " + testCode + ", ok", "code " + Redacted + ", ok"},
		{"code inside a longer number", "id 1" + testCode + "7", "id 1" + testCode + "7"},
		{"code inside an id", "a1b-" + testCode + "ef-x", "a1b-" + testCode + "ef-x"},
		{"code twice", testCode + " " + testCode, Redacted + " " + Redacted},
		{"code, one hit and one inside a number", testCode + " 9" + testCode, Redacted + " 9" + testCode},
		{"code in a decimal number", "0." + testCode, "0." + testCode},
		{"code before a sentence period", "code is " + testCode + ".", "code is " + Redacted + "."},
		{"phone with letters around", "tel:" + testPhone + "x", "tel:" + Redacted + "x"},
		{"phone with korean particle", "번호" + testPhone + "로", "번호" + Redacted + "로"},
		{"phone followed by a digit", testPhone + "9", testPhone + "9"},
		{"nothing", "no secret here", "no secret here"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := current().replace(tt.in)
			if got != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, got)
			}
		})
	}
}

func Test_Fire_numberOptionAndDomesticPhone(t *testing.T) {
	l, buf := testLogger(t)

	l.WithField("action", &action.Action{Type: action.TypeSMSCodeVerify, Option: map[string]any{"code": 654321}}).Debug("x")
	l.WithField("variables", map[string]string{
		"voipbin.conversation_message.text": "010-1234-5678",
		"other":                             "keep-me",
	}).Debug("y")
	l.WithField("variables", map[string]string{"voipbin.conversation_message.text": "order 1234567"}).Debug("z")

	out := buf.String()
	for _, s := range []string{"654321", "010-1234-5678"} {
		if strings.Contains(out, s) {
			t.Errorf("Wrong match. expect: %q is redacted, got: %s", s, out)
		}
	}
	for _, s := range []string{"keep-me", "order 1234567"} {
		if !strings.Contains(out, s) {
			t.Errorf("Wrong match. expect: %q stays, got: %s", s, out)
		}
	}
}

func Test_Register_expireAndCap(t *testing.T) {
	Reset()
	t.Cleanup(func() {
		Reset()
		nowFunc = time.Now
	})

	base := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	nowFunc = func() time.Time { return base }
	Register(testCode)
	if got := literals(); len(got) != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d", len(got))
	}

	nowFunc = func() time.Time { return base.Add(registryTTL + time.Second) }
	if got := literals(); len(got) != 0 {
		t.Errorf("Wrong match. expect: expired, got: %d", len(got))
	}

	// the cap: the newest value is always kept.
	nowFunc = func() time.Time { return base }
	for i := 0; i < registryMaxSize+10; i++ {
		Register("value-" + strings.Repeat("x", 3) + string(rune('a'+i%26)) + time.Duration(i).String())
	}
	Register("999888")
	found := false
	for _, l := range literals() {
		if l == "999888" {
			found = true
		}
	}
	if !found {
		t.Errorf("Wrong match. expect: the newest value is kept")
	}
	if len(literals()) > registryMaxSize {
		t.Errorf("Wrong match. expect: at most %d values, got: %d", registryMaxSize, len(literals()))
	}
}

func Test_Hook_levels(t *testing.T) {
	if got := New().Levels(); len(got) != len(logrus.AllLevels) {
		t.Errorf("Wrong match. expect: all levels, got: %v", got)
	}
}

func Benchmark_Fire_plainAction(b *testing.B) {
	benchmarkFire(b, 2)
}

func Benchmark_Fire_plainAction_fullRegistry(b *testing.B) {
	benchmarkFire(b, registryMaxSize)
}

func benchmarkFire(b *testing.B, registered int) {
	Reset()
	for i := 0; i < registered; i++ {
		Register("+1202555" + time.Duration(1000+i).String())
	}
	h := New()
	act := &action.Action{Type: action.TypeSleep, Option: map[string]any{"duration": 1000, "text": "hello"}}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e := &logrus.Entry{Message: "Executing action handle.", Data: logrus.Fields{"action": act, "activeflow_id": "x"}}
		_ = h.Fire(e)
	}
}

func Test_poppySignInValues(t *testing.T) {
	Reset()
	defer Reset()

	history := `[{"role":"user","text":"my order ${x} <1234>","created_at":"2026-01-01T00:00:00Z"}]`
	phone := "+15550000001"
	RegisterSensitive("voipbin.poppy.history", history)
	RegisterSensitive("voipbin.poppy.phone_number", phone)
	RegisterSensitive("voipbin.poppy.scope", "orders:read")

	buf := &bytes.Buffer{}
	logger := logrus.New()
	logger.SetOutput(buf)
	logger.SetFormatter(&logrus.JSONFormatter{})
	logger.SetLevel(logrus.DebugLevel)
	logger.AddHook(New())

	logger.WithField("variables", map[string]string{"voipbin.poppy.history": "unregistered ${y} text", "voipbin.poppy.phone_number": "+15550000099"}).Debug("keys")
	logger.WithField("option", map[string]any{"text": "history: " + history, "to": phone}).Debug("substituted " + phone)
	logger.WithField("scope", "orders:read").Debug("scope")

	got := buf.String()
	for _, secret := range []string{"unregistered", "+15550000099", "my order", phone} {
		if strings.Contains(got, secret) {
			t.Errorf("Wrong match. a sign-in value is in the log: %s", secret)
		}
	}
	if !strings.Contains(got, "orders:read") {
		t.Errorf("Wrong match. another value was redacted: %s", got)
	}
}

func Test_RegisterSensitive_poppyEmail(t *testing.T) {
	const address = "poppy-user@example.com"

	if !shouldMaskKey("voipbin.poppy.email", address) || shouldMaskKey("voipbin.poppy.email", "") {
		t.Errorf("Wrong match. the address of a sign-in is data of the system")
	}

	RegisterSensitive("voipbin.poppy.email", address)
	buf := &bytes.Buffer{}
	logger := logrus.New()
	logger.SetOutput(buf)
	logger.SetFormatter(&logrus.JSONFormatter{})
	logger.SetLevel(logrus.DebugLevel)
	logger.AddHook(New())
	logger.WithField("variables", map[string]string{"voipbin.poppy.email": "other.user@example.com"}).Debug("Set " + address)
	if res := buf.String(); strings.Contains(res, address) || strings.Contains(res, "other.user") {
		t.Errorf("Wrong match. the address is logged: %s", res)
	}
}
