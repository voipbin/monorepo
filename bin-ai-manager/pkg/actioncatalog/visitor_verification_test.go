package actioncatalog

import (
	"strings"
	"testing"

	fmaction "monorepo/bin-flow-manager/models/action"
)

// visitor_verification is the entry for a new webchat verification; the entries of the three-action layouts point to it.
func Test_ActionCatalogVisitorVerification(t *testing.T) {
	desc, err := DescribeAction(string(fmaction.TypeVisitorVerification))
	if err != nil {
		t.Fatalf("expect: the action is in the catalog, got: %v", err)
	}

	for _, want := range []string{"webchat", "not_supported", "Use it for every new webchat verification", "method", "next message", "max_retries", "code_timeout", "ask_contact", "invalid_contact", "failure_target_id", "billed"} {
		if !strings.Contains(desc, want) {
			t.Errorf("the description does not have %q", want)
		}
	}

	if meta := fmaction.MetaByType[fmaction.TypeVisitorVerification]; meta.Exposure != fmaction.ExposureSensitive {
		t.Errorf("expect: sensitive, got: %v", meta.Exposure)
	}

	for _, typ := range []fmaction.Type{fmaction.TypeSMSVerification, fmaction.TypeEmailVerification, fmaction.TypeVerificationCheck, fmaction.TypePhoneNumberCollect, fmaction.TypeEmailCollect} {
		old, errOld := DescribeAction(string(typ))
		if errOld != nil {
			t.Fatalf("expect: ok, got: %v", errOld)
		}
		if !strings.Contains(old, "use visitor_verification instead") {
			t.Errorf("%s does not point to visitor_verification", typ)
		}
	}
}
