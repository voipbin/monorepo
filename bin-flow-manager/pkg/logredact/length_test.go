package logredact

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/variable"
)

// The codes of 4 to 8 digits (the option code_length of sms_code_issue) are registered and redacted like the
// 6 digit code was.
func Test_Register_codeLengths(t *testing.T) {
	for _, code := range []string{"4821", "48213", "482135", "4821357", "48213570"} {
		t.Run(fmt.Sprintf("%d digits", len(code)), func(t *testing.T) {
			Reset()
			t.Cleanup(Reset)
			Register(code)

			if len(literals()) != 1 {
				t.Fatalf("Wrong match. expect: the code is registered, got: %v", literals())
			}

			tests := []struct {
				name   string
				in     string
				expect string
			}{
				{"alone", code, Redacted},
				{"in a sentence", "code " + code + ", ok", "code " + Redacted + ", ok"},
				{"before a period", "code is " + code + ".", "code is " + Redacted + "."},
				{"inside a longer number", "id 1" + code + "7", "id 1" + code + "7"},
				{"inside an id", "a1b-" + code + "ef-x", "a1b-" + code + "ef-x"},
				{"in a decimal number", "0." + code, "0." + code},
				{"twice", code + " " + code, Redacted + " " + Redacted},
				{"nothing", "no secret here", "no secret here"},
			}
			for _, tt := range tests {
				if got := current().replace(tt.in); got != tt.expect {
					t.Errorf("Wrong match. %s. expect: %s, got: %s", tt.name, tt.expect, got)
				}
			}

			// the structured entries, in the log of the logger of the service
			l, buf := testLogger(t)
			Register(code)
			l.WithField("text", "sent "+code).WithField("act", map[string]any{"b": code}).Debugf("typed %s", code)
			if strings.Contains(buf.String(), code) {
				t.Errorf("Wrong match. expect: %q is redacted, got: %s", code, buf.String())
			}
		})
	}
}

func Test_Register_tooShortCode(t *testing.T) {
	Reset()
	t.Cleanup(Reset)

	Register("123", " 12 ")
	if len(literals()) != 0 {
		t.Errorf("Wrong match. expect: values shorter than 4 are not registered, got: %v", literals())
	}
}

// A 4 digit value and an 8 digit value share the prefix of the index: the longest match wins at a position.
func Test_replace_samePrefix(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	Register("1234", "12345678")

	tests := []struct {
		in     string
		expect string
	}{
		{"12345678", Redacted},
		{"1234", Redacted},
		{"1234 and 12345678", Redacted + " and " + Redacted},
		{"12345", "12345"},
	}
	for _, tt := range tests {
		if got := current().replace(tt.in); got != tt.expect {
			t.Errorf("Wrong match. in: %s, expect: %s, got: %s", tt.in, tt.expect, got)
		}
	}
}

// The text of the visitor that is a code of 4 to 8 digits is masked in the variables, as the 6 digit text was.
func Test_Fire_variables_codeShapes(t *testing.T) {
	tests := []struct {
		text string
		gone bool
	}{
		{"4821", true},
		{"48213", true},
		{"482135", true},
		{"4821357", true},
		{"48213570", true},
		{" 4821 ", true},
		{"482", false},
		{"hello 4821", false},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			l, buf := testLogger(t)
			l.WithField("variable", &variable.Variable{Variables: map[string]string{"voipbin.conversation_message.text": tt.text}}).Debug("x")

			has := strings.Contains(buf.String(), strings.TrimSpace(tt.text))
			if tt.gone && has {
				t.Errorf("Wrong match. expect: %q is masked, got: %s", tt.text, buf.String())
			}
			if !tt.gone && !has {
				t.Errorf("Wrong match. expect: %q stays, got: %s", tt.text, buf.String())
			}
		})
	}
}

// Phone numbers share a 4 byte prefix of the index (+821 for most numbers of one country) where they shared 6 bytes
// before. This is the worst case of the index for a text that holds such a prefix: the registry is full of numbers (both
// forms of 2,048 numbers) and one log entry of about 200 characters holds the prefix once.
func Benchmark_Fire_phonePrefix_fullRegistry(b *testing.B) {
	Reset()
	for i := 0; i < registryMaxSize/2; i++ {
		Register(fmt.Sprintf("+8210%08d", i), fmt.Sprintf("+82 10-%04d-%04d", i/10000, i%10000))
	}
	h := New()
	msg := "The caller +82100000000 reached the queue and the flow continues with the next action of the customer. " +
		strings.Repeat("padding ", 12)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e := &logrus.Entry{Message: msg, Data: logrus.Fields{"activeflow_id": "x"}}
		_ = h.Fire(e)
	}
}

func Test_phonePrefix_registryIsFull(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	for i := 0; i < registryMaxSize/2; i++ {
		Register(fmt.Sprintf("+8210%08d", i), fmt.Sprintf("+82 10-%04d-%04d", i/10000, i%10000))
	}
	if got := len(literals()); got != registryMaxSize {
		t.Fatalf("Wrong match. expect: %d, got: %d", registryMaxSize, got)
	}

}
