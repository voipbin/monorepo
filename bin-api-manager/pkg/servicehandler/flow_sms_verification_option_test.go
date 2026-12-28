package servicehandler

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"monorepo/bin-api-manager/gens/openapi_server"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmverification "monorepo/bin-flow-manager/models/verification"
)

func strictDecode(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func promptKeysOf(t *testing.T, raw []byte) []string {
	t.Helper()

	var generic struct {
		Prompts map[string]any `json:"prompts"`
	}
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	got := make([]string, 0, len(generic.Prompts))
	for k := range generic.Prompts {
		got = append(got, k)
	}
	sort.Strings(got)

	return got
}

func promptJSON(keys []string) string {
	items := make([]string, 0, len(keys))
	for _, k := range keys {
		items = append(items, `"`+k+`":"x"`)
	}

	return `{` + strings.Join(items, ",") + `}`
}

// The option of sms_verification in the API contract and in flow-manager are the same fields. A max_retries of 0 (no
// send again) survives the generated type, and the prompt keys are the keys of flow-manager.
func Test_FlowManagerActionOptionSMSVerification_matchesFlowManager(t *testing.T) {
	full := `{"phone_number":"${voipbin.collect.phone_number}","source":{"type":"tel","target":"+15550100999"},"message":"m ${verify.code}",` +
		`"code_length":6,"max_attempts":3,"max_retries":4,"code_timeout":600,"prompts":` + promptJSON(fmverification.SMSVerificationPromptKeys) +
		`,"failure_target_id":"6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12"}`

	// the contract type accepts the option
	var api openapi_server.FlowManagerActionOptionSMSVerification
	if err := strictDecode([]byte(full), &api); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if api.PhoneNumber != "${voipbin.collect.phone_number}" || api.MaxRetries == nil || *api.MaxRetries != 4 || api.CodeTimeout == nil || *api.CodeTimeout != 600 {
		t.Errorf("Wrong match. got: %+v", api)
	}

	// flow-manager accepts what the contract type writes
	raw, err := json.Marshal(api)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var opt fmaction.OptionSMSVerification
	if errDecode := strictDecode(raw, &opt); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}
	if opt.PhoneNumber != api.PhoneNumber || opt.MaxRetries != 4 || opt.CodeTimeout != 600 || opt.Prompts == nil || opt.Prompts.Verified == nil || opt.Prompts.Failed == nil || opt.FailureTargetID.IsNil() {
		t.Errorf("Wrong match. got: %+v", opt)
	}

	// the contract type accepts what flow-manager writes
	back, _ := json.Marshal(opt)
	var out openapi_server.FlowManagerActionOptionSMSVerification
	if errDecode := strictDecode(back, &out); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}

	// the keys of the prompts
	got := promptKeysOf(t, raw)
	want := append([]string(nil), fmverification.SMSVerificationPromptKeys...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Wrong match. expect: %v, got: %v", want, got)
	}
}

func Test_FlowManagerActionOptionPhoneNumberCollect_matchesFlowManager(t *testing.T) {
	full := `{"prompts":` + promptJSON(fmverification.PhoneNumberCollectPromptKeys) + `}`

	var api openapi_server.FlowManagerActionOptionPhoneNumberCollect
	if err := strictDecode([]byte(full), &api); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	raw, err := json.Marshal(api)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var opt fmaction.OptionPhoneNumberCollect
	if errDecode := strictDecode(raw, &opt); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}
	if opt.Prompts == nil || opt.Prompts.AskPhone == nil || opt.Prompts.InvalidNumber == nil {
		t.Errorf("Wrong match. got: %+v", opt)
	}

	back, _ := json.Marshal(opt)
	var out openapi_server.FlowManagerActionOptionPhoneNumberCollect
	if errDecode := strictDecode(back, &out); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}

	got := promptKeysOf(t, raw)
	want := append([]string(nil), fmverification.PhoneNumberCollectPromptKeys...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Wrong match. expect: %v, got: %v", want, got)
	}
}

