package action

import (
	"encoding/json"
	"fmt"
	"math"
	"unicode/utf16"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

// ValidateSMSCodeLength checks the code_length of the option of sms_code_issue. The option is the raw map, so
// a value of a wrong type (a string, a bool, a template) is also found. An absent, null or 0 value is the
// default length. Any number must be finite, whole, and in 4..8.
func ValidateSMSCodeLength(option map[string]any) error {
	v, ok := option["code_length"]
	if !ok || v == nil {
		return nil
	}

	// the types that the option map holds: a number of a JSON decode is float64, the other types are for the
	// values that Go code puts in the map.
	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case float32:
		f = float64(t)
	case int:
		f = float64(t)
	case int32:
		f = float64(t)
	case int64:
		f = float64(t)
	case json.Number:
		// the struct that the handler parses the option into takes an integer only, so the same rule is used here.
		parsed, err := t.Int64()
		if err != nil {
			return fmt.Errorf("code_length is not a whole number")
		}
		f = float64(parsed)
	default:
		return fmt.Errorf("code_length is not a number")
	}

	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return fmt.Errorf("code_length is not a whole number")
	}
	if f != 0 && (f < verification.CodeLengthMin || f > verification.CodeLengthMax) {
		return fmt.Errorf("code_length is out of range")
	}

	return nil
}

// wholeNumber returns the value of a number of the option map. The types are the ones that ValidateSMSCodeLength reads.
func wholeNumber(name string, v any) (int, error) {
	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case float32:
		f = float64(t)
	case int:
		f = float64(t)
	case int32:
		f = float64(t)
	case int64:
		f = float64(t)
	case json.Number:
		parsed, err := t.Int64()
		if err != nil {
			return 0, fmt.Errorf("%s is not a whole number", name)
		}
		f = float64(parsed)
	default:
		return 0, fmt.Errorf("%s is not a number", name)
	}

	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || math.Abs(f) > 1<<31 {
		return 0, fmt.Errorf("%s is not a whole number", name)
	}

	return int(f), nil
}

// utf16Length returns the length of the text in UTF-16 code units.
func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}

	return n
}

// ValidateSMSVerification checks the option of sms_verification. The option is the raw map, so a value of a wrong
// type or a template is also found. ownID is the id of the action (uuid.Nil when it has none yet); the action can
// not be its own failure target.
func ValidateSMSVerification(option map[string]any, ownID uuid.UUID) error {
	if err := ValidateSMSCodeLength(option); err != nil {
		return err
	}

	if err := validateSMSVerificationCounts(option); err != nil {
		return err
	}

	if v, ok := option["message"]; ok && v != nil {
		if _, isString := v.(string); !isString {
			return fmt.Errorf("message is not a string")
		}
	}

	if v, ok := option["source"]; ok && v != nil {
		if _, isMap := v.(map[string]any); !isMap {
			return fmt.Errorf("source is not an object")
		}
	}

	if err := validateSMSVerificationPrompts(option["prompts"]); err != nil {
		return err
	}

	return validateSMSVerificationFailureTarget(option["failure_target_id"], ownID)
}

// validateSMSVerificationCounts checks max_attempts and max_retries.
func validateSMSVerificationCounts(option map[string]any) error {
	if v, ok := option["max_attempts"]; ok && v != nil {
		n, err := wholeNumber("max_attempts", v)
		if err != nil {
			return err
		}
		if n != 0 && (n < verification.MaxAttemptsMin || n > verification.MaxAttempts) {
			return fmt.Errorf("max_attempts is out of range")
		}
	}

	if v, ok := option["max_retries"]; ok && v != nil {
		n, err := wholeNumber("max_retries", v)
		if err != nil {
			return err
		}
		if n < 0 || n > verification.MaxRetriesMax {
			return fmt.Errorf("max_retries is out of range")
		}
	}

	return nil
}

// validateSMSVerificationFailureTarget checks failure_target_id. An empty string is no target.
func validateSMSVerificationFailureTarget(v any, ownID uuid.UUID) error {
	if v == nil {
		return nil
	}

	str, isString := v.(string)
	if !isString {
		return fmt.Errorf("failure_target_id is not a string")
	}
	if str == "" {
		return nil
	}

	id, err := uuid.FromString(str)
	if err != nil || id == uuid.Nil {
		return fmt.Errorf("failure_target_id is not an action id")
	}
	if id == ownID {
		return fmt.Errorf("failure_target_id is the id of the action itself")
	}

	return nil
}

func validateSMSVerificationPrompts(v any) error {
	if v == nil {
		return nil
	}

	prompts, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("prompts is not an object")
	}

	for key, val := range prompts {
		known := false
		for _, k := range verification.PromptKeys {
			if k == key {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("prompts has an unknown key")
		}

		if val == nil {
			continue
		}
		str, isString := val.(string)
		if !isString {
			return fmt.Errorf("a prompt is not a string. key: %s", key)
		}
		if utf16Length(str) > verification.PromptMaxLength {
			return fmt.Errorf("a prompt is too long. key: %s", key)
		}
	}

	return nil
}
