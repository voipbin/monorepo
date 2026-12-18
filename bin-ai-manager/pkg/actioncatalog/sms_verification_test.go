package actioncatalog

import (
	"strings"
	"testing"

	fmaction "monorepo/bin-flow-manager/models/action"
)

// sms_verification is one entry that tells the model what the action is for, that it is webchat only, how it is laid
// out with the other two actions and that max_retries and failure_target_id can be left out.
func Test_ActionCatalogSMSVerification(t *testing.T) {
	desc, err := DescribeAction(string(fmaction.TypeSMSVerification))
	if err != nil {
		t.Fatalf("expect: the action is in the catalog, got: %v", err)
	}

	for _, want := range []string{"webchat", "not_supported", "retries_exhausted", "code_expired", "max_retries", "code_timeout", "phone_number", "voipbin.collect.phone_number", "prompts", "failure_target_id", "Can be left empty", "(no send again)"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description does not have %q", want)
		}
	}

	meta := fmaction.MetaByType[fmaction.TypeSMSVerification]
	if meta.Exposure != fmaction.ExposureSensitive {
		t.Errorf("expect: sensitive, got: %v", meta.Exposure)
	}
}

// the two other actions of the layout are in the catalog with their targets and prompts.
func Test_ActionCatalogVerificationCheckAndPhoneNumberCollect(t *testing.T) {
	tests := []struct {
		typ   fmaction.Type
		wants []string
	}{
		{fmaction.TypeVerificationCheck, []string{"pending_target_id", "none_target_id", "sends nothing", "webchat"}},
		{fmaction.TypePhoneNumberCollect, []string{"voipbin.collect.phone_number", "prompts", "ask_phone", "invalid_number", "webchat"}},
	}

	for _, tt := range tests {
		desc, err := DescribeAction(string(tt.typ))
		if err != nil {
			t.Fatalf("expect: the action is in the catalog, got: %v", err)
		}
		for _, want := range tt.wants {
			if !strings.Contains(desc, want) {
				t.Errorf("%s: the description does not have %q", tt.typ, want)
			}
		}

		if meta := fmaction.MetaByType[tt.typ]; meta.Exposure != fmaction.ExposureCore {
			t.Errorf("%s: expect: core, got: %v", tt.typ, meta.Exposure)
		}
	}
}
