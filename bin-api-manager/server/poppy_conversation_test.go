package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/logtest"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

const (
	convBase = "/poppies/" + poppyPublicSlug + "/conversations"
	convID   = "0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d"
)

var convAccess = &poppy.Access{
	CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
	PoppyID:    uuid.FromStringOrNil("a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f"),
	ClientID:   "https://agent.example.org/agent.json",
	UserID:     "user-1",
}

func convEngine(mockSvc servicehandler.ServiceHandler, limit gin.HandlerFunc) *gin.Engine {
	r := poppyPublicEngine(mockSvc, passThrough)
	NewPoppyPublicServer(mockSvc).RegisterConversationRoutes(r, limit)

	return r
}

func convDo(r *gin.Engine, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	return w
}

func convJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	var res map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("Wrong match. the body is not JSON: %v. body: %s", err, w.Body.String())
	}

	return res
}

func Test_PoppyConversation_routes(t *testing.T) {
	msgBody := `{"id":"req-1","message":{"text":"hello","author":{"type":"agent","id":"a1"}}}`
	idBody := `{"id":"req-2"}`
	accepted := &cvpoppy.Accepted{ConversationID: convID}

	tests := []struct {
		name   string
		method string
		path   string
		body   string

		expectStatus int
		expectCall   func(m *servicehandler.MockServiceHandler)
	}{
		{
			name: "create", method: "POST", path: convBase, body: msgBody, expectStatus: http.StatusCreated,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationCreate(gomock.Any(), convAccess, "req-1", gomock.Any(), uuid.Nil, "", gomock.Any()).
					DoAndReturn(func(_ any, _ *poppy.Access, _, hash string, _ uuid.UUID, _ string, msg *cvpoppy.Message) (*cvpoppy.Accepted, error) {
						expectHash, _ := poppy.RequestHash("POST", convBase, []byte(msgBody))
						if hash != expectHash {
							t.Errorf("Wrong match. expect hash: %s, got: %s", expectHash, hash)
						}
						if msg == nil || msg.Text != "hello" || msg.Author.Type != "agent" {
							t.Errorf("Wrong match. message: %v", msg)
						}
						return accepted, nil
					})
			},
		},
		{
			name: "author type that is not known is passed on", method: "POST", path: convBase, body: `{"id":"req-1","message":{"text":"hello","author":{"type":"robot"}}}`, expectStatus: http.StatusCreated,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationCreate(gomock.Any(), convAccess, "req-1", gomock.Any(), uuid.Nil, "", gomock.Any()).
					DoAndReturn(func(_ any, _ *poppy.Access, _, _ string, _ uuid.UUID, _ string, msg *cvpoppy.Message) (*cvpoppy.Accepted, error) {
						if msg == nil || msg.Author.Type != "robot" {
							t.Errorf("Wrong match. message: %v", msg)
						}
						return accepted, nil
					})
			},
		},
		{
			name: "create with null members", method: "POST", path: convBase,
			body:         `{"id":"req-1","message":null,"parent_conversation_id":null,"user_requested_event_id":null,"x":null}`,
			expectStatus: http.StatusCreated,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationCreate(gomock.Any(), convAccess, "req-1", gomock.Any(), uuid.Nil, "", nil).Return(accepted, nil)
			},
		},
		{
			name: "create with an upper case parent", method: "POST", path: convBase,
			body:         `{"id":"req-1","parent_conversation_id":"0A1B2C3D-4E5F-6A7B-8C9D-0E1F2A3B4C5D","message":{"text":"x","author":{"type":"human"}}}`,
			expectStatus: http.StatusCreated,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationCreate(gomock.Any(), convAccess, "req-1", gomock.Any(), uuid.FromStringOrNil(convID), "", gomock.Any()).Return(accepted, nil)
			},
		},
		{
			name: "create without message", method: "POST", path: convBase,
			body:         `{"id":"req-1","parent_conversation_id":"` + convID + `","user_requested_event_id":"evt-1"}`,
			expectStatus: http.StatusCreated,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationCreate(gomock.Any(), convAccess, "req-1", gomock.Any(), uuid.FromStringOrNil(convID), "evt-1", nil).Return(accepted, nil)
			},
		},
		{
			name: "message", method: "POST", path: convBase + "/" + convID + "/messages", body: msgBody, expectStatus: http.StatusAccepted,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationMessageCreate(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "req-1", gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ any, _ *poppy.Access, _ uuid.UUID, _, hash string, _ *cvpoppy.Message) (*cvpoppy.Accepted, error) {
						expectHash, _ := poppy.RequestHash("POST", convBase+"/"+convID+"/messages", []byte(msgBody))
						if hash != expectHash {
							t.Errorf("Wrong match. expect hash: %s, got: %s", expectHash, hash)
						}
						return accepted, nil
					})
			},
		},
		{
			name: "message to an upper case id uses the canonical path in the hash", method: "POST", path: convBase + "/" + strings.ToUpper(convID) + "/messages", body: msgBody, expectStatus: http.StatusAccepted,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationMessageCreate(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "req-1", gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ any, _ *poppy.Access, _ uuid.UUID, _, hash string, _ *cvpoppy.Message) (*cvpoppy.Accepted, error) {
						expectHash, _ := poppy.RequestHash("POST", convBase+"/"+convID+"/messages", []byte(msgBody))
						if hash != expectHash {
							t.Errorf("Wrong match. expect hash: %s, got: %s", expectHash, hash)
						}
						return accepted, nil
					})
			},
		},
		{
			name: "handoff", method: "POST", path: convBase + "/" + convID + "/handoff", body: idBody, expectStatus: http.StatusAccepted,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationHandoff(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "req-2", gomock.Any()).Return(accepted, nil)
			},
		},
		{
			name: "handoff cancel", method: "POST", path: convBase + "/" + convID + "/handoff/cancel", body: idBody, expectStatus: http.StatusAccepted,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationHandoffCancel(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "req-2", gomock.Any()).Return(accepted, nil)
			},
		},
		{
			name: "close", method: "POST", path: convBase + "/" + convID + "/close", body: idBody, expectStatus: http.StatusAccepted,
			expectCall: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().PoppyConversationClose(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "req-2", gomock.Any()).Return(accepted, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)

			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
			tt.expectCall(mockSvc)

			w := convDo(r, tt.method, tt.path, tt.body, nil)
			if w.Code != tt.expectStatus {
				t.Fatalf("Wrong status. expect: %d, got: %d. body: %s", tt.expectStatus, w.Code, w.Body.String())
			}
			if got := convJSON(t, w)["conversation_id"]; got != convID {
				t.Errorf("Wrong match. expect: %s, got: %v", convID, got)
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Wrong match. expect: no-store, got: %s", cc)
			}
		})
	}
}

