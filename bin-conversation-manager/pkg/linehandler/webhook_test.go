package linehandler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/line/line-bot-sdk-go/v7/linebot"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/internal/logtest"
	"monorepo/bin-conversation-manager/models/account"
)

const testWebhookAccountID = "e8f5795a-e6eb-11ec-bb81-c3cec34bd99c"

// testWebhookLINE is a local LINE API that records the requests.
type testWebhookLINE struct {
	mu       sync.Mutex
	requests []string
}

func newTestWebhookLINE(t *testing.T) (*testWebhookLINE, linebot.ClientOption) {
	t.Helper()

	res := &testWebhookLINE{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		res.mu.Lock()
		res.requests = append(res.requests, r.Method+" "+r.URL.Path+" "+strings.TrimSpace(string(body)))
		res.mu.Unlock()

		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(server.Close)

	return res, linebot.WithEndpointBase(server.URL)
}

func (l *testWebhookLINE) received() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]string(nil), l.requests...)
}

func testWebhookAccount() *account.Account {
	res := &account.Account{Type: account.TypeLine, Secret: "test-secret", Token: "test-token"}
	res.ID = uuid.FromStringOrNil(testWebhookAccountID)

	return res
}

// Test_Setup_webhookAddress checks the address that is sent to LINE.
func Test_Setup_webhookAddress(t *testing.T) {
	tests := []struct {
		name  string
		value string

		expectBase string
	}{
		{"empty is the default", "", "https://hook.voipbin.net"},
		{"configured", "https://hook.example.com", "https://hook.example.com"},
		{"trailing slash", "https://hook.example.com/", "https://hook.example.com"},
		{"trailing slashes", "https://hook.example.com//", "https://hook.example.com"},
		{"port", "https://hook.example.com:8443/", "https://hook.example.com:8443"},
		{"address literal", "https://[2001:db8::1]:8443", "https://[2001:db8::1]:8443"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, option := newTestWebhookLINE(t)
			h := NewLineHandler(nil, nil, tt.value, option)

			if err := h.Setup(context.Background(), testWebhookAccount()); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			expect := `PUT /v2/bot/channel/webhook/endpoint {"endpoint":"` + tt.expectBase + `/v1.0/conversation/accounts/` + testWebhookAccountID + `"}`
			if got := line.received(); len(got) != 1 || got[0] != expect {
				t.Errorf("Wrong match. expect: %s, got: %v", expect, got)
			}
		})
	}
}

// Test_Setup_unusableAddress checks that an unusable address fails the registration without a call to
// LINE, that the value is not printed, and that the teardown is not affected.
func Test_Setup_unusableAddress(t *testing.T) {
	const marker = "zzmarker"

	tests := []struct {
		name  string
		value string
	}{
		{"http", "http://zzmarker.example.com"},
		{"no scheme", "zzmarker.example.com"},
		{"opaque", "https:zzmarker"},
		{"other scheme", "ftp://zzmarker.example.com"},
		{"no host", "https://"},
		{"only a slash", "/"},
		{"port without host", "https://:443"},
		{"empty port", "https://zzmarker.example.com:"},
		{"path", "https://hook.example.com/zzmarker"},
		{"query", "https://hook.example.com?key=zzmarker"},
		{"empty query", "https://zzmarker.example.com?"},
		{"fragment", "https://hook.example.com#zzmarker"},
		{"empty fragment", "https://zzmarker.example.com#"},
		{"user information", "https://user:zzmarker@hook.example.com"},
		{"user information that does not parse", "https://user:zzmarker@hook.example.com:abc"},
		{"leading space", " https://zzmarker.example.com"},
		{"only a space", " "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logtest.Capture(t)
			line, option := newTestWebhookLINE(t)
			h := NewLineHandler(nil, nil, tt.value, option)

			err := h.Setup(context.Background(), testWebhookAccount())
			if err == nil {
				t.Fatalf("Wrong match. expect: error, got: ok")
			}
			if got := line.received(); len(got) != 0 {
				t.Errorf("Wrong match. expect: no request, got: %v", got)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("Wrong match. the error holds the value: %v", err)
			}

			startErrors := 0
			for _, e := range logs.AllEntries() {
				if e.Level == logrus.ErrorLevel && strings.HasPrefix(e.Message, "Invalid HOOK_PUBLIC_BASE_URL.") {
					startErrors++
				}
				line, errString := e.String()
				if errString != nil || strings.Contains(line, marker) {
					t.Errorf("Wrong match. the log holds the value or can not be read. line: %s, err: %v", line, errString)
				}
			}
			if startErrors != 1 {
				t.Errorf("Wrong match. expect one start error, got: %d", startErrors)
			}

			if errTeardown := h.Teardown(context.Background(), testWebhookAccount()); errTeardown != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", errTeardown)
			}
			expect := `PUT /v2/bot/channel/webhook/endpoint {"endpoint":""}`
			if got := line.received(); len(got) != 1 || got[0] != expect {
				t.Errorf("Wrong match. expect: %s, got: %v", expect, got)
			}
		})
	}
}

// Test_NewLineHandler_startLog checks that the address in use is logged.
func Test_NewLineHandler_startLog(t *testing.T) {
	tests := []struct {
		name  string
		value string

		expect string
	}{
		{"default", "", "Using the LINE webhook base URL. base_url: https://hook.voipbin.net"},
		{"configured", "https://hook.example.com/", "Using the LINE webhook base URL. base_url: https://hook.example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logtest.Capture(t)

			NewLineHandler(nil, nil, tt.value)

			e := logs.LastEntry()
			if e == nil || e.Level != logrus.InfoLevel || e.Message != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.expect, e)
			}
		})
	}
}
