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
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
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
	maxLiteralLen   = 64 // a value longer than a phone number or a code is not one of them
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
// shorter than 6 or longer than 64 characters are ignored. When the registry is full the values that
// expire first are dropped.
func Register(values ...string) {
	muRegistry.Lock()
	defer muRegistry.Unlock()

	now := nowFunc()
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < minLiteralLen || len(v) > maxLiteralLen {
			continue
		}

		if _, exist := registry[v]; !exist && len(registry) >= registryMaxSize {
			evict(now)
		}
		registry[v] = now.Add(registryTTL)
	}
}

// evict removes the expired values, and then a quarter of the values that expire first. The caller
// holds the lock.
func evict(now time.Time) {
	for k, exp := range registry {
		if now.After(exp) {
			delete(registry, k)
		}
	}
	if len(registry) < registryMaxSize {
		return
	}

	type item struct {
		key string
		exp time.Time
	}
	items := make([]item, 0, len(registry))
	for k, exp := range registry {
		items = append(items, item{k, exp})
	}
	sort.Slice(items, func(a, b int) bool { return items[a].exp.Before(items[b].exp) })
	for _, it := range items[:len(items)/4] {
		delete(registry, it.key)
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
	case []byte:
		str := string(t)
		res := replaceLiterals(str, lits)
		if res != str {
			return res, true
		}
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

	// fast path: the value holds nothing that can be redacted.
	if !mayHold(raw, lits) {
		return v, false
	}

	var tree any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // numbers keep their digits
	if err := dec.Decode(&tree); err != nil {
		return v, false
	}

	res, changed := walk(tree, lits)
	if !changed {
		return v, false
	}
	return res, true
}

// markers are the texts that a value must have to be changed by the structural rules.
var markers = [][]byte{
	[]byte(keyVerifyPhoneNumber),
	[]byte(keyMessageText),
	[]byte(typeSMSCodeIssue),
	[]byte(typeSMSCodeVerify),
}

// mayHold tells whether the JSON text may hold a value to redact. It is a cheap check; false
// negatives are not possible because the registered values are checked in both the plain and the
// JSON escaped form.
func mayHold(raw []byte, lits []string) bool {
	for _, m := range markers {
		if bytes.Contains(raw, m) {
			return true
		}
	}
	for _, lit := range lits {
		if bytes.Contains(raw, []byte(lit)) {
			return true
		}
		if esc, err := json.Marshal(lit); err == nil && bytes.Contains(raw, esc[1:len(esc)-1]) {
			return true
		}
	}
	return false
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

		// a registered value used as a key
		for k, elem := range t {
			if nk := replaceLiterals(k, lits); nk != k {
				delete(t, k)
				t[nk] = elem
				changed = true
			}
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
