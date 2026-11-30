package servicehandler

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"
	hmhook "monorepo/bin-hook-manager/models/hook"
)

// Test_Conversation_ReceivedURI pins that the ReceivedURI sent to conversation-manager
// carries only the request path and query, so it is independent of the Host header value.
func Test_Conversation_ReceivedURI(t *testing.T) {
	const (
		accountPath  = "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c"
		customerPath = "/v1.0/conversation/customers/93a3d022-ea7a-11ec-a955-03ad3ccd0ea9/line"
		kakaoPath    = "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c/FAKESECRET/cstalk/message"
	)

	tests := []struct {
		name string

		host  string
		path  string
		query string
	}{
		// S1: hosts that make url.Parse fail when the host is joined in front of the path.
		{"S1 ipv4 with port", "10.0.0.5:8080", accountPath, ""},
		{"S1 ipv6 with port", "[::1]:80", accountPath, ""},
		{"S1 digit-leading host with port", "1hook:443", customerPath, ""},
		// S2: hosts that make url.Parse silently take the host as the scheme.
		{"S2 hostname with port", "hook.voipbin.net:443", accountPath, ""},
		{"S2 hostname with invalid port", "hook.voipbin.net:abc", accountPath, ""},
		// S3: plain hostname, query kept.
		{"S3 plain hostname", "hook.voipbin.net", accountPath, ""},
		{"S3 plain hostname with query", "hook.voipbin.net", customerPath, "hub.mode=subscribe&hub.challenge=c1"},
		// KakaoTalk shape: the account id stays at the same segment index.
		{"S1 kakaotalk path with ipv4 port", "10.0.0.5:8080", kakaoPath, ""},
		// characterization: already path-only before the change.
		{"empty host", "", accountPath, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := serviceHandler{reqHandler: mockReq}

			ctx := context.Background()

			target := tt.path
			if tt.query != "" {
				target += "?" + tt.query
			}

			r, _ := http.NewRequest(http.MethodPost, "http://hook.voipbin.net"+target, bytes.NewReader([]byte(`{"k":"v"}`)))
			r.Host = tt.host

			var got *hmhook.Hook
			mockReq.EXPECT().ConversationV1Hook(ctx, gomock.Any()).DoAndReturn(
				func(_ context.Context, req *hmhook.Hook) error {
					got = req
					return nil
				},
			)

			if _, err := h.Conversation(ctx, r); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if got.ReceivedURI != target {
				t.Errorf("Wrong ReceivedURI. expect: %q, got: %q", target, got.ReceivedURI)
			}

			u, err := url.Parse(got.ReceivedURI)
			if err != nil {
				t.Fatalf("ReceivedURI must parse. uri: %q, err: %v", got.ReceivedURI, err)
			}
			if u.Path != tt.path {
				t.Errorf("Wrong parsed path. expect: %q, got: %q", tt.path, u.Path)
			}
			if u.RawQuery != tt.query {
				t.Errorf("Wrong parsed query. expect: %q, got: %q", tt.query, u.RawQuery)
			}
		})
	}
}
