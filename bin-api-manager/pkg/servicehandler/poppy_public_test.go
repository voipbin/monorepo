package servicehandler

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func newServingState(poppyID string, domains []string) *wcpoppy.PublicState {
	issuer := "https://api.example.net/poppies/" + poppyID

	return &wcpoppy.PublicState{
		Serving: true,
		Poppy: &wcpoppy.Poppy{
			Identity:         commonidentity.Identity{ID: uuid.FromStringOrNil(poppyID), CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")},
			Name:             "Acme Support",
			Domains:          domains,
			SessionFlowID:    uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555"),
			MessageFlowID:    uuid.FromStringOrNil("66666666-7777-8888-9999-000000000000"),
			BlockedClientIDs: []string{"https://blocked.example.org/agent.json"},
		},
		Issuer:               issuer,
		ConversationEndpoint: issuer + "/conversations",
	}
}

func Test_poppyPublicState_notFound(t *testing.T) {
	typedNotFound := cerrors.NotFound(commonoutline.ServiceNameWebchatManager, "POPPY_NOT_FOUND", "not found")

	tests := []struct {
		name    string
		poppyID string

		callRPC       bool
		responseErr   error
		responseState *wcpoppy.PublicState
	}{
		{name: "a slug sends no rpc", poppyID: "acme-support"},
		{name: "an uppercase id sends no rpc", poppyID: strings.ToUpper("a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f")},
		{name: "an id in braces sends no rpc", poppyID: "{a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f}"},
		{name: "a urn id sends no rpc", poppyID: "urn:uuid:a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f"},
		{name: "an id without hyphens sends no rpc", poppyID: strings.ReplaceAll("a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f", "-", "")},
		{name: "the nil id sends no rpc", poppyID: uuid.Nil.String()},
		{name: "an empty id sends no rpc", poppyID: ""},
		{name: "typed not found", poppyID: testPoppyPathID, callRPC: true, responseErr: typedNotFound},
		{name: "bare not found", poppyID: testPoppyPathID, callRPC: true, responseErr: requesthandler.ErrNotFound},
		{name: "service not found", poppyID: testPoppyPathID, callRPC: true, responseErr: serviceerrors.ErrNotFound},
		{name: "nil state", poppyID: testPoppyPathID, callRPC: true},
		{name: "not serving not_verified", poppyID: testPoppyPathID, callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonNotVerified}},
		{name: "not serving verification_failed", poppyID: testPoppyPathID, callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonVerificationFailed}},
		{name: "not serving verification_stale", poppyID: testPoppyPathID, callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonVerificationStale}},
		{name: "not serving no_domains", poppyID: testPoppyPathID, callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonNoDomains}},
		{name: "not serving issuer_unavailable", poppyID: testPoppyPathID, callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonIssuerUnavailable}},
		{
			name: "not serving with a complete state", poppyID: testPoppyPathID, callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState(testPoppyPathID, []string{"example.com"})
				st.Serving = false
				st.Reason = wcpoppy.PublicStateReasonVerificationStale
				return st
			}(),
		},
		{name: "serving without a poppy", poppyID: testPoppyPathID, callRPC: true, responseState: &wcpoppy.PublicState{Serving: true, Issuer: "https://api.example.net/poppies/a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f"}},
		{
			name: "serving with another id in the poppy", poppyID: testPoppyPathID, callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState(testPoppyPathID, []string{"example.com"})
				st.Poppy.ID = uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
				return st
			}(),
		},
		{
			name: "serving without domains", poppyID: testPoppyPathID, callRPC: true,
			responseState: newServingState(testPoppyPathID, []string{}),
		},
		{
			name: "serving with an issuer that is not https", poppyID: testPoppyPathID, callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState(testPoppyPathID, []string{"example.com"})
				st.Issuer = "http://api.example.net/poppies/a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f"
				return st
			}(),
		},
		{
			name: "serving with an issuer of another path", poppyID: testPoppyPathID, callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState(testPoppyPathID, []string{"example.com"})
				st.Issuer = "https://api.example.net/poppies/11111111-1111-4111-8111-111111111111"
				return st
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			if tt.callRPC {
				mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, uuid.FromStringOrNil(tt.poppyID)).Return(tt.responseState, tt.responseErr)
			}

			if _, err := h.PoppyPublicSignIn(ctx, tt.poppyID); !errors.Is(err, serviceerrors.ErrNotFound) {
				t.Errorf("Wrong match for serve. expect: %v, got: %v", serviceerrors.ErrNotFound, err)
			}

			if tt.callRPC {
				mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, uuid.FromStringOrNil(tt.poppyID)).Return(tt.responseState, tt.responseErr)
			}

			res, err := h.PoppyPublicMetadataGet(ctx, tt.poppyID)
			if !errors.Is(err, serviceerrors.ErrNotFound) || res != nil {
				t.Errorf("Wrong match for metadata. expect: not found and nil, got: %v, %v", res, err)
			}
		})
	}
}

