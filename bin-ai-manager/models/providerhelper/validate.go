package providerhelper

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// Input limits of the interpret request.
const (
	MaxSteps           = 40
	MaxStepIDChars     = 64
	MaxScenarioChars   = 64
	MaxStatusChars     = 32
	MaxSummaryChars    = 500
	MaxHintCodeChars   = 64
	MaxEvidenceBytes   = 4096 // serialized size of the evidence of one step
	MaxHostnameChars   = 255
	MaxShapeChars      = 64
	MaxCodecsChars     = 128
	MaxHeaderNames     = 20
	MaxHeaderNameChars = 64
)

// Limits of the model answer.
const (
	MaxMessageChars = 1500
	MaxSuggestions  = 5
	MaxReasonChars  = 300
	MaxAffixChars   = 64
	MaxCodecCount   = 8
	MaxHeaderCount  = 8
)

var (
	hostnameRE   = regexp.MustCompile(`^[A-Za-z0-9.-]{1,255}$`)
	codecNameRE  = regexp.MustCompile(`^[A-Za-z0-9]{2,16}$`)
	headerNameRE = regexp.MustCompile(`^[A-Za-z0-9-]{2,64}$`)

	// list markers at the head of a line: "- ", "* ", "+ ", "1. ", "2) ".
	listHeadRE = regexp.MustCompile(`^(?:[-*+]|\d{1,3}[.)])\s+`)
	// heading marks at the head of a line.
	headingHeadRE = regexp.MustCompile(`^#{1,6}\s*`)
)

func invalidArg(msg string) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, ReasonInvalidArgument, msg)
}

// ValidateRequest checks the size limits of an interpret request. The returned error is a *VoipbinError
// that never echoes the input.
func ValidateRequest(req *InterpretRequest) error {
	if req == nil {
		return invalidArg("the request is missing")
	}
	if n := len(req.Steps); n < 1 || n > MaxSteps {
		return invalidArg(fmt.Sprintf("steps must hold 1 to %d items", MaxSteps))
	}

	s := req.Provider
	if utf8.RuneCountInString(s.Hostname) > MaxHostnameChars ||
		utf8.RuneCountInString(s.TechPrefixShape) > MaxShapeChars ||
		utf8.RuneCountInString(s.TechPostfixShape) > MaxShapeChars ||
		utf8.RuneCountInString(s.Codecs) > MaxCodecsChars {
		return invalidArg("a provider setting is too long")
	}
	if len(s.TechHeaderNames) > MaxHeaderNames {
		return invalidArg("too many tech header names")
	}
	for _, n := range s.TechHeaderNames {
		if utf8.RuneCountInString(n) > MaxHeaderNameChars {
			return invalidArg("a tech header name is too long")
		}
	}

	for i := range req.Steps {
		st := &req.Steps[i]
		if utf8.RuneCountInString(st.ID) > MaxStepIDChars ||
			utf8.RuneCountInString(st.Scenario) > MaxScenarioChars ||
			utf8.RuneCountInString(st.Status) > MaxStatusChars ||
			utf8.RuneCountInString(st.Summary) > MaxSummaryChars ||
			utf8.RuneCountInString(st.HintCode) > MaxHintCodeChars {
			return invalidArg("a step field is too long")
		}
		if len(st.Evidence) > 0 {
			b, err := json.Marshal(st.Evidence)
			if err != nil || len(b) > MaxEvidenceBytes {
				return invalidArg("the evidence of a step is too large")
			}
		}
	}
	return nil
}

