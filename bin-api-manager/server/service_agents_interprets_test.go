package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"go.uber.org/mock/gomock"
)

func Test_PostInterprets_directionAndVoice(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		expect interpret.Options
	}{
		{
			name:   "direction in with voice_id",
			body:   `,"direction":"in","voice_id":"voice-in"`,
			expect: interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, VoiceID: "voice-in"},
		},
		{
			name:   "direction both with both voices",
			body:   `,"direction":"both","voice_id":"voice-in","peer_voice_id":"voice-out"`,
			expect: interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth, VoiceID: "voice-in", PeerVoiceID: "voice-out"},
		},
		{
			name:   "direction out",
			body:   `,"direction":"out"`,
			expect: interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionOut},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`{"call_id":"` + testInterpretCall.String() + `","language":"en-US","peer_language":"es-ES"` + tt.body + `}`)
			w := interpretServe(t, testInterpretAgent, http.MethodPost, "/interprets", body, func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().InterpretCreate(gomock.Any(), testInterpretAgent, testInterpretCall, tt.expect).Return(&interpret.WebhookMessage{Direction: tt.expect.Direction}, nil)
			})
			if w.Code != http.StatusOK {
				t.Fatalf("Wrong match. expect: %d, got: %d, body: %s", http.StatusOK, w.Code, w.Body)
			}
		})
	}
}