func Test_FlowManagerActionOptionVerificationCheck_matchesFlowManager(t *testing.T) {
	full := `{"pending_target_id":"6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12","none_target_id":"7a2d8b4f-3c5e-4d9b-8f62-1b8e4c6d0a23"}`

	var api openapi_server.FlowManagerActionOptionVerificationCheck
	if err := strictDecode([]byte(full), &api); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	raw, err := json.Marshal(api)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var opt fmaction.OptionVerificationCheck
	if errDecode := strictDecode(raw, &opt); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}
	if opt.PendingTargetID.IsNil() || opt.NoneTargetID.IsNil() || opt.PendingTargetID == opt.NoneTargetID {
		t.Errorf("Wrong match. got: %+v", opt)
	}

	back, _ := json.Marshal(opt)
	var out openapi_server.FlowManagerActionOptionVerificationCheck
	if errDecode := strictDecode(back, &out); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}
}

// The option of visitor_verification in the API contract and in flow-manager are the same fields, the prompt keys are
// the keys of flow-manager and a max_retries of 0 survives the generated type.
func Test_FlowManagerActionOptionVisitorVerification_matchesFlowManager(t *testing.T) {
	full := `{"method":"email","source":{"type":"tel","target":"+155****0999"},"subject":"s ${verify.code}","message":"m ${verify.code}",` +
		`"code_length":6,"max_attempts":3,"max_retries":0,"code_timeout":600,"prompts":` + promptJSON(fmverification.VisitorVerificationPromptKeys) +
		`,"failure_target_id":"6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12"}`

	var api openapi_server.FlowManagerActionOptionVisitorVerification
	if err := strictDecode([]byte(full), &api); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if string(api.Method) != "email" || api.MaxRetries == nil || *api.MaxRetries != 0 {
		t.Errorf("Wrong match. got: %+v", api)
	}

	raw, err := json.Marshal(api)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var opt fmaction.OptionVisitorVerification
	if errDecode := strictDecode(raw, &opt); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}
	if opt.Method != "email" || opt.MaxRetries == nil || *opt.MaxRetries != 0 || opt.CodeTimeout != 600 || opt.Source == nil || opt.Prompts == nil || opt.FailureTargetID.IsNil() {
		t.Errorf("Wrong match. got: %+v", opt)
	}

	back, _ := json.Marshal(opt)
	var out openapi_server.FlowManagerActionOptionVisitorVerification
	if errDecode := strictDecode(back, &out); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}

	got := promptKeysOf(t, raw)
	want := append([]string(nil), fmverification.VisitorVerificationPromptKeys...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Wrong match. expect: %v, got: %v", want, got)
	}
	if string(openapi_server.FlowManagerActionTypeVisitorVerification) != string(fmaction.TypeVisitorVerification) {
		t.Errorf("Wrong match. got: %s", openapi_server.FlowManagerActionTypeVisitorVerification)
	}
}

// the action types of flow-manager are the types of the contract.
func Test_FlowManagerActionType_matchesFlowManager(t *testing.T) {
	for _, typ := range []fmaction.Type{fmaction.TypeVerificationCheck, fmaction.TypePhoneNumberCollect, fmaction.TypeSMSVerification} {
		if _, ok := fmaction.OptionStructByType[typ]; !ok {
			t.Errorf("Wrong match. the option struct of %s is not registered", typ)
		}
	}

	pairs := map[fmaction.Type]openapi_server.FlowManagerActionType{
		fmaction.TypeVerificationCheck:  openapi_server.FlowManagerActionTypeVerificationCheck,
		fmaction.TypePhoneNumberCollect: openapi_server.FlowManagerActionTypePhoneNumberCollect,
		fmaction.TypeSMSVerification:    openapi_server.FlowManagerActionTypeSMSVerification,
	}
	for typ, api := range pairs {
		if string(typ) != string(api) {
			t.Errorf("Wrong match. expect: %s, got: %s", typ, api)
		}
	}
}
