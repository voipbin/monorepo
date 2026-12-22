package listenhandler

import (
	"encoding/json"
	"testing"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/poppyhandler"
)

func Test_processRequest_poppyConversations(t *testing.T) {
	convID := uuid.FromStringOrNil("33333333-0000-0000-0000-000000000001")
	flowID := uuid.FromStringOrNil("44444444-0000-0000-0000-000000000001")
	owner := poppy.Owner{
		CustomerID: uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001"),
		PoppyID:    uuid.FromStringOrNil("22222222-0000-0000-0000-000000000001"),
		ClientID:   "client-a",
		UserID:     "user-a",
	}
	ownerJSON, _ := json.Marshal(owner)
	accepted := &poppy.Accepted{ConversationID: convID.String()}
	acceptedJSON := `{"conversation_id":"33333333-0000-0000-0000-000000000001"}`

	tests := []struct {
		name    string
		method  sock.RequestMethod
		uri     string
		body    string
		expect  func(m *poppyhandler.MockPoppyHandler)
		expData string
	}{
		{
			name: "create", method: sock.RequestMethodPost, uri: "/v1/poppy_conversations",
			body: `{"owner":` + string(ownerJSON) + `,"request_id":"r1","request_hash":"h1","flow_id":"` + flowID.String() + `","message":{"text":"hi"}}`,
			expect: func(m *poppyhandler.MockPoppyHandler) {
				m.EXPECT().Create(gomock.Any(), owner, "r1", "h1", flowID, uuid.Nil, "", &poppy.Message{Text: "hi"}).Return(accepted, nil)
			},
			expData: acceptedJSON,
		},
		{
			name: "message create", method: sock.RequestMethodPost, uri: "/v1/poppy_conversations/" + convID.String() + "/messages",
			body: `{"owner":` + string(ownerJSON) + `,"request_id":"r2","request_hash":"h2","flow_id":"` + flowID.String() + `","message":{"text":"hi"}}`,
			expect: func(m *poppyhandler.MockPoppyHandler) {
				m.EXPECT().MessageCreate(gomock.Any(), owner, convID, "r2", "h2", flowID, &poppy.Message{Text: "hi"}).Return(accepted, nil)
			},
			expData: acceptedJSON,
		},
		{
			name: "event list", method: sock.RequestMethodGet, uri: "/v1/poppy_conversations/" + convID.String() + "/events",
			body: `{"owner":` + string(ownerJSON) + `,"cursor":"c1","size":5}`,
			expect: func(m *poppyhandler.MockPoppyHandler) {
				m.EXPECT().EventList(gomock.Any(), owner, convID, "c1", 5).Return(&poppy.EventList{
					ConversationID: convID.String(), Events: []*poppy.Event{}, Cursor: "c1",
					Handoff: poppy.HandoffNone, Responder: poppy.ResponderAgent,
				}, nil)
			},
			expData: `{"conversation_id":"33333333-0000-0000-0000-000000000001","events":[],"cursor":"c1","has_more":false,"working":false,"handoff":"none","responder":"agent","closed":false}`,
		},
		{
			name: "handoff", method: sock.RequestMethodPost, uri: "/v1/poppy_conversations/" + convID.String() + "/handoff",
			body: `{"owner":` + string(ownerJSON) + `,"request_id":"r3","request_hash":"h3"}`,
			expect: func(m *poppyhandler.MockPoppyHandler) {
				m.EXPECT().Handoff(gomock.Any(), owner, convID, "r3", "h3").Return(accepted, nil)
			},
			expData: acceptedJSON,
		},
		{
			name: "handoff cancel", method: sock.RequestMethodPost, uri: "/v1/poppy_conversations/" + convID.String() + "/handoff/cancel",
			body: `{"owner":` + string(ownerJSON) + `,"request_id":"r4","request_hash":"h4"}`,
			expect: func(m *poppyhandler.MockPoppyHandler) {
				m.EXPECT().HandoffCancel(gomock.Any(), owner, convID, "r4", "h4").Return(accepted, nil)
			},
			expData: acceptedJSON,
		},
		{
			name: "close", method: sock.RequestMethodPost, uri: "/v1/poppy_conversations/" + convID.String() + "/close",
			body: `{"owner":` + string(ownerJSON) + `,"request_id":"r5","request_hash":"h5"}`,
			expect: func(m *poppyhandler.MockPoppyHandler) {
				m.EXPECT().Close(gomock.Any(), owner, convID, "r5", "h5").Return(accepted, nil)
			},
			expData: acceptedJSON,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockPoppy := poppyhandler.NewMockPoppyHandler(mc)
			h := &listenHandler{poppyHandler: mockPoppy}
			tt.expect(mockPoppy)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: tt.method, DataType: "application/json", Data: []byte(tt.body)})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != 200 || string(res.Data) != tt.expData {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %d %s", tt.expData, res.StatusCode, res.Data)
			}
		})
	}
}

