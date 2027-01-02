package engine_openai_handler

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sashabaranov/go-openai"
)

func Test_Send_success(t *testing.T) {
	var gotPath string
	var gotReq openai.ChatCompletionRequest

	h, _ := newTestEngine(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotReq)
		writeJSON(w, http.StatusOK, `{"id":"cmpl-3","choices":[{"index":0,"message":{"role":"assistant","content":"sent ok"}}]}`)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := h.Send(ctx, &openai.ChatCompletionRequest{
		Model:    "send-model",
		Messages: []openai.ChatCompletionMessage{{Role: "user", Content: "ping"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ID != "cmpl-3" || len(res.Choices) != 1 || res.Choices[0].Message.Content != "sent ok" {
		t.Errorf("wrong response: %+v", res)
	}
	if gotPath != "/chat/completions" {
		t.Errorf("wrong path: %s", gotPath)
	}
	if gotReq.Model != "send-model" || len(gotReq.Messages) != 1 || gotReq.Messages[0].Content != "ping" {
		t.Errorf("wrong request body: %+v", gotReq)
	}
}

// Test_Send_retry counts the requests that Send makes for each kind of failure. A 4xx other than
// 408 and 429 is answered once and the error of the client library is returned unchanged; the other
// failures are retried. The fake server succeeds on the second request, so a retried case ends
// after one backoff interval.
func Test_Send_retry(t *testing.T) {
	const okBody = `{"id":"cmpl-ok","choices":[{"index":0,"message":{"role":"assistant","content":"ok"}}]}`

	isAPIError := func(err error) bool {
		_, ok := err.(*openai.APIError)
		return ok
	}
	isRequestError := func(err error) bool {
		_, ok := err.(*openai.RequestError)
		return ok
	}

	tests := []struct {
		name   string
		status int
		body   string
		drop   bool // the connection is closed without a response

		wantCalls int32
		wantError func(error) bool // nil when Send succeeds
	}{
		{"400 object body", http.StatusBadRequest, `{"error":{"code":400,"message":"bad level","status":"INVALID_ARGUMENT"}}`, false, 1, isAPIError},
		{"400 array body", http.StatusBadRequest, `[{"error":{"code":400,"message":"bad level","status":"INVALID_ARGUMENT"}}]`, false, 1, isRequestError},
		// the error object can not be read: a RequestError that wraps an APIError without status
		{"400 unreadable error object", http.StatusBadRequest, `{"error":{"message":123}}`, false, 1, isRequestError},
		{"401", http.StatusUnauthorized, `{"error":{"message":"bad key"}}`, false, 1, isAPIError},
		{"408", http.StatusRequestTimeout, `{"error":{"message":"timeout"}}`, false, 2, nil},
		{"429", http.StatusTooManyRequests, `[{"error":{"code":429,"message":"slow down"}}]`, false, 2, nil},
		{"500", http.StatusInternalServerError, `{"error":{"message":"oops"}}`, false, 2, nil},
		{"dropped connection", 0, "", true, 2, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			h, _ := newTestEngine(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) > 1 {
					writeJSON(w, http.StatusOK, okBody)
					return
				}
				if tt.drop {
					panic(http.ErrAbortHandler)
				}
				writeJSON(w, tt.status, tt.body)
			})

			res, err := h.Send(context.Background(), &openai.ChatCompletionRequest{
				Model:    "send-model",
				Messages: []openai.ChatCompletionMessage{{Role: "user", Content: "ping"}},
			})
			if got := calls.Load(); got != tt.wantCalls {
				t.Errorf("wrong number of requests. expect: %d, got: %d", tt.wantCalls, got)
			}
			if tt.wantError == nil {
				if err != nil || res == nil || res.ID != "cmpl-ok" {
					t.Errorf("expected the response of the retry. res: %+v, err: %v", res, err)
				}
				return
			}
			if res != nil || !tt.wantError(err) {
				t.Errorf("wrong error. res: %+v, err: %T %v", res, err, err)
			}
		})
	}
}