func Test_PoppyConversation_sessionInput(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		headers [][2]string

		expectInput *poppy.SessionInput
	}{
		{
			name: "create with the three headers", method: "POST", path: convBase, body: `{"id":"r"}`,
			headers:     [][2]string{{"Poppy-Session", "tok"}, {"Poppy-Version", "1.0"}, {"Authorization", "Bearer t1"}},
			expectInput: &poppy.SessionInput{Session: "tok", SessionCount: 1, Version: "1.0", VersionCount: 1, Authorization: "Bearer t1", AuthorizationCount: 1, Method: "POST", Path: ""},
		},
		{
			name: "events", method: "GET", path: convBase + "/" + convID + "/events",
			headers:     [][2]string{{"Poppy-Session", "tok"}, {"Poppy-Version", "1.0"}},
			expectInput: &poppy.SessionInput{Session: "tok", SessionCount: 1, Version: "1.0", VersionCount: 1, Method: "GET", Path: "/" + convID + "/events"},
		},
		{
			name: "repeated headers are counted and not read", method: "POST", path: convBase + "/" + convID + "/close", body: `{"id":"r"}`,
			headers:     [][2]string{{"Poppy-Session", "a"}, {"Poppy-Session", "b"}, {"Poppy-Version", "1.0"}, {"Poppy-Version", "1.1"}},
			expectInput: &poppy.SessionInput{SessionCount: 2, VersionCount: 2, Method: "POST", Path: "/" + convID + "/close"},
		},
		{
			name: "no headers", method: "POST", path: convBase + "/" + convID + "/handoff/cancel", body: `{"id":"r"}`,
			expectInput: &poppy.SessionInput{Method: "POST", Path: "/" + convID + "/handoff/cancel"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)

			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, tt.expectInput).Return(nil, poppy.NewError(poppy.CodeInvalidSession))

			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			for _, h := range tt.headers {
				req.Header.Add(h[0], h[1])
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest {
				t.Errorf("Wrong status. expect: 400, got: %d", w.Code)
			}
		})
	}
}

