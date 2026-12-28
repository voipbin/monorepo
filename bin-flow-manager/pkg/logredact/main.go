// Package logredact keeps the values of the webchat SMS verification actions (sms_code_issue,
// sms_code_verify) out of the logs of bin-flow-manager. The values are the full phone number, the
// code that was sent and the code that the visitor entered. It does the same for the phone number and
// the history of a Poppy sign-in.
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

	"monorepo/bin-flow-manager/models/verification"
)

// Redacted is the text that replaces a value.
const Redacted = "[REDACTED]"

const (
	keyVerifyPhoneNumber = "verify.phone_number"
	keyMessageText       = "voipbin.conversation_message.text"
	keyCollectPhone      = "voipbin.collect.phone_number"
	keyPoppyPhoneNumber  = "voipbin.poppy.phone_number"
	keyPoppyHistory      = "voipbin.poppy.history"
	keyPoppyEmail        = "voipbin.poppy.email"
	keyVerifyEmail       = "verify.email"
	keyCollectEmail      = "voipbin.collect.email"

	typeSMSCodeIssue    = "sms_code_issue"
	typeSMSCodeVerify   = "sms_code_verify"
	typeSMSVerification = "sms_verification"
	typeEmailVerify     = "email_verification"
	typeVisitorVerify   = "visitor_verification"

	optionPhoneNumber = "phone_number"
	optionCode        = "code"
	optionMessage     = "message"
	optionEmail       = "email"
	optionSubject     = "subject"

	registryTTL     = 2 * time.Hour
	registryMaxSize = 4096
	minLiteralLen   = 4  // the shortest code (4 digits). It is also the length of the prefix that the scan looks up
	maxLiteralLen   = 64 // a value longer than a phone number or a code is not one of them
	maxEmailLen     = verification.EmailAddressMaxLength

	maxLongLiteralLen = 16 << 10 // the limit of the history in RegisterSensitive, above the size of a Poppy history
)

var (
	// shapes of the visitor message text that the actions consume: a phone number (with or without
	// the country code and separators, at least 7 digits) or a code of 4 to 8 digits. Other message texts
	// are not touched.
	regexPhoneShape = regexp.MustCompile(`^\s*\+?[\d\s\-().]{7,24}\s*$`)
	regexCodeShape  = regexp.MustCompile(`^\s*\d{4,8}\s*$`)
	regexDigit      = regexp.MustCompile(`\d`)
	regexEmail      = regexp.MustCompile(verification.EmailPattern)
)

// markers are the texts that a value must have to be changed by the structural rules.
var markers = [][]byte{
	[]byte(keyVerifyPhoneNumber),
	[]byte(keyMessageText),
	[]byte(keyCollectPhone),
	[]byte(keyPoppyPhoneNumber),
	[]byte(keyPoppyHistory),
	[]byte(keyPoppyEmail),
	[]byte(typeSMSCodeIssue),
	[]byte(typeSMSCodeVerify),
	[]byte(typeSMSVerification),
	[]byte(keyVerifyEmail),
	[]byte(keyCollectEmail),
	[]byte(typeEmailVerify),
	[]byte(typeVisitorVerify),
}

var (
	muRegistry sync.Mutex
	registry   = map[string]time.Time{} // literal value -> expire time
	cached     *snapshot                // nil when the registry changed
	cachedExp  time.Time                // the earliest expire time of the cached values
	nowFunc    = time.Now
)

// snapshot is the registered values in a form that is cheap to search: the values are indexed by
// their first 4 bytes, so a text is scanned once whatever the number of the values is.
type snapshot struct {
	plain map[string][]string // prefix -> values
	esc   map[string][]string // prefix -> JSON escaped values that differ from the plain ones
	count int
}

// Register makes the given values redacted wherever they appear in a log entry for a while. Values
// shorter than 4 or longer than 64 characters are ignored. When the registry is full the values that
// expire first are dropped.
func Register(values ...string) {
	register(maxLiteralLen, values)
}

// RegisterEmail is Register for email addresses, which can be longer than a phone number or a code. A value that
// does not look like it holds an address is ignored.
func RegisterEmail(values ...string) {
	for _, v := range values {
		if strings.Contains(v, "@") {
			register(maxEmailLen, []string{v})
		}
	}
}

// RegisterSensitive is Register for the value of the variable with the key. It registers the values
// of the Poppy sign-in, which are written and substituted as variables, and ignores any other key.
func RegisterSensitive(key, value string) {
	switch key {
	case keyPoppyPhoneNumber:
		register(maxLiteralLen, []string{value})
	case keyPoppyHistory:
		register(maxLongLiteralLen, []string{value})
	case keyVerifyEmail, keyCollectEmail, keyPoppyEmail:
		RegisterEmail(value)
	}
}

