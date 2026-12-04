package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

var (
	testInterpretID    = uuid.FromStringOrNil("5b0f7a3c-2c7e-4f55-8a56-1c3d9e0a1b01")
	testInterpretCall  = uuid.FromStringOrNil("5b0f7a3c-2c7e-4f55-8a56-1c3d9e0a1b02")
	testInterpretAgent = auth.NewAgentIdentity(&amagent.Agent{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("5b0f7a3c-2c7e-4f55-8a56-1c3d9e0a1b03")},
	})
)

// interpretServe serves a request with the agent identity (nil for none) and returns the recorder.
func interpretServe(t *testing.T, agent *auth.AuthIdentity, method, path string, body []byte, setup func(m *servicehandler.MockServiceHandler)) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	if setup != nil {
		setup(mockSvc)
	}
	h := &server{serviceHandler: mockSvc}

	w := httptest.NewRecorder()
	_, r := gin.CreateTestContext(w)
	r.Use(middleware.RequestID())
	r.Use(func(c *gin.Context) {
		if agent != nil {
			c.Set("auth_identity", agent)
		}
	})
	openapi_server.RegisterHandlers(r, h)

	var req *http.Request
	if body == nil {
		req, _ = http.NewRequest(method, path, nil)
	} else {
		req, _ = http.NewRequest(method, path, bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
	}
	r.ServeHTTP(w, req)

	return w
}

func Test_PostInterprets(t *testing.T) {
	t.Run("all options are passed", func(t *testing.T) {
		body := []byte(`{"call_id":"` + testInterpretCall.String() + `","origin_language":"en-US","peer_language":"es-ES","keep_original_audio":true,"original_attenuation_db":-12,"provider":"gcp","origin_voice_id":"v1","peer_voice_id":"v2"}`)
		expect := interpret.Options{
			OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: -12,
			Provider: "gcp", OriginVoiceID: "v1", PeerVoiceID: "v2",
		}

		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/interprets", body, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretCreate(gomock.Any(), testInterpretAgent, testInterpretCall, expect).
				Return(&interpret.WebhookMessage{Identity: commonidentity.Identity{ID: testInterpretID}}, nil)
		})
		if w.Code != http.StatusOK {
			t.Fatalf("Wrong match. expect: %d, got: %d, body: %s", http.StatusOK, w.Code, w.Body)
		}
		var res map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res["id"] != testInterpretID.String() {
			t.Errorf("Wrong match. got: %s, err: %v", w.Body, err)
		}
	})

	t.Run("optional options stay empty", func(t *testing.T) {
		body := []byte(`{"call_id":"` + testInterpretCall.String() + `","origin_language":"en-US","peer_language":"es-ES"}`)
		expect := interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES"}

		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/interprets", body, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretCreate(gomock.Any(), testInterpretAgent, testInterpretCall, expect).Return(&interpret.WebhookMessage{}, nil)
		})
		if w.Code != http.StatusOK {
			t.Errorf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
		}
	})

	t.Run("invalid call id", func(t *testing.T) {
		body := []byte(`{"call_id":"nope","origin_language":"en-US","peer_language":"es-ES"}`)
		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/interprets", body, nil)
		assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_CALL_ID")
	})

	t.Run("invalid json", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/interprets", []byte(`{`), nil)
		assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_JSON_BODY")
	})

	t.Run("no auth identity", func(t *testing.T) {
		w := interpretServe(t, nil, http.MethodPost, "/interprets", []byte(`{}`), nil)
		assertErrorResponse(t, w, cerrors.StatusUnauthenticated, "AUTHENTICATION_REQUIRED")
	})

	t.Run("service error", func(t *testing.T) {
		body := []byte(`{"call_id":"` + testInterpretCall.String() + `","origin_language":"en-US","peer_language":"es-ES"}`)
		w := interpretServe(t, testInterpretAgent, http.MethodPost, "/interprets", body, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		})
		if w.Code == http.StatusOK {
			t.Errorf("Wrong match. expect: an error status, got: %d", w.Code)
		}
	})
}

