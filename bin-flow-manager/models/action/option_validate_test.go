package action

import (
	"encoding/json"
	"math"
	"testing"
)

func Test_ValidateSMSCodeLength(t *testing.T) {
	tests := []struct {
		name   string
		option map[string]any
		ok     bool
	}{
		{"no option", nil, true},
		{"absent", map[string]any{"phone_number": "+15550100001"}, true},
		{"null", map[string]any{"code_length": nil}, true},
		{"zero is the default", map[string]any{"code_length": float64(0)}, true},
		{"4 as float64", map[string]any{"code_length": float64(4)}, true},
		{"5 as float64", map[string]any{"code_length": float64(5)}, true},
		{"6 as float64", map[string]any{"code_length": float64(6)}, true},
		{"7 as float64", map[string]any{"code_length": float64(7)}, true},
		{"8 as float64", map[string]any{"code_length": float64(8)}, true},
		{"4.0 is 4", map[string]any{"code_length": 4.0}, true},
		{"6 as int", map[string]any{"code_length": 6}, true},
		{"6 as int64", map[string]any{"code_length": int64(6)}, true},
		{"6 as int32", map[string]any{"code_length": int32(6)}, true},
		{"6 as float32", map[string]any{"code_length": float32(6)}, true},
		{"6 as json.Number", map[string]any{"code_length": json.Number("6")}, true},
		{"6.0 as json.Number is refused, the option struct takes an integer", map[string]any{"code_length": json.Number("6.0")}, false},
		{"4e0 as json.Number is refused", map[string]any{"code_length": json.Number("4e0")}, false},

		{"3 is too short", map[string]any{"code_length": float64(3)}, false},
		{"9 is too long", map[string]any{"code_length": float64(9)}, false},
		{"1", map[string]any{"code_length": 1}, false},
		{"negative", map[string]any{"code_length": -6}, false},
		{"4.5 is not whole", map[string]any{"code_length": 4.5}, false},
		{"1e20", map[string]any{"code_length": 1e20}, false},
		{"NaN", map[string]any{"code_length": math.NaN()}, false},
		{"infinity", map[string]any{"code_length": math.Inf(1)}, false},
		{"string", map[string]any{"code_length": "6"}, false},
		{"template", map[string]any{"code_length": "${x}"}, false},
		{"bool", map[string]any{"code_length": true}, false},
		{"object", map[string]any{"code_length": map[string]any{"a": 1}}, false},
		{"json.Number that is not a number", map[string]any{"code_length": json.Number("abc")}, false},
		{"json.Number out of range", map[string]any{"code_length": json.Number("9")}, false},
		{"int64 out of range", map[string]any{"code_length": int64(9)}, false},
		{"a type that no decode produces", map[string]any{"code_length": uint8(6)}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSMSCodeLength(tt.option)
			if tt.ok && err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if !tt.ok && err == nil {
				t.Errorf("Wrong match. expect: error, got: ok")
			}
		})
	}
}

// The option struct has the field and the verify option has none: the length of the check is the length that was issued.
func Test_OptionSMSCode_codeLengthField(t *testing.T) {
	var issue OptionSMSCodeIssue
	if err := ParseOption(map[string]any{"code_length": 7}, &issue); err != nil || issue.CodeLength != 7 {
		t.Errorf("Wrong match. expect: 7, got: %d, %v", issue.CodeLength, err)
	}

	tmp, _ := json.Marshal(OptionSMSCodeVerify{Code: "1"})
	var m map[string]any
	_ = json.Unmarshal(tmp, &m)
	if _, ok := m["code_length"]; ok {
		t.Errorf("Wrong match. expect: the verify option has no code_length, got: %v", m)
	}
}