func Test_PoppyConversation_accessErrors(t *testing.T) {
	invalidToken := poppy.NewErrorf(poppy.CodeInvalidToken, "the access token is not valid")
	invalidToken.Challenge = `Bearer realm="https://api.example.net/poppies/acme-support", error="invalid_token"`

	tests := []struct {
		name string
		err  error

		expectStatus    int
		expectCode      string
		expectChallenge string
		expectReason    string
		expectRetry     string
	}{
		{"invalid session", poppy.NewErrorf(poppy.CodeInvalidSession, "aud is not the issuer"), 400, "invalid_session", "", "", ""},
		{"version", poppy.NewError(poppy.CodeVersionUnsupported), 400, "version_unsupported", "", "", ""},
		{"invalid token", invalidToken, 401, "invalid_token", invalidToken.Challenge, "", ""},
		{"unserved slug", serviceerrors.ErrNotFound, 404, "", "", "RESOURCE_NOT_FOUND", ""},
		{"busy", poppy.ErrBusy, 503, "", "", "SERVICE_BUSY", "1"},
		{"internal", errors.New("boom"), 500, "", "", "INTERNAL", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(nil, tt.err)

			w := convDo(r, "POST", convBase, `{"id":"r"}`, nil)
			if w.Code != tt.expectStatus {
				t.Fatalf("Wrong status. expect: %d, got: %d. body: %s", tt.expectStatus, w.Code, w.Body.String())
			}

			body := convJSON(t, w)
			if tt.expectCode != "" && body["error"] != tt.expectCode {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.expectCode, body["error"])
			}
			if got := w.Header().Get("WWW-Authenticate"); got != tt.expectChallenge {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectChallenge, got)
			}
			if got := w.Header().Get("Retry-After"); got != tt.expectRetry {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectRetry, got)
			}
			if tt.expectReason != "" {
				env, _ := body["error"].(map[string]any)
				if env["reason"] != tt.expectReason {
					t.Errorf("Wrong match. expect reason: %s, got: %v", tt.expectReason, body)
				}
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Wrong match. expect: no-store, got: %s", cc)
			}
		})
	}
}