func register(maxLen int, values []string) {
	muRegistry.Lock()
	defer muRegistry.Unlock()

	now := nowFunc()
	for _, v := range values {
		v = strings.TrimSpace(v)
		if len(v) < minLiteralLen || len(v) > maxLen {
			continue
		}

		_, exist := registry[v]
		if !exist && len(registry) >= registryMaxSize {
			evict(now)
		}
		registry[v] = now.Add(registryTTL)
		// a value that is registered again only lives longer: the snapshot stays valid.
		if !exist {
			cached = nil
		}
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
	cached = nil
}

// literals returns the registered values that did not expire. It is for the tests.
func literals() []string {
	muRegistry.Lock()
	defer muRegistry.Unlock()

	now := nowFunc()
	res := make([]string, 0, len(registry))
	for k, exp := range registry {
		if now.After(exp) {
			delete(registry, k)
			cached = nil
			continue
		}
		res = append(res, k)
	}
	return res
}

// current returns the snapshot of the registered values. It is rebuilt only when a value was
// registered or the earliest value expired.
func current() *snapshot {
	muRegistry.Lock()
	defer muRegistry.Unlock()

	now := nowFunc()
	if cached != nil && now.Before(cachedExp) {
		return cached
	}

	snap := &snapshot{plain: map[string][]string{}, esc: map[string][]string{}}
	var earliest time.Time
	for k, exp := range registry {
		if now.After(exp) {
			delete(registry, k)
			continue
		}
		if earliest.IsZero() || exp.Before(earliest) {
			earliest = exp
		}

		snap.count++
		snap.plain[k[:minLiteralLen]] = append(snap.plain[k[:minLiteralLen]], k)
		if raw, err := json.Marshal(k); err == nil {
			if e := string(raw[1 : len(raw)-1]); e != k && len(e) >= minLiteralLen {
				snap.esc[e[:minLiteralLen]] = append(snap.esc[e[:minLiteralLen]], e)
			}
		}
	}

	cached = snap
	cachedExp = earliest
	if earliest.IsZero() {
		cachedExp = now.Add(registryTTL)
	}
	return snap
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
	snap := current()

	if msg := snap.replace(e.Message); msg != e.Message {
		e.Message = msg
	}

	for k, v := range e.Data {
		if red, changed := redactValue(v, snap); changed {
			e.Data[k] = red
		}
	}

	return nil
}

// redactValue returns the redacted value and whether anything was changed.
func redactValue(v any, snap *snapshot) (any, bool) {
	switch t := v.(type) {
	case nil:
		return v, false
	case string:
		res := snap.replace(t)
		return res, res != t
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return v, false
	case []byte:
		str := string(t)
		res := snap.replace(str)
		if res != str {
			return res, true
		}
		return v, false
	case error:
		msg := t.Error()
		res := snap.replace(msg)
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
	if !mayHold(raw, snap) {
		return v, false
	}

	var tree any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // numbers keep their digits
	if err := dec.Decode(&tree); err != nil {
		return v, false
	}

	res, changed := walk(tree, snap)
	if !changed {
		return v, false
	}
	return res, true
}

// mayHold tells whether the JSON text may hold a value to redact. It is a cheap check that has no
// false negative: the registered values are searched in both the plain and the JSON escaped form.
func mayHold(raw []byte, snap *snapshot) bool {
	for _, m := range markers {
		if bytes.Contains(raw, m) {
			return true
		}
	}
	if snap.count == 0 {
		return false
	}

	s := string(raw)
	return snap.hits(s, snap.plain) || snap.hits(s, snap.esc)
}

// hits tells whether any value of the index is in the text (no boundary check).
func (snap *snapshot) hits(s string, index map[string][]string) bool {
	if len(index) == 0 {
		return false
	}
	for i := 0; i+minLiteralLen <= len(s); i++ {
		for _, lit := range index[s[i:i+minLiteralLen]] {
			if strings.HasPrefix(s[i:], lit) {
				return true
			}
		}
	}
	return false
}

// walk redacts a decoded JSON tree.
func walk(node any, snap *snapshot) (any, bool) {
	switch t := node.(type) {
	case string:
		res := snap.replace(t)
		return res, res != t

	case []any:
		changed := false
		for i, elem := range t {
			if res, c := walk(elem, snap); c {
				t[i] = res
				changed = true
			}
		}
		return t, changed

	case map[string]any:
		changed := false

		// a registered value used as a key
		type rename struct{ from, to string }
		var renames []rename
		for k := range t {
			if nk := snap.replace(k); nk != k {
				renames = append(renames, rename{k, nk})
			}
		}
		for _, r := range renames {
			t[r.to] = t[r.from]
			delete(t, r.from)
			changed = true
		}

		isSMSCodeAction := false
		if typ, ok := t["type"].(string); ok && (typ == typeSMSCodeIssue || typ == typeSMSCodeVerify || typ == typeSMSVerification || typ == typeEmailVerify || typ == typeVisitorVerify) {
			isSMSCodeAction = true
		}

		for k, elem := range t {
			// an address inside the text of the visitor is removed wherever it is, also next to other text.
			if s, ok := elem.(string); ok && k == keyMessageText && regexEmail.MatchString(s) {
				t[k] = regexEmail.ReplaceAllString(s, Redacted)
				changed = true
				continue
			}

			if s, ok := elem.(string); ok && shouldMaskKey(k, s) {
				t[k] = Redacted
				changed = true
				continue
			}

			if isSMSCodeAction && k == "option" {
				if maskOption(elem) {
					changed = true
				}
			}

			if res, c := walk(t[k], snap); c {
				t[k] = res
				changed = true
			}
		}
		return t, changed
	}

	return node, false
}

// maskOption masks the phone_number and code of the option of an sms code action. The value may
// be a string or a number. A template (${...}) is not a secret.
//
// The message of sms_code_issue is masked as a whole, also when it holds a template: it is the text
// of the customer after the variable substitution, so it may hold a phone number or a text of the
// visitor that the key based rules can not recognise.
func maskOption(elem any) bool {
	opt, ok := elem.(map[string]any)
	if !ok {
		return false
	}

	changed := false
	for key, val := range opt {
		// the subject of email_verification is a text of the customer like the message.
		if key == optionMessage || key == optionSubject {
			if v, ok := val.(string); ok && v != "" && v != Redacted {
				opt[key] = Redacted
				changed = true
			}
			continue
		}

		if key != optionPhoneNumber && key != optionCode && key != optionEmail {
			continue
		}

		switch v := val.(type) {
		case string:
			if v != "" && v != Redacted && !strings.Contains(v, "${") {
				opt[key] = Redacted
				changed = true
			}
		case json.Number:
			opt[key] = Redacted
			changed = true
		}
	}
	return changed
}

// shouldMaskKey tells whether the value of the key of a variable map is one of the values.
func shouldMaskKey(key, val string) bool {
	// the values of a sign-in are data of the system, never a template.
	if key == keyPoppyPhoneNumber || key == keyPoppyHistory || key == keyPoppyEmail {
		return val != "" && val != Redacted
	}

	if val == "" || val == Redacted || strings.Contains(val, "${") {
		return false
	}

	switch key {
	case keyVerifyPhoneNumber, keyCollectPhone, keyVerifyEmail, keyCollectEmail:
		return true
	case keyMessageText:
		if regexCodeShape.MatchString(val) {
			return true
		}
		return regexPhoneShape.MatchString(val) && len(regexDigit.FindAllString(val, -1)) >= 7
	}

	return false
}

// replace replaces the registered values in the text. A value that has only digits is replaced only
// when no letter, digit or decimal point of a number is next to it, so ids and numbers that merely
// contain the same digits stay as they are. A value with a + or a separator (a phone number) is
// replaced unless a digit is next to it.
func (snap *snapshot) replace(s string) string {
	if snap.count == 0 || len(s) < minLiteralLen || !snap.hits(s, snap.plain) {
		return s
	}

	var b strings.Builder
	last := 0
	for i := 0; i+minLiteralLen <= len(s); {
		hit := ""
		for _, lit := range snap.plain[s[i:i+minLiteralLen]] {
			if len(lit) > len(hit) && strings.HasPrefix(s[i:], lit) && boundary(s, i, i+len(lit), lit) {
				hit = lit
			}
		}
		if hit == "" {
			i++
			continue
		}

		b.WriteString(s[last:i])
		b.WriteString(Redacted)
		i += len(hit)
		last = i
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// boundary tells whether the match at [start, end) of s is a value of its own.
func boundary(s string, start, end int, lit string) bool {
	digitsOnly := true
	for _, r := range lit {
		if r < '0' || r > '9' {
			digitsOnly = false
			break
		}
	}

	var prev, next rune
	if start > 0 {
		prev, _ = utf8.DecodeLastRuneInString(s[:start])
	}
	if end < len(s) {
		next, _ = utf8.DecodeRuneInString(s[end:])
	}

	if !digitsOnly {
		return !unicode.IsDigit(prev) && !unicode.IsDigit(next)
	}

	if unicode.IsLetter(prev) || unicode.IsDigit(prev) || unicode.IsLetter(next) || unicode.IsDigit(next) {
		return false
	}
	// the digits of a decimal number
	if prev == '.' && start > 1 && s[start-2] >= '0' && s[start-2] <= '9' {
		return false
	}
	if next == '.' && end+1 < len(s) && s[end+1] >= '0' && s[end+1] <= '9' {
		return false
	}
	return true
}
