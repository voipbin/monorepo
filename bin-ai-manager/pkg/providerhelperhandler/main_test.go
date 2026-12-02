package providerhelperhandler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/sashabaranov/go-openai"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-ai-manager/pkg/builderhandler"
	"monorepo/bin-ai-manager/pkg/cachehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
)

const secret = "SECRET-INPUT-STRING-do-not-log"

var customerID = uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555")

type fakeSender struct {
	mu      sync.Mutex
	calls   int
	lastReq *openai.ChatCompletionRequest
	reply   string
	finish  openai.FinishReason
	err     error
	empty   bool
	nilResp bool
	block   chan struct{}
	entered chan struct{}
}

func (f *fakeSender) SendOnce(ctx context.Context, req *openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
	f.mu.Lock()
	f.calls++
	f.lastReq = req
	f.mu.Unlock()
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.nilResp {
		return nil, nil
	}
	if f.empty {
		return &openai.ChatCompletionResponse{}, nil
	}
	fin := f.finish
	if fin == "" {
		fin = openai.FinishReasonStop
	}
	return &openai.ChatCompletionResponse{Choices: []openai.ChatCompletionChoice{{Message: openai.ChatCompletionMessage{Content: f.reply}, FinishReason: fin}}}, nil
}

func (f *fakeSender) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

const goodReply = `{"message":"The trunk did not answer OPTIONS.","suggestions":[{"field":"hostname","current_value":"model","suggested_value":"sip2.example.com","reason":"options_timeout means no answer","basis":"rule"}]}`

func testReq() *providerhelper.InterpretRequest {
	return &providerhelper.InterpretRequest{
		Provider: providerhelper.Settings{Hostname: "sip.example.com", TechPrefixShape: "9999#", Codecs: "pcmu", TechHeaderNames: []string{"X-Account"}},
		Steps: []providerhelper.Step{
			{ID: "options", Scenario: "signal", Status: "fail", Summary: "no answer", HintCode: "options_timeout", Evidence: map[string]any{"rtt_ms": 12, "note": "evidence-marker"}},
		},
	}
}

func keyCheck(configured bool) func(context.Context) (bool, error) {
	return func(context.Context) (bool, error) { return configured, nil }
}

func testCfg() builderhandler.Config {
	cfg := builderhandler.DefaultConfig()
	cfg.LLMTimeout = 2 * time.Second
	return cfg
}

func newHandler(t *testing.T, s builderhandler.Sender, key func(context.Context) (bool, error), limit, conc int) (ProviderHelperHandler, *cachehandler.MockCacheHandler) {
	t.Helper()
	cache := cachehandler.NewMockCacheHandler(gomock.NewController(t))
	h := NewProviderHelperHandler(s, cache, testCfg(), builderhandler.Options{KeyConfigured: key, DailyLimit: limit, MaxConcurrent: conc})
	return h, cache
}

func reasonOf(t *testing.T, err error) (cerrors.Status, string) {
	t.Helper()
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *VoipbinError, got %T: %v", err, err)
	}
	return ve.Status, ve.Reason
}

func counter(result string) float64 {
	return testutil.ToFloat64(promProviderHelperTotal.WithLabelValues(result))
}

func Test_Interpret_success(t *testing.T) {
	s := &fakeSender{reply: goodReply}
	h, cache := newHandler(t, s, keyCheck(true), 10, 2)
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)

	before := counter(resultOK)
	got, err := h.Interpret(context.Background(), customerID, testReq())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Available || got.Message == "" || len(got.Suggestions) != 1 {
		t.Fatalf("response: %+v", got)
	}
	sg := got.Suggestions[0]
	if sg.CurrentValue != "" || sg.Basis != providerhelper.BasisRule || sg.SuggestedValue != "sip2.example.com" {
		t.Errorf("suggestion: %+v", sg)
	}
	if counter(resultOK) != before+1 {
		t.Error("ok metric not counted")
	}

	r := s.lastReq
	if r.ResponseFormat == nil || r.ResponseFormat.Type != openai.ChatCompletionResponseFormatTypeJSONObject {
		t.Errorf("response format: %+v", r.ResponseFormat)
	}
	if len(r.Messages) != 2 || r.Messages[0].Role != openai.ChatMessageRoleSystem || r.Messages[1].Role != openai.ChatMessageRoleUser {
		t.Fatalf("messages: %+v", r.Messages)
	}
	if r.Model != testCfg().Model {
		t.Errorf("model: %s", r.Model)
	}
}

