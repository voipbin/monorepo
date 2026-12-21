package servicehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_PoppyDocumentsGet(t *testing.T) {
	customerID := uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	poppyID := uuid.FromStringOrNil("a1e6b3a0-7c5d-4f0e-9d3a-2b1f0c9d8e7f")

	agentIdentity := func(permission amagent.Permission) *auth.AuthIdentity {
		return auth.NewAgentIdentity(&amagent.Agent{
			Identity:   commonidentity.Identity{ID: uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"), CustomerID: customerID},
			Permission: permission,
		})
	}

	documents := &wcpoppy.Documents{Domain: "example.com", PoppyJSON: "{\"a\":1}\n", OAuthProtectedResource: "{\"b\":2}\n"}
	typedErr := cerrors.InvalidArgument(commonoutline.ServiceNameWebchatManager, "POPPY_DOMAIN_NOT_FOUND", "not a domain of this poppy")

	tests := []struct {
		name string
		a    *auth.AuthIdentity

		callRPC     bool
		responseRes *wcpoppy.Documents
		responseErr error

		expectRes *wcpoppy.Documents
		expectErr error
	}{
		{name: "customer admin", a: agentIdentity(amagent.PermissionCustomerAdmin), callRPC: true, responseRes: documents, expectRes: documents},
		{name: "customer manager", a: agentIdentity(amagent.PermissionCustomerManager), callRPC: true, responseRes: documents, expectRes: documents},
		{name: "typed error passes through", a: agentIdentity(amagent.PermissionCustomerAdmin), callRPC: true, responseErr: typedErr, expectErr: typedErr},
		{name: "no role sends no rpc", a: agentIdentity(amagent.PermissionNone), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "direct identity sends no rpc", a: auth.NewDirectIdentity(&auth.DirectScope{}), expectErr: serviceerrors.ErrDirectAccessNotSupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			if tt.callRPC {
				mockReq.EXPECT().WebchatV1PoppyDocumentsGenerate(ctx, customerID, poppyID, "example.com").Return(tt.responseRes, tt.responseErr)
			}

			res, err := h.PoppyDocumentsGet(ctx, tt.a, poppyID, "example.com")
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}
