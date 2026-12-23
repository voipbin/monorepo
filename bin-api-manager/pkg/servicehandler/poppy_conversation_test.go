package servicehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

const (
	testPoppyPathID   = "a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f"
	testPoppyClientID = "https://agent.example.org/agent.json"
)

var (
	testPoppyCustomerID = uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	testPoppyID         = uuid.FromStringOrNil("a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f")
	testSessionFlowID   = uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555")
	testMessageFlowID   = uuid.FromStringOrNil("66666666-7777-8888-9999-000000000000")
	testConversationID  = uuid.FromStringOrNil("0a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d")
)

func newTestAccess() *poppy.Access {
	return &poppy.Access{
		CustomerID:    testPoppyCustomerID,
		PoppyID:       testPoppyID,
		SessionFlowID: testSessionFlowID,
		MessageFlowID: testMessageFlowID,
		Issuer:        "https://api.example.net/poppies/" + testPoppyPathID,
		HTU:           "https://api.example.net/poppies/" + testPoppyPathID + "/conversations",
		ClientID:      testPoppyClientID,
		UserID:        "user-1",
		SessionID:     "sid-1",
	}
}

func newTestSessionInput() *poppy.SessionInput {
	return &poppy.SessionInput{
		Session:      "session.jwt.value",
		SessionCount: 1,
		Version:      "1.0",
		VersionCount: 1,
		Method:       "POST",
		Path:         "",
	}
}

func assertPoppyError(t *testing.T, err error, code string) *poppy.Error {
	t.Helper()

	var pe *poppy.Error
	if !errors.As(err, &pe) {
		t.Fatalf("Wrong match. expect: *poppy.Error %s, got: %v", code, err)
	}
	if pe.Code != code {
		t.Fatalf("Wrong match. expect: %s, got: %s", code, pe.Code)
	}

	return pe
}

func Test_PoppyConversationAccess_notServed(t *testing.T) {
	tests := []struct {
		name  string
		state func() *wcpoppy.PublicState
	}{
		{"endpoint is not below the issuer", func() *wcpoppy.PublicState {
			st := newServingState(testPoppyPathID, []string{"example.com"})
			st.ConversationEndpoint = st.Issuer + "/other"
			return st
		}},
		{"not serving", func() *wcpoppy.PublicState {
			st := newServingState(testPoppyPathID, []string{"example.com"})
			st.Serving = false
			return st
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockSession := poppysession.NewMockVerifier(mc)
			h := &serviceHandler{reqHandler: mockReq, poppySession: mockSession}
			ctx := context.Background()

			mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(tt.state(), nil)

			_, err := h.PoppyConversationAccess(ctx, testPoppyPathID, newTestSessionInput())
			if !errors.Is(err, serviceerrors.ErrNotFound) {
				t.Errorf("Wrong match. expect: %v, got: %v", serviceerrors.ErrNotFound, err)
			}
		})
	}

	// an unknown poppy is a 404 before any header is read, even for a request without headers
	mc := gomock.NewController(t)
	defer mc.Finish()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq, poppySession: poppysession.NewMockVerifier(mc)}
	ctx := context.Background()
	mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(nil, requesthandler.ErrNotFound)

	_, err := h.PoppyConversationAccess(ctx, testPoppyPathID, &poppy.SessionInput{})
	if !errors.Is(err, serviceerrors.ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", serviceerrors.ErrNotFound, err)
	}

	// a failure of the state call is not a not found
	mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(nil, errors.New("rpc timeout"))
	if _, err := h.PoppyConversationAccess(ctx, testPoppyPathID, newTestSessionInput()); err == nil || errors.Is(err, serviceerrors.ErrNotFound) {
		t.Errorf("Wrong match. expect: the error of the call, got: %v", err)
	}
}