// ValidateResponse turns the decoded model answer into the checked response. It drops what cannot be trusted
// instead of failing: a suggestion with an unknown field, a bad value or a bad shape is removed, a basis that
// the report does not back is lowered to inference, markdown is flattened, and current_value is always empty
// (api-manager fills it from the real provider). The answer fails (ReasonResponseInvalid) only when no message
// is left. The result has Available=true.
func ValidateResponse(req *InterpretRequest, raw *InterpretResponse) (*InterpretResponse, error) {
	if raw == nil {
		return nil, responseInvalid()
	}
	msg := truncateRunes(Plainify(raw.Message), MaxMessageChars)
	if msg == "" {
		return nil, responseInvalid()
	}

	hints := map[string]bool{}
	if req != nil {
		for i := range req.Steps {
			if h := strings.ToLower(strings.TrimSpace(req.Steps[i].HintCode)); h != "" {
				hints[h] = true
			}
		}
	}

	out := &InterpretResponse{Available: true, Message: msg, Suggestions: []Suggestion{}}
	for _, s := range raw.Suggestions {
		if len(out.Suggestions) >= MaxSuggestions {
			break
		}
		field := strings.TrimSpace(s.Field)
		value, ok := CheckSuggestedValue(field, s.SuggestedValue)
		if !ok {
			continue
		}
		reason := truncateRunes(oneLine(s.Reason), MaxReasonChars)
		out.Suggestions = append(out.Suggestions, Suggestion{
			Field:          field,
			CurrentValue:   "",
			SuggestedValue: value,
			Reason:         reason,
			Basis:          checkBasis(s.Basis, reason, hints),
		})
	}
	return out, nil
}

func responseInvalid() error {
	return cerrors.Unavailable(commonoutline.ServiceNameAIManager, ReasonResponseInvalid, "the provider helper gave an unusable answer, try again")
}

// checkBasis keeps "rule" only when the reason names a hint code that is in the report.
func checkBasis(basis, reason string, hints map[string]bool) string {
	if strings.ToLower(strings.TrimSpace(basis)) != BasisRule {
		return BasisInference
	}
	lr := strings.ToLower(reason)
	for h := range hints {
		if strings.Contains(lr, h) {
			return BasisRule
		}
	}
	return BasisInference
}

// CheckSuggestedValue checks the format of a suggested value for a field. It returns the cleaned value and
// whether the value is acceptable. An unknown field is never acceptable.
func CheckSuggestedValue(field, value string) (string, bool) {
	value = strings.TrimSpace(value)
	switch field {
	case FieldHostname:
		if !hostnameRE.MatchString(value) {
			return "", false
		}
		return value, true

	case FieldTechPrefix, FieldTechPostfix:
		// An empty value means "remove it" and is allowed.
		if utf8.RuneCountInString(value) > MaxAffixChars {
			return "", false
		}
		for i := 0; i < len(value); i++ {
			if value[i] < 0x20 || value[i] > 0x7e {
				return "", false
			}
		}
		return value, true

	case FieldCodecs:
		parts := splitList(value)
		if len(parts) == 0 || len(parts) > MaxCodecCount {
			return "", false
		}
		for i, p := range parts {
			if !codecNameRE.MatchString(p) {
				return "", false
			}
			parts[i] = strings.ToLower(p)
		}
		return strings.Join(parts, ","), true

	case FieldTechHeaders:
		parts := splitList(value)
		if len(parts) == 0 || len(parts) > MaxHeaderCount {
			return "", false
		}
		for _, p := range parts {
			if !headerNameRE.MatchString(p) {
				return "", false
			}
		}
		return strings.Join(parts, ","), true
	}
	return "", false
}

// splitList splits a comma separated list. An empty element makes the list invalid by returning nil.
func splitList(v string) []string {
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil
		}
		parts[i] = p
	}
	return parts
}

// Plainify flattens markdown: code fences and backticks go, heading marks, list markers and emphasis stars at
// the head of a line go, lines are trimmed and empty lines dropped.
func Plainify(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "*", "")

	var lines []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		l = headingHeadRE.ReplaceAllString(l, "")
		l = listHeadRE.ReplaceAllString(l, "")
		l = strings.TrimSpace(l)
		if l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// oneLine removes CR and LF (a reason is a single line) and flattens markdown marks.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(Plainify(s), "\n", " ")), " ")
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}
