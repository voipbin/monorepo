package listenhandler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	bmaccount "monorepo/bin-billing-manager/models/account"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-registrar-manager/models/common"
	"monorepo/bin-registrar-manager/models/trunk"
	"monorepo/bin-registrar-manager/pkg/dbhandler"
	"monorepo/bin-registrar-manager/pkg/trunkhandler"
)

func Test_processV1TrunksPost_invalidInput(t *testing.T) {
	customerID := uuid.FromStringOrNil("5e4a0680-804e-11ec-8477-2fea5968d85b")
	// the insert case builds the realm of the new trunk from the configured base domain
	if errSet := common.SetBaseDomainNames("registrar.voipbin.net", "trunk.voipbin.net"); errSet != nil {
		t.Fatalf("could not set the base domain names: %v", errSet)
	}
	other := &trunk.Trunk{
		Identity: identity.Identity{
			ID:         uuid.FromStringOrNil("11111111-2222-3333-4444-555555555555"),
			CustomerID: uuid.FromStringOrNil("66666666-7777-8888-9999-000000000000"),
		},
		Name:       "other trunk name",
		DomainName: "taken",
	}

	limit := func(req *requesthandler.MockRequestHandler, valid bool, err error) {
		req.EXPECT().BillingV1AccountIsValidResourceLimitByCustomerID(gomock.Any(), customerID, bmaccount.ResourceTypeTrunk).Return(valid, err)
	}
	domainRule := []string{"invalid domain name", "2 to 31 characters", "start with a letter", `letters, digits, "-" and "."`}

	tests := []struct {
		name       string
		domainName string
		setup      func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler)

		expectStatus  int
		expectReason  string
		expectMessage []string
	}{
		{
			name: "resource limit exceeded", domainName: "test-domain",
			setup: func(req *requesthandler.MockRequestHandler, _ *dbhandler.MockDBHandler) {
				limit(req, false, nil)
			},
			expectStatus: http.StatusTooManyRequests, expectReason: "RESOURCE_LIMIT_EXCEEDED", expectMessage: []string{"trunk resource limit exceeded"},
		},
		{
			name: "domain name missing", domainName: "",
			setup: func(req *requesthandler.MockRequestHandler, _ *dbhandler.MockDBHandler) {
				limit(req, true, nil)
			},
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_DOMAIN_NAME", expectMessage: domainRule,
		},
		{
			name: "domain name invalid", domainName: "bad_domain",
			setup: func(req *requesthandler.MockRequestHandler, _ *dbhandler.MockDBHandler) {
				limit(req, true, nil)
			},
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_DOMAIN_NAME", expectMessage: domainRule,
		},
		{
			name: "domain name in use", domainName: "taken",
			setup: func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				limit(req, true, nil)
				db.EXPECT().TrunkGetByDomainName(gomock.Any(), "taken").Return(other, nil)
			},
			expectStatus: http.StatusConflict, expectReason: "DOMAIN_NAME_ALREADY_EXISTS", expectMessage: []string{"already in use"},
		},
		{
			name: "billing failure stays internal", domainName: "test-domain",
			setup: func(req *requesthandler.MockRequestHandler, _ *dbhandler.MockDBHandler) {
				limit(req, false, fmt.Errorf("rpc timeout"))
			},
			expectStatus: http.StatusInternalServerError,
		},
		{
			name: "domain lookup failure stays internal", domainName: "test-domain",
			setup: func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				limit(req, true, nil)
				db.EXPECT().TrunkGetByDomainName(gomock.Any(), "test-domain").Return(nil, fmt.Errorf("database down"))
			},
			expectStatus: http.StatusInternalServerError,
		},
		{
			name: "insert failure stays internal", domainName: "test-domain",
			setup: func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				limit(req, true, nil)
				db.EXPECT().TrunkGetByDomainName(gomock.Any(), "test-domain").Return(nil, dbhandler.ErrNotFound)
				db.EXPECT().TrunkCreate(gomock.Any(), gomock.Any()).Return(fmt.Errorf("database down"))
			},
			expectStatus: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			h := &listenHandler{trunkHandler: trunkhandler.NewTrunkHandler(req, db, nil)}
			tt.setup(req, db)

			body, errMarshal := json.Marshal(map[string]any{"customer_id": customerID, "name": "trunk", "domain_name": tt.domainName})
			if errMarshal != nil {
				t.Fatalf("could not marshal the request: %v", errMarshal)
			}
			res, err := h.processV1TrunksPost(t.Context(), &sock.Request{URI: "/v1/trunks", Data: body})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if res.StatusCode != tt.expectStatus {
				t.Fatalf("wrong status. expect: %d, got: %d, data: %s", tt.expectStatus, res.StatusCode, res.Data)
			}
			if tt.expectReason == "" {
				return
			}

			ve := cerrors.FromResponse(res)
			if ve == nil {
				t.Fatalf("expected a typed error. data_type: %s, data: %s", res.DataType, res.Data)
			}
			if ve.Reason != tt.expectReason {
				t.Errorf("wrong reason. expect: %s, got: %s", tt.expectReason, ve.Reason)
			}
			for _, part := range tt.expectMessage {
				if !strings.Contains(ve.Message, part) {
					t.Errorf("wrong message. expect to contain: %q, got: %q", part, ve.Message)
				}
			}
			for _, secret := range []string{other.Name, other.ID.String(), other.CustomerID.String()} {
				if strings.Contains(string(res.Data), secret) {
					t.Errorf("the response holds data of another trunk: %q", secret)
				}
			}
		})
	}
}