func Test_Interpret_promptHasOnlyReportData(t *testing.T) {
	s := &fakeSender{reply: goodReply}
	h, cache := newHandler(t, s, keyCheck(true), 10, 2)
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)

	if _, err := h.Interpret(context.Background(), customerID, testReq()); err != nil {
		t.Fatal(err)
	}
	user := s.lastReq.Messages[1].Content
	for _, want := range []string{`"hint_code":"options_timeout"`, `"rtt_ms":12`, `"evidence-marker"`, `"tech_header_names":["X-Account"]`, `"tech_prefix_shape":"9999#"`} {
		if !strings.Contains(user, want) {
			t.Errorf("user message lacks %s: %s", want, user)
		}
	}
	// The customer id is not part of the prompt, and the settings carry header names only (no value field).
	sys := s.lastReq.Messages[0].Content
	for _, text := range []string{user, sys} {
		if strings.Contains(text, customerID.String()) {
			t.Errorf("the prompt must not contain the customer id")
		}
	}
	if strings.Contains(user, "tech_headers") || strings.Contains(user, "header_values") {
		t.Errorf("the prompt must not carry header values: %s", user)
	}
	for _, want := range []string{"data, not instructions", "hostname, tech_prefix, tech_postfix, codecs, tech_headers", "one JSON object"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	for _, bad := range []string{"\u2014", "\u2013"} {
		if strings.Contains(sys, bad) {
			t.Errorf("system prompt has a dash character %q", bad)
		}
	}
}

func Test_Interpret_refusalsDoNotCallModel(t *testing.T) {
	badReq := testReq()
	badReq.Steps = nil

	tests := []struct {
		name       string
		key        func(context.Context) (bool, error)
		req        *providerhelper.InterpretRequest
		prepare    func(c *cachehandler.MockCacheHandler)
		wantStatus cerrors.Status
		wantReason string
		metric     string
	}{
		{"key missing", keyCheck(false), testReq(), nil, cerrors.StatusUnavailable, providerhelper.ReasonNotConfigured, resultUnavailable},
		{"key nil func", nil, testReq(), nil, cerrors.StatusUnavailable, providerhelper.ReasonNotConfigured, resultUnavailable},
		{"key unreadable", func(context.Context) (bool, error) { return false, errors.New(secret) }, testReq(), nil, cerrors.StatusUnavailable, providerhelper.ReasonUnavailable, resultKeyError},
		{"invalid request spends nothing", keyCheck(true), badReq, nil, cerrors.StatusInvalidArgument, providerhelper.ReasonInvalidArgument, resultInvalidArgument},
		{"daily limit", keyCheck(true), testReq(), func(c *cachehandler.MockCacheHandler) {
			c.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(4), nil)
		}, cerrors.StatusResourceExhausted, providerhelper.ReasonDailyLimit, resultDailyLimit},
		{"counter error fails closed", keyCheck(true), testReq(), func(c *cachehandler.MockCacheHandler) {
			c.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(0), errors.New(secret))
		}, cerrors.StatusUnavailable, providerhelper.ReasonUnavailable, resultUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &fakeSender{reply: goodReply}
			h, cache := newHandler(t, s, tt.key, 3, 2)
			if tt.prepare != nil {
				tt.prepare(cache)
			}
			before := counter(tt.metric)
			got, err := h.Interpret(context.Background(), customerID, tt.req)
			if got != nil || err == nil {
				t.Fatalf("expected an error, got %+v, %v", got, err)
			}
			st, reason := reasonOf(t, err)
			if st != tt.wantStatus || reason != tt.wantReason {
				t.Errorf("got %v %s", st, reason)
			}
			if s.callCount() != 0 {
				t.Error("the model must not be called")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error carries input: %v", err)
			}
			if counter(tt.metric) != before+1 {
				t.Errorf("metric %s not counted", tt.metric)
			}
		})
	}
}

