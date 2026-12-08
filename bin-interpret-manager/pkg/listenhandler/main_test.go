package listenhandler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
	"monorepo/bin-interpret-manager/pkg/interprethandler"
)

var (
	testID         = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e01")
	testID2        = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e07")
	testCustomerID = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e02")
	testActiveID   = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e03")
	testCallID     = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e04")
	testConfID     = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e05")
	testOriginCall = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e06")
)

func newTestHandler(t *testing.T) (*listenHandler, *interprethandler.MockInterpretHandler, *sockhandler.MockSockHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockInterpret := interprethandler.NewMockInterpretHandler(mc)

	h := NewListenHandler(mockSock, mockInterpret).(*listenHandler)
	return h, mockInterpret, mockSock
}

func Test_Run(t *testing.T) {
	tests := []struct {
		name     string
		queueErr error
		wantErr  bool
	}{
		{"normal", nil, false},
		{"queue create error", errors.New("queue error"), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _, mockSock := newTestHandler(t)

			mockSock.EXPECT().QueueCreate("test-queue", "normal").Return(tt.queueErr)
			if !tt.wantErr {
				mockSock.EXPECT().ConsumeRPC(gomock.Any(), "test-queue", constConsumerName, false, false, false, 10, gomock.Any()).Return(nil).AnyTimes()
			}

			err := h.Run("test-queue")
			if (err != nil) != tt.wantErr {
				t.Errorf("Run() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func Test_simpleResponse_errorResponse(t *testing.T) {
	notFound := cerrors.NotFound(commonoutline.ServiceNameInterpretManager, "not_found", "missing")
	invalid := cerrors.InvalidArgument(commonoutline.ServiceNameInterpretManager, "bad", "bad value")
	exhausted := cerrors.ResourceExhausted(commonoutline.ServiceNameInterpretManager, "limit", "too many")

	tests := []struct {
		name     string
		err      error
		wantCode int
		wantType string
	}{
		{"nil error", nil, 500, ""},
		{"voipbin not found", notFound, 404, cerrors.DataTypeVoipbinError},
		{"voipbin invalid", invalid, 400, cerrors.DataTypeVoipbinError},
		{"voipbin exhausted", exhausted, cerrors.HTTPStatusFor(cerrors.StatusResourceExhausted), cerrors.DataTypeVoipbinError},
		{"wrapped voipbin", fmt.Errorf("wrap: %w", notFound), 404, cerrors.DataTypeVoipbinError},
		{"db not found", dbhandler.ErrNotFound, 404, ""},
		{"wrapped db not found", fmt.Errorf("wrap: %w", dbhandler.ErrNotFound), 404, ""},
		{"other error", errors.New("boom"), 500, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := errorResponse(tt.err)
			if res.StatusCode != tt.wantCode {
				t.Errorf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
			if res.DataType != tt.wantType {
				t.Errorf("datatype = %q, want %q", res.DataType, tt.wantType)
			}
		})
	}
}

// Test_processRequest_notfound covers unknown routes, unsupported methods and malformed ids.
func Test_processRequest_notfound(t *testing.T) {
	tests := []struct {
		name   string
		uri    string
		method sock.RequestMethod
	}{
		{"unknown path", "/v1/unknown", sock.RequestMethodGet},
		{"unknown subpath", "/v1/interprets/" + testID.String() + "/unknown", sock.RequestMethodGet},
		{"invalid uuid get", "/v1/interprets/not-a-uuid", sock.RequestMethodGet},
		{"invalid uuid delete", "/v1/interprets/not-a-uuid", sock.RequestMethodDelete},
		{"invalid uuid stop", "/v1/interprets/not-a-uuid/stop", sock.RequestMethodPost},
		{"invalid uuid utterances", "/v1/interprets/not-a-uuid/utterances", sock.RequestMethodGet},
		{"put on collection", "/v1/interprets", sock.RequestMethodPut},
		{"get on confbridge", "/v1/interprets/confbridge", sock.RequestMethodGet},
		{"get on stop", "/v1/interprets/stop", sock.RequestMethodGet},
		{"put on id", "/v1/interprets/" + testID.String(), sock.RequestMethodPut},
		{"get on id stop", "/v1/interprets/" + testID.String() + "/stop", sock.RequestMethodGet},
		{"post on utterances", "/v1/interprets/" + testID.String() + "/utterances", sock.RequestMethodPost},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _, _ := newTestHandler(t)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: tt.method})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != http.StatusNotFound {
				t.Errorf("status = %d, want 404", res.StatusCode)
			}
		})
	}
}