func Test_PoppyConversation_inputErrors(t *testing.T) {
	good := `{"id":"req-1","message":{"text":"hello","author":{"type":"agent"}}}`

	tests := []struct {
		name   string
		method string
		path   string
		body   string

		expectStatus int
		expectCode   string
	}{
		{"empty body", "POST", convBase, "", 400, "invalid_request"},
		{"body is not JSON", "POST", convBase, "{", 400, "invalid_request"},
		{"body is an array", "POST", convBase, "[]", 400, "invalid_request"},
		{"body is null", "POST", convBase, "null", 400, "invalid_request"},
		{"body without id", "POST", convBase, `{"message":{"text":"x","author":{"type":"agent"}}}`, 400, "invalid_request"},
		{"id is a number", "POST", convBase, `{"id":7}`, 400, "invalid_request"},
		{"id outside the alphabet", "POST", convBase, `{"id":"a b","message":{"text":"x","author":{"type":"agent"}}}`, 400, "invalid_request"},
		{"id over 256", "POST", convBase, `{"id":"` + strings.Repeat("a", 257) + `"}`, 400, "invalid_request"},
		{"body over 128 KiB", "POST", convBase, `{"id":"r","pad":"` + strings.Repeat("a", poppy.BodyMaxBytes) + `"}`, 400, "invalid_request"},
		{"message is a string", "POST", convBase, `{"id":"r","message":"hello"}`, 400, "invalid_request"},
		{"message is an array", "POST", convBase, `{"id":"r","message":[]}`, 400, "invalid_request"},
		{"message without author", "POST", convBase, `{"id":"r","message":{"text":"x"}}`, 400, "invalid_request"},
		{"message with an empty author type", "POST", convBase, `{"id":"r","message":{"text":"x","author":{"type":""}}}`, 400, "invalid_request"},
		{"message with an author that is not an object", "POST", convBase, `{"id":"r","message":{"text":"x","author":"agent"}}`, 400, "invalid_request"},
		{"message route without message", "POST", convBase + "/" + convID + "/messages", `{"id":"r"}`, 400, "invalid_request"},
		{"message route with null message", "POST", convBase + "/" + convID + "/messages", `{"id":"r","message":null}`, 400, "invalid_request"},
		{"parent with a bad character", "POST", convBase, `{"id":"r","parent_conversation_id":"a/b","message":{"text":"x","author":{"type":"agent"}}}`, 400, "invalid_request"},
		{"parent that is not a uuid", "POST", convBase, `{"id":"r","parent_conversation_id":"abc","message":{"text":"x","author":{"type":"agent"}}}`, 404, "conversation_not_found"},
		{"event id with a bad character", "POST", convBase, `{"id":"r","user_requested_event_id":"a b"}`, 400, "invalid_request"},
		{"path id with a bad character", "POST", convBase + "/a.b/close", `{"id":"r"}`, 400, "invalid_request"},
		{"path id over 256", "POST", convBase + "/" + strings.Repeat("a", 257) + "/close", `{"id":"r"}`, 400, "invalid_request"},
		{"path id that is not a uuid", "POST", convBase + "/abc/close", `{"id":"r"}`, 404, "conversation_not_found"},
		{"nil uuid", "POST", convBase + "/00000000-0000-0000-0000-000000000000/close", `{"id":"r"}`, 404, "conversation_not_found"},
		{"wait is a fraction", "POST", convBase + "?wait=1.5", good, 400, "invalid_request"},
		{"wait is negative", "POST", convBase + "?wait=-1", good, 400, "invalid_request"},
		{"wait has a sign", "POST", convBase + "?wait=%2B1", good, 400, "invalid_request"},
		{"wait is empty", "POST", convBase + "?wait=", good, 400, "invalid_request"},
		{"wait is repeated", "POST", convBase + "?wait=1&wait=2", good, 400, "invalid_request"},
		{"wait is an exponent", "POST", convBase + "?wait=1e3", good, 400, "invalid_request"},
		{"cursor over 256", "POST", convBase + "?cursor=" + strings.Repeat("a", 257), good, 400, "invalid_cursor"},
		{"id in another case", "POST", convBase, `{"ID":"r","message":{"text":"x","author":{"type":"agent"}}}`, 400, "invalid_request"},
		{"id only in another case next to a valid one is ignored", "POST", convBase + "/" + convID + "/messages", `{"id":"r","ID":"b!","Message":{"text":"x"}}`, 400, "invalid_request"},
		{"cursor repeated", "GET", convBase + "/" + convID + "/events?cursor=a&cursor=b", "", 400, "invalid_cursor"},
		{"events wait is a fraction", "GET", convBase + "/" + convID + "/events?wait=0.5", "", 400, "invalid_request"},
		{"events id that is not a uuid", "GET", convBase + "/abc/events", "", 404, "conversation_not_found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// no operation runs: only the Session check does
			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)

			w := convDo(r, tt.method, tt.path, tt.body, nil)
			if w.Code != tt.expectStatus {
				t.Fatalf("Wrong status. expect: %d, got: %d. body: %s", tt.expectStatus, w.Code, w.Body.String())
			}
			if got := convJSON(t, w)["error"]; got != tt.expectCode {
				t.Errorf("Wrong match. expect: %s, got: %v", tt.expectCode, got)
			}
		})
	}
}

