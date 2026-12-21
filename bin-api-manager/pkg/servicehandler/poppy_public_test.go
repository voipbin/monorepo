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

func newServingState(slug string, domains []string) *wcpoppy.PublicState {
	issuer := "https://api.example.net/poppies/" + slug

	return &wcpoppy.PublicState{
		Serving: true,
		Poppy: &wcpoppy.Poppy{
			Identity:         commonidentity.Identity{ID: uuid.FromStringOrNil("a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f"), CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")},
			Name:             "Acme Support",
			Slug:             slug,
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
		name string
		slug string

		callRPC       bool
		responseErr   error
		responseState *wcpoppy.PublicState
	}{
		{name: "two character slug sends no rpc", slug: "ab"},
		{name: "64 character slug sends no rpc", slug: strings.Repeat("a", 64)},
		{name: "uppercase slug sends no rpc", slug: "Acme-Support"},
		{name: "slug with a dot sends no rpc", slug: "acme.support"},
		{name: "empty slug sends no rpc", slug: ""},
		{name: "typed not found", slug: "acme-support", callRPC: true, responseErr: typedNotFound},
		{name: "bare not found", slug: "acme-support", callRPC: true, responseErr: requesthandler.ErrNotFound},
		{name: "service not found", slug: "acme-support", callRPC: true, responseErr: serviceerrors.ErrNotFound},
		{name: "nil state", slug: "acme-support", callRPC: true},
		{name: "not serving not_verified", slug: "acme-support", callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonNotVerified}},
		{name: "not serving verification_failed", slug: "acme-support", callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonVerificationFailed}},
		{name: "not serving verification_stale", slug: "acme-support", callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonVerificationStale}},
		{name: "not serving no_domains", slug: "acme-support", callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonNoDomains}},
		{name: "not serving issuer_unavailable", slug: "acme-support", callRPC: true, responseState: &wcpoppy.PublicState{Reason: wcpoppy.PublicStateReasonIssuerUnavailable}},
		{
			name: "not serving with a complete state", slug: "acme-support", callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState("acme-support", []string{"example.com"})
				st.Serving = false
				st.Reason = wcpoppy.PublicStateReasonVerificationStale
				return st
			}(),
		},
		{name: "serving without a poppy", slug: "acme-support", callRPC: true, responseState: &wcpoppy.PublicState{Serving: true, Issuer: "https://api.example.net/poppies/acme-support"}},
		{
			name: "serving with another slug in the poppy", slug: "acme-support", callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState("acme-support", []string{"example.com"})
				st.Poppy.Slug = "other-slug"
				return st
			}(),
		},
		{
			name: "serving without domains", slug: "acme-support", callRPC: true,
			responseState: newServingState("acme-support", []string{}),
		},
		{
			name: "serving with an issuer that is not https", slug: "acme-support", callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState("acme-support", []string{"example.com"})
				st.Issuer = "http://api.example.net/poppies/acme-support"
				return st
			}(),
		},
		{
			name: "serving with an issuer of another path", slug: "acme-support", callRPC: true,
			responseState: func() *wcpoppy.PublicState {
				st := newServingState("acme-support", []string{"example.com"})
				st.Issuer = "https://api.example.net/poppies/other-slug"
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
				mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, tt.slug).Return(tt.responseState, tt.responseErr)
			}

			if err := h.PoppyPublicServe(ctx, tt.slug); !errors.Is(err, serviceerrors.ErrNotFound) {
				t.Errorf("Wrong match for serve. expect: %v, got: %v", serviceerrors.ErrNotFound, err)
			}

			if tt.callRPC {
				mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, tt.slug).Return(tt.responseState, tt.responseErr)
			}

			res, err := h.PoppyPublicMetadataGet(ctx, tt.slug)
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
	mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, "acme-support").Return(nil, rpcErr)

	err := h.PoppyPublicServe(ctx, "acme-support")
	if !errors.Is(err, rpcErr) {
		t.Errorf("Wrong match. expect: %v, got: %v", rpcErr, err)
	}
}

func Test_PoppyPublicServe_serving(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq}
	ctx := context.Background()

	mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, "acme-support").Return(newServingState("acme-support", []string{"example.com"}), nil)

	if err := h.PoppyPublicServe(ctx, "acme-support"); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_PoppyPublicMetadataGet(t *testing.T) {
	tests := []struct {
		name  string
		slug  string
		state *wcpoppy.PublicState

		expect *poppy.AuthorizationServerMetadata
	}{
		{
			name:  "two domains in the stored order",
			slug:  "acme-support",
			state: newServingState("acme-support", []string{"shop.example.com", "example.com"}),
			expect: &poppy.AuthorizationServerMetadata{
				Issuer:                 "https://api.example.net/poppies/acme-support",
				TokenEndpoint:          "https://api.example.net/poppies/acme-support/token",
				RevocationEndpoint:     "https://api.example.net/poppies/acme-support/revoke",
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

			mockReq.EXPECT().WebchatV1PoppyPublicState(ctx, tt.slug).Return(tt.state, nil)

			res, err := h.PoppyPublicMetadataGet(ctx, tt.slug)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expect, res)
			}

			// nothing private of the stored poppy reaches the answer
			body, err := json.Marshal(res)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			for _, private := range []string{
				tt.state.Poppy.CustomerID.String(), tt.state.Poppy.ID.String(),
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
