package listenhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/poppyhandler"
	"monorepo/bin-poppy-manager/pkg/signinhandler"
)

const (
	testIDCust  = "11111111-aaaa-bbbb-cccc-000000000004"
	testIDNil   = "00000000-0000-0000-0000-000000000000"
	testIDOther = "11111111-aaaa-bbbb-cccc-000000000005"
)

type testMocks struct {
	sock   *sockhandler.MockSockHandler
	poppy  *poppyhandler.MockPoppyHandler
	signin *signinhandler.MockSigninHandler
}

func newTestHandler(mc *gomock.Controller) (*listenHandler, *testMocks) {
	m := &testMocks{
		sock:   sockhandler.NewMockSockHandler(mc),
		poppy:  poppyhandler.NewMockPoppyHandler(mc),
		signin: signinhandler.NewMockSigninHandler(mc),
	}
	h := &listenHandler{
		sockHandler:   m.sock,
		poppyHandler:  m.poppy,
		signinHandler: m.signin,
		ready:         func(context.Context) bool { return true },
	}
	return h, m
}

func newTestRequest(method sock.RequestMethod, uri string, data string) *sock.Request {
	r := &sock.Request{
		URI:      uri,
		Method:   method,
		DataType: "application/json",
	}
	if data != "" {
		r.Data = json.RawMessage(data)
	}
	return r
}

func Test_errorResponse(t *testing.T) {
	denied := cerrors.PermissionDenied(outline.ServiceNamePoppyManager, "TEST", "denied")
	var typedNil *cerrors.VoipbinError

	tests := []struct {
		name string

		err error

		expectStatus   int
		expectDataType string
	}{
		{"nil error", nil, http.StatusInternalServerError, ""},
		{"typed error", denied, http.StatusForbidden, cerrors.DataTypeVoipbinError},
		{"wrapped typed error", fmt.Errorf("wrap: %w", denied), http.StatusForbidden, cerrors.DataTypeVoipbinError},
		{"typed nil pointer fails to encode", typedNil, http.StatusInternalServerError, ""},
		{"legacy not found", dbhandler.ErrNotFound, http.StatusNotFound, ""},
		{"wrapped legacy not found", fmt.Errorf("wrap: %w", dbhandler.ErrNotFound), http.StatusNotFound, ""},
		{"other error", errors.New("boom"), http.StatusInternalServerError, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := errorResponse(tt.err)
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if res.DataType != tt.expectDataType {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectDataType, res.DataType)
			}
		})
	}
}

func Test_errorResponse_typedBody(t *testing.T) {
	e := cerrors.PermissionDenied(outline.ServiceNamePoppyManager, "TEST_REASON", "denied message")

	res := errorResponse(e)

	var got cerrors.VoipbinError
	if err := json.Unmarshal(res.Data, &got); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got.Status != cerrors.StatusPermissionDenied || got.Reason != "TEST_REASON" || got.Message != "denied message" {
		t.Errorf("Wrong match. got: %+v", got)
	}
}

func Test_simpleResponse(t *testing.T) {
	res := simpleResponse(http.StatusTeapot)
	if res.StatusCode != http.StatusTeapot || len(res.Data) != 0 || res.DataType != "" {
		t.Errorf("Wrong match. got: %+v", res)
	}
}

func Test_NewListenHandler(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockPoppy := poppyhandler.NewMockPoppyHandler(mc)
	mockSignin := signinhandler.NewMockSigninHandler(mc)

	res := NewListenHandler(mockSock, mockPoppy, mockSignin, func(context.Context) bool { return true })

	h, ok := res.(*listenHandler)
	if !ok {
		t.Fatalf("Wrong type. got: %T", res)
	}
	if h.sockHandler != mockSock || h.poppyHandler != mockPoppy || h.signinHandler != mockSignin {
		t.Errorf("handlers are not wired to the given instances")
	}
	if h.utilHanlder == nil {
		t.Errorf("utilHanlder must be initialized")
	}
}