func Test_PoppyConversation_serviceErrors(t *testing.T) {
	directID := "99999999-8888-7777-6666-555555555555"
	direct := cvpoppy.ErrDirectOpen(uuid.FromStringOrNil(directID))

	tests := []struct {
		name string
		err  error

		expectStatus         int
		expectCode           string
		expectConversationID string
		expectDescription    string
		expectEnvelope       bool
	}{
		{"not found", cvpoppy.ErrNotFound(), 404, "conversation_not_found", "", "", false},
		{"closed", cvpoppy.ErrClosed(), 409, "conversation_closed", "", "", false},
		{"direct open", direct, 409, "direct_conversation_open", directID, "", false},
		{"request id conflict", cvpoppy.ErrRequestIDConflict(), 409, "request_id_conflict", "", "", false},
		{"invalid cursor", cvpoppy.ErrInvalidCursor(), 400, "invalid_cursor", "", "", false},
		{"invalid request", cvpoppy.ErrInvalidRequest("a message is required"), 400, "invalid_request", "", "a message is required", false},
		{"other typed error", cerrors.Internal(commonoutline.ServiceNameConversationManager, "SOMETHING", "x"), 500, "", "", "", true},
		{"unexpected error", errors.New("boom"), 500, "", "", "", true},
	}

	calls := []struct {
		name   string
		method string
		path   string
		body   string
		set    func(m *servicehandler.MockServiceHandler, err error)
	}{
		{"create", "POST", convBase, `{"id":"r","message":{"text":"x","author":{"type":"agent"}}}`, func(m *servicehandler.MockServiceHandler, err error) {
			m.EXPECT().PoppyConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, err)
		}},
		{"message", "POST", convBase + "/" + convID + "/messages", `{"id":"r","message":{"text":"x","author":{"type":"agent"}}}`, func(m *servicehandler.MockServiceHandler, err error) {
			m.EXPECT().PoppyConversationMessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, err)
		}},
		{"handoff", "POST", convBase + "/" + convID + "/handoff", `{"id":"r"}`, func(m *servicehandler.MockServiceHandler, err error) {
			m.EXPECT().PoppyConversationHandoff(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, err)
		}},
		{"handoff cancel", "POST", convBase + "/" + convID + "/handoff/cancel", `{"id":"r"}`, func(m *servicehandler.MockServiceHandler, err error) {
			m.EXPECT().PoppyConversationHandoffCancel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, err)
		}},
		{"close", "POST", convBase + "/" + convID + "/close", `{"id":"r"}`, func(m *servicehandler.MockServiceHandler, err error) {
			m.EXPECT().PoppyConversationClose(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, err)
		}},
		{"events", "GET", convBase + "/" + convID + "/events", "", func(m *servicehandler.MockServiceHandler, err error) {
			m.EXPECT().PoppyConversationEventList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, err)
		}},
	}

	for _, call := range calls {
		for _, tt := range tests {
			t.Run(call.name+" "+tt.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				defer mc.Finish()

				mockSvc := servicehandler.NewMockServiceHandler(mc)
				r := convEngine(mockSvc, passThrough)
				mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
				call.set(mockSvc, tt.err)

				w := convDo(r, call.method, call.path, call.body, nil)
				if w.Code != tt.expectStatus {
					t.Fatalf("Wrong status. expect: %d, got: %d. body: %s", tt.expectStatus, w.Code, w.Body.String())
				}

				body := convJSON(t, w)
				if tt.expectEnvelope {
					if _, ok := body["error"].(map[string]any); !ok {
						t.Errorf("Wrong match. expect: the API error envelope, got: %v", body)
					}
					return
				}
				if body["error"] != tt.expectCode {
					t.Errorf("Wrong match. expect: %s, got: %v", tt.expectCode, body["error"])
				}
				if got, _ := body["conversation_id"].(string); got != tt.expectConversationID {
					t.Errorf("Wrong match. expect conversation_id: %s, got: %s", tt.expectConversationID, got)
				}
				if got, _ := body["error_description"].(string); got != tt.expectDescription {
					t.Errorf("Wrong match. expect description: %s, got: %s", tt.expectDescription, got)
				}
			})
		}
	}
}

