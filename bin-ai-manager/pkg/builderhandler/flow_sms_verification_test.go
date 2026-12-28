package builderhandler

import (
	"strings"
	"testing"

	"github.com/gofrs/uuid"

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

// visitor_verification runs in every reference, is sensitive and its failure target is a label.
func Test_FlowCatalog_visitorVerification(t *testing.T) {
	cat := FlowCatalog([]fmaction.Type{fmaction.TypeVisitorVerification})
	if !strings.Contains(cat, "type visitor_verification (flow: continue; media: any; sensitive:") {
		t.Errorf("unexpected catalog head: %q", cat)
	}
	if !strings.Contains(cat, "label fields (value is another node's label): failure_target_id") {
		t.Errorf("failure_target_id is not taught as a label: %q", cat)
	}
}

// verification_check and phone_number_collect run in every reference too. verification_check has two labels.
func Test_FlowCatalog_verificationCheckAndPhoneNumberCollect(t *testing.T) {
	cat := FlowCatalog([]fmaction.Type{fmaction.TypeVerificationCheck, fmaction.TypePhoneNumberCollect})
	if !strings.Contains(cat, "type verification_check (flow: continue; media: any)") {
		t.Errorf("unexpected catalog: %q", cat)
	}
	if !strings.Contains(cat, "type phone_number_collect (flow: continue; media: any)") {
		t.Errorf("unexpected catalog: %q", cat)
	}
	if !strings.Contains(cat, "label fields (value is another node's label): pending_target_id, none_target_id") {
		t.Errorf("the targets of verification_check are not taught as labels: %q", cat)
	}
}

func Test_ValidateDraft_verificationActionsAreNotMediaMixed(t *testing.T) {
	check := fmaction.Action{ID: mustID(t, "1"), Type: fmaction.TypeVerificationCheck, Option: map[string]any{}}
	collect := fmaction.Action{ID: mustID(t, "2"), Type: fmaction.TypePhoneNumberCollect, Option: map[string]any{}}
	talk := fmaction.Action{ID: uuid.FromStringOrNil("11111111-0000-11f0-8000-000000000003"), Type: fmaction.TypeTalk, Option: map[string]any{"text": "hi"}}
	warnings := ValidateDraft([]fmaction.Action{check, collect, talk}, nil)
	if containsExact(warnings, flowbuilder.WarningMediaMixed) {
		t.Errorf("warnings = %v, want no %s", warnings, flowbuilder.WarningMediaMixed)
	}
}