func Test_processRequest_interprets_post(t *testing.T) {
	opts := interpret.Options{Language: "en-US", PeerLanguage: "ko-KR", KeepOriginalAudio: true, OriginalAttenuationDB: 12, Provider: "gcp"}
	session := &interpret.Interpret{}
	session.ID = testID

	body, _ := json.Marshal(map[string]any{
		"customer_id":   testCustomerID,
		"activeflow_id": testActiveID,
		"call_id":       testCallID,
		"options":       opts,
	})

	tests := []struct {
		name     string
		data     []byte
		setup    func(m *interprethandler.MockInterpretHandler)
		wantCode int
		wantID   bool
	}{
		{
			name: "normal",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().Create(gomock.Any(), testCustomerID, testActiveID, testCallID, opts).Return(session, nil)
			},
			wantCode: 200,
			wantID:   true,
		},
		{
			name:     "invalid json",
			data:     []byte("{invalid"),
			setup:    func(m *interprethandler.MockInterpretHandler) {},
			wantCode: 400,
		},
		{
			name: "voipbin invalid argument",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().Create(gomock.Any(), testCustomerID, testActiveID, testCallID, opts).
					Return(nil, cerrors.InvalidArgument(commonoutline.ServiceNameInterpretManager, "bad_language", "bad"))
			},
			wantCode: 400,
		},
		{
			name: "voipbin not found",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().Create(gomock.Any(), testCustomerID, testActiveID, testCallID, opts).
					Return(nil, cerrors.NotFound(commonoutline.ServiceNameInterpretManager, "call_not_found", "no call"))
			},
			wantCode: 404,
		},
		{
			name: "db not found",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().Create(gomock.Any(), testCustomerID, testActiveID, testCallID, opts).Return(nil, dbhandler.ErrNotFound)
			},
			wantCode: 404,
		},
		{
			name: "unexpected error",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().Create(gomock.Any(), testCustomerID, testActiveID, testCallID, opts).Return(nil, errors.New("boom"))
			},
			wantCode: 500,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)
			tt.setup(mockInterpret)

			res, err := h.processRequest(&sock.Request{URI: "/v1/interprets", Method: sock.RequestMethodPost, DataType: "application/json", Data: tt.data})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != tt.wantCode {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
			if tt.wantID {
				var got interpret.Interpret
				if errUnmarshal := json.Unmarshal(res.Data, &got); errUnmarshal != nil {
					t.Fatalf("could not unmarshal the response: %v", errUnmarshal)
				}
				if got.ID != testID || res.DataType != "application/json" {
					t.Errorf("unexpected body. id = %s, datatype = %s", got.ID, res.DataType)
				}
			}
		})
	}
}