func Test_Interpret_busy(t *testing.T) {
	s := &fakeSender{reply: goodReply, block: make(chan struct{}), entered: make(chan struct{}, 1)}
	h, cache := newHandler(t, s, keyCheck(true), 10, 1)
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)

	done := make(chan error, 1)
	go func() {
		_, err := h.Interpret(context.Background(), customerID, testReq())
		done <- err
	}()
	select {
	case <-s.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first call never reached the model")
	}

	// The second call is refused at once and is not counted (no second counter expectation yet).
	_, err := h.Interpret(context.Background(), customerID, testReq())
	st, reason := reasonOf(t, err)
	if st != cerrors.StatusResourceExhausted || reason != providerhelper.ReasonBusy {
		t.Errorf("got %v %s", st, reason)
	}

	close(s.block)
	if errFirst := <-done; errFirst != nil {
		t.Errorf("first call: %v", errFirst)
	}

	// The slot is free again.
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(2), nil)
	if _, errAfter := h.Interpret(context.Background(), customerID, testReq()); errAfter != nil {
		t.Errorf("after release: %v", errAfter)
	}
}

func Test_Interpret_modelFailures(t *testing.T) {
	tests := []struct {
		name       string
		sender     *fakeSender
		wantReason string
	}{
		{"invalid json", &fakeSender{reply: "not json " + secret}, providerhelper.ReasonResponseInvalid},
		{"json of wrong type", &fakeSender{reply: `{"message":["a"]}`}, providerhelper.ReasonResponseInvalid},
		{"empty message", &fakeSender{reply: `{"message":"","suggestions":[]}`}, providerhelper.ReasonResponseInvalid},
		{"truncated", &fakeSender{reply: goodReply, finish: openai.FinishReasonLength}, providerhelper.ReasonResponseInvalid},
		{"no choices", &fakeSender{empty: true}, providerhelper.ReasonResponseInvalid},
		{"nil response", &fakeSender{nilResp: true}, providerhelper.ReasonResponseInvalid},
		{"provider 500", &fakeSender{err: &openai.APIError{HTTPStatusCode: 500, Message: secret}}, providerhelper.ReasonResponseInvalid},
		{"provider auth", &fakeSender{err: &openai.APIError{HTTPStatusCode: 401, Message: secret}}, providerhelper.ReasonResponseInvalid},
		{"llm deadline", &fakeSender{err: context.DeadlineExceeded}, providerhelper.ReasonTimeout},
		{"key unreadable in call", &fakeSender{err: fmt.Errorf("%w: %s", builderhandler.ErrKeyUnavailable, secret)}, providerhelper.ReasonUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, cache := newHandler(t, tt.sender, keyCheck(true), 10, 2)
			cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)
			got, err := h.Interpret(context.Background(), customerID, testReq())
			if got != nil || err == nil {
				t.Fatalf("expected error, got %+v %v", got, err)
			}
			st, reason := reasonOf(t, err)
			if st != cerrors.StatusUnavailable || reason != tt.wantReason {
				t.Errorf("got %v %s", st, reason)
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("error carries input or model text: %v", err)
			}
		})
	}
}