func Test_serviceAgentsInterprets(t *testing.T) {
	created := time.Date(2026, 12, 8, 1, 2, 3, 456000000, time.UTC)
	row := &interpret.WebhookMessage{Identity: commonidentity.Identity{ID: testInterpretID}, Direction: interpret.DirectionIn, TMCreate: &created}
	utt := &utterance.WebhookMessage{Identity: commonidentity.Identity{ID: testInterpretID}, TMCreate: &created}
	callQuery := "call_id=" + testInterpretCall.String()
	idPath := "/service_agents/interprets/" + testInterpretID.String()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		agent  *auth.AuthIdentity

		setup func(m *servicehandler.MockServiceHandler)

		expectCode int
		expectNext string
	}{
		{
			name: "start passes direction and voice", method: http.MethodPost, path: "/service_agents/interprets", agent: testInterpretAgent,
			body: `{"call_id":"` + testInterpretCall.String() + `","language":"en-US","peer_language":"es-ES","direction":"in","voice_id":"voice-in"}`,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretCreate(gomock.Any(), testInterpretAgent, testInterpretCall,
					interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, VoiceID: "voice-in"}).Return(row, nil)
			},
			expectCode: http.StatusOK,
		},
		{
			name: "start without direction", method: http.MethodPost, path: "/service_agents/interprets", agent: testInterpretAgent,
			body: `{"call_id":"` + testInterpretCall.String() + `","language":"en-US","peer_language":"es-ES","peer_voice_id":"v"}`,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretCreate(gomock.Any(), testInterpretAgent, testInterpretCall,
					interpret.Options{Language: "en-US", PeerLanguage: "es-ES", PeerVoiceID: "v"}).Return(row, nil)
			},
			expectCode: http.StatusOK,
		},
		{
			name: "list needs a call id", method: http.MethodGet, path: "/service_agents/interprets", agent: testInterpretAgent,
			expectCode: http.StatusBadRequest,
		},
		{
			name: "list with an invalid call id", method: http.MethodGet, path: "/service_agents/interprets?call_id=nope", agent: testInterpretAgent,
			expectCode: http.StatusBadRequest,
		},
		{
			name: "list", method: http.MethodGet, path: "/service_agents/interprets?" + callQuery + "&page_size=5&page_token=tok", agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretList(gomock.Any(), testInterpretAgent, testInterpretCall, uint64(5), "tok").Return([]*interpret.WebhookMessage{row}, nil)
			},
			expectCode: http.StatusOK, expectNext: "2026-12-08T01:02:03.456000Z",
		},
		{
			name: "list denied", method: http.MethodGet, path: "/service_agents/interprets?" + callQuery, agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretList(gomock.Any(), testInterpretAgent, testInterpretCall, uint64(100), "").Return(nil, serviceerrors.ErrPermissionDenied)
			},
			expectCode: http.StatusForbidden,
		},
		{
			name: "get", method: http.MethodGet, path: idPath, agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretGet(gomock.Any(), testInterpretAgent, testInterpretID).Return(row, nil)
			},
			expectCode: http.StatusOK,
		},
		{
			name: "get denied", method: http.MethodGet, path: idPath, agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretGet(gomock.Any(), testInterpretAgent, testInterpretID).Return(nil, serviceerrors.ErrPermissionDenied)
			},
			expectCode: http.StatusForbidden,
		},
		{
			name: "get with an invalid id", method: http.MethodGet, path: "/service_agents/interprets/nope", agent: testInterpretAgent,
			expectCode: http.StatusBadRequest,
		},
		{
			name: "stop", method: http.MethodPost, path: idPath + "/stop", agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretStop(gomock.Any(), testInterpretAgent, testInterpretID).Return(row, nil)
			},
			expectCode: http.StatusOK,
		},
		{
			name: "stop denied", method: http.MethodPost, path: idPath + "/stop", agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretStop(gomock.Any(), testInterpretAgent, testInterpretID).Return(nil, serviceerrors.ErrPermissionDenied)
			},
			expectCode: http.StatusForbidden,
		},
		{
			name: "utterances", method: http.MethodGet, path: idPath + "/utterances?page_size=7", agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretUtteranceList(gomock.Any(), testInterpretAgent, testInterpretID, uint64(7), "").Return([]*utterance.WebhookMessage{utt}, nil)
			},
			expectCode: http.StatusOK, expectNext: "2026-12-08T01:02:03.456000Z",
		},
		{
			name: "utterances denied", method: http.MethodGet, path: idPath + "/utterances", agent: testInterpretAgent,
			setup: func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().ServiceAgentInterpretUtteranceList(gomock.Any(), testInterpretAgent, testInterpretID, uint64(100), "").Return(nil, serviceerrors.ErrPermissionDenied)
			},
			expectCode: http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body []byte
			if tt.body != "" {
				body = []byte(tt.body)
			}

			w := interpretServe(t, tt.agent, tt.method, tt.path, body, tt.setup)
			if w.Code != tt.expectCode {
				t.Fatalf("Wrong match. expect: %d, got: %d, body: %s", tt.expectCode, w.Code, w.Body)
			}

			if tt.expectNext != "" {
				var res struct {
					NextPageToken string `json:"next_page_token"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.NextPageToken != tt.expectNext {
					t.Errorf("Wrong next token. expect: %s, got: %s, err: %v", tt.expectNext, res.NextPageToken, err)
				}
			}
		})
	}
}

func Test_serviceAgentsInterprets_noAuthIdentity(t *testing.T) {
	idPath := "/service_agents/interprets/" + testInterpretID.String()
	tests := []struct {
		method string
		path   string
		body   []byte
	}{
		{http.MethodPost, "/service_agents/interprets", []byte(`{}`)},
		{http.MethodGet, "/service_agents/interprets?call_id=" + testInterpretCall.String(), nil},
		{http.MethodGet, idPath, nil},
		{http.MethodPost, idPath + "/stop", nil},
		{http.MethodGet, idPath + "/utterances", nil},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			w := interpretServe(t, nil, tt.method, tt.path, tt.body, nil)
			assertErrorResponse(t, w, cerrors.StatusUnauthenticated, "AUTHENTICATION_REQUIRED")
		})
	}
}

func Test_PostServiceAgentsInterprets_invalidInput(t *testing.T) {
	t.Run("invalid call id", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/service_agents/interprets", []byte(`{"call_id":"nope","language":"en-US","peer_language":"es-ES"}`), nil)
		assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_CALL_ID")
	})

	t.Run("invalid json", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/service_agents/interprets", []byte(`{`), nil)
		assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_JSON_BODY")
	})

	t.Run("service error", func(t *testing.T) {
		body := []byte(`{"call_id":"` + testInterpretCall.String() + `","language":"en-US","peer_language":"es-ES"}`)
		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/service_agents/interprets", body, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().ServiceAgentInterpretCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		})
		if w.Code == http.StatusOK {
			t.Errorf("Wrong match. expect: an error status, got: %d", w.Code)
		}
	})
}
