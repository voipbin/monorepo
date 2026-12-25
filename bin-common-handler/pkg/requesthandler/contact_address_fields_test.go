package requesthandler

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/sock"
)

// Test_ContactV1AddressUpdate_fields verifies that name and detail reach
// contact-manager on both update routes: an empty string is sent, an absent key
// is not.
func Test_ContactV1AddressUpdate_fields(t *testing.T) {
	calls := map[string]func(h *requestHandler, fields map[string]any){
		"nested": func(h *requestHandler, fields map[string]any) {
			_, _ = h.ContactV1AddressUpdate(context.Background(), uuid.Nil, uuid.Nil, fields)
		},
		"independent": func(h *requestHandler, fields map[string]any) {
			_, _ = h.ContactV1ContactAddressUpdate(context.Background(), uuid.Nil, uuid.Nil, uuid.Nil, fields)
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			for _, tt := range []struct {
				fields map[string]any
				want   string
			}{
				{map[string]any{"name": "n", "detail": "d"}, `{"name":"n","detail":"d"}`},
				{map[string]any{"name": "", "detail": ""}, `{"name":"","detail":""}`},
				{map[string]any{}, `{}`},
			} {
				fs := &errPathSock{res: &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{}`)}}
				call(&requestHandler{sock: fs}, tt.fields)
				if fs.lastReq == nil || string(fs.lastReq.Data) != tt.want {
					t.Errorf("request: %v, want data: %s", fs.lastReq, tt.want)
				}
			}
		})
	}
}

// Test_ContactV1ContactAddressList_filters verifies that unresolved is sent and
// that a target with "+" is read back unchanged by the receiver.
func Test_ContactV1ContactAddressList_filters(t *testing.T) {
	fs := &errPathSock{res: &sock.Response{StatusCode: 200, DataType: "application/json", Data: []byte(`{"result":[]}`)}}
	h := &requestHandler{sock: fs}

	filters := map[string]any{"unresolved": true, "type": "tel", "target": "+15550001111"}
	if _, err := h.ContactV1ContactAddressList(context.Background(), uuid.Nil, filters, "", 0); err != nil {
		t.Fatalf("could not list. err: %v", err)
	}

	u, err := url.Parse(fs.lastReq.URI)
	if err != nil {
		t.Fatalf("could not parse the uri. err: %v", err)
	}
	for key, want := range map[string]string{"unresolved": "true", "type": "tel", "target": "+15550001111"} {
		if got := u.Query().Get(key); got != want {
			t.Errorf("%s: %q, want: %q", key, got, want)
		}
	}
}

// Test_ConferenceV1ConferenceDeleteDelay_body verifies that the delayed request
// carries the deadline it was made for.
func Test_ConferenceV1ConferenceDeleteDelay_body(t *testing.T) {
	fs := &errPathSock{}
	h := &requestHandler{sock: fs}

	deadline := time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC)
	if err := h.ConferenceV1ConferenceDeleteDelay(context.Background(), uuid.Nil, 1000, deadline); err != nil {
		t.Fatalf("could not schedule. err: %v", err)
	}
	if want := `{"tm_timeout":"2026-01-01T00:00:00.123456Z"}`; fs.lastReq == nil || string(fs.lastReq.Data) != want {
		t.Errorf("request: %v, want data: %s", fs.lastReq, want)
	}
}
