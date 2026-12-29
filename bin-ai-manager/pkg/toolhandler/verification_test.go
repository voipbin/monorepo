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

	if !has([]tool.ToolName{tool.ToolNameAll}, ai.TypeNormal) {
		t.Errorf("all must expose the tool")
	}
	if has([]tool.ToolName{tool.ToolNameAll}, ai.TypeInsight) {
		t.Errorf("all of an insight ai must not expose the tool")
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

// No tool can be left out of "all" unnoticed: "all" of a normal AI gives exactly tool.AllToolNames, and every
// defined tool is given by "all" of a normal or of an Insight AI.
func Test_GetByNames_allCoversDefinitions(t *testing.T) {
	h := NewToolHandler()
	all := []tool.ToolName{tool.ToolNameAll}

	normal := map[tool.ToolName]bool{}
	for _, tl := range h.GetByNames(ai.TypeNormal, all) {
		normal[tl.Name] = true
	}
	if len(normal) != len(tool.AllToolNames) {
		t.Errorf("all of a normal ai gives %d tools, want %d", len(normal), len(tool.AllToolNames))
	}
	for _, name := range tool.AllToolNames {
		if !normal[name] {
			t.Errorf("all of a normal ai misses %s", name)
		}
	}

	insight := map[tool.ToolName]bool{}
	for _, tl := range h.GetByNames(ai.TypeInsight, all) {
		insight[tl.Name] = true
	}
	for _, tl := range h.GetAll() {
		if !normal[tl.Name] && !insight[tl.Name] {
			t.Errorf("no all gives %s", tl.Name)
		}
	}
}
