package toolhandler

import (
	"testing"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/tool"
)

func Test_GetByNames_requestVerification(t *testing.T) {
	has := func(names []tool.ToolName, aiType ai.Type) bool {
		for _, tl := range NewToolHandler().GetByNames(aiType, names) {
			if tl.Name == tool.ToolNameRequestVerification {
				return true
			}
		}
		return false
	}

	if has([]tool.ToolName{tool.ToolNameAll}, ai.TypeNormal) {
		t.Errorf("all must not expose the tool")
	}
	if !has([]tool.ToolName{tool.ToolNameAll, tool.ToolNameRequestVerification}, ai.TypeNormal) {
		t.Errorf("all and the name must expose the tool")
	}
	if !has([]tool.ToolName{tool.ToolNameRequestVerification}, ai.TypeNormal) {
		t.Errorf("the name must expose the tool")
	}
	if has([]tool.ToolName{tool.ToolNameRequestVerification}, ai.TypeInsight) {
		t.Errorf("an insight ai must not get the tool")
	}
}
