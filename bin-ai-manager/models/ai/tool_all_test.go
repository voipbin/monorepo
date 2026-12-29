package ai

import (
	"reflect"
	"testing"

	"monorepo/bin-ai-manager/models/tool"
)

// "all" of a normal AI is every tool a normal AI may name, request_verification included. An Insight AI has it
// neither by name nor by "all".
func Test_allIncludesRequestVerification(t *testing.T) {
	name := tool.ToolNameRequestVerification
	if !ExpandAllToolNames(TypeNormal)[name] {
		t.Errorf("all must include %s", name)
	}
	if !reflect.DeepEqual(ExpandAllToolNames(TypeNormal), AllowedToolNames(TypeNormal)) {
		t.Errorf("all: %v, allowed: %v", ExpandAllToolNames(TypeNormal), AllowedToolNames(TypeNormal))
	}
	if AllowedToolNames(TypeInsight)[name] || ExpandAllToolNames(TypeInsight)[name] {
		t.Errorf("an insight ai must not use %s", name)
	}
	for _, names := range [][]tool.ToolName{{tool.ToolNameAll}, {tool.ToolNameAll, name}, {name}} {
		if err := ValidateToolNames(TypeNormal, names); err != nil {
			t.Errorf("%v must be valid: %v", names, err)
		}
	}
	if err := ValidateToolNames(TypeInsight, []tool.ToolName{name}); err == nil {
		t.Errorf("an insight ai can not name %s", name)
	}
}