func Test_Run(t *testing.T) {
	t.Run("queue create error", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h, m := newTestHandler(mc)

		m.sock.EXPECT().QueueCreate("test-queue", "normal").Return(errors.New("queue failure"))

		if err := h.Run("test-queue", "delay"); err == nil {
			t.Errorf("Wrong match. expect: error, got: nil")
		}
	})

	t.Run("consume started", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h, m := newTestHandler(mc)

		called := make(chan sock.CbMsgRPC, 1)
		m.sock.EXPECT().QueueCreate("test-queue", "normal").Return(nil)
		m.sock.EXPECT().ConsumeRPC(gomock.Any(), "test-queue", "poppy-manager", false, false, false, 10, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, _ string, _ bool, _ bool, _ bool, _ int, cb sock.CbMsgRPC) error {
				called <- cb
				return nil
			})

		if err := h.Run("test-queue", "delay"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		select {
		case cb := <-called:
			if cb == nil {
				t.Errorf("the consume callback must not be nil")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("ConsumeRPC was not called")
		}
	})

	t.Run("consume error is only logged", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h, m := newTestHandler(mc)

		called := make(chan struct{}, 1)
		m.sock.EXPECT().QueueCreate("test-queue", "normal").Return(nil)
		m.sock.EXPECT().ConsumeRPC(gomock.Any(), "test-queue", "poppy-manager", false, false, false, 10, gomock.Any()).
			DoAndReturn(func(_ context.Context, _ string, _ string, _ bool, _ bool, _ bool, _ int, _ sock.CbMsgRPC) error {
				defer close(called)
				return errors.New("consume failure")
			})

		if err := h.Run("test-queue", "delay"); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}

		select {
		case <-called:
		case <-time.After(2 * time.Second):
			t.Fatalf("ConsumeRPC was not called")
		}
	})
}

// The routes of the other resources of bin-webchat-manager are not served here.
func Test_processRequest_notFound(t *testing.T) {
	tests := []struct {
		name string
		uri  string
	}{
		{"unknown path", "/v1/unknown"},
		{"widgets", "/v1/widgets"},
		{"sessions", "/v1/sessions"},
		{"messages", "/v1/messages"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _ := newTestHandler(mc)

			res, err := h.processRequest(newTestRequest(sock.RequestMethodGet, tt.uri, ""))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != http.StatusNotFound {
				t.Errorf("Wrong match. expect: %d, got: %d", http.StatusNotFound, res.StatusCode)
			}
		})
	}
}

// Test_processRequest_notReady: until the data is in place no request reaches a handler.
func Test_processRequest_notReady(t *testing.T) {
	poppyID := uuid.Must(uuid.NewV4()).String()

	for _, r := range []*sock.Request{
		newTestRequest(sock.RequestMethodGet, "/v1/poppies?page_size=10", ""),
		newTestRequest(sock.RequestMethodPost, "/v1/poppies", "{}"),
		newTestRequest(sock.RequestMethodDelete, "/v1/poppies/"+poppyID, ""),
		newTestRequest(sock.RequestMethodPost, "/v1/poppies/"+poppyID+"/signing-keys/rotate", "{}"),
		newTestRequest(sock.RequestMethodGet, "/v1/unknown", ""),
	} {
		mc := gomock.NewController(t)
		h, _ := newTestHandler(mc) // no handler expectation: a call fails the test
		h.ready = func(context.Context) bool { return false }

		res, err := h.processRequest(r)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.StatusCode != http.StatusServiceUnavailable || res.DataType != cerrors.DataTypeVoipbinError {
			t.Errorf("Wrong response. uri: %s, got: %d %s", r.URI, res.StatusCode, res.DataType)
		}
		if got := cerrors.FromResponse(res); got == nil || !strings.Contains(got.Error(), "POPPY_DATA_NOT_READY") {
			t.Errorf("Wrong error. got: %v", got)
		}
		mc.Finish()
	}
}
