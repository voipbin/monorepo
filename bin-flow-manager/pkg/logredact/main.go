// Package logredact keeps the values of the webchat SMS verification actions (sms_code_issue,
// sms_code_verify) out of the logs of bin-flow-manager. The values are the full phone number, the
// code that was sent and the code that the visitor entered.
//
// The service logs the substituted action options and the whole variable maps at debug level and
// the level is not configurable, so the values are removed in a logrus hook just before an entry is
// formatted. The hook changes only the entries that hold such a value. It changes neither the log
// level nor any other field of any other entry.
package logredact

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sirupsen/logrus"
)

// Redacted is the text that replaces a value.
const Redacted = "[REDACTED]"

const (
	keyVerifyPhoneNumber = "verify.phone_number"
	keyMessageText       = "voipbin.conversation_message.text"

	typeSMSCodeIssue  = "sms_code_issue"
	typeSMSCodeVerify = "sms_code_verify"

	optionPhoneNumber = "phone_number"
	optionCode        = "code"

	registryTTL     = 2 * time.Hour
	registryMaxSize = 4096
	minLiteralLen   = 6
)

var (
	// shapes of the visitor message text that the actions consume: a phone number with the
	// country code, or a 6 digit code. Other message texts are not touched.
	regexPhoneShape = regexp.MustCompile(`^\s*\+[\d\s\-().]{6,24}\s*$`)
	regexCodeShape  = regexp.MustCompile(`^\s*\d{6}\s*$`)
)

var (
	muRegistry sync.Mutex
	registry   = map[string]time.Time{} // literal value -> expire time
	nowFunc    = time.Now
)

// Register makes the given values redacted wherever they appear in a log entry for a while. Values
// shorter than 6 characters are ignored.
func Register(values ...string) {
	muRegistry.Lock()
	defer muRegistry.Unlock()

	now := nowFunc()
	if len(registry) >= registryMaxSize {
		for k, exp := range registry {
			if now.After(exp) {
				delete(registry, k)
			}
		}
		if len(registry) >= registryMaxSize {
			// fail closed on the content: the oldest knowledge is dropped, not the new value.
			registry = map[string]time.Time{}
		}
	}

	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < minLiteralLen {
			continue
		}
		registry[v] = now.Add(registryTTL)
	}
}

// Reset clears the registered values. It is for the tests.
func Reset() {
	muRegistry.Lock()
	defer muRegistry.Unlock()
	registry = map[string]time.Time{}
}

func literals() []string {
	muRegistry.Lock()
	defer muRegistry.Unlock()

	now := nowFunc()
	res := make([]string, 0, len(registry))
	for k, exp := range registry {
		if now.After(exp) {
			delete(registry, k)
			continue
		}
		res = append(res, k)
	}
	return res
}

// Hook is the logrus hook.
type Hook struct{}

// New returns the hook.
func New() *Hook {
	return &Hook{}
}

// Levels returns all levels.
func (h *Hook) Levels() []logrus.Level {
	return logrus.AllLevels
}

// Fire redacts the entry. The entry is a copy that logrus made for this log call.
func (h *Hook) Fire(e *logrus.Entry) error {
	lits := literals()

	if msg := replaceLiterals(e.Message, lits); msg != e.Message {
		e.Message = msg
	}

	for k, v := range e.Data {
		if red, changed := redactValue(v, lits); changed {
			e.Data[k] = red
		}
	}

	return nil
}

// redactValue returns the redacted value and whether anything was changed.
func redactValue(v any, lits []string) (any, bool) {
	switch t := v.(type) {
	case nil:
		return v, false
	case string:
		res := replaceLiterals(t, lits)
		return res, res != t
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return v, false
	case error:
		msg := t.Error()
		res := replaceLiterals(msg, lits)
		if res != msg {
			return res, true
		}
		return v, false
	}

	raw, err := json.Marshal(v)
	if err != nil {
		return v, false
	}

	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return v, false
	}

	res, changed := walk(tree, lits)
	if !changed {
		return v, false
	}
	return res, true
}

// walk redacts a decoded JSON tree.
func walk(node any, lits []string) (any, bool) {
	switch t := node.(type) {
	case string:
		res := replaceLiterals(t, lits)
		return res, res != t

	case []any:
		changed := false
		for i, elem := range t {
			if res, c := walk(elem, lits); c {
				t[i] = res
				changed = true
			}
		}
		return t, changed

	case map[string]any:
		changed := false

		isSMSCodeAction := false
		if typ, ok := t["type"].(string); ok && (typ == typeSMSCodeIssue || typ == typeSMSCodeVerify) {
			isSMSCodeAction = true
		}

		for k, elem := range t {
			if s, ok := elem.(string); ok && shouldMaskKey(k, s) {
				t[k] = Redacted
				changed = true
				continue
			}

			if isSMSCodeAction && k == "option" {
				if opt, ok := elem.(map[string]any); ok {
					for ok2, ov := range opt {
						if s, ok3 := ov.(string); ok3 && (ok2 == optionPhoneNumber || ok2 == optionCode) && s != "" && !strings.Contains(s, "${") {
							opt[ok2] = Redacted
							changed = true
						}
					}
				}
			}

			if res, c := walk(t[k], lits); c {
				t[k] = res
				changed = true
			}
		}
		return t, changed
	}

	return node, false
}

// shouldMaskKey tells whether the value of the key of a variable map is one of the values.
func shouldMaskKey(key, val string) bool {
	if val == "" || val == Redacted || strings.Contains(val, "${") {
		return false
	}

	switch key {
	case keyVerifyPhoneNumber:
		return true
	case keyMessageText:
		return regexPhoneShape.MatchString(val) || regexCodeShape.MatchString(val)
	}

	return false
}

// replaceLiterals replaces the registered values in the text. A value is replaced only when the
// characters around it are not letters or digits, so ids and numbers that merely contain the same
// digits stay as they are.
func replaceLiterals(s string, lits []string) string {
	for _, lit := range lits {
		if !strings.Contains(s, lit) {
			continue
		}

		var b strings.Builder
		rest := s
		for {
			idx := strings.Index(rest, lit)
			if idx < 0 {
				b.WriteString(rest)
				break
			}

			end := idx + len(lit)
			if boundary(rest, idx, end) {
				b.WriteString(rest[:idx])
				b.WriteString(Redacted)
			} else {
				b.WriteString(rest[:end])
			}
			rest = rest[end:]
		}
		s = b.String()
	}

	return s
}

// boundary tells whether the match at [start, end) of s has no letter or digit next to it.
func boundary(s string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:start])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	if end < len(s) {
		r, _ := utf8.DecodeRuneInString(s[end:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