// The direction and the voice of the session call go through the options, and the response is the session with its direction.
func Test_processRequest_interprets_post_direction(t *testing.T) {
	tests := []struct {
		name string
		opts interpret.Options
	}{
		{"in", interpret.Options{Language: "en-US", PeerLanguage: "ko-KR", Direction: interpret.DirectionIn, VoiceID: "voice-self"}},
		{"both", interpret.Options{Language: "en-US", PeerLanguage: "ko-KR", Direction: interpret.DirectionBoth, VoiceID: "voice-self", PeerVoiceID: "voice-peer"}},
		{"out", interpret.Options{Language: "en-US", PeerLanguage: "ko-KR", Direction: interpret.DirectionOut, PeerVoiceID: "voice-peer"}},
		{"unset", interpret.Options{Language: "en-US", PeerLanguage: "ko-KR"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)

			session := &interpret.Interpret{Direction: tt.opts.Direction, VoiceID: tt.opts.VoiceID}
			session.ID = testID
			mockInterpret.EXPECT().Create(gomock.Any(), testCustomerID, testActiveID, testCallID, tt.opts).Return(session, nil)

			body, _ := json.Marshal(map[string]any{
				"customer_id": testCustomerID, "activeflow_id": testActiveID, "call_id": testCallID, "options": tt.opts,
			})
			res, err := h.processRequest(&sock.Request{URI: "/v1/interprets", Method: sock.RequestMethodPost, DataType: "application/json", Data: body})
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("expected 200, got %v, %v", res, err)
			}

			var got interpret.Interpret
			if errUnmarshal := json.Unmarshal(res.Data, &got); errUnmarshal != nil {
				t.Fatalf("could not unmarshal the response: %v", errUnmarshal)
			}
			if got.Direction != tt.opts.Direction || got.VoiceID != tt.opts.VoiceID {
				t.Errorf("direction = %q, voice = %q", got.Direction, got.VoiceID)
			}
		})
	}
}

// The confbridge request carries the direction of the origin row: one both row instead of two rows.
func Test_processRequest_confbridge_post_directionOfTheOriginRow(t *testing.T) {
	h, mockInterpret, _ := newTestHandler(t)

	origin := &interpret.Options{Language: "en-US", PeerLanguage: "ja-JP", Direction: interpret.DirectionBoth, VoiceID: "v1", PeerVoiceID: "v2"}
	session := &interpret.Interpret{Direction: interpret.DirectionBoth}
	session.ID = testID
	mockInterpret.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, origin, (*interpret.Options)(nil)).
		Return([]*interpret.Interpret{session}, nil)

	body, _ := json.Marshal(map[string]any{
		"customer_id": testCustomerID, "activeflow_id": testActiveID, "confbridge_id": testConfID,
		"origin_call_id": testOriginCall, "origin_options": origin,
	})
	res, err := h.processRequest(&sock.Request{URI: "/v1/interprets/confbridge", Method: sock.RequestMethodPost, DataType: "application/json", Data: body})
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("expected 200, got %v, %v", res, err)
	}

	var got []*interpret.Interpret
	if errUnmarshal := json.Unmarshal(res.Data, &got); errUnmarshal != nil || len(got) != 1 || got[0].Direction != interpret.DirectionBoth {
		t.Errorf("unexpected body: %s, %v", res.Data, errUnmarshal)
	}
}

