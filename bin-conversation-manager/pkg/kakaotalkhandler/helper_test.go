package kakaotalkhandler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/models/account"
)

const (
	testSecret    = "Abcdefghij_0123456789-xyz"
	testSenderKey = "test-sender-key-1"
	testToken     = "test-api-token-1"
	testUserKey   = "UserKey_aB-9"
	testMsgKey    = "20260101000000000TEST000000000001"
)

var (
	testAccountID  = uuid.FromStringOrNil("11111111-0000-4000-8000-000000000001")
	testCustomerID = uuid.FromStringOrNil("22222222-0000-4000-8000-000000000002")
)

func testAccount() *account.Account {
	return &account.Account{
		Identity: commonidentity.Identity{ID: testAccountID, CustomerID: testCustomerID},
		Type:     account.TypeKakaoTalk,
		Secret:   testSecret,
		Token:    testToken,

		ProviderData: []byte(`{"sender_key":"` + testSenderKey + `"}`),
	}
}

// hostGuardTransport fails every request that does not go to the test server host, so that a test
// that forgot to point the handler at the test server fails instead of calling a real dealer.
type hostGuardTransport struct {
	host string
}

func (g *hostGuardTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != g.host {
		return nil, fmt.Errorf("blocked: request to a host that is not the test server")
	}

	return http.DefaultTransport.RoundTrip(r)
}

// fakeLocker is an in-memory Locker.
type fakeLocker struct {
	mu       sync.Mutex
	held     map[string]string
	tryErr   error
	tryCount int
}

func newFakeLocker() *fakeLocker {
	return &fakeLocker{held: map[string]string{}}
}

func (l *fakeLocker) HookLockTry(_ context.Context, key string, token string, _ time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.tryCount++
	if l.tryErr != nil {
		return false, l.tryErr
	}
	if _, ok := l.held[key]; ok {
		return false, nil
	}
	l.held[key] = token

	return true, nil
}

func (l *fakeLocker) HookLockRelease(_ context.Context, key string, token string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.held[key] == token {
		delete(l.held, key)
	}

	return nil
}

func (l *fakeLocker) heldCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.held)
}

// newTestHandler builds a handler whose dealer base url is the given test server.
func newTestHandler(t *testing.T, srv *httptest.Server, req requesthandler.RequestHandler, locker Locker) *kakaotalkHandler {
	t.Helper()

	h, ok := NewKakaoTalkHandler(req, locker).(*kakaotalkHandler)
	if !ok {
		t.Fatalf("NewKakaoTalkHandler did not return *kakaotalkHandler")
	}

	h.lockWait = 30 * time.Millisecond
	h.lockStep = 5 * time.Millisecond

	h.baseURL = "http://127.0.0.1:1" // unreachable on purpose unless a server is given
	host := "127.0.0.1:1"
	if srv != nil {
		h.baseURL = srv.URL
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatalf("could not parse the test server url. err: %v", err)
		}
		host = u.Host
	}
	h.httpClient = &http.Client{Timeout: 300 * time.Millisecond, Transport: &hostGuardTransport{host: host}}

	return h
}