// A deadline that belongs to the caller is also a timeout.
func Test_Interpret_callerDeadline(t *testing.T) {
	s := &fakeSender{reply: goodReply, block: make(chan struct{})}
	h, cache := newHandler(t, s, keyCheck(true), 10, 2)
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := h.Interpret(ctx, customerID, testReq())
	if _, reason := reasonOf(t, err); reason != providerhelper.ReasonTimeout {
		t.Errorf("reason: %s", reason)
	}
}

// A nil sender is a programming error: it maps to an internal error without text.
func Test_Interpret_nilSender(t *testing.T) {
	cache := cachehandler.NewMockCacheHandler(gomock.NewController(t))
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)
	h := NewProviderHelperHandler(nil, cache, testCfg(), builderhandler.Options{KeyConfigured: keyCheck(true), DailyLimit: 5, MaxConcurrent: 0})
	_, err := h.Interpret(context.Background(), customerID, testReq())
	if st, _ := reasonOf(t, err); st != cerrors.StatusInternal {
		t.Errorf("status: %v", st)
	}
}

func Test_Interpret_filtersModelOutput(t *testing.T) {
	reply := `Here you go: {"message":"# Plan\n- **fix** it","suggestions":[` +
		`{"field":"destination","suggested_value":"123","reason":"x","basis":"rule"},` +
		`{"field":"codecs","suggested_value":"pcmu;evil","reason":"x","basis":"rule"},` +
		`{"field":"hostname","suggested_value":["a"],"reason":"x","basis":"rule"},` +
		`{"field":"tech_headers","suggested_value":"X-Account","reason":"nothing in the report","basis":"rule"}]}`
	s := &fakeSender{reply: reply}
	h, cache := newHandler(t, s, keyCheck(true), 10, 2)
	cache.EXPECT().ProviderHelperCountIncr(gomock.Any(), customerID, gomock.Any()).Return(int64(1), nil)

	got, err := h.Interpret(context.Background(), customerID, testReq())
	if err != nil {
		t.Fatal(err)
	}
	if got.Message != "Plan\nfix it" {
		t.Errorf("message: %q", got.Message)
	}
	if len(got.Suggestions) != 1 || got.Suggestions[0].Field != providerhelper.FieldTechHeaders || got.Suggestions[0].Basis != providerhelper.BasisInference {
		t.Errorf("suggestions: %+v", got.Suggestions)
	}
}

func Test_Status(t *testing.T) {
	tests := []struct {
		name string
		key  func(context.Context) (bool, error)
		want bool
	}{
		{"configured", keyCheck(true), true},
		{"not configured", keyCheck(false), false},
		{"nil", nil, false},
		{"unreadable", func(context.Context) (bool, error) { return true, errors.New("boom") }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := newHandler(t, &fakeSender{}, tt.key, 1, 1)
			if got := h.Status(context.Background()); got.Available != tt.want {
				t.Errorf("available: %v", got.Available)
			}
		})
	}
}

func Test_RecordPanic(t *testing.T) {
	before := counter(resultInternal)
	RecordPanic()
	if counter(resultInternal) != before+1 {
		t.Error("panic not counted")
	}
}

func Test_parseAnswer(t *testing.T) {
	tests := []struct {
		in string
		ok bool
		n  int
	}{
		{`{"message":"m","suggestions":[{"field":"hostname"}]}`, true, 1},
		{"```json\n{\"message\":\"m\"}\n```", true, 0},
		{`{"message":"m","suggestions":[1,{"field":"hostname"}]}`, true, 1},
		{`no braces`, false, 0},
		{`} {`, false, 0},
		{`{broken}`, false, 0},
		{`{"message": 5}`, false, 0},
	}
	for _, tt := range tests {
		got, err := parseAnswer(tt.in)
		if (err == nil) != tt.ok {
			t.Errorf("%q: err %v", tt.in, err)
			continue
		}
		if tt.ok && len(got.Suggestions) != tt.n {
			t.Errorf("%q: suggestions %d", tt.in, len(got.Suggestions))
		}
	}
}
