package providerhelper

import (
	"errors"
	"strings"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
)

func validReq() *InterpretRequest {
	return &InterpretRequest{
		Provider: Settings{Hostname: "sip.example.com", TechPrefixShape: "9999#", Codecs: "pcmu,pcma", TechHeaderNames: []string{"X-Account"}},
		Steps: []Step{
			{ID: "options", Scenario: "signal", Status: "fail", Summary: "no answer", HintCode: "options_timeout", Evidence: map[string]any{"code": 0}},
		},
	}
}

func Test_ValidateRequest(t *testing.T) {
	many := make([]Step, MaxSteps+1)
	big := validReq()
	big.Steps[0].Evidence = map[string]any{"k": strings.Repeat("a", MaxEvidenceBytes+1)}

	tests := []struct {
		name string
		mod  func() *InterpretRequest
		ok   bool
	}{
		{"valid", validReq, true},
		{"nil", func() *InterpretRequest { return nil }, false},
		{"no steps", func() *InterpretRequest { r := validReq(); r.Steps = nil; return r }, false},
		{"too many steps", func() *InterpretRequest { r := validReq(); r.Steps = many; return r }, false},
		{"40 steps", func() *InterpretRequest { r := validReq(); r.Steps = many[:MaxSteps]; return r }, true},
		{"hostname long", func() *InterpretRequest {
			r := validReq()
			r.Provider.Hostname = strings.Repeat("a", MaxHostnameChars+1)
			return r
		}, false},
		{"shape long", func() *InterpretRequest {
			r := validReq()
			r.Provider.TechPostfixShape = strings.Repeat("9", MaxShapeChars+1)
			return r
		}, false},
		{"codecs long", func() *InterpretRequest {
			r := validReq()
			r.Provider.Codecs = strings.Repeat("a", MaxCodecsChars+1)
			return r
		}, false},
		{"too many header names", func() *InterpretRequest {
			r := validReq()
			r.Provider.TechHeaderNames = make([]string, MaxHeaderNames+1)
			return r
		}, false},
		{"header name long", func() *InterpretRequest {
			r := validReq()
			r.Provider.TechHeaderNames = []string{strings.Repeat("a", MaxHeaderNameChars+1)}
			return r
		}, false},
		{"summary long", func() *InterpretRequest {
			r := validReq()
			r.Steps[0].Summary = strings.Repeat("a", MaxSummaryChars+1)
			return r
		}, false},
		{"hint long", func() *InterpretRequest {
			r := validReq()
			r.Steps[0].HintCode = strings.Repeat("a", MaxHintCodeChars+1)
			return r
		}, false},
		{"id long", func() *InterpretRequest {
			r := validReq()
			r.Steps[0].ID = strings.Repeat("a", MaxStepIDChars+1)
			return r
		}, false},
		{"evidence large", func() *InterpretRequest { return big }, false},
		{"evidence unmarshalable", func() *InterpretRequest {
			r := validReq()
			r.Steps[0].Evidence = map[string]any{"c": make(chan int)}
			return r
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRequest(tt.mod())
			if tt.ok {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Reason != ReasonInvalidArgument || ve.Status != cerrors.StatusInvalidArgument {
				t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
			}
		})
	}
}

func Test_ValidateRequest_errorHasNoInput(t *testing.T) {
	r := validReq()
	r.Steps[0].Summary = "SECRET-" + strings.Repeat("a", MaxSummaryChars)
	err := ValidateRequest(r)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error must exist and not echo input: %v", err)
	}
}