func Test_PoppyConversation_events(t *testing.T) {
	list := &cvpoppy.EventList{ConversationID: convID, Events: []*cvpoppy.Event{}, Cursor: "c2", Handoff: "none", Responder: "agent"}

	tests := []struct {
		name    string
		query   string
		headers map[string]string

		expectCursor string
		expectWait   time.Duration
	}{
		{"no query", "", nil, "", 0},
		{"cursor and wait", "?cursor=c1&wait=10", nil, "c1", 10 * time.Second},
		{"cursor of exactly 256 bytes", "?cursor=" + strings.Repeat("a", 256), nil, strings.Repeat("a", 256), 0},
		{"wait zero", "?wait=0", nil, "", 0},
		{"huge wait is capped by the service", "?wait=99999999999999999999999", nil, "", time.Hour},
		{"another accept gets JSON", "", map[string]string{"Accept": "application/json"}, "", 0},
		{"wildcard accept gets JSON", "", map[string]string{"Accept": "*/*"}, "", 0},
		{"last event id is ignored without a stream", "?cursor=c1", map[string]string{"Last-Event-ID": "c9"}, "c1", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
			mockSvc.EXPECT().PoppyConversationEventList(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), tt.expectCursor, tt.expectWait).Return(list, nil)

			w := convDo(r, "GET", convBase+"/"+convID+"/events"+tt.query, "", tt.headers)
			if w.Code != http.StatusOK {
				t.Fatalf("Wrong status. expect: 200, got: %d. body: %s", w.Code, w.Body.String())
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Wrong match. expect: no-store, got: %s", cc)
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Wrong match. expect: JSON, got: %s", ct)
			}

			body := convJSON(t, w)
			for _, field := range []string{"conversation_id", "events", "cursor", "has_more", "working", "handoff", "responder", "closed"} {
				if _, ok := body[field]; !ok {
					t.Errorf("Wrong match. the field %s is missing: %v", field, body)
				}
			}
		})
	}
}

func Test_PoppyConversation_postWithWait(t *testing.T) {
	accepted := &cvpoppy.Accepted{ConversationID: convID}
	list := &cvpoppy.EventList{ConversationID: convID, Events: []*cvpoppy.Event{}, Cursor: "c2"}
	idBody := `{"id":"req-2"}`

	tests := []struct {
		name  string
		query string

		readResult *cvpoppy.EventList
		readErr    error
		expectRead bool

		expectReadCursor string
		expectReadWait   time.Duration
		expectField      string
	}{
		{name: "no wait", query: "", expectField: "conversation_id"},
		{name: "wait zero reads", query: "?wait=0", readResult: list, expectRead: true, expectReadWait: 0, expectField: "events"},
		{name: "wait with cursor", query: "?wait=5&cursor=c1", readResult: list, expectRead: true, expectReadCursor: "c1", expectReadWait: 5 * time.Second, expectField: "events"},
		{name: "read fails", query: "?wait=5", readErr: errors.New("rpc failure"), expectRead: true, expectReadWait: 5 * time.Second, expectField: "conversation_id"},
		{name: "read of a closed conversation fails", query: "?wait=5", readErr: cvpoppy.ErrClosed(), expectRead: true, expectReadWait: 5 * time.Second, expectField: "conversation_id"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
			mockSvc.EXPECT().PoppyConversationClose(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "req-2", gomock.Any()).Return(accepted, nil)
			if tt.expectRead {
				mockSvc.EXPECT().PoppyConversationEventList(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), tt.expectReadCursor, tt.expectReadWait).Return(tt.readResult, tt.readErr)
			}

			w := convDo(r, "POST", convBase+"/"+convID+"/close"+tt.query, idBody, nil)
			if w.Code != http.StatusAccepted {
				t.Fatalf("Wrong status. expect: 202, got: %d. body: %s", w.Code, w.Body.String())
			}
			if _, ok := convJSON(t, w)[tt.expectField]; !ok {
				t.Errorf("Wrong match. expect the field %s: %s", tt.expectField, w.Body.String())
			}
		})
	}
}

