package toolhandler

import (
	"testing"

	amai "monorepo/bin-ai-manager/models/ai"
	aitool "monorepo/bin-ai-manager/models/tool"
)

// A tool list of "all" exposes request_verification to a normal AI, as naming it does.
func Test_GetByNames_requestVerification(t *testing.T) {
	name := aitool.ToolNameRequestVerification
	h := &toolHandler{tools: []aitool.Tool{{Name: name}, {Name: aitool.ToolNameStopFlow}}}
	has := func(aiType amai.Type, names ...aitool.ToolName) bool {
		for _, tl := range h.GetByNames(aiType, names) {
			if tl.Name == name {
				return true
			}
		}
		return false
	}

	if !has(amai.TypeNormal, aitool.ToolNameAll) {
		t.Errorf("all must expose the tool")
	}
	if has(amai.TypeInsight, aitool.ToolNameAll) {
		t.Errorf("all of an insight ai must not expose the tool")
	}
	if !has(amai.TypeNormal, aitool.ToolNameAll, name) || !has(amai.TypeNormal, name) {
		t.Errorf("naming the tool must expose it")
	}
	if has(amai.TypeInsight, name) {
		t.Errorf("an insight ai must not get the tool")
	}
}