func Test_CheckSuggestedValue(t *testing.T) {
	tests := []struct {
		field, in string
		want      string
		ok        bool
	}{
		{FieldHostname, "sip.example.com", "sip.example.com", true},
		{FieldHostname, "sip.example.com:5060", "", false},
		{FieldHostname, "sip example", "", false},
		{FieldHostname, "", "", false},
		{FieldHostname, strings.Repeat("a", 256), "", false},
		{FieldTechPrefix, "0099#", "0099#", true},
		{FieldTechPrefix, "", "", true},
		{FieldTechPrefix, strings.Repeat("1", 65), "", false},
		{FieldTechPostfix, "ab\r\ncd", "", false},
		{FieldTechPostfix, "caf\u00e9", "", false},
		{FieldCodecs, "PCMU, pcma,g729", "pcmu,pcma,g729", true},
		{FieldCodecs, "opus", "opus", true},
		{FieldCodecs, "a", "", false},
		{FieldCodecs, "pcmu,,pcma", "", false},
		{FieldCodecs, "pcmu;pcma", "", false},
		{FieldCodecs, "a1,b2,c3,d4,e5,f6,g7,h8,i9", "", false},
		{FieldCodecs, "", "", false},
		{FieldTechHeaders, "X-Account", "X-Account", true},
		{FieldTechHeaders, "X-A1, P-Asserted", "X-A1,P-Asserted", true},
		{FieldTechHeaders, "X-Account: abc", "", false},
		{FieldTechHeaders, "X-Account=abc", "", false},
		{FieldTechHeaders, "X", "", false},
		{"destination", "1234", "", false},
		{"", "x", "", false},
	}
	for _, tt := range tests {
		got, ok := CheckSuggestedValue(tt.field, tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("%s %q: got (%q,%v), want (%q,%v)", tt.field, tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func Test_ValidateResponse(t *testing.T) {
	req := validReq()

	t.Run("nil and empty message", func(t *testing.T) {
		if _, err := ValidateResponse(req, nil); err == nil {
			t.Error("nil must fail")
		}
		if _, err := ValidateResponse(req, &InterpretResponse{Message: "  ``` \n * "}); err == nil {
			t.Error("a message that is empty after flattening must fail")
		}
		var ve *cerrors.VoipbinError
		_, err := ValidateResponse(req, &InterpretResponse{})
		if !errors.As(err, &ve) || ve.Reason != ReasonResponseInvalid {
			t.Errorf("reason: %v", err)
		}
	})

	t.Run("markdown is flattened and capped", func(t *testing.T) {
		raw := &InterpretResponse{Message: "# Title\n- **bold** item\n1. `code` step\n2) next\n\n```\nblock\n```\n" + strings.Repeat("x", 2000)}
		got, err := ValidateResponse(req, raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"`", "*", "#"} {
			if strings.Contains(got.Message, bad) {
				t.Errorf("message still has %q: %q", bad, got.Message)
			}
		}
		if !strings.HasPrefix(got.Message, "Title\nbold item\ncode step\nnext\nblock\n") {
			t.Errorf("flattened message: %q", got.Message)
		}
		if n := len([]rune(got.Message)); n > MaxMessageChars {
			t.Errorf("message too long: %d", n)
		}
		if !got.Available {
			t.Error("available must be true")
		}
	})

	t.Run("suggestions are checked", func(t *testing.T) {
		raw := &InterpretResponse{Message: "ok", Suggestions: []Suggestion{
			{Field: "hostname", CurrentValue: "model-said", SuggestedValue: "sip2.example.com", Reason: "line1\r\nline2 options_timeout seen", Basis: "rule"},
			{Field: "destination", SuggestedValue: "123", Reason: "r", Basis: "rule"},           // unknown field
			{Field: "codecs", SuggestedValue: "pcmu;x", Reason: "r", Basis: "rule"},             // bad format
			{Field: "tech_prefix", SuggestedValue: "0", Reason: "unrelated", Basis: "rule"},     // rule not backed
			{Field: "tech_postfix", SuggestedValue: "1", Reason: "options_timeout", Basis: "x"}, // other basis value
			{Field: "tech_headers", SuggestedValue: "X-Account", Reason: strings.Repeat("r", 400), Basis: "inference"},
		}}
		got, err := ValidateResponse(req, raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Suggestions) != 4 {
			t.Fatalf("kept %d: %+v", len(got.Suggestions), got.Suggestions)
		}
		s0 := got.Suggestions[0]
		if s0.CurrentValue != "" || s0.Basis != BasisRule || strings.ContainsAny(s0.Reason, "\r\n") {
			t.Errorf("first: %+v", s0)
		}
		if got.Suggestions[1].Field != FieldTechPrefix || got.Suggestions[1].Basis != BasisInference {
			t.Errorf("rule without a hint in the reason must be lowered: %+v", got.Suggestions[1])
		}
		if got.Suggestions[2].Basis != BasisInference {
			t.Errorf("other basis value must be inference: %+v", got.Suggestions[2])
		}
		if n := len([]rune(got.Suggestions[3].Reason)); n != MaxReasonChars {
			t.Errorf("reason length %d", n)
		}
	})

	t.Run("max five suggestions", func(t *testing.T) {
		var list []Suggestion
		for i := 0; i < 8; i++ {
			list = append(list, Suggestion{Field: "hostname", SuggestedValue: "a.example.com", Reason: "r"})
		}
		got, _ := ValidateResponse(req, &InterpretResponse{Message: "m", Suggestions: list})
		if len(got.Suggestions) != MaxSuggestions {
			t.Errorf("kept %d", len(got.Suggestions))
		}
	})

	t.Run("all dropped is still success", func(t *testing.T) {
		got, err := ValidateResponse(req, &InterpretResponse{Message: "m", Suggestions: []Suggestion{{Field: "x", SuggestedValue: "y"}}})
		if err != nil || got.Suggestions == nil || len(got.Suggestions) != 0 {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("nil request has no hints", func(t *testing.T) {
		got, err := ValidateResponse(nil, &InterpretResponse{Message: "m", Suggestions: []Suggestion{{Field: "hostname", SuggestedValue: "a.b", Reason: "options_timeout", Basis: "rule"}}})
		if err != nil || got.Suggestions[0].Basis != BasisInference {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}
