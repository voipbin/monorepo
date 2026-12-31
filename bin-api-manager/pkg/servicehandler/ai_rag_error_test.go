package servicehandler

import (
	"context"
	"errors"
	"fmt"
	"testing"

	gomock "go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	amai "monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmrag "monorepo/bin-rag-manager/models/rag"
)

// Test_AI_ragLookupError checks which RAG lookup errors AICreate and AIUpdate pass to the caller.
func Test_AI_ragLookupError(t *testing.T) {
	admin := h2AgentIdentity(h2CustomerID, amagent.PermissionCustomerAdmin)
	notFound := cerrors.NotFound(commonoutline.ServiceNameRagManager, "RAG_NOT_FOUND", "The RAG was not found.")

	tests := []struct {
		name string

		rag    *rmrag.Rag
		ragErr error

		// expectReason is the reason of the typed error that has to reach the caller.
		expectReason string
		expectErr    error
	}{
		{name: "rag does not exist", ragErr: notFound, expectReason: "RAG_NOT_FOUND"},
		{name: "rag of another customer", rag: &rmrag.Rag{ID: h2RagID, CustomerID: h2OtherCustomerID}, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "typed internal error", ragErr: cerrors.Internal(commonoutline.ServiceNameRagManager, "INTERNAL", "An internal error occurred."), expectErr: serviceerrors.ErrInternal},
		{name: "typed unavailable error", ragErr: cerrors.Unavailable(commonoutline.ServiceNameRagManager, "SERVICE_UNAVAILABLE", "unavailable"), expectErr: serviceerrors.ErrInternal},
		{name: "bare not found status", ragErr: requesthandler.ErrNotFound, expectErr: serviceerrors.ErrInternal},
		{name: "transport failure", ragErr: fmt.Errorf("rpc timeout"), expectErr: serviceerrors.ErrInternal},
	}

	calls := map[string]func(ctx context.Context, h *serviceHandler, a *auth.AuthIdentity) error{
		"AICreate": func(ctx context.Context, h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.AICreate(ctx, a, "nm", "dt", amai.TypeNormal, amai.EngineModel("openai.gpt-4o"), nil, "key", "", nil, h2RagID, "prompt", amai.TTSTypeNone, "voice", amai.STTTypeNone, "en-US", nil, nil, false, nil, false)
			return err
		},
		"AIUpdate": func(ctx context.Context, h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.AIUpdate(ctx, a, h2AIID, "nm", "dt", amai.TypeNormal, amai.EngineModel("openai.gpt-4o"), nil, stringPtr("key"), "", nil, h2RagID, "prompt", amai.TTSTypeNone, "voice", amai.STTTypeNone, "en-US", nil, nil, false, nil, false)
			return err
		},
	}

	for method, call := range calls {
		for _, tt := range tests {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				ctx := context.Background()
				mc := gomock.NewController(t)
				req := requesthandler.NewMockRequestHandler(mc)
				h := &serviceHandler{reqHandler: req}

				if method == "AIUpdate" {
					h2AILookup(ctx, req, h2CustomerID, false)
				}
				req.EXPECT().RagV1RagGet(ctx, h2RagID).Return(tt.rag, tt.ragErr)

				err := call(ctx, h, admin)
				if tt.expectReason == "" {
					if !errors.Is(err, tt.expectErr) {
						t.Errorf("wrong error. expect: %v, got: %v", tt.expectErr, err)
					}
					var ve *cerrors.VoipbinError
					if errors.As(err, &ve) {
						t.Errorf("the typed error of rag-manager must not pass through: %v", ve)
					}
					return
				}

				var ve *cerrors.VoipbinError
				if !errors.As(err, &ve) {
					t.Fatalf("expected a typed error, got: %v", err)
				}
				if ve.Status != cerrors.StatusNotFound || ve.Reason != tt.expectReason {
					t.Errorf("wrong error. expect: %s/%s, got: %s/%s", cerrors.StatusNotFound, tt.expectReason, ve.Status, ve.Reason)
				}
			})
		}
	}
}