func Test_processRequest_confbridge_post(t *testing.T) {
	originOpts := &interpret.Options{Language: "en-US", PeerLanguage: "ja-JP", PeerVoiceID: "v1"}
	peerOpts := &interpret.Options{Language: "ja-JP", PeerLanguage: "en-US", PeerVoiceID: "v2"}
	session := &interpret.Interpret{}
	session.ID = testID
	session2 := &interpret.Interpret{}
	session2.ID = testID2

	newBody := func(origin, peer *interpret.Options) []byte {
		m := map[string]any{
			"customer_id":    testCustomerID,
			"activeflow_id":  testActiveID,
			"confbridge_id":  testConfID,
			"origin_call_id": testOriginCall,
		}
		if origin != nil {
			m["origin_options"] = origin
		}
		if peer != nil {
			m["peer_options"] = peer
		}
		b, _ := json.Marshal(m)
		return b
	}
	body := newBody(originOpts, peerOpts)

	tests := []struct {
		name     string
		data     []byte
		setup    func(m *interprethandler.MockInterpretHandler)
		wantCode int
		wantIDs  []uuid.UUID
	}{
		{
			name: "both sides",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, originOpts, peerOpts).
					Return([]*interpret.Interpret{session, session2}, nil)
			},
			wantCode: 200,
			wantIDs:  []uuid.UUID{testID, testID2},
		},
		{
			name: "origin side only",
			data: newBody(originOpts, nil),
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, originOpts, (*interpret.Options)(nil)).
					Return([]*interpret.Interpret{session}, nil)
			},
			wantCode: 200,
			wantIDs:  []uuid.UUID{testID},
		},
		{
			name: "peer side only",
			data: newBody(nil, peerOpts),
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, (*interpret.Options)(nil), peerOpts).
					Return([]*interpret.Interpret{session2}, nil)
			},
			wantCode: 200,
			wantIDs:  []uuid.UUID{testID2},
		},
		{
			name: "nil result is an empty array",
			data: newBody(nil, nil),
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, (*interpret.Options)(nil), (*interpret.Options)(nil)).
					Return(nil, nil)
			},
			wantCode: 200,
			wantIDs:  []uuid.UUID{},
		},
		{
			name:     "invalid json",
			data:     []byte("not json"),
			setup:    func(m *interprethandler.MockInterpretHandler) {},
			wantCode: 400,
		},
		{
			name: "voipbin error",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, originOpts, peerOpts).
					Return(nil, cerrors.NotFound(commonoutline.ServiceNameInterpretManager, "not_found", "x"))
			},
			wantCode: 404,
		},
		{
			name: "unexpected error",
			data: body,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().CreateForConfbridge(gomock.Any(), testCustomerID, testActiveID, testConfID, testOriginCall, originOpts, peerOpts).Return(nil, errors.New("boom"))
			},
			wantCode: 500,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)
			tt.setup(mockInterpret)

			res, err := h.processRequest(&sock.Request{URI: "/v1/interprets/confbridge", Method: sock.RequestMethodPost, Data: tt.data})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != tt.wantCode {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
			if tt.wantIDs != nil {
				if string(res.Data) == "null" {
					t.Fatalf("the body must be a JSON array, got null")
				}
				var got []*interpret.Interpret
				if errUnmarshal := json.Unmarshal(res.Data, &got); errUnmarshal != nil {
					t.Fatalf("could not unmarshal the response: %v", errUnmarshal)
				}
				ids := []uuid.UUID{}
				for _, g := range got {
					ids = append(ids, g.ID)
				}
				if !reflect.DeepEqual(ids, tt.wantIDs) {
					t.Errorf("ids = %v, want %v", ids, tt.wantIDs)
				}
			}
		})
	}
}

func Test_processRequest_stop_post(t *testing.T) {
	session := &interpret.Interpret{}
	session.ID = testID

	byCall := []byte(`{"call_id":"` + testCallID.String() + `"}`)
	byConf := []byte(`{"confbridge_id":"` + testConfID.String() + `"}`)
	both := []byte(`{"call_id":"` + testCallID.String() + `","confbridge_id":"` + testConfID.String() + `"}`)

	tests := []struct {
		name     string
		data     []byte
		setup    func(m *interprethandler.MockInterpretHandler)
		wantCode int
		wantArr  bool
	}{
		{
			name: "by call",
			data: byCall,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().StopByCall(gomock.Any(), testCallID).Return(session, nil)
			},
			wantCode: 200,
		},
		{
			name: "by confbridge",
			data: byConf,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().StopByConfbridge(gomock.Any(), testConfID).Return([]*interpret.Interpret{session}, nil)
			},
			wantCode: 200,
			wantArr:  true,
		},
		{
			name: "by confbridge nothing active",
			data: byConf,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().StopByConfbridge(gomock.Any(), testConfID).Return(nil, nil)
			},
			wantCode: 200,
			wantArr:  true,
		},
		{"invalid json", []byte("{"), func(m *interprethandler.MockInterpretHandler) {}, 400, false},
		{"empty object", []byte(`{}`), func(m *interprethandler.MockInterpretHandler) {}, 400, false},
		{"both ids", both, func(m *interprethandler.MockInterpretHandler) {}, 400, false},
		{
			name: "by call not found",
			data: byCall,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().StopByCall(gomock.Any(), testCallID).Return(nil, dbhandler.ErrNotFound)
			},
			wantCode: 404,
		},
		{
			name: "by confbridge voipbin error",
			data: byConf,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().StopByConfbridge(gomock.Any(), testConfID).
					Return(nil, cerrors.FailedPrecondition(commonoutline.ServiceNameInterpretManager, "x", "y"))
			},
			wantCode: cerrors.HTTPStatusFor(cerrors.StatusFailedPrecondition),
		},
		{
			name: "by call unexpected error",
			data: byCall,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().StopByCall(gomock.Any(), testCallID).Return(nil, errors.New("boom"))
			},
			wantCode: 500,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)
			tt.setup(mockInterpret)

			res, err := h.processRequest(&sock.Request{URI: "/v1/interprets/stop", Method: sock.RequestMethodPost, Data: tt.data})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != tt.wantCode {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
			if tt.wantCode == 200 {
				isArr := len(res.Data) > 0 && res.Data[0] == '['
				if isArr != tt.wantArr {
					t.Errorf("array body = %v, want %v. body: %s", isArr, tt.wantArr, res.Data)
				}
			}
		})
	}
}

