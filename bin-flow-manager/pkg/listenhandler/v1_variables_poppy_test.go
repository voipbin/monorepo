package listenhandler

import (
	"regexp"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

const poppyTestVariableID = "6a2b3c4d-5e6f-4a1b-8c9d-0e1f2a3b4c5d"

// newPoppyTestListenHandler returns a listen handler with the real variable handler. The database mock
// has no default expectation, so a write that must be rejected fails the test if it reaches the database.
func newPoppyTestListenHandler(mc *gomock.Controller) (*listenHandler, *dbhandler.MockDBHandler) {
	mockDB := dbhandler.NewMockDBHandler(mc)
	return &listenHandler{
		sockHandler:     sockhandler.NewMockSockHandler(mc),
		variableHandler: variablehandler.NewVariableHandler(mockDB, requesthandler.NewMockRequestHandler(mc)),
	}, mockDB
}

func Test_v1VariablesIDVariablesPost_reserved(t *testing.T) {
	bodies := []string{
		`{"variables":{"voipbin.poppy.decision":"allow"}}`,
		`{"variables":{"VOIPBIN.POPPY.decision":"allow"}}`,
		`{"variables":{" VoIPBin.Poppy.x ":"allow"}}`,
		`{"variables":{"a":"1","voipbin.poppy.x":"allow","voipbin.call.x":"2"}}`,
	}

	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _ := newPoppyTestListenHandler(mc)

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/variables/" + poppyTestVariableID + "/variables",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(body),
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != 400 {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}
}

func Test_v1VariablesIDVariablesPost_otherSystemKey(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, mockDB := newPoppyTestListenHandler(mc)
	id := uuid.FromStringOrNil(poppyTestVariableID)

	mockDB.EXPECT().VariableGet(gomock.Any(), id).Return(&variable.Variable{ID: id, Variables: map[string]string{}}, nil)
	mockDB.EXPECT().VariableUpdate(gomock.Any(), &variable.Variable{ID: id, Variables: map[string]string{"voipbin.conversation.self.name": "n"}}).Return(nil)

	res, err := h.processRequest(&sock.Request{
		URI:      "/v1/variables/" + poppyTestVariableID + "/variables",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(`{"variables":{"voipbin.conversation.self.name":"n"}}`),
	})
	if err != nil || res.StatusCode != 200 {
		t.Errorf("Wrong match. expect: 200, got: %v, %v", res, err)
	}
}

func Test_v1VariablesIDVariablesKeyDelete_reserved(t *testing.T) {
	keys := []string{
		"voipbin.poppy.decision",
		"VOIPBIN.POPPY.decision",
		"voipbin.%2570oppy.x", // double encoded: decoded twice by the handler
		"voipbin.poppy.x+",
		"+voipbin.poppy.x",
		"%20voipbin.poppy.x",
		"voipbin.poppy.a%2Fb", // an encoded slash cuts the key at the slash (existing behavior), the cut key is checked
	}

	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _ := newPoppyTestListenHandler(mc)

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/variables/" + poppyTestVariableID + "/variables/" + key,
				Method:   sock.RequestMethodDelete,
				DataType: "application/json",
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != 400 {
				t.Errorf("Wrong match. expect: 400, got: %d", res.StatusCode)
			}
		})
	}
}

func Test_v1VariablesIDPoppyVariablesPost(t *testing.T) {
	tests := []struct {
		name string
		body string

		setup      func(mockDB *dbhandler.MockDBHandler, id uuid.UUID)
		expectCode int
	}{
		{
			name: "canonical keys are stored",
			body: `{"variables":{"voipbin.poppy.decision":"allow"}}`,
			setup: func(mockDB *dbhandler.MockDBHandler, id uuid.UUID) {
				mockDB.EXPECT().VariableGet(gomock.Any(), id).Return(&variable.Variable{ID: id, Variables: map[string]string{}}, nil)
				mockDB.EXPECT().VariableUpdate(gomock.Any(), &variable.Variable{ID: id, Variables: map[string]string{"voipbin.poppy.decision": "allow"}}).Return(nil)
			},
			expectCode: 200,
		},
		{name: "other system key", body: `{"variables":{"voipbin.call.x":"1"}}`, expectCode: 400},
		{name: "plain key", body: `{"variables":{"x":"1"}}`, expectCode: 400},
		{name: "upper case variant", body: `{"variables":{"VOIPBIN.POPPY.x":"1"}}`, expectCode: 400},
		{name: "mixed", body: `{"variables":{"voipbin.poppy.x":"1","y":"2"}}`, expectCode: 400},
		{name: "bad json", body: `{`, expectCode: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockDB := newPoppyTestListenHandler(mc)
			if tt.setup != nil {
				tt.setup(mockDB, uuid.FromStringOrNil(poppyTestVariableID))
			}

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/variables/" + poppyTestVariableID + "/poppy_variables",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(tt.body),
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectCode {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectCode, res.StatusCode)
			}
		})
	}
}

// Test_poppyVariablesRouting checks that the trusted route and the generic variable routes do not match
// each other's URIs, and that the trusted route accepts POST only.
func Test_poppyVariablesRouting(t *testing.T) {
	poppy := "/v1/variables/" + poppyTestVariableID + "/poppy_variables"
	generic := []string{
		"/v1/variables/" + poppyTestVariableID + "/variables",
		"/v1/variables/" + poppyTestVariableID + "/variables/key1",
		"/v1/variables/" + poppyTestVariableID,
		"/v1/variables/" + poppyTestVariableID + "/substitute",
	}

	for _, uri := range generic {
		if regV1VariablesIDPoppyVariables.MatchString(uri) {
			t.Errorf("The trusted route must not match %s", uri)
		}
	}
	for _, re := range []*regexp.Regexp{regV1VariablesID, regV1VariablesIDSubstitute, regV1VariablesIDVariables, regV1VariablesIDVariablesKey} {
		if re.MatchString(poppy) {
			t.Errorf("The route %s must not match the trusted URI", re)
		}
	}

	for _, uri := range []string{poppy + "/extra", "/v1/variables/not-a-uuid/poppy_variables"} {
		mc := gomock.NewController(t)
		h, _ := newPoppyTestListenHandler(mc)
		res, err := h.processRequest(&sock.Request{URI: uri, Method: sock.RequestMethodPost, DataType: "application/json", Data: []byte(`{"variables":{"voipbin.poppy.x":"1"}}`)})
		if err != nil || res.StatusCode != 404 {
			t.Errorf("Wrong match. uri: %s, expect: 404, got: %v, %v", uri, res, err)
		}
		mc.Finish()
	}

	for _, method := range []sock.RequestMethod{sock.RequestMethodGet, sock.RequestMethodPut, sock.RequestMethodDelete} {
		mc := gomock.NewController(t)
		h, _ := newPoppyTestListenHandler(mc)
		res, err := h.processRequest(&sock.Request{URI: poppy, Method: method, DataType: "application/json", Data: []byte(`{"variables":{"voipbin.poppy.x":"1"}}`)})
		if err != nil || res.StatusCode != 404 {
			t.Errorf("Wrong match. method: %s, expect: 404, got: %v, %v", method, res, err)
		}
		mc.Finish()
	}
}