func Test_PoppyConversation_cancelledRequest(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)

	req := httptest.NewRequest("GET", convBase+"/"+convID+"/events", nil)
	ctx, cancel := contextCancelled()
	defer cancel()
	req = req.WithContext(ctx)

	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
	mockSvc.EXPECT().PoppyConversationEventList(gomock.Any(), convAccess, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, ctx.Err())

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Body.Len() != 0 {
		t.Errorf("Wrong match. a cancelled request gets no body, got: %s", w.Body.String())
	}
}

func Test_PoppyConversation_logsNoCredential(t *testing.T) {
	capture := logtest.New(t)

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(nil, poppy.NewErrorf(poppy.CodeInvalidSession, "refused"))

	w := convDo(r, "POST", convBase, `{"id":"r"}`, map[string]string{
		"Poppy-Session": "fake-session-jwt-value",
		"Poppy-Version": "1.0",
		"Authorization": "Bearer fake-access-token-value",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("Wrong status. got: %d", w.Code)
	}

	// a line that is written by the request path proves that the capture works
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
	mockSvc.EXPECT().PoppyConversationClose(gomock.Any(), convAccess, gomock.Any(), gomock.Any(), gomock.Any()).Return(&cvpoppy.Accepted{ConversationID: convID}, nil)
	mockSvc.EXPECT().PoppyConversationEventList(gomock.Any(), convAccess, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("rpc failure"))
	convDo(r, "POST", convBase+"/"+convID+"/close?wait=1", `{"id":"r"}`, map[string]string{
		"Poppy-Session": "fake-session-jwt-value",
		"Authorization": "Bearer fake-access-token-value",
	})

	if capture.Len() == 0 {
		t.Fatalf("Wrong match. expect the handler to write a log line")
	}
	capture.AssertAbsent(t, "fake-session-jwt-value", "fake-access-token-value")
}

func Test_PoppyConversation_rateLimit(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, middleware.RateLimit("poppy_conversation", 0.001, 1))

	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(nil, poppy.NewError(poppy.CodeInvalidSession)).Times(1)

	if w := convDo(r, "POST", convBase, `{"id":"r"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("Wrong status. expect: 400, got: %d", w.Code)
	}

	w := convDo(r, "POST", convBase, `{"id":"r"}`, nil)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("Wrong status. expect: 429, got: %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Errorf("Wrong match. expect: a Retry-After header")
	}
}

func Test_PoppyConversation_rateLimitDisabled(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, middleware.RateLimit("poppy_conversation", 0, 0))

	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(nil, poppy.NewError(poppy.CodeInvalidSession)).Times(5)

	for i := 0; i < 5; i++ {
		if w := convDo(r, "POST", convBase, `{"id":"r"}`, nil); w.Code != http.StatusBadRequest {
			t.Fatalf("Wrong status. expect: 400, got: %d", w.Code)
		}
	}
}

func Test_PoppyConversation_unservedSlug(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)

	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(nil, serviceerrors.ErrNotFound)
	mockSvc.EXPECT().PoppyPublicSignIn(gomock.Any(), poppyPublicSlug).Return(nil, serviceerrors.ErrNotFound)

	conv := convDo(r, "POST", convBase, `{"id":"r"}`, nil)
	revoke := convDo(r, "POST", poppyPublicRevoke, "", nil)

	if conv.Code != http.StatusNotFound || revoke.Code != http.StatusNotFound {
		t.Fatalf("Wrong status. expect: 404 and 404, got: %d and %d", conv.Code, revoke.Code)
	}

	var a, b map[string]map[string]any
	_ = json.Unmarshal(conv.Body.Bytes(), &a)
	_ = json.Unmarshal(revoke.Body.Bytes(), &b)
	if a["error"]["reason"] != b["error"]["reason"] || a["error"]["message"] != b["error"]["message"] {
		t.Errorf("Wrong match. the answers must be the same. got: %v and %v", a, b)
	}
}

func Test_isDigits(t *testing.T) {
	tests := []struct {
		value  string
		expect bool
	}{
		{"0", true}, {"25", true}, {"007", true}, {"", false}, {"-1", false}, {"+1", false}, {"1.5", false}, {"1e3", false}, {" 1", false}, {"१", false},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := isDigits(tt.value); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func contextCancelled() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	return ctx, cancel
}

func Test_PoppyConversation_trailingSlash(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// the engine's own redirect answers before any handler: no Session check runs
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)

	for _, path := range []string{convBase + "/", convBase + "/" + convID + "/close/"} {
		w := convDo(r, "POST", path, `{"id":"r"}`, nil)
		if w.Code != http.StatusTemporaryRedirect {
			t.Errorf("Wrong status for %s. expect: 307, got: %d", path, w.Code)
		}
	}
}

func Test_PoppyConversation_emptyEventsAreAList(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
	mockSvc.EXPECT().PoppyConversationEventList(gomock.Any(), convAccess, uuid.FromStringOrNil(convID), "", time.Duration(0)).
		Return(&cvpoppy.EventList{ConversationID: convID}, nil)

	w := convDo(r, "GET", convBase+"/"+convID+"/events", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"events":[]`) {
		t.Errorf("Wrong match. expect: an empty list, got: %d %s", w.Code, w.Body.String())
	}
}

