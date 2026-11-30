package kakaotalkhandler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
)

func Test_Send(t *testing.T) {
	okBody := `{"common":{"authCode":"A000","authResult":"Success"},"data":{"code":"A000","result":"Success","msgKey":"` + testMsgKey + `","ref":"ref-1"}}`

	tests := []struct {
		name string

		status int
		body   string
		delay  time.Duration

		expectMsgKey string
		expectStatus cerrors.Status
		expectReason string
	}{
		{name: "success", status: 200, body: okBody, expectMsgKey: testMsgKey},
		{name: "http 400", status: 400, body: `{}`, expectStatus: cerrors.StatusFailedPrecondition, expectReason: ReasonSendRejected},
		{name: "http 401", status: 401, body: `{}`, expectStatus: cerrors.StatusFailedPrecondition, expectReason: ReasonSendRejected},
		{name: "http 429", status: 429, body: `{}`, expectStatus: cerrors.StatusFailedPrecondition, expectReason: ReasonSendRejected},
		{name: "http 500", status: 500, body: `{}`, expectStatus: cerrors.StatusUnavailable, expectReason: ReasonProviderUnavailable},
		{name: "http 503", status: 503, body: `{}`, expectStatus: cerrors.StatusUnavailable, expectReason: ReasonProviderUnavailable},
		{name: "http 302", status: 302, body: ``, expectStatus: cerrors.StatusUnavailable, expectReason: ReasonProviderUnavailable},
		{name: "not json", status: 200, body: `<html>`, expectStatus: cerrors.StatusUnavailable, expectReason: ReasonProviderUnavailable},
		{name: "too large", status: 200, body: `{"pad":"` + strings.Repeat("x", maxResponseBytes+10) + `"}`, expectStatus: cerrors.StatusUnavailable, expectReason: ReasonProviderUnavailable},
		{name: "auth code fail", status: 200, body: `{"common":{"authCode":"A401"},"data":{"code":"A000","msgKey":"k"}}`, expectStatus: cerrors.StatusFailedPrecondition, expectReason: ReasonSendRejected},
		{name: "data code fail", status: 200, body: `{"common":{"authCode":"A000"},"data":{"code":"C201","msgKey":""}}`, expectStatus: cerrors.StatusFailedPrecondition, expectReason: ReasonSendRejected},
		{name: "no message key", status: 200, body: `{"common":{"authCode":"A000"},"data":{"code":"A000"}}`, expectStatus: cerrors.StatusFailedPrecondition, expectReason: ReasonSendRejected},
		{name: "timeout", status: 200, body: okBody, delay: time.Second, expectStatus: cerrors.StatusUnavailable, expectReason: ReasonProviderUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var gotPath, gotAuth, gotType string
			var gotBody sendRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				mu.Lock()
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				gotType = r.Header.Get("Content-Type")
				_ = json.Unmarshal(data, &gotBody)
				mu.Unlock()

				if tt.delay > 0 {
					time.Sleep(tt.delay)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			h := newTestHandler(t, srv, nil, newFakeLocker())

			res, err := h.Send(context.Background(), testAccount(), testUserKey, "hello text", "ref-1")
			if tt.expectReason == "" {
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				if res != tt.expectMsgKey {
					t.Errorf("Wrong message key. expect: %s, got: %s", tt.expectMsgKey, res)
				}
			} else {
				var ve *cerrors.VoipbinError
				if !errors.As(err, &ve) {
					t.Fatalf("Expected a typed error, got: %v", err)
				}
				if ve.Status != tt.expectStatus || ve.Reason != tt.expectReason {
					t.Errorf("Wrong error. status: %s, reason: %s", ve.Status, ve.Reason)
				}
				for _, secretValue := range []string{testToken, testSenderKey, testUserKey, "hello text"} {
					if strings.Contains(ve.Message, secretValue) || strings.Contains(err.Error(), secretValue) {
						t.Errorf("The error must not hold a credential, the user key or the text.")
					}
				}
			}

			// the request
			mu.Lock()
			defer mu.Unlock()
			if gotPath != sendPath {
				t.Errorf("Wrong path. expect: %s, got: %s", sendPath, gotPath)
			}
			if gotAuth != "ApiKey "+testToken || gotType != "application/json" {
				t.Errorf("Wrong headers.")
			}
			if gotBody.UserKey != testUserKey || gotBody.SenderKey != testSenderKey || gotBody.MsgType != "TEXT" || gotBody.Message != "hello text" || gotBody.Ref != "ref-1" {
				t.Errorf("Wrong request body. got: %+v", gotBody)
			}
		})
	}
}

func Test_Send_unusableAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("The dealer must not be called for an unusable account.")
	}))
	defer srv.Close()
	h := newTestHandler(t, srv, nil, newFakeLocker())

	ac := testAccount()
	ac.Token = ""
	_, err := h.Send(context.Background(), ac, testUserKey, "text", "ref")

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Reason != ReasonAccountInvalid {
		t.Errorf("Expected the account invalid error, got: %v", err)
	}

	ac = testAccount()
	ac.ProviderData = []byte(`{}`)
	_, err = h.Send(context.Background(), ac, testUserKey, "text", "ref")
	if !errors.As(err, &ve) || ve.Reason != ReasonAccountInvalid {
		t.Errorf("Expected the account invalid error, got: %v", err)
	}
}

func Test_Send_blockedHost(t *testing.T) {
	// a handler that is not pointed at a test server must not reach any real host.
	h := newTestHandler(t, nil, nil, newFakeLocker())
	h.baseURL = "https://mars.ibapi.kr"

	_, err := h.Send(context.Background(), testAccount(), testUserKey, "text", "ref")

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Reason != ReasonProviderUnavailable {
		t.Fatalf("Expected the provider unavailable error from the blocked transport, got: %v", err)
	}
}

func Test_safeCode(t *testing.T) {
	tests := []struct {
		in, expect string
	}{
		{"A000", "A000"},
		{"C_201", "C_201"},
		{"", "unknown"},
		{strings.Repeat("A", 17), "unknown"},
		{"bad code", "unknown"},
		{"x\ny", "unknown"},
	}
	for _, tt := range tests {
		if got := safeCode(tt.in); got != tt.expect {
			t.Errorf("Wrong result. in: %q, expect: %s, got: %s", tt.in, tt.expect, got)
		}
	}
}