func Test_processRequest_list_get(t *testing.T) {
	item := &interpret.Interpret{}
	item.ID = testID

	tests := []struct {
		name        string
		uri         string
		data        []byte
		setup       func(m *interprethandler.MockInterpretHandler)
		wantCode    int
		wantListLen int
	}{
		{
			name: "normal with page params and filters",
			uri:  "/v1/interprets?page_size=10&page_token=2026-01-01T00:00:00.000000Z",
			data: []byte(`{"customer_id":"` + testCustomerID.String() + `","status":"progressing","deleted":false}`),
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(10), "2026-01-01T00:00:00.000000Z", map[interpret.Field]any{
					interpret.FieldCustomerID: testCustomerID,
					interpret.FieldStatus:     "progressing",
					interpret.FieldDeleted:    false,
				}).Return([]*interpret.Interpret{item}, nil)
			},
			wantCode:    200,
			wantListLen: 1,
		},
		{
			name: "no body no page size",
			uri:  "/v1/interprets?page_token=abc",
			data: nil,
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(0), "abc", map[interpret.Field]any{}).Return([]*interpret.Interpret{item}, nil)
			},
			wantCode:    200,
			wantListLen: 1,
		},
		{
			name: "non numeric page size becomes zero",
			uri:  "/v1/interprets?page_size=abc",
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(0), "", gomock.Any()).Return([]*interpret.Interpret{}, nil)
			},
			wantCode: 200,
		},
		{
			name:     "invalid filter json",
			uri:      "/v1/interprets?page_size=10",
			data:     []byte("{bad"),
			setup:    func(m *interprethandler.MockInterpretHandler) {},
			wantCode: 400,
		},
		{
			name: "call_id filter",
			uri:  "/v1/interprets?page_size=10",
			data: []byte(`{"call_id":"` + testCallID.String() + `","origin_call_id":"` + testOriginCall.String() + `"}`),
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(10), "", map[interpret.Field]any{
					interpret.FieldCallID: testCallID,
				}).Return([]*interpret.Interpret{item}, nil)
			},
			wantCode:    200,
			wantListLen: 1,
		},
		{
			name: "unknown filter field is ignored",
			uri:  "/v1/interprets?page_size=10",
			data: []byte(`{"no_such_field":"x"}`),
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(10), "", map[interpret.Field]any{}).Return([]*interpret.Interpret{}, nil)
			},
			wantCode: 200,
		},
		{
			name:     "invalid uuid filter value",
			uri:      "/v1/interprets?page_size=10",
			data:     []byte(`{"customer_id":"not-a-uuid"}`),
			setup:    func(m *interprethandler.MockInterpretHandler) {},
			wantCode: 400,
		},
		{
			name: "voipbin error",
			uri:  "/v1/interprets?page_size=10",
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(10), "", gomock.Any()).
					Return(nil, cerrors.InvalidArgument(commonoutline.ServiceNameInterpretManager, "x", "y"))
			},
			wantCode: 400,
		},
		{
			name: "unexpected error",
			uri:  "/v1/interprets?page_size=10",
			setup: func(m *interprethandler.MockInterpretHandler) {
				m.EXPECT().List(gomock.Any(), uint64(10), "", gomock.Any()).Return(nil, errors.New("boom"))
			},
			wantCode: 500,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)
			tt.setup(mockInterpret)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodGet, Data: tt.data})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != tt.wantCode {
				t.Fatalf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
			if tt.wantCode == 200 {
				var got []*interpret.Interpret
				if errUnmarshal := json.Unmarshal(res.Data, &got); errUnmarshal != nil {
					t.Fatalf("could not unmarshal: %v", errUnmarshal)
				}
				if len(got) != tt.wantListLen {
					t.Errorf("list len = %d, want %d", len(got), tt.wantListLen)
				}
			}
		})
	}
}