func Test_PoppyConversationAccess_headers(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(in *poppy.SessionInput)

		expectCode string
	}{
		{"no Poppy-Session", func(in *poppy.SessionInput) { in.SessionCount = 0; in.Session = "" }, poppy.CodeInvalidSession},
		{"repeated Poppy-Session", func(in *poppy.SessionInput) { in.SessionCount = 2 }, poppy.CodeInvalidSession},
		{"empty Poppy-Session", func(in *poppy.SessionInput) { in.Session = "" }, poppy.CodeInvalidSession},
		{"no Poppy-Version", func(in *poppy.SessionInput) { in.VersionCount = 0; in.Version = "" }, poppy.CodeVersionUnsupported},
		{"repeated Poppy-Version", func(in *poppy.SessionInput) { in.VersionCount = 2 }, poppy.CodeVersionUnsupported},
		{"version 2.0", func(in *poppy.SessionInput) { in.Version = "2.0" }, poppy.CodeVersionUnsupported},
		{"version 0.9", func(in *poppy.SessionInput) { in.Version = "0.9" }, poppy.CodeVersionUnsupported},
		{"version without minor", func(in *poppy.SessionInput) { in.Version = "1" }, poppy.CodeVersionUnsupported},
		{"version with a patch", func(in *poppy.SessionInput) { in.Version = "1.0.1" }, poppy.CodeVersionUnsupported},
		{"version with letters", func(in *poppy.SessionInput) { in.Version = "1.x" }, poppy.CodeVersionUnsupported},
		{"version with a sign", func(in *poppy.SessionInput) { in.Version = "+1.0" }, poppy.CodeVersionUnsupported},
		{"version with white space", func(in *poppy.SessionInput) { in.Version = " 1.0" }, poppy.CodeVersionUnsupported},
		{"repeated Authorization", func(in *poppy.SessionInput) { in.AuthorizationCount = 2; in.Authorization = "Bearer t" }, poppy.CodeInvalidSession},
		{"Authorization with Basic", func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "Basic dXNlcjpwYXNz" }, poppy.CodeInvalidSession},
		{"Authorization without credential", func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "Bearer" }, poppy.CodeInvalidSession},
		{"Authorization with an empty credential", func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "Bearer   " }, poppy.CodeInvalidSession},
		{"empty Authorization", func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "" }, poppy.CodeInvalidSession},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			// the verifier is never called: no expectation
			h := &serviceHandler{reqHandler: mockReq, poppySession: poppysession.NewMockVerifier(mc)}
			ctx := context.Background()

			mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(newServingState(testPoppyPathID, []string{"example.com"}), nil)

			in := newTestSessionInput()
			tt.mutate(in)

			_, err := h.PoppyConversationAccess(ctx, testPoppyPathID, in)
			pe := assertPoppyError(t, err, tt.expectCode)
			if pe.Status != 400 {
				t.Errorf("Wrong match. expect: 400, got: %d", pe.Status)
			}
		})
	}
}

