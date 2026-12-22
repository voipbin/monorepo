package requesthandler

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"
)

func Test_ConversationV1PoppyConversation(t *testing.T) {
	owner := cvpoppy.Owner{
		CustomerID: uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111"),
		PoppyID:    uuid.FromStringOrNil("22222222-2222-2222-2222-222222222222"),
		ClientID:   "client",
		UserID:     "user",
	}
	convID := uuid.FromStringOrNil("33333333-3333-3333-3333-333333333333")
	flowID := uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444")
	accepted := `{"conversation_id":"33333333-3333-3333-3333-333333333333"}`

	tests := []struct {
		name string
		call func(r *requestHandler) (any, error)

		expectURI    string
		expectMethod sock.RequestMethod
		expectBody   map[string]any

		response  string
		expectRes any
	}{
		{
			name: "create",
			call: func(r *requestHandler) (any, error) {
				return r.ConversationV1PoppyConversationCreate(context.Background(), owner, "req1", "hash1", flowID, uuid.Nil, "", &cvpoppy.Message{Text: "hi"})
			},
			expectURI:    "/v1/poppy_conversations",
			expectMethod: sock.RequestMethodPost,
			expectBody:   map[string]any{"request_id": "req1", "request_hash": "hash1", "flow_id": flowID.String()},
			response:     accepted,
			expectRes:    &cvpoppy.Accepted{ConversationID: convID.String()},
		},
		{
			name: "message create",
			call: func(r *requestHandler) (any, error) {
				return r.ConversationV1PoppyConversationMessageCreate(context.Background(), owner, convID, "req2", "hash2", flowID, &cvpoppy.Message{Text: "hi"})
			},
			expectURI:    "/v1/poppy_conversations/" + convID.String() + "/messages",
			expectMethod: sock.RequestMethodPost,
			expectBody:   map[string]any{"request_id": "req2", "request_hash": "hash2"},
			response:     accepted,
			expectRes:    &cvpoppy.Accepted{ConversationID: convID.String()},
		},
		{
			name: "event list",
			call: func(r *requestHandler) (any, error) {
				return r.ConversationV1PoppyConversationEventList(context.Background(), owner, convID, "evt_a", 10)
			},
			expectURI:    "/v1/poppy_conversations/" + convID.String() + "/events",
			expectMethod: sock.RequestMethodGet,
			expectBody:   map[string]any{"cursor": "evt_a", "size": float64(10)},
			response:     `{"conversation_id":"33333333-3333-3333-3333-333333333333","events":[],"cursor":"evt_a","has_more":false,"working":false,"handoff":"none","responder":"agent","closed":false}`,
			expectRes: &cvpoppy.EventList{
				ConversationID: convID.String(), Events: []*cvpoppy.Event{}, Cursor: "evt_a",
				Handoff: cvpoppy.HandoffNone, Responder: cvpoppy.ResponderAgent,
			},
		},
		{
			name: "handoff",
			call: func(r *requestHandler) (any, error) {
				return r.ConversationV1PoppyConversationHandoff(context.Background(), owner, convID, "req3", "hash3")
			},
			expectURI:    "/v1/poppy_conversations/" + convID.String() + "/handoff",
			expectMethod: sock.RequestMethodPost,
			expectBody:   map[string]any{"request_id": "req3"},
			response:     accepted,
			expectRes:    &cvpoppy.Accepted{ConversationID: convID.String()},
		},
		{
			name: "handoff cancel",
			call: func(r *requestHandler) (any, error) {
				return r.ConversationV1PoppyConversationHandoffCancel(context.Background(), owner, convID, "req4", "hash4")
			},
			expectURI:    "/v1/poppy_conversations/" + convID.String() + "/handoff/cancel",
			expectMethod: sock.RequestMethodPost,
			expectBody:   map[string]any{"request_id": "req4"},
			response:     accepted,
			expectRes:    &cvpoppy.Accepted{ConversationID: convID.String()},
		},
		{
			name: "close",
			call: func(r *requestHandler) (any, error) {
				return r.ConversationV1PoppyConversationClose(context.Background(), owner, convID, "req5", "hash5")
			},
			expectURI:    "/v1/poppy_conversations/" + convID.String() + "/close",
			expectMethod: sock.RequestMethodPost,
			expectBody:   map[string]any{"request_id": "req5"},
			response:     accepted,
			expectRes:    &cvpoppy.Accepted{ConversationID: convID.String()},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			r := &requestHandler{sock: mockSock}

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.conversation-manager.request", gomock.Any()).DoAndReturn(
				func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
					if req.URI != tt.expectURI || req.Method != tt.expectMethod {
						t.Errorf("Wrong request. expect: %s %s, got: %s %s", tt.expectMethod, tt.expectURI, req.Method, req.URI)
					}
					var body map[string]any
					if err := json.Unmarshal(req.Data, &body); err != nil {
						t.Fatalf("Wrong body. err: %v", err)
					}
					for k, v := range tt.expectBody {
						if body[k] != v {
							t.Errorf("Wrong body field. key: %s, expect: %v, got: %v", k, v, body[k])
						}
					}
					if _, ok := body["owner"].(map[string]any); !ok {
						t.Errorf("Wrong body. expect: the owner, got: %v", body)
					}
					return &sock.Response{StatusCode: 200, DataType: ContentTypeJSON, Data: []byte(tt.response)}, nil
				},
			)

			res, err := tt.call(r)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			got, _ := json.Marshal(res)
			want, _ := json.Marshal(tt.expectRes)
			if string(got) != string(want) {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", want, got)
			}
		})
	}
}

// Test_ConversationV1PoppyConversation_typedError verifies that the typed error of the service, with the
// id of the open Direct conversation in its details, reaches the caller.
func Test_ConversationV1PoppyConversation_typedError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	r := &requestHandler{sock: mockSock}

	ve := cvpoppy.ErrDirectOpen(uuid.FromStringOrNil("55555555-5555-5555-5555-555555555555"))
	resp, err := cerrors.ToResponse(ve)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).Return(resp, nil)

	_, errCall := r.ConversationV1PoppyConversationClose(context.Background(), cvpoppy.Owner{}, uuid.Nil, "req", "hash")

	var got *cerrors.VoipbinError
	if !errors.As(errCall, &got) {
		t.Fatalf("Wrong match. expect: a typed error, got: %v", errCall)
	}
	if got.Reason != cvpoppy.ReasonDirectConversationOp || got.Status != cerrors.StatusFailedPrecondition {
		t.Errorf("Wrong match. got: %+v", got)
	}
	if len(got.Details) != 1 || got.Details[0]["conversation_id"] != "55555555-5555-5555-5555-555555555555" {
		t.Errorf("Wrong details. got: %v", got.Details)
	}
}

func Test_ConversationV1PoppyConversationAuthorizationRequest(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	convID := uuid.FromStringOrNil("33333333-0000-0000-0000-000000000001")
	customerID := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")

	mockSock := sockhandler.NewMockSockHandler(mc)
	r := &requestHandler{sock: mockSock}

	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.conversation-manager.request", gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
			want := `{"customer_id":"11111111-0000-0000-0000-000000000001","scope":"a b"}`
			if req.URI != "/v1/poppy_conversations/"+convID.String()+"/authorization" || req.Method != sock.RequestMethodPost || string(req.Data) != want {
				t.Errorf("Wrong request. got: %s %s %s", req.Method, req.URI, req.Data)
			}
			return &sock.Response{StatusCode: 200}, nil
		},
	)

	if err := r.ConversationV1PoppyConversationAuthorizationRequest(context.Background(), convID, customerID, "a b"); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
