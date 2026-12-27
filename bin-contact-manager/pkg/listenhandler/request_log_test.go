package listenhandler

import (
	"testing"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/logtest"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	"monorepo/bin-contact-manager/models/casenote"
	"monorepo/bin-contact-manager/models/kase"
)

// Test_processRequest_caseContentNotLogged pins that the content of a case and
// of a case note stays out of the logs, at debug level, on success and on
// failure. The returned case and note hold other markers than the requests, so
// the response log is checked on its own.
func Test_processRequest_caseContentNotLogged(t *testing.T) {
	customerID := uuid.FromStringOrNil("bbbbbbbb-0101-0101-0101-000000000001")
	caseID := uuid.FromStringOrNil("bbbbbbbb-0101-0101-0101-000000000002")

	caseBody := `{"customer_id":"bbbbbbbb-0101-0101-0101-000000000001","self":{"type":"webchat","target":"reqself"},"peer":{"type":"web_session","target":"reqpeer","target_name":"reqtargetname"},"reference_type":"conversation_message","name":"reqname","detail":"Email: req@example.com"}`
	noteBody := `{"customer_id":"bbbbbbbb-0101-0101-0101-000000000001","author_type":"ai","text":"reqtext req@example.com"}`

	tests := []struct {
		name string

		uri  string
		body string
		err  error

		expectStatus int
	}{
		{"create case", "/v1/cases", caseBody, nil, 200},
		{"create case fails", "/v1/cases", caseBody, errors.New("insert failed"), 500},
		{"create case with a broken body", "/v1/cases", `{"detail":"Email: req@example.com"`, nil, 400},
		{"create note", "/v1/cases/bbbbbbbb-0101-0101-0101-000000000002/notes", noteBody, nil, 200},
		{"create note fails", "/v1/cases/bbbbbbbb-0101-0101-0101-000000000002/notes", noteBody, errors.New("insert failed"), 500},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockCase := newTestListenHandlerWithCase(mc)
			logs := logtest.New(t)

			switch {
			case tt.expectStatus == 400:
			case tt.uri == "/v1/cases":
				mockCase.EXPECT().Create(gomock.Any(), customerID, gomock.Any(), gomock.Any(), "conversation_message", "reqname", "Email: req@example.com", "").
					Return(&kase.Case{ID: caseID, Name: "resname", Detail: "res@example.com"}, tt.err)
			default:
				mockCase.EXPECT().CaseNoteCreate(gomock.Any(), customerID, caseID, "ai", gomock.Any(), "reqtext req@example.com").
					Return(&casenote.CaseNote{Text: "restext res@example.com"}, tt.err)
			}

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodPost, DataType: "application/json", Data: []byte(tt.body)})
			if err != nil {
				t.Fatalf("processRequest() error = %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if logs.Len() == 0 {
				t.Fatalf("Wrong match. expect the request to be logged")
			}
			logs.AssertAbsent(t, "@example", "reqself", "reqpeer", "reqtargetname", "reqname", "resname", "reqtext", "restext")
		})
	}
}

// Test_requestForLog_otherRoutes pins that the other routes log as before.
func Test_requestForLog_otherRoutes(t *testing.T) {
	tests := []struct {
		name string

		method sock.RequestMethod
		uri    string
	}{
		{"get cases", sock.RequestMethodGet, "/v1/cases?page_size=10"},
		{"get notes", sock.RequestMethodGet, "/v1/cases/bbbbbbbb-0101-0101-0101-000000000002/notes"},
		{"create contact", sock.RequestMethodPost, "/v1/contacts"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &sock.Request{URI: tt.uri, Method: tt.method}
			res := &sock.Response{StatusCode: 200}

			if got := requestForLog(req); got != any(req) {
				t.Errorf("Wrong match. expect the request itself, got: %v", got)
			}
			if got := responseForLog(req, res); got != any(res) {
				t.Errorf("Wrong match. expect the response itself, got: %v", got)
			}
		})
	}
}