// Test_processRequest_id covers GET, DELETE and POST stop of /v1/interprets/<id>.
func Test_processRequest_id(t *testing.T) {
	session := &interpret.Interpret{}
	session.ID = testID
	idURI := "/v1/interprets/" + testID.String()
	nilURI := "/v1/interprets/00000000-0000-0000-0000-000000000000"

	tests := []struct {
		name     string
		uri      string
		method   sock.RequestMethod
		setup    func(m *interprethandler.MockInterpretHandler)
		wantCode int
	}{
		{"get normal", idURI, sock.RequestMethodGet, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Get(gomock.Any(), testID).Return(session, nil)
		}, 200},
		{"get db not found", idURI, sock.RequestMethodGet, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Get(gomock.Any(), testID).Return(nil, dbhandler.ErrNotFound)
		}, 404},
		{"get voipbin not found", idURI, sock.RequestMethodGet, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Get(gomock.Any(), testID).Return(nil, cerrors.NotFound(commonoutline.ServiceNameInterpretManager, "nf", "m"))
		}, 404},
		{"get unexpected error", idURI, sock.RequestMethodGet, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Get(gomock.Any(), testID).Return(nil, errors.New("boom"))
		}, 500},
		{"get nil uuid", nilURI, sock.RequestMethodGet, func(m *interprethandler.MockInterpretHandler) {}, 400},

		{"delete normal", idURI, sock.RequestMethodDelete, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Delete(gomock.Any(), testID).Return(session, nil)
		}, 200},
		{"delete not ended", idURI, sock.RequestMethodDelete, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Delete(gomock.Any(), testID).Return(nil, cerrors.FailedPrecondition(commonoutline.ServiceNameInterpretManager, "not_ended", "m"))
		}, cerrors.HTTPStatusFor(cerrors.StatusFailedPrecondition)},
		{"delete db not found", idURI, sock.RequestMethodDelete, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Delete(gomock.Any(), testID).Return(nil, dbhandler.ErrNotFound)
		}, 404},
		{"delete unexpected error", idURI, sock.RequestMethodDelete, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Delete(gomock.Any(), testID).Return(nil, errors.New("boom"))
		}, 500},
		{"delete nil uuid", nilURI, sock.RequestMethodDelete, func(m *interprethandler.MockInterpretHandler) {}, 400},

		{"stop normal", idURI + "/stop", sock.RequestMethodPost, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Stop(gomock.Any(), testID).Return(session, nil)
		}, 200},
		{"stop voipbin not found", idURI + "/stop", sock.RequestMethodPost, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Stop(gomock.Any(), testID).Return(nil, cerrors.NotFound(commonoutline.ServiceNameInterpretManager, "nf", "m"))
		}, 404},
		{"stop db not found", idURI + "/stop", sock.RequestMethodPost, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Stop(gomock.Any(), testID).Return(nil, dbhandler.ErrNotFound)
		}, 404},
		{"stop unexpected error", idURI + "/stop", sock.RequestMethodPost, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().Stop(gomock.Any(), testID).Return(nil, errors.New("boom"))
		}, 500},
		{"stop nil uuid", nilURI + "/stop", sock.RequestMethodPost, func(m *interprethandler.MockInterpretHandler) {}, 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)
			tt.setup(mockInterpret)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: tt.method})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != tt.wantCode {
				t.Errorf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
		})
	}
}

