package listenhandler

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/activeflowhandler"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

func Test_v1Verifications(t *testing.T) {
	customerID := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	id := uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")
	afID := uuid.FromStringOrNil("44444444-4444-4444-8444-444444444444")
	pressed := time.Date(2026, 12, 29, 1, 2, 3, 0, time.UTC)

	tests := []struct {
		uri    string
		data   string
		expect func(m *activeflowhandler.MockActiveflowHandler, err error)
	}{
		{
			"/v1/verifications/start",
			`{"customer_id":"` + customerID.String() + `","reference_type":"call","reference_id":"` + id.String() + `","activeflow_id":"` + afID.String() + `","method":"sms"}`,
			func(m *activeflowhandler.MockActiveflowHandler, err error) {
				m.EXPECT().VerificationAIStart(gomock.Any(), customerID, verification.ReferenceTypeCall, id, afID, verification.MethodSMS).Return(&verification.AIResult{}, err)
			},
		},
		{
			"/v1/verifications/input",
			`{"customer_id":"` + customerID.String() + `","conversation_id":"` + id.String() + `","activeflow_id":"` + afID.String() + `"}`,
			func(m *activeflowhandler.MockActiveflowHandler, err error) {
				m.EXPECT().VerificationAIInput(gomock.Any(), customerID, id, afID).Return(&verification.AIResult{}, err)
			},
		},
		{
			"/v1/verifications/digit",
			`{"customer_id":"` + customerID.String() + `","call_id":"` + id.String() + `","digit":"1","tm_pressed":"2026-12-29T01:02:03Z"}`,
			func(m *activeflowhandler.MockActiveflowHandler, err error) {
				m.EXPECT().VerificationAIDigit(gomock.Any(), customerID, id, "1", pressed).Return(&verification.AIResult{}, err)
			},
		},
		{
			"/v1/verifications/status",
			`{"customer_id":"` + customerID.String() + `","reference_type":"call","reference_id":"` + id.String() + `"}`,
			func(m *activeflowhandler.MockActiveflowHandler, err error) {
				m.EXPECT().VerificationAIGet(gomock.Any(), customerID, verification.ReferenceTypeCall, id).Return(&verification.AIStatusResult{}, err)
			},
		},
	}

	for _, tt := range tests {
		// a 404 means "no verification route", so an error of a handler is never one.
		notFound := errors.Wrap(dbhandler.ErrNotFound, "could not get the variables")
		typedNotFound := errors.Wrap(cerrors.NotFound(commonoutline.ServiceNameCallManager, "CALL_NOT_FOUND", "The call was not found."), "could not get the call")
		for _, failure := range []error{nil, errors.New("down"), notFound, typedNotFound} {
			t.Run(tt.uri, func(t *testing.T) {
				mc := gomock.NewController(t)
				mockActiveflow := activeflowhandler.NewMockActiveflowHandler(mc)
				h := &listenHandler{activeflowHandler: mockActiveflow}
				tt.expect(mockActiveflow, failure)

				res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodPost, DataType: "application/json", Data: []byte(tt.data)})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if ok := res.StatusCode == 200; ok != (failure == nil) {
					t.Errorf("status: %d", res.StatusCode)
				}
				if res.StatusCode == 404 {
					t.Errorf("a failure must not be answered with 404")
				}
			})
		}
		h := &listenHandler{}
		if res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodPost, Data: []byte(`{`)}); err == nil && res.StatusCode == 200 {
			t.Errorf("%s: a broken request must fail", tt.uri)
		}
	}
}

// No request can set a verification variable.
func Test_v1VariablesIDVariablesPost_verificationKey(t *testing.T) {
	for _, key := range []string{"verify.state", "Verify.phone_number", " verify.email"} {
		mc := gomock.NewController(t)
		h := &listenHandler{variableHandler: variablehandler.NewMockVariableHandler(mc)} // no write is expected

		res, err := h.processRequest(&sock.Request{
			URI:      "/v1/variables/f842de3c-ccfd-11ec-bfcb-670259cb01f7/variables",
			Method:   sock.RequestMethodPost,
			DataType: "application/json",
			Data:     []byte(`{"variables":{"ok":"1","` + key + `":"verified"}}`),
		})
		if err == nil && res.StatusCode == 200 {
			t.Errorf("%q: the request must be refused", key)
		}
	}
}