func Test_PoppyConversationAccess_verify(t *testing.T) {
	state := newServingState(testPoppyPathID, []string{"example.com"})
	claims := &poppysession.Claims{ClientID: testPoppyClientID, UserID: "user-1", SessionID: "sid-1", AgentID: "agent-7"}

	tests := []struct {
		name   string
		mutate func(in *poppy.SessionInput)

		verifyErr    error
		verifyClaims *poppysession.Claims

		expectToken  string
		expectHTU    string
		expectMethod string
		expectCode   string
		expectErr    error
	}{
		{
			name: "version 1.7 and an agent id",
			mutate: func(in *poppy.SessionInput) {
				in.Version = "1.7"
			},
			verifyClaims: claims,
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
		},
		{
			name: "route path is part of the htu",
			mutate: func(in *poppy.SessionInput) {
				in.Method = "GET"
				in.Path = "/" + testConversationID.String() + "/events"
			},
			verifyClaims: claims,
			expectHTU:    state.ConversationEndpoint + "/" + testConversationID.String() + "/events",
			expectMethod: "GET",
		},
		{
			name:         "access token is passed to the verifier and refused with sign-in off",
			mutate:       func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "Bearer tok-1" },
			verifyClaims: claims,
			expectToken:  "tok-1",
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectCode:   poppy.CodeInvalidToken,
		},
		{
			name:         "bearer in lower case",
			mutate:       func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "bearer tok-3" },
			verifyClaims: claims,
			expectToken:  "tok-3",
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectCode:   poppy.CodeInvalidToken,
		},
		{
			name:         "DPoP credential is read",
			mutate:       func(in *poppy.SessionInput) { in.AuthorizationCount = 1; in.Authorization = "dpop tok-2" },
			verifyClaims: claims,
			expectToken:  "tok-2",
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectCode:   poppy.CodeInvalidToken,
		},
		{
			name:         "verifier refuses",
			verifyErr:    poppy.NewErrorf(poppy.CodeInvalidSession, "aud is not the issuer of this endpoint"),
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectCode:   poppy.CodeInvalidSession,
		},
		{
			name:         "verifier has no free slot",
			verifyErr:    poppy.ErrBusy,
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectErr:    poppy.ErrBusy,
		},
		{
			name:         "blocked client id after the verification",
			verifyClaims: &poppysession.Claims{ClientID: "https://blocked.example.org/agent.json", UserID: "user-1", SessionID: "sid-1"},
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectCode:   poppy.CodeInvalidSession,
		},
		{
			name:         "owner that is too long after the verification",
			verifyClaims: &poppysession.Claims{ClientID: testPoppyClientID, UserID: string(make([]byte, 300)), SessionID: "sid-1"},
			expectHTU:    state.ConversationEndpoint,
			expectMethod: "POST",
			expectCode:   poppy.CodeInvalidSession,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockSession := poppysession.NewMockVerifier(mc)
			h := &serviceHandler{reqHandler: mockReq, poppySession: mockSession}
			ctx := context.Background()

			mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(state, nil)
			mockSession.EXPECT().Verify(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, in *poppysession.VerifyInput) (*poppysession.Claims, error) {
				expect := &poppysession.VerifyInput{Token: "session.jwt.value", Audience: state.Issuer, Method: tt.expectMethod, HTU: tt.expectHTU, AccessToken: tt.expectToken}
				if in.Precheck == nil {
					t.Errorf("Wrong match. the precheck is missing")
				}
				in.Precheck = nil
				if !reflect.DeepEqual(in, expect) {
					t.Errorf("Wrong match. expect: %v, got: %v", expect, in)
				}

				return tt.verifyClaims, tt.verifyErr
			})

			in := newTestSessionInput()
			if tt.mutate != nil {
				tt.mutate(in)
			}

			res, err := h.PoppyConversationAccess(ctx, testPoppyPathID, in)

			switch {
			case tt.expectErr != nil:
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			case tt.expectCode != "":
				pe := assertPoppyError(t, err, tt.expectCode)
				if tt.expectCode == poppy.CodeInvalidToken {
					expectChallenge := `Bearer realm="` + state.Issuer + `", error="invalid_token"`
					if pe.Status != 401 || pe.Challenge != expectChallenge {
						t.Errorf("Wrong match. expect: 401 %s, got: %d %s", expectChallenge, pe.Status, pe.Challenge)
					}
				}
			default:
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				expect := &poppy.Access{
					CustomerID:    testPoppyCustomerID,
					PoppyID:       testPoppyID,
					SessionFlowID: testSessionFlowID,
					MessageFlowID: testMessageFlowID,
					Issuer:        state.Issuer,
					HTU:           tt.expectHTU,
					ClientID:      testPoppyClientID,
					UserID:        "user-1",
					SessionID:     "sid-1",
					AgentID:       "agent-7",
					ScopeNames:    []string{"voipbin:history"},
				}
				if !reflect.DeepEqual(res, expect) {
					t.Errorf("Wrong match. expect: %v, got: %v", expect, res)
				}
			}
		})
	}
}

func Test_PoppyConversationAccess_precheck(t *testing.T) {
	state := newServingState(testPoppyPathID, []string{"example.com"})

	tests := []struct {
		name     string
		clientID string
		userID   string

		expectErr bool
	}{
		{"accepted", testPoppyClientID, "user-1", false},
		{"blocked client id", "https://blocked.example.org/agent.json", "user-1", true},
		{"similar client id is not blocked", "https://blocked.example.org/agent.json/", "user-1", false},
		{"user id over the limit", testPoppyClientID, string(make([]byte, cvpoppy.UserIDMaxBytes+1)), true},
		{"empty user id", testPoppyClientID, "", true},
		{"client id over the limit", string(make([]byte, cvpoppy.ClientIDMaxBytes+1)), "user-1", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockSession := poppysession.NewMockVerifier(mc)
			h := &serviceHandler{reqHandler: mockReq, poppySession: mockSession}
			ctx := context.Background()

			mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(state, nil)
			mockSession.EXPECT().Verify(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, in *poppysession.VerifyInput) (*poppysession.Claims, error) {
				err := in.Precheck(tt.clientID, tt.userID)
				if (err != nil) != tt.expectErr {
					t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
				}
				if err != nil {
					pe := assertPoppyError(t, err, poppy.CodeInvalidSession)
					if pe.Description != poppy.AgentNotVerified {
						t.Errorf("Wrong match. expect: %s, got: %s", poppy.AgentNotVerified, pe.Description)
					}
				}

				return nil, errors.New("stop")
			})

			_, _ = h.PoppyConversationAccess(ctx, testPoppyPathID, newTestSessionInput())
		})
	}
}