func Test_PoppyConversation_directOpenWithoutDetails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)

	// a service error of this reason without details must not break the answer
	noDetails := cerrors.FailedPrecondition(commonoutline.ServiceNameConversationManager, cvpoppy.ReasonDirectConversationOp, "open")
	mockSvc.EXPECT().PoppyConversationClose(gomock.Any(), convAccess, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, noDetails)

	w := convDo(r, "POST", convBase+"/"+convID+"/close", `{"id":"r"}`, nil)
	body := convJSON(t, w)
	if w.Code != http.StatusConflict || body["error"] != "direct_conversation_open" {
		t.Errorf("Wrong match. got: %d %v", w.Code, body)
	}
	if _, ok := body["conversation_id"]; ok {
		t.Errorf("Wrong match. expect: no conversation_id, got: %v", body)
	}
}

func Test_PoppyConversation_postWaitWithoutConversationID(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
	mockSvc.EXPECT().PoppyConversationClose(gomock.Any(), convAccess, gomock.Any(), gomock.Any(), gomock.Any()).Return(&cvpoppy.Accepted{ConversationID: "not-a-uuid"}, nil)

	// no read is made for an answer without a usable conversation id
	w := convDo(r, "POST", convBase+"/"+convID+"/close?wait=5", `{"id":"r"}`, nil)
	if w.Code != http.StatusAccepted || convJSON(t, w)["conversation_id"] != "not-a-uuid" {
		t.Errorf("Wrong match. got: %d %s", w.Code, w.Body.String())
	}
}

// a challenge of a request without a token has no error code and no body (RFC 6750 section 3.1).
func Test_PoppyConversation_signInChallenge(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	challenge := `Bearer realm="https://api.example.net/poppies/acme-support", scope="voipbin:history"`
	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(nil, &poppy.Error{Status: 401, Challenge: challenge})

	w := convDo(r, "POST", convBase, `{"id":"r"}`, nil)
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") != challenge || w.Body.Len() != 0 {
		t.Errorf("Wrong match. got: %d %q %q", w.Code, w.Header().Get("WWW-Authenticate"), w.Body.String())
	}
}
