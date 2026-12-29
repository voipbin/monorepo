package ai

import (
	"testing"

	"monorepo/bin-ai-manager/models/tool"
)

func Test_optInTools(t *testing.T) {
	name := tool.ToolNameRequestVerification
	if ExpandAllToolNames(TypeNormal)[name] {
		t.Errorf("all must not include %s", name)
	}
	if !AllowedToolNames(TypeNormal)[name] {
		t.Errorf("a normal ai may name %s", name)
	}
	if AllowedToolNames(TypeInsight)[name] || ExpandAllToolNames(TypeInsight)[name] {
		t.Errorf("an insight ai must not use %s", name)
	}
	if err := ValidateToolNames(TypeNormal, []tool.ToolName{tool.ToolNameAll, name}); err != nil {
		t.Errorf("all and the name are valid: %v", err)
	}
	if err := ValidateToolNames(TypeInsight, []tool.ToolName{name}); err == nil {
		t.Errorf("an insight ai can not name %s", name)
	}
}