func Test_poppyVersionSupported(t *testing.T) {
	tests := []struct {
		value  string
		expect bool
	}{
		{"1.0", true},
		{"1.1", true},
		{"1.25", true},
		{"01.0", true},
		{"2.0", false},
		{"0.1", false},
		{"1", false},
		{"", false},
		{"1.0.0", false},
		{"v1.0", false},
		{"1.0 ", false},
		{"1,0", false},
		{"1.9999999", false},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := poppyVersionSupported(tt.value); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_PoppyConversationCreate(t *testing.T) {
	owner := poppyOwner(newTestAccess())
	msg := &cvpoppy.Message{ID: "r1", Text: "hello"}
	accepted := &cvpoppy.Accepted{ConversationID: testConversationID.String()}
	parentID := uuid.FromStringOrNil("99999999-8888-7777-6666-555555555555")

	tests := []struct {
		name   string
		access func(a *poppy.Access)

		parentID uuid.UUID
		eventID  string

		expectFlow uuid.UUID
	}{
		{"session flow first", nil, uuid.Nil, "", testSessionFlowID},
		{"message flow when there is no session flow", func(a *poppy.Access) { a.SessionFlowID = uuid.Nil }, uuid.Nil, "", testMessageFlowID},
		{"no flow at all", func(a *poppy.Access) { a.SessionFlowID = uuid.Nil; a.MessageFlowID = uuid.Nil }, uuid.Nil, "", uuid.Nil},
		{"direct conversation", nil, parentID, "evt-1", testSessionFlowID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			a := newTestAccess()
			if tt.access != nil {
				tt.access(a)
			}

			mockReq.EXPECT().ConversationV1PoppyConversationCreate(gomock.Any(), owner, "r1", "hash-1", tt.expectFlow, tt.parentID, tt.eventID, msg).Return(accepted, nil)

			res, err := h.PoppyConversationCreate(ctx, a, "r1", "hash-1", tt.parentID, tt.eventID, msg)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, accepted) {
				t.Errorf("Wrong match. expect: %v, got: %v", accepted, res)
			}
		})
	}
}

func Test_PoppyConversationCreate_withoutMessage(t *testing.T) {
	owner := poppyOwner(newTestAccess())
	parentID := uuid.FromStringOrNil("99999999-8888-7777-6666-555555555555")
	rpcErr := cvpoppy.ErrNotFound()

	tests := []struct {
		name     string
		parentID uuid.UUID

		readResponse *cvpoppy.EventList
		readErr      error

		expectRead   bool
		expectCode   string
		expectReason string
		expectErr    error
	}{
		{name: "no parent", parentID: uuid.Nil, expectCode: poppy.CodeInvalidRequest},
		{name: "open parent", parentID: parentID, readResponse: &cvpoppy.EventList{}, expectRead: true, expectCode: poppy.CodeInvalidRequest},
		{name: "closed parent", parentID: parentID, readResponse: &cvpoppy.EventList{Closed: true}, expectRead: true, expectReason: cvpoppy.ReasonConversationClosed},
		{name: "unknown parent", parentID: parentID, readErr: rpcErr, expectRead: true, expectErr: rpcErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			if tt.expectRead {
				mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), owner, tt.parentID, "", 1).Return(tt.readResponse, tt.readErr)
			}

			_, err := h.PoppyConversationCreate(ctx, newTestAccess(), "r1", "hash-1", tt.parentID, "evt-1", nil)

			switch {
			case tt.expectErr != nil:
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			case tt.expectReason != "":
				var ve *cerrors.VoipbinError
				if !errors.As(err, &ve) || ve.Reason != tt.expectReason {
					t.Errorf("Wrong match. expect: reason %s, got: %v", tt.expectReason, err)
				}
			default:
				assertPoppyError(t, err, tt.expectCode)
			}
		})
	}
}

