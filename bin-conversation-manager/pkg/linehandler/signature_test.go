package linehandler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/line/line-bot-sdk-go/v7/linebot"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-conversation-manager/internal/logtest"
)

func Test_verifySignature(t *testing.T) {
	const (
		secret = "test-channel-secret"
		body   = `{"destination":"U0","events":[]}`
		// printf '%s' "$body" | openssl dgst -sha256 -hmac "$secret" -binary | base64
		signature = "gQe1nlhCYUjCASVA8bc80PkuRrptjwZp4BwaK3x1fFw="
	)

	tests := []struct {
		name string

		secret    string
		body      string
		signature string

		expect error
	}{
		{"fixed vector", secret, body, signature, nil},
		{"empty secret", "", body, signature, errSecretEmpty},
		{"empty secret and signature", "", body, "", errSecretEmpty},
		{"empty signature", secret, body, "", errSignatureMissing},
		{"not base64", secret, body, "%%%", errSignatureMismatch},
		{"url safe base64", secret, body, "gQe1nlhCYUjCASVA8bc80PkuRrptjwZp4BwaK3x1fFw", errSignatureMismatch},
		{"truncated signature", secret, body, signature[:len(signature)-4], errSignatureMismatch},
		{"another secret", "another-secret", body, signature, errSignatureMismatch},
		{"another body", secret, body + " ", signature, errSignatureMismatch},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := verifySignature(tt.secret, []byte(tt.body), tt.signature); !errors.Is(err, tt.expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, err)
			}
		})
	}
}

// Test_Hook_signatureRejected checks that a rejected webhook reaches no request, lock or LINE API.
func Test_Hook_signatureRejected(t *testing.T) {
	const body = `{"events":[{"type":"message","source":{"type":"user","userId":"Utest-user"},"message":{"type":"text","id":"1","text":"hi"}}]}`

	tests := []struct {
		name      string
		signature string
		expect    error
	}{
		{"missing", "", errSignatureMissing},
		{"mismatch", testSign("another-secret", []byte(body)), errSignatureMismatch},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			var apiCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { apiCalls.Add(1) }))
			defer server.Close()

			locker := newTestLocker()
			h := NewLineHandler(requesthandler.NewMockRequestHandler(mc), locker, "", linebot.WithEndpointBase(server.URL))

			res, err := h.Hook(context.Background(), testHookAccount(), []byte(body), tt.signature)
			if !errors.Is(err, tt.expect) || res != nil {
				t.Errorf("Wrong match. expect: %v, got: %v, res: %v", tt.expect, err, res)
			}
			if locker.tries != 0 || apiCalls.Load() != 0 {
				t.Errorf("Wrong match. expect no calls. lock: %d, api: %d", locker.tries, apiCalls.Load())
			}
		})
	}
}

// Test_Hook_deletedAccount checks that a deleted account is refused before the signature check.
func Test_Hook_deletedAccount(t *testing.T) {
	logs := logtest.Capture(t)

	ac := testHookAccount()
	tmDelete := time.Now()
	ac.TMDelete = &tmDelete
	h := newTestHandler(nil, newTestLocker())

	if _, err := h.Hook(context.Background(), ac, []byte(`{"events":[]}`), ""); err == nil || errors.Is(err, errSignatureMissing) {
		t.Errorf("Wrong match. expect: deleted account error, got: %v", err)
	}
	for _, e := range logs.AllEntries() {
		if e.Level == logrus.WarnLevel {
			t.Errorf("Wrong match. expect no rejection warning, got: %q", e.Message)
		}
	}
}