func Test_poppyPublicState_rpcError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}
	ctx := context.Background()

	rpcErr := errors.New("request timeout")
	mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, testPoppyID).Return(nil, rpcErr)

	_, err := h.PoppyPublicSignIn(ctx, testPoppyPathID)
	if !errors.Is(err, rpcErr) {
		t.Errorf("Wrong match. expect: %v, got: %v", rpcErr, err)
	}
}

func Test_PoppyPublicMetadataGet(t *testing.T) {
	tests := []struct {
		name    string
		poppyID string
		state   *wcpoppy.PublicState

		expect *poppy.AuthorizationServerMetadata
	}{
		{
			name:    "two domains in the stored order",
			poppyID: testPoppyPathID,
			state:   newServingState(testPoppyPathID, []string{"shop.example.com", "example.com"}),
			expect: &poppy.AuthorizationServerMetadata{
				Issuer:                 "https://api.example.net/poppies/a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f",
				TokenEndpoint:          "https://api.example.net/poppies/a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f/token",
				RevocationEndpoint:     "https://api.example.net/poppies/a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f/revoke",
				GrantTypesSupported:    []string{"refresh_token"},
				ResponseTypesSupported: []string{},
				ProtectedResources:     []string{"https://shop.example.com", "https://example.com"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, uuid.FromStringOrNil(tt.poppyID)).Return(tt.state, nil)

			res, err := h.PoppyPublicMetadataGet(ctx, tt.poppyID)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expect, res)
			}

			// nothing private of the stored poppy reaches the answer (the id is part of the issuer)
			body, err := json.Marshal(res)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			for _, private := range []string{
				tt.state.Poppy.CustomerID.String(),
				tt.state.Poppy.SessionFlowID.String(), tt.state.Poppy.MessageFlowID.String(),
				"blocked.example.org", "Acme Support",
			} {
				if strings.Contains(string(body), private) {
					t.Errorf("Wrong match. the answer holds a private value: %s", private)
				}
			}
		})
	}
}

func Test_PoppyPublicDocuments(t *testing.T) {
	id := uuid.FromStringOrNil("3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18")
	docs := &wcpoppy.Documents{Domain: "example.com", PoppyJSON: "{}\n", OAuthProtectedResource: "{}\n"}
	errRPC := errors.New("request timeout")

	tests := []struct {
		name string
		res  *wcpoppy.Documents
		err  error

		expect    *wcpoppy.Documents
		expectErr error
	}{
		{name: "found", res: docs, expect: docs},
		{name: "bare not found", err: requesthandler.ErrNotFound, expectErr: serviceerrors.ErrNotFound},
		{name: "typed not found", err: cerrors.NotFound(commonoutline.ServiceNameWebchatManager, "X", "x"), expectErr: serviceerrors.ErrNotFound},
		{name: "rpc failure is kept", err: errRPC, expectErr: errRPC},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}

			// the RPC is not canceled with the request
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			mockReq.EXPECT().WebchatV1PoppyPublicDocuments(gomock.Any(), id, "example.com").DoAndReturn(
				func(rpcCtx context.Context, _ uuid.UUID, _ string) (*wcpoppy.Documents, error) {
					if rpcCtx.Err() != nil {
						t.Errorf("Wrong match. the RPC context is canceled: %v", rpcCtx.Err())
					}
					return tt.res, tt.err
				})

			res, err := h.PoppyPublicDocuments(ctx, id, "example.com")
			if res != tt.expect || err != tt.expectErr {
				t.Errorf("Wrong match. expect: %v, %v, got: %v, %v", tt.expect, tt.expectErr, res, err)
			}
		})
	}
}