func Test_PoppyConversationMessageAndStateRequests(t *testing.T) {
	a := newTestAccess()
	owner := poppyOwner(a)
	msg := &cvpoppy.Message{ID: "r2", Text: "next"}
	accepted := &cvpoppy.Accepted{ConversationID: testConversationID.String()}
	ctx := context.Background()

	t.Run("message uses the message flow", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}

		mockReq.EXPECT().ConversationV1PoppyConversationMessageCreate(gomock.Any(), owner, testConversationID, "r2", "hash-2", testMessageFlowID, msg).Return(accepted, nil)

		res, err := h.PoppyConversationMessageCreate(ctx, a, testConversationID, "r2", "hash-2", msg)
		if err != nil || !reflect.DeepEqual(res, accepted) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", accepted, res, err)
		}
	})

	tests := []struct {
		name string
		call func(h *serviceHandler) (*cvpoppy.Accepted, error)
		set  func(m *requesthandler.MockRequestHandler, res *cvpoppy.Accepted, err error)
	}{
		{
			"handoff",
			func(h *serviceHandler) (*cvpoppy.Accepted, error) {
				return h.PoppyConversationHandoff(ctx, a, testConversationID, "r3", "hash-3")
			},
			func(m *requesthandler.MockRequestHandler, res *cvpoppy.Accepted, err error) {
				m.EXPECT().ConversationV1PoppyConversationHandoff(gomock.Any(), owner, testConversationID, "r3", "hash-3").Return(res, err)
			},
		},
		{
			"handoff cancel",
			func(h *serviceHandler) (*cvpoppy.Accepted, error) {
				return h.PoppyConversationHandoffCancel(ctx, a, testConversationID, "r3", "hash-3")
			},
			func(m *requesthandler.MockRequestHandler, res *cvpoppy.Accepted, err error) {
				m.EXPECT().ConversationV1PoppyConversationHandoffCancel(gomock.Any(), owner, testConversationID, "r3", "hash-3").Return(res, err)
			},
		},
		{
			"close",
			func(h *serviceHandler) (*cvpoppy.Accepted, error) {
				return h.PoppyConversationClose(ctx, a, testConversationID, "r3", "hash-3")
			},
			func(m *requesthandler.MockRequestHandler, res *cvpoppy.Accepted, err error) {
				m.EXPECT().ConversationV1PoppyConversationClose(gomock.Any(), owner, testConversationID, "r3", "hash-3").Return(res, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}

			tt.set(mockReq, accepted, nil)
			res, err := tt.call(h)
			if err != nil || !reflect.DeepEqual(res, accepted) {
				t.Errorf("Wrong match. expect: %v, got: %v, %v", accepted, res, err)
			}

			closed := cvpoppy.ErrClosed()
			tt.set(mockReq, nil, closed)
			if _, err := tt.call(h); !errors.Is(err, closed) {
				t.Errorf("Wrong match. the error of the service must be returned unchanged. expect: %v, got: %v", closed, err)
			}
		})
	}
}

func companyEvent() *cvpoppy.Event {
	return &cvpoppy.Event{ID: "e2", Type: cvpoppy.EventTypeMessage, Message: &cvpoppy.Message{Role: cvpoppy.RoleCompany, Text: "hi"}}
}

func userEvent() *cvpoppy.Event {
	return &cvpoppy.Event{ID: "e1", Type: cvpoppy.EventTypeMessage, Message: &cvpoppy.Message{Role: cvpoppy.RoleUser, Text: "hello"}}
}

