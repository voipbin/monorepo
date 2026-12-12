package variablehandler

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

// captureWarnings captures the log entries of the standard logger at warn level
// and restores the previous hooks and level when the test ends.
func captureWarnings(t *testing.T) *logtest.Hook {
	t.Helper()

	logger := logrus.StandardLogger()
	oldHooks := logger.ReplaceHooks(make(logrus.LevelHooks))
	oldLevel := logger.GetLevel()
	logger.SetLevel(logrus.WarnLevel)
	t.Cleanup(func() {
		logger.ReplaceHooks(oldHooks)
		logger.SetLevel(oldLevel)
	})

	return logtest.NewGlobal()
}

func Test_SubstituteOption_scalarTypes(t *testing.T) {
	h := &variableHandler{}

	// an action option decoded from JSON: numbers are float64, booleans are bool, null is nil.
	var decoded map[string]any
	if err := json.Unmarshal([]byte(`{"duration": 60, "ratio": 0.5, "beep": true, "none": null, "text": "${voipbin.test.name}"}`), &decoded); err != nil {
		t.Fatalf("could not decode the option. err: %v", err)
	}

	tests := []struct {
		name   string
		option map[string]any
		expect map[string]any
	}{
		{
			name:   "json decoded scalars",
			option: decoded,
			expect: map[string]any{"duration": float64(60), "ratio": 0.5, "beep": true, "none": nil, "text": "test name"},
		},
		{
			name: "go numeric kinds and json.Number",
			option: map[string]any{
				"i": 1, "i8": int8(2), "i16": int16(3), "i32": int32(4), "i64": int64(5),
				"u": uint(6), "u8": uint8(7), "u16": uint16(8), "u32": uint32(9), "u64": uint64(10),
				"f32": float32(1.5), "f64": 2.5, "num": json.Number("11"),
			},
			expect: map[string]any{
				"i": 1, "i8": int8(2), "i16": int16(3), "i32": int32(4), "i64": int64(5),
				"u": uint(6), "u8": uint8(7), "u16": uint16(8), "u32": uint32(9), "u64": uint64(10),
				"f32": float32(1.5), "f64": 2.5, "num": json.Number("11"),
			},
		},
		{
			name:   "nested map and slice of maps keep scalars",
			option: map[string]any{"m": map[string]any{"duration": float64(3)}, "l": []map[string]any{{"on": true}}},
			expect: map[string]any{"m": map[string]any{"duration": float64(3)}, "l": []map[string]any{{"on": true}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook := captureWarnings(t)

			h.SubstituteOption(context.Background(), tt.option, testVars())

			if !reflect.DeepEqual(tt.option, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expect, tt.option)
			}
			if len(hook.AllEntries()) != 0 {
				t.Errorf("expected no log entries, got %d. first: %s", len(hook.AllEntries()), hook.AllEntries()[0].Message)
			}
		})
	}
}

func Test_SubstituteOption_unexpectedTypeWarns(t *testing.T) {
	h := &variableHandler{}
	hook := captureWarnings(t)

	type unexpected struct{ A int }
	option := map[string]any{"k": unexpected{A: 1}}
	h.SubstituteOption(context.Background(), option, testVars())

	if !reflect.DeepEqual(option, map[string]any{"k": unexpected{A: 1}}) {
		t.Errorf("the value must stay untouched. got: %v", option)
	}
	if len(hook.AllEntries()) != 1 || hook.LastEntry().Level != logrus.WarnLevel {
		t.Fatalf("expected one warning, got %d", len(hook.AllEntries()))
	}
	if msg := hook.LastEntry().Message; !strings.Contains(msg, "variablehandler.unexpected") || !strings.Contains(msg, "key: k") {
		t.Errorf("the warning must name the type and the key. got: %s", msg)
	}
}
