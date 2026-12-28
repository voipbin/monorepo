package action

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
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
// not be its own failure target. requirePhone is true when the action is saved: phone_number is required then. It is
// false when a stored action is checked before it runs, because a run that checks a code has no phone number (the
// variable that the template reads is empty in a new run of the flow).
func ValidateSMSVerification(option map[string]any, ownID uuid.UUID, requirePhone bool) error {
	if requirePhone {
		if err := validateSMSVerificationPhoneNumber(option["phone_number"]); err != nil {
			return err
		}
	}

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

	if err := validatePrompts(option["prompts"], verification.SMSVerificationPromptKeys); err != nil {
		return err
	}

	return validateSMSVerificationFailureTarget(option["failure_target_id"], ownID)
}

// ValidatePhoneNumberCollect checks the option of phone_number_collect.
func ValidatePhoneNumberCollect(option map[string]any) error {
	return validatePrompts(option["prompts"], verification.PhoneNumberCollectPromptKeys)
}

// ValidateEmailCollect checks the option of email_collect.
func ValidateEmailCollect(option map[string]any) error {
	return validatePrompts(option["prompts"], verification.EmailCollectPromptKeys)
}

// ValidateEmailVerification checks the option of email_verification. requireEmail is true when the action is saved:
// email is required then. It is false when a stored action is checked before it runs, because a run that checks a
// code can have no address (the variable that the template reads is empty in a new run of the flow).
func ValidateEmailVerification(option map[string]any, ownID uuid.UUID, requireEmail bool) error {
	if requireEmail {
		if err := validateEmailVerificationEmail(option["email"]); err != nil {
			return err
		}
	}

	if err := ValidateSMSCodeLength(option); err != nil {
		return err
	}

	// the counts have the same ranges as the ones of sms_verification.
	if err := validateSMSVerificationCounts(option); err != nil {
		return err
	}

	for _, key := range []string{"email", "subject", "message"} {
		if v, ok := option[key]; ok && v != nil {
			if _, isString := v.(string); !isString {
				return fmt.Errorf("%s is not a string", key)
			}
		}
	}

	if err := validatePrompts(option["prompts"], verification.EmailVerificationPromptKeys); err != nil {
		return err
	}

	return validateSMSVerificationFailureTarget(option["failure_target_id"], ownID)
}

// validateEmailVerificationEmail checks email of a saved action. A template is checked when it runs, a literal must
// be one plain address.
func validateEmailVerificationEmail(v any) error {
	str, isString := v.(string)
	if !isString || strings.TrimSpace(str) == "" {
		return fmt.Errorf("email is required")
	}
	if utf16Length(str) > verification.EmailOptionMaxLength {
		return fmt.Errorf("email is too long")
	}
	if !strings.Contains(str, "${") {
		if _, ok := verification.NormalizeEmail(str); !ok {
			return fmt.Errorf("email is not one email address")
		}
	}

	return nil
}

// ValidateVisitorVerification checks the option of visitor_verification. ownID is the id of the action (uuid.Nil when
// it has none yet). The option of the other method (source, subject) is not checked. The code_length is checked first
// so that a caller can tell its error apart with ValidateSMSCodeLength.
func ValidateVisitorVerification(option map[string]any, ownID uuid.UUID) error {
	method, isString := option["method"].(string)
	if !isString || (verification.Method(method) != verification.MethodSMS && verification.Method(method) != verification.MethodEmail) {
		return fmt.Errorf("method is not sms or email")
	}

	if err := ValidateSMSCodeLength(option); err != nil {
		return err
	}

	// the counts have the same ranges as the ones of sms_verification.
	if err := validateSMSVerificationCounts(option); err != nil {
		return err
	}

	texts := []string{"message"}
	if verification.Method(method) == verification.MethodEmail {
		texts = append(texts, "subject")
	} else if v, ok := option["source"]; ok && v != nil {
		if _, isMap := v.(map[string]any); !isMap {
			return fmt.Errorf("source is not an object")
		}
	}
	for _, key := range texts {
		if v, ok := option[key]; ok && v != nil {
			if _, isText := v.(string); !isText {
				return fmt.Errorf("%s is not a string", key)
			}
		}
	}

	if err := validatePrompts(option["prompts"], verification.VisitorVerificationPromptKeys); err != nil {
		return err
	}

	return validateSMSVerificationFailureTarget(option["failure_target_id"], ownID)
}

// ValidateVerificationCheck checks the option of verification_check. Both targets are required. ownID is the id of
// the action (uuid.Nil when it has none yet).
func ValidateVerificationCheck(option map[string]any, ownID uuid.UUID) error {
	if v, ok := option["method"]; ok && v != nil {
		method, isString := v.(string)
		if !isString || (method != "" && verification.Method(method) != verification.MethodSMS && verification.Method(method) != verification.MethodEmail) {
			return fmt.Errorf("method is not sms or email")
		}
	}

	for _, name := range []string{"pending_target_id", "none_target_id"} {
		if err := validateRequiredTarget(name, option[name], ownID); err != nil {
			return err
		}
	}

	return nil
}

var phoneInputRegex = regexp.MustCompile(verification.PhoneInputPattern)

// validateSMSVerificationPhoneNumber checks phone_number of a saved action. A template is checked when it runs, a
// literal must be a phone number with + and the country code.
func validateSMSVerificationPhoneNumber(v any) error {
	str, isString := v.(string)
	if !isString {
		return fmt.Errorf("phone_number is required")
	}

	trimmed := strings.TrimSpace(str)
	if trimmed == "" {
		return fmt.Errorf("phone_number is required")
	}
	if utf16Length(str) > verification.PhoneNumberMaxLength {
		return fmt.Errorf("phone_number is too long")
	}
	if !strings.Contains(trimmed, "${") && !phoneInputRegex.MatchString(trimmed) {
		return fmt.Errorf("phone_number is not a phone number with + and the country code")
	}

	return nil
}

// validateSMSVerificationCounts checks max_attempts, max_retries and code_timeout.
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

	if v, ok := option["code_timeout"]; ok && v != nil {
		n, err := wholeNumber("code_timeout", v)
		if err != nil {
			return err
		}
		if n != 0 && (n < verification.CodeTimeoutMin || n > verification.CodeTimeoutMax) {
			return fmt.Errorf("code_timeout is out of range")
		}
	}

	return nil
}

// validateRequiredTarget checks a target that must be set: a UUID string that is not nil and not the action itself.
func validateRequiredTarget(name string, v any, ownID uuid.UUID) error {
	str, isString := v.(string)
	if !isString {
		return fmt.Errorf("%s is required", name)
	}

	id, err := uuid.FromString(str)
	if err != nil || id == uuid.Nil {
		return fmt.Errorf("%s is not an action id", name)
	}
	if id == ownID {
		return fmt.Errorf("%s is the id of the action itself", name)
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

// validatePrompts checks the prompts option: null, or an object of the known keys with null or text values.
func validatePrompts(v any, keys []string) error {
	if v == nil {
		return nil
	}

	prompts, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("prompts is not an object")
	}

	for key, val := range prompts {
		known := false
		for _, k := range keys {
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