func Test_poppyReadReady(t *testing.T) {
	tests := []struct {
		name       string
		res        *cvpoppy.EventList
		wasWorking bool

		expect bool
	}{
		{"nothing, not working", &cvpoppy.EventList{}, false, false},
		{"nothing, working", &cvpoppy.EventList{Working: true}, false, false},
		{"has more", &cvpoppy.EventList{HasMore: true, Working: true}, false, true},
		{"closed", &cvpoppy.EventList{Closed: true}, false, true},
		{"working ended", &cvpoppy.EventList{}, true, true},
		{"company message", &cvpoppy.EventList{Events: []*cvpoppy.Event{companyEvent()}, Working: true}, false, true},
		{"state event", &cvpoppy.EventList{Events: []*cvpoppy.Event{{ID: "e3", Type: cvpoppy.EventTypeState}}, Working: true}, false, true},
		{"own message while working", &cvpoppy.EventList{Events: []*cvpoppy.Event{userEvent()}, Working: true}, false, false},
		{"own message, not working", &cvpoppy.EventList{Events: []*cvpoppy.Event{userEvent()}}, false, true},
		{"message event without a message", &cvpoppy.EventList{Events: []*cvpoppy.Event{{ID: "e4", Type: cvpoppy.EventTypeMessage}}, Working: true}, false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := poppyReadReady(tt.res, tt.wasWorking); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_PoppyConversationEventList(t *testing.T) {
	a := newTestAccess()
	owner := poppyOwner(a)

	working := &cvpoppy.EventList{Working: true}
	idle := &cvpoppy.EventList{}
	answered := &cvpoppy.EventList{Events: []*cvpoppy.Event{userEvent(), companyEvent()}}
	ownWorking := &cvpoppy.EventList{Events: []*cvpoppy.Event{userEvent()}, Working: true}
	rpcErr := errors.New("rpc failure")

	tests := []struct {
		name string
		wait time.Duration
		max  time.Duration

		reads []*cvpoppy.EventList
		errs  []error

		expectReads  int
		expectResult *cvpoppy.EventList
		expectErr    error
	}{
		{name: "no wait reads once", wait: 0, reads: []*cvpoppy.EventList{working}, expectReads: 1, expectResult: working},
		{name: "working starts and ends without events", wait: time.Second, reads: []*cvpoppy.EventList{idle, working, idle}, expectReads: 3, expectResult: idle},
		{name: "ready at once", wait: time.Second, reads: []*cvpoppy.EventList{answered}, expectReads: 1, expectResult: answered},
		{name: "events after two polls", wait: time.Second, reads: []*cvpoppy.EventList{working, working, answered}, expectReads: 3, expectResult: answered},
		{name: "working ends", wait: time.Second, reads: []*cvpoppy.EventList{working, idle}, expectReads: 2, expectResult: idle},
		{name: "own message while working holds until the end", wait: 60 * time.Millisecond, reads: []*cvpoppy.EventList{ownWorking}, expectReads: -1, expectResult: ownWorking},
		{name: "nothing happens until the end", wait: 60 * time.Millisecond, reads: []*cvpoppy.EventList{idle}, expectReads: -1, expectResult: idle},
		{name: "the cap shortens the hold", wait: time.Hour, max: 60 * time.Millisecond, reads: []*cvpoppy.EventList{working}, expectReads: -1, expectResult: working},
		{name: "error of the first read", wait: time.Second, reads: []*cvpoppy.EventList{nil}, errs: []error{rpcErr}, expectReads: 1, expectErr: rpcErr},
		{name: "error of a poll", wait: time.Second, reads: []*cvpoppy.EventList{working, nil}, errs: []error{nil, rpcErr}, expectReads: 2, expectErr: rpcErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq, poppyPollInterval: 5 * time.Millisecond, poppyWaitMax: tt.max}
			ctx := context.Background()

			calls := 0
			mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), owner, testConversationID, "cur-1", cvpoppy.EventListSizeMax).
				DoAndReturn(func(context.Context, cvpoppy.Owner, uuid.UUID, string, int) (*cvpoppy.EventList, error) {
					i := calls
					calls++
					if i >= len(tt.reads) {
						i = len(tt.reads) - 1
					}
					var err error
					if i < len(tt.errs) {
						err = tt.errs[i]
					}
					return tt.reads[i], err
				}).MinTimes(1)

			start := time.Now()
			res, err := h.PoppyConversationEventList(ctx, a, testConversationID, "cur-1", tt.wait)
			elapsed := time.Since(start)

			if tt.expectErr != nil {
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			} else {
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				if !reflect.DeepEqual(res, tt.expectResult) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectResult, res)
				}
			}

			if tt.expectReads >= 0 && calls != tt.expectReads {
				t.Errorf("Wrong match. expect: %d reads, got: %d", tt.expectReads, calls)
			}
			if tt.expectReads < 0 {
				if calls < 3 {
					t.Errorf("Wrong match. expect: several polls, got: %d", calls)
				}
				if elapsed < 50*time.Millisecond || elapsed > time.Second {
					t.Errorf("Wrong match. expect: a hold of about 60ms, got: %v", elapsed)
				}
			}
			if n := h.poppyWaiting.Load(); n != 0 {
				t.Errorf("Wrong match. expect: no waiting request is left, got: %d", n)
			}
		})
	}
}