func Test_processRequest_utterances_get(t *testing.T) {
	u := &utterance.Utterance{InterpretID: testID, SpeechText: "hello", TranslatedText: "annyeong"}
	base := "/v1/interprets/" + testID.String() + "/utterances"
	nilURI := "/v1/interprets/00000000-0000-0000-0000-000000000000/utterances"

	tests := []struct {
		name     string
		uri      string
		setup    func(m *interprethandler.MockInterpretHandler)
		wantCode int
	}{
		{"normal with page params", base + "?page_size=5&page_token=tok", func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().UtteranceList(gomock.Any(), testID, uint64(5), "tok").Return([]*utterance.Utterance{u}, nil)
		}, 200},
		{"no query string", base, func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().UtteranceList(gomock.Any(), testID, uint64(0), "").Return([]*utterance.Utterance{u}, nil)
		}, 200},
		{"non numeric page size", base + "?page_size=x", func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().UtteranceList(gomock.Any(), testID, uint64(0), "").Return([]*utterance.Utterance{}, nil)
		}, 200},
		{"nil uuid", nilURI + "?page_size=5", func(m *interprethandler.MockInterpretHandler) {}, 400},
		{"db not found", base + "?page_size=5", func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().UtteranceList(gomock.Any(), testID, uint64(5), "").Return(nil, dbhandler.ErrNotFound)
		}, 404},
		{"voipbin not found", base + "?page_size=5", func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().UtteranceList(gomock.Any(), testID, uint64(5), "").Return(nil, cerrors.NotFound(commonoutline.ServiceNameInterpretManager, "nf", "m"))
		}, 404},
		{"unexpected error", base + "?page_size=5", func(m *interprethandler.MockInterpretHandler) {
			m.EXPECT().UtteranceList(gomock.Any(), testID, uint64(5), "").Return(nil, errors.New("boom"))
		}, 500},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockInterpret, _ := newTestHandler(t)
			tt.setup(mockInterpret)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodGet})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.StatusCode != tt.wantCode {
				t.Errorf("status = %d, want %d", res.StatusCode, tt.wantCode)
			}
		})
	}
}

func Test_jsonResponse(t *testing.T) {
	res := jsonResponse(&interpret.Interpret{})
	if res.StatusCode != 200 || res.DataType != "application/json" {
		t.Errorf("unexpected response: %d %s", res.StatusCode, res.DataType)
	}

	// a value that cannot be marshaled is a 500
	res = jsonResponse(make(chan int))
	if res.StatusCode != 500 {
		t.Errorf("status = %d, want 500", res.StatusCode)
	}
}

func Test_idFromURI(t *testing.T) {
	tests := []struct {
		uri  string
		want uuid.UUID
	}{
		{"/v1/interprets/" + testID.String(), testID},
		{"/v1/interprets/" + testID.String() + "/stop", testID},
		{"/v1/interprets/" + testID.String() + "/utterances?page_size=1", testID},
		{"/v1/interprets", uuid.Nil},
		{"/v1/interprets/xyz", uuid.Nil},
		{"", uuid.Nil},
	}

	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			if got := idFromURI(tt.uri); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("idFromURI(%q) = %s, want %s", tt.uri, got, tt.want)
			}
		})
	}
}