func Test_GetInterprets(t *testing.T) {
	created := time.Date(2026, 12, 4, 1, 2, 3, 456000000, time.UTC)
	rows := []*interpret.WebhookMessage{{Identity: commonidentity.Identity{ID: testInterpretID}, TMCreate: &created}}

	tests := []struct {
		name         string
		path         string
		expectSize   uint64
		expectToken  string
		expectNext   string
		responseRows []*interpret.WebhookMessage
	}{
		{"default page size and next token", "/interprets", 100, "", "2026-12-04T01:02:03.456000Z", rows},
		{"given page size and token", "/interprets?page_size=5&page_token=tok", 5, "tok", "2026-12-04T01:02:03.456000Z", rows},
		{"zero page size is the default", "/interprets?page_size=0", 100, "", "2026-12-04T01:02:03.456000Z", rows},
		{"page size above the bound is the bound", "/interprets?page_size=101", 100, "", "2026-12-04T01:02:03.456000Z", rows},
		{"empty result has no token", "/interprets", 100, "", "", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := interpretServe(t, testInterpretAgent, http.MethodGet, tt.path, nil, func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().InterpretList(gomock.Any(), testInterpretAgent, tt.expectSize, tt.expectToken).Return(tt.responseRows, nil)
			})
			if w.Code != http.StatusOK {
				t.Fatalf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}
			var res struct {
				Result        []map[string]any `json:"result"`
				NextPageToken string           `json:"next_page_token"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
				t.Fatalf("Wrong body. err: %v", err)
			}
			if res.NextPageToken != tt.expectNext || len(res.Result) != len(tt.responseRows) {
				t.Errorf("Wrong match. next: %q (expect %q), result: %d", res.NextPageToken, tt.expectNext, len(res.Result))
			}
		})
	}

	t.Run("no auth identity", func(t *testing.T) {
		w := interpretServe(t, nil, http.MethodGet, "/interprets", nil, nil)
		assertErrorResponse(t, w, cerrors.StatusUnauthenticated, "AUTHENTICATION_REQUIRED")
	})

	t.Run("service error", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodGet, "/interprets", nil, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		})
		if w.Code == http.StatusOK {
			t.Errorf("Wrong match. expect: an error status, got: %d", w.Code)
		}
	})
}

func Test_interpretsID(t *testing.T) {
	path := "/interprets/" + testInterpretID.String()

	tests := []struct {
		name   string
		method string
		path   string
		setup  func(m *servicehandler.MockServiceHandler)
	}{
		{"get", http.MethodGet, path, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretGet(gomock.Any(), testInterpretAgent, testInterpretID).Return(&interpret.WebhookMessage{Identity: commonidentity.Identity{ID: testInterpretID}}, nil)
		}},
		{"delete", http.MethodDelete, path, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretDelete(gomock.Any(), testInterpretAgent, testInterpretID).Return(&interpret.WebhookMessage{Identity: commonidentity.Identity{ID: testInterpretID}}, nil)
		}},
		{"stop", http.MethodPost, path + "/stop", func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretStop(gomock.Any(), testInterpretAgent, testInterpretID).Return(&interpret.WebhookMessage{Identity: commonidentity.Identity{ID: testInterpretID}}, nil)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := interpretServe(t, testInterpretAgent, tt.method, tt.path, nil, tt.setup)
			if w.Code != http.StatusOK {
				t.Fatalf("Wrong match. expect: %d, got: %d, body: %s", http.StatusOK, w.Code, w.Body)
			}
			var res map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res["id"] != testInterpretID.String() {
				t.Errorf("Wrong match. got: %s, err: %v", w.Body, err)
			}
		})

		t.Run(tt.name+" invalid id", func(t *testing.T) {
			bad := "/interprets/not-a-uuid"
			if tt.name == "stop" {
				bad += "/stop"
			}
			w := interpretServe(t, testInterpretAgent, tt.method, bad, nil, nil)
			assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_ID")
		})

		t.Run(tt.name+" no auth identity", func(t *testing.T) {
			w := interpretServe(t, nil, tt.method, tt.path, nil, nil)
			assertErrorResponse(t, w, cerrors.StatusUnauthenticated, "AUTHENTICATION_REQUIRED")
		})
	}

	t.Run("service error", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodGet, path, nil, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretGet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		})
		if w.Code == http.StatusOK {
			t.Errorf("Wrong match. expect: an error status, got: %d", w.Code)
		}
	})
}

func Test_GetInterpretsIdUtterances(t *testing.T) {
	path := "/interprets/" + testInterpretID.String() + "/utterances"
	created := time.Date(2026, 12, 4, 1, 2, 3, 456000000, time.UTC)
	rows := []*utterance.WebhookMessage{{TMCreate: &created}}

	tests := []struct {
		name        string
		path        string
		expectSize  uint64
		expectToken string
		expectNext  string
		response    []*utterance.WebhookMessage
	}{
		{"default", path, 100, "", "2026-12-04T01:02:03.456000Z", rows},
		{"page size and token", path + "?page_size=7&page_token=t", 7, "t", "2026-12-04T01:02:03.456000Z", rows},
		{"page size above the bound", path + "?page_size=500", 100, "", "2026-12-04T01:02:03.456000Z", rows},
		{"empty", path, 100, "", "", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := interpretServe(t, testInterpretAgent, http.MethodGet, tt.path, nil, func(m *servicehandler.MockServiceHandler) {
				m.EXPECT().InterpretUtteranceList(gomock.Any(), testInterpretAgent, testInterpretID, tt.expectSize, tt.expectToken).Return(tt.response, nil)
			})
			if w.Code != http.StatusOK {
				t.Fatalf("Wrong match. expect: %d, got: %d", http.StatusOK, w.Code)
			}
			var res struct {
				NextPageToken string `json:"next_page_token"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.NextPageToken != tt.expectNext {
				t.Errorf("Wrong match. next: %q (expect %q), err: %v", res.NextPageToken, tt.expectNext, err)
			}
		})
	}

	t.Run("invalid id", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodGet, "/interprets/bad/utterances", nil, nil)
		assertErrorResponse(t, w, cerrors.StatusInvalidArgument, "INVALID_ID")
	})

	t.Run("service error", func(t *testing.T) {
		w := interpretServe(t, testInterpretAgent, http.MethodGet, path, nil, func(m *servicehandler.MockServiceHandler) {
			m.EXPECT().InterpretUtteranceList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		})
		if w.Code == http.StatusOK {
			t.Errorf("Wrong match. expect: an error status, got: %d", w.Code)
		}
	})
}
