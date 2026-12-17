package actioncatalog

import (
	"strings"
	"testing"

	fmaction "monorepo/bin-flow-manager/models/action"
)

// sms_verification is one entry that tells the model what the action is for, that it is webchat only and that the
// options max_retries and failure_target_id can be left out.
func Test_ActionCatalogSMSVerification(t *testing.T) {
	desc, err := DescribeAction(string(fmaction.TypeSMSVerification))
	if err != nil {
		t.Fatalf("expect: the action is in the catalog, got: %v", err)
	}

	for _, want := range []string{"webchat", "not_supported", "retries_exhausted", "max_retries", "prompts", "failure_target_id", "Can be left empty", "0 means no send again"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description does not have %q", want)
		}
	}

	meta := fmaction.MetaByType[fmaction.TypeSMSVerification]
	if meta.Exposure != fmaction.ExposureSensitive {
		t.Errorf("expect: sensitive, got: %v", meta.Exposure)
	}
}
