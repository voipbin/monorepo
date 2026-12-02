package listenhandler

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-ai-manager/pkg/providerhelperhandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
)

var helperCustomerID = uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555")

func newProviderHelperListenHandler(t *testing.T) (*listenHandler, *providerhelperhandler.MockProviderHelperHandler) {
	t.Helper()
	m := providerhelperhandler.NewMockProviderHelperHandler(gomock.NewController(t))
	return &listenHandler{providerHelperHandler: m}, m
}

func helperInterpretRequest(t *testing.T, customerID uuid.UUID) *sock.Request {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"customer_id": customerID,
		"provider":    map[string]any{"hostname": "sip.example.com"},
		"steps":       []map[string]any{{"id": "options", "scenario": "signal", "status": "fail", "summary": "s", "hint_code": "options_timeout"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &sock.Request{URI: providerhelper.URIInterpret, Method: sock.RequestMethodPost, DataType: "application/json", Data: data}
}

func Test_isProviderHelperRoute(t *testing.T) {
	tests := []struct {
		uri    string
		method sock.RequestMethod
		want   bool
	}{
		{providerhelper.URIInterpret, sock.RequestMethodPost, true},
		{providerhelper.URIStatus, sock.RequestMethodGet, true},
		{providerhelper.URIInterpret, sock.RequestMethodGet, true},
		{providerhelper.URIStatus, sock.RequestMethodDelete, true},
		{providerhelper.URIInterpret + "/", sock.RequestMethodPost, false},
		{providerhelper.URIStatus + "?x=1", sock.RequestMethodGet, false},
		{"/v1/provider_helper", sock.RequestMethodGet, false},
		{"/v1/ais", sock.RequestMethodGet, false},
		{"", sock.RequestMethodGet, false},
	}
	for _, tt := range tests {
		if got := isProviderHelperRoute(&sock.Request{URI: tt.uri, Method: tt.method}); got != tt.want {
			t.Errorf("%s %s: got %v, want %v", tt.method, tt.uri, got, tt.want)
		}
	}
}

func Test_processProviderHelper_interpretSuccess(t *testing.T) {
	h, m := newProviderHelperListenHandler(t)
	m.EXPECT().Interpret(gomock.Any(), helperCustomerID, gomock.Any()).DoAndReturn(
		func(_ any, _ uuid.UUID, req *providerhelper.InterpretRequest) (*providerhelper.InterpretResponse, error) {
			if req.Provider.Hostname != "sip.example.com" || len(req.Steps) != 1 || req.Steps[0].HintCode != "options_timeout" {
				t.Errorf("the request must reach the handler intact: %+v", req)
			}
			return &providerhelper.InterpretResponse{Available: true, Message: "hi", Suggestions: []providerhelper.Suggestion{}}, nil
		})

	resp, err := h.processRequest(helperInterpretRequest(t, helperCustomerID))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("resp: %+v, err: %v", resp, err)
	}
	var out providerhelper.InterpretResponse
	if errUnmarshal := json.Unmarshal(resp.Data, &out); errUnmarshal != nil || out.Message != "hi" || !out.Available {
		t.Errorf("body: %s (%v)", resp.Data, errUnmarshal)
	}
}

func Test_processProviderHelper_interpretErrors(t *testing.T) {
	t.Run("missing customer", func(t *testing.T) {
		h, _ := newProviderHelperListenHandler(t)
		resp, err := h.processRequest(helperInterpretRequest(t, uuid.Nil))
		if err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("resp: %+v, err: %v", resp, err)
		}
	})

	t.Run("bad body", func(t *testing.T) {
		h, _ := newProviderHelperListenHandler(t)
		req := &sock.Request{URI: providerhelper.URIInterpret, Method: sock.RequestMethodPost, Data: []byte(`{"customer_id": SECRET-BODY`)}
		resp, err := h.processRequest(req)
		if err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("resp: %+v, err: %v", resp, err)
		}
		if strings.Contains(string(resp.Data), "SECRET") {
			t.Errorf("the error must not quote the body: %s", resp.Data)
		}
	})

	t.Run("handler error is an error response, not an error", func(t *testing.T) {
		h, m := newProviderHelperListenHandler(t)
		m.EXPECT().Interpret(gomock.Any(), helperCustomerID, gomock.Any()).Return(nil,
			providerhelperErr())
		resp, err := h.processRequest(helperInterpretRequest(t, helperCustomerID))
		if err != nil || resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("resp: %+v, err: %v", resp, err)
		}
	})

	t.Run("panic becomes a bare 500", func(t *testing.T) {
		h, m := newProviderHelperListenHandler(t)
		m.EXPECT().Interpret(gomock.Any(), helperCustomerID, gomock.Any()).DoAndReturn(
			func(_ any, _ uuid.UUID, _ *providerhelper.InterpretRequest) (*providerhelper.InterpretResponse, error) {
				panic("SECRET-PANIC")
			})
		resp, err := h.processRequest(helperInterpretRequest(t, helperCustomerID))
		if err != nil || resp.StatusCode != http.StatusInternalServerError || len(resp.Data) != 0 {
			t.Errorf("resp: %+v, err: %v", resp, err)
		}
	})
}

func Test_processProviderHelper_status(t *testing.T) {
	for _, available := range []bool{true, false} {
		h, m := newProviderHelperListenHandler(t)
		m.EXPECT().Status(gomock.Any()).Return(&providerhelper.StatusResponse{Available: available})

		resp, err := h.processRequest(&sock.Request{URI: providerhelper.URIStatus, Method: sock.RequestMethodGet})
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("resp: %+v, err: %v", resp, err)
		}
		var out providerhelper.StatusResponse
		if errUnmarshal := json.Unmarshal(resp.Data, &out); errUnmarshal != nil || out.Available != available {
			t.Errorf("body: %s", resp.Data)
		}
	}
}

func Test_processProviderHelper_wrongMethod(t *testing.T) {
	for _, req := range []*sock.Request{
		{URI: providerhelper.URIInterpret, Method: sock.RequestMethodGet},
		{URI: providerhelper.URIStatus, Method: sock.RequestMethodPost, Data: []byte(`SECRET`)},
	} {
		h, _ := newProviderHelperListenHandler(t)
		resp, err := h.processRequest(req)
		if err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s: resp: %+v, err: %v", req.Method, req.URI, resp, err)
		}
	}
}

func providerhelperErr() error {
	return cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonTimeout, "the provider helper took too long, try again")
}
