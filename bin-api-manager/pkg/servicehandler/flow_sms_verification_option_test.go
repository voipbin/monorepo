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

// The option of sms_verification in the API contract and in flow-manager are the same fields. A max_retries of 0
// (no send again) survives the generated type, a left out max_retries stays left out, and the prompt keys are the
// keys of flow-manager.
func Test_FlowManagerActionOptionSMSVerification_matchesFlowManager(t *testing.T) {
	keys := make([]string, 0, len(fmverification.PromptKeys))
	for _, k := range fmverification.PromptKeys {
		keys = append(keys, `"`+k+`":"x"`)
	}
	full := `{"source":{"type":"tel","target":"+15550100999"},"message":"m ${verify.code}","code_length":6,"max_attempts":3,` +
		`"max_retries":0,"prompts":{` + strings.Join(keys, ",") + `},"failure_target_id":"6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12"}`

	strict := func(raw []byte, out any) error {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		return dec.Decode(out)
	}

	// the contract type accepts the option and keeps max_retries 0
	var api openapi_server.FlowManagerActionOptionSMSVerification
	if err := strict([]byte(full), &api); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if api.MaxRetries == nil || *api.MaxRetries != 0 {
		t.Errorf("Wrong match. max_retries 0 must stay 0, got: %v", api.MaxRetries)
	}

	// flow-manager accepts what the contract type writes
	raw, err := json.Marshal(api)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var opt fmaction.OptionSMSVerification
	if errDecode := strict(raw, &opt); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}
	if opt.MaxRetries == nil || *opt.MaxRetries != 0 || opt.Prompts == nil || opt.Prompts.Verified == nil || opt.FailureTargetID.IsNil() {
		t.Errorf("Wrong match. got: %+v", opt)
	}

	// the contract type accepts what flow-manager writes
	back, _ := json.Marshal(opt)
	var out openapi_server.FlowManagerActionOptionSMSVerification
	if errDecode := strict(back, &out); errDecode != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDecode)
	}

	// a left out max_retries is not 0
	var left openapi_server.FlowManagerActionOptionSMSVerification
	if errDecode := strict([]byte(`{"code_length":6}`), &left); errDecode != nil || left.MaxRetries != nil {
		t.Errorf("Wrong match. expect: nil, got: %v, %v", left.MaxRetries, errDecode)
	}

	// the keys of the prompts
	var generic struct {
		Prompts map[string]any `json:"prompts"`
	}
	if errUnmarshal := json.Unmarshal(raw, &generic); errUnmarshal != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errUnmarshal)
	}
	got := make([]string, 0, len(generic.Prompts))
	for k := range generic.Prompts {
		got = append(got, k)
	}
	want := append([]string(nil), fmverification.PromptKeys...)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Wrong match. expect: %v, got: %v", want, got)
	}
}