func Test_processRequest_poppyConversations_errors(t *testing.T) {
	convID := uuid.FromStringOrNil("33333333-0000-0000-0000-000000000001")

	t.Run("a typed error becomes its status and body", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockPoppy := poppyhandler.NewMockPoppyHandler(mc)
		h := &listenHandler{poppyHandler: mockPoppy}
		mockPoppy.EXPECT().Close(gomock.Any(), gomock.Any(), convID, "r", "h").Return(nil, poppy.ErrDirectOpen(convID))

		res, err := h.processRequest(&sock.Request{URI: "/v1/poppy_conversations/" + convID.String() + "/close", Method: sock.RequestMethodPost, Data: []byte(`{"request_id":"r","request_hash":"h"}`)})
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.StatusCode != 409 {
			t.Errorf("Wrong status. expect: 409, got: %d, body: %s", res.StatusCode, res.Data)
		}
		var body struct {
			Reason  string           `json:"reason"`
			Details []map[string]any `json:"details"`
		}
		if errJSON := json.Unmarshal(res.Data, &body); errJSON != nil || body.Reason != poppy.ReasonDirectConversationOp ||
			len(body.Details) != 1 || body.Details[0]["conversation_id"] != convID.String() {
			t.Errorf("Wrong body. err: %v, body: %s", errJSON, res.Data)
		}
	})

	t.Run("not found is 404", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockPoppy := poppyhandler.NewMockPoppyHandler(mc)
		h := &listenHandler{poppyHandler: mockPoppy}
		mockPoppy.EXPECT().EventList(gomock.Any(), gomock.Any(), convID, "", 0).Return(nil, poppy.ErrNotFound())

		res, _ := h.processRequest(&sock.Request{URI: "/v1/poppy_conversations/" + convID.String() + "/events", Method: sock.RequestMethodGet, Data: []byte(`{}`)})
		if res.StatusCode != 404 {
			t.Errorf("Wrong status. expect: 404, got: %d", res.StatusCode)
		}
	})

	t.Run("a broken body is 400", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h := &listenHandler{poppyHandler: poppyhandler.NewMockPoppyHandler(mc)}

		res, _ := h.processRequest(&sock.Request{URI: "/v1/poppy_conversations", Method: sock.RequestMethodPost, Data: []byte(`{`)})
		if res.StatusCode != 400 {
			t.Errorf("Wrong status. expect: 400, got: %d", res.StatusCode)
		}
	})
}

func Test_processRequest_poppyConversationsAuthorization(t *testing.T) {
	convID := uuid.FromStringOrNil("33333333-0000-0000-0000-000000000001")
	customerID := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockPoppy := poppyhandler.NewMockPoppyHandler(mc)
	h := &listenHandler{poppyHandler: mockPoppy}
	mockPoppy.EXPECT().AuthorizationRequest(gomock.Any(), customerID, convID, "a b").Return(nil)

	res, err := h.processRequest(&sock.Request{
		URI:      "/v1/poppy_conversations/" + convID.String() + "/authorization",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(`{"customer_id":"` + customerID.String() + `","scope":"a b"}`),
	})
	if err != nil || res.StatusCode != 200 {
		t.Errorf("Wrong match. got: %+v, %v", res, err)
	}
}
