package builderhandler

import (
	"strings"
	"testing"

	"monorepo/bin-ai-manager/models/flowbuilder"
	fmaction "monorepo/bin-flow-manager/models/action"
)

// sms_verification runs in every reference, so the catalog says "any", it asks for a confirmation as a sensitive node and it
// is not a reason for the media mixed warning.
func Test_FlowCatalog_smsVerification(t *testing.T) {
	cat := FlowCatalog([]fmaction.Type{fmaction.TypeSMSVerification})
	if !strings.Contains(cat, "type sms_verification (flow: continue; media: any; sensitive:") {
		t.Errorf("unexpected catalog head: %q", cat)
	}
	if !strings.Contains(cat, "label fields (value is another node's label): failure_target_id") {
		t.Errorf("failure_target_id is not taught as a label: %q", cat)
	}
}

func Test_ValidateDraft_smsVerificationIsNotMediaMixed(t *testing.T) {
	verification := fmaction.Action{ID: mustID(t, "1"), Type: fmaction.TypeSMSVerification, Option: map[string]any{}}
	talk := fmaction.Action{ID: mustID(t, "2"), Type: fmaction.TypeTalk, Option: map[string]any{"text": "hi"}}
	warnings := ValidateDraft([]fmaction.Action{verification, talk}, nil)
	if containsExact(warnings, flowbuilder.WarningMediaMixed) {
		t.Errorf("warnings = %v, want no %s", warnings, flowbuilder.WarningMediaMixed)
	}
}