func Test_PoppyConversationEventList_cancelled(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	a := newTestAccess()
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq, poppyPollInterval: time.Hour}

	ctx, cancel := context.WithCancel(context.Background())
	mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), poppyOwner(a), testConversationID, "", cvpoppy.EventListSizeMax).
		DoAndReturn(func(context.Context, cvpoppy.Owner, uuid.UUID, string, int) (*cvpoppy.EventList, error) {
			cancel()
			return &cvpoppy.EventList{Working: true}, nil
		})

	_, err := h.PoppyConversationEventList(ctx, a, testConversationID, "", time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Wrong match. expect: context canceled, got: %v", err)
	}
	if n := h.poppyWaiting.Load(); n != 0 {
		t.Errorf("Wrong match. expect: no waiting request is left, got: %d", n)
	}
}

func Test_PoppyConversationEventList_waitLimit(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	a := newTestAccess()
	working := &cvpoppy.EventList{Working: true}
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq, poppyWaitLimit: 2, poppyPollInterval: time.Hour}
	ctx := context.Background()

	// two requests are already waiting: the third is answered at once with one read
	h.poppyWaiting.Store(2)
	mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), poppyOwner(a), testConversationID, "", cvpoppy.EventListSizeMax).Return(working, nil).Times(1)

	res, err := h.PoppyConversationEventList(ctx, a, testConversationID, "", time.Hour)
	if err != nil || !reflect.DeepEqual(res, working) {
		t.Errorf("Wrong match. expect: %v, got: %v, %v", working, res, err)
	}
	if n := h.poppyWaiting.Load(); n != 2 {
		t.Errorf("Wrong match. the counter must be unchanged. expect: 2, got: %d", n)
	}
}

func Test_serviceHandler_poppyDefaults(t *testing.T) {
	h := &serviceHandler{}

	if h.pollInterval() != time.Second || h.waitMax() != 25*time.Second || h.waitLimit() != 256 {
		t.Errorf("Wrong match. the defaults are wrong: %v %v %v", h.pollInterval(), h.waitMax(), h.waitLimit())
	}

	h = &serviceHandler{poppyPollInterval: time.Millisecond, poppyWaitMax: time.Second, poppyWaitLimit: 3}
	if h.pollInterval() != time.Millisecond || h.waitMax() != time.Second || h.waitLimit() != 3 {
		t.Errorf("Wrong match. the set values are wrong: %v %v %v", h.pollInterval(), h.waitMax(), h.waitLimit())
	}
}

func Test_PoppyConversationEventList_waitLimitBoundary(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	a := newTestAccess()
	working := &cvpoppy.EventList{Working: true}
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq, poppyWaitLimit: 2, poppyPollInterval: 5 * time.Millisecond}
	ctx := context.Background()

	// one request is waiting and the limit is two: this request may wait too
	h.poppyWaiting.Store(1)
	calls := 0
	mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), poppyOwner(a), testConversationID, "", cvpoppy.EventListSizeMax).
		DoAndReturn(func(context.Context, cvpoppy.Owner, uuid.UUID, string, int) (*cvpoppy.EventList, error) {
			calls++
			return working, nil
		}).AnyTimes()

	if _, err := h.PoppyConversationEventList(ctx, a, testConversationID, "", 60*time.Millisecond); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if calls < 3 {
		t.Errorf("Wrong match. expect: the request waited and polled, got: %d reads", calls)
	}
	if n := h.poppyWaiting.Load(); n != 1 {
		t.Errorf("Wrong match. expect: the counter is back to 1, got: %d", n)
	}
}
