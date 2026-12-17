package action

import (
	"encoding/json"
	"fmt"
	"math"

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

	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case float32:
		f = float64(t)
	case int:
		f = float64(t)
	case int8:
		f = float64(t)
	case int16:
		f = float64(t)
	case int32:
		f = float64(t)
	case int64:
		f = float64(t)
	case uint:
		f = float64(t)
	case uint8:
		f = float64(t)
	case uint16:
		f = float64(t)
	case uint32:
		f = float64(t)
	case uint64:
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
