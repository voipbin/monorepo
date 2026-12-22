package servicehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	fmflow "monorepo/bin-flow-manager/models/flow"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wcsignin "monorepo/bin-webchat-manager/models/signin"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
)

var (
	poppyCustomerID      = uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	poppyOtherCustomerID = uuid.FromStringOrNil("00000000-0000-0000-0000-000000000099")
	poppyID              = uuid.FromStringOrNil("aa847807-6cc4-4713-9dec-53a42840e74c")
	poppySessionFlowID   = uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")
	poppyMessageFlowID   = uuid.FromStringOrNil("11111111-0000-0000-0000-000000000002")
)

func poppyAgent(customerID uuid.UUID, permission amagent.Permission) *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
			CustomerID: customerID,
		},
		Permission: permission,
	})
}

func poppyDirect() *auth.AuthIdentity {
	return auth.NewDirectIdentity(&auth.DirectScope{
		CustomerID:           poppyCustomerID,
		ResourceType:         "webchat_widget",
		ResourceID:           uuid.FromStringOrNil("aa847807-6cc4-4713-9dec-53a42840e74d"),
		AllowedResourceTypes: []string{"webchat_session"},
	})
}

func poppyRecord(customerID uuid.UUID) *wcpoppy.Poppy {
	return &wcpoppy.Poppy{
		Identity: commonidentity.Identity{ID: poppyID, CustomerID: customerID},
		Name:     "Support",
		Slug:     "acme-support",
		Status:   wcpoppy.StatusActive,
		Domains:  []string{"example.com"},
	}
}

func poppyRecordTime() time.Time {
	return time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)
}

func poppyFlow(customerID uuid.UUID, id uuid.UUID) *fmflow.Flow {
	return &fmflow.Flow{Identity: commonidentity.Identity{ID: id, CustomerID: customerID}}
}

func poppyHandler(mc *gomock.Controller) (*serviceHandler, *requesthandler.MockRequestHandler, *utilhandler.MockUtilHandler) {
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	return &serviceHandler{reqHandler: mockReq, utilHandler: mockUtil}, mockReq, mockUtil
}

// Test_WebchatPoppy_notAllowed verifies that every method refuses a direct identity
// and a caller without the admin or manager role before any request is sent.
func Test_WebchatPoppy_notAllowed(t *testing.T) {
	status := wcpoppy.StatusActive
	blocked := []string{}

	calls := map[string]func(h *serviceHandler, a *auth.AuthIdentity) error{
		"get": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppyGet(context.Background(), a, poppyID)
			return err
		},
		"list": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppyList(context.Background(), a, 10, "t")
			return err
		},
		"create": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppyCreate(context.Background(), a, "n", "acme-support", "o", "d", nil, poppySessionFlowID, uuid.Nil)
			return err
		},
		"update": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppyUpdate(context.Background(), a, poppyID, "n", "o", "d", nil, poppySessionFlowID, uuid.Nil, &status, &blocked, wcpoppy.SignInChange{})
			return err
		},
		"delete": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppyDelete(context.Background(), a, poppyID)
			return err
		},
		"signing key rotate": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppySigningKeyRotate(context.Background(), a, poppyID, true)
			return err
		},
		"grants revoke": func(h *serviceHandler, a *auth.AuthIdentity) error {
			_, err := h.WebchatPoppyGrantsRevoke(context.Background(), a, poppyID)
			return err
		},
	}

	tests := []struct {
		name      string
		a         *auth.AuthIdentity
		expectErr error
	}{
		{"direct identity", poppyDirect(), serviceerrors.ErrDirectAccessNotSupported},
		{"agent without the role", poppyAgent(poppyCustomerID, amagent.PermissionNone), serviceerrors.ErrPermissionDenied},
	}

	for method, call := range calls {
		for _, tt := range tests {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				defer mc.Finish()

				// no request is expected: the mocks fail the test on any call
				h, _, _ := poppyHandler(mc)

				err := call(h, tt.a)
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			})
		}
	}
}

func Test_WebchatPoppyGet(t *testing.T) {
	deleted := poppyRecord(poppyCustomerID)
	tmDelete := poppyRecordTime()
	deleted.TMDelete = &tmDelete

	tests := []struct {
		name string

		a        *auth.AuthIdentity
		response *wcpoppy.Poppy
		rpcErr   error

		expectRes *wcpoppy.WebhookMessage
		expectErr error
	}{
		{
			name:      "admin gets the poppy",
			a:         poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin),
			response:  poppyRecord(poppyCustomerID),
			expectRes: poppyRecord(poppyCustomerID).ConvertWebhookMessage(),
		},
		{
			name:      "manager gets the poppy",
			a:         poppyAgent(poppyCustomerID, amagent.PermissionCustomerManager),
			response:  poppyRecord(poppyCustomerID),
			expectRes: poppyRecord(poppyCustomerID).ConvertWebhookMessage(),
		},
		{
			name:      "the stored resource reports not found",
			a:         poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin),
			rpcErr:    errors.New("not found"),
			expectErr: errors.New("not found"),
		},
		{
			name:      "a record of another customer is not found even if the request returns it",
			a:         poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin),
			response:  poppyRecord(poppyOtherCustomerID),
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:      "a deleted record is not found even if the request returns it",
			a:         poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin),
			response:  deleted,
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:      "a project super admin of another customer is scoped to the own customer",
			a:         poppyAgent(poppyOtherCustomerID, amagent.PermissionProjectSuperAdmin),
			rpcErr:    serviceerrors.ErrNotFound,
			expectErr: serviceerrors.ErrNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, _ := poppyHandler(mc)
			ctx := context.Background()

			// the request is always scoped to the customer of the caller
			mockReq.EXPECT().WebchatV1PoppyGet(ctx, tt.a.CustomerID, poppyID).Return(tt.response, tt.rpcErr)

			res, err := h.WebchatPoppyGet(ctx, tt.a, poppyID)
			if tt.expectErr != nil {
				if err == nil || (!errors.Is(err, tt.expectErr) && err.Error() != tt.expectErr.Error()) {
					t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_WebchatPoppyList(t *testing.T) {
	a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerManager)

	tests := []struct {
		name string

		token     string
		responses []*wcpoppy.Poppy
		rpcErr    error

		expectToken string
		expectRes   []*wcpoppy.WebhookMessage
		expectErr   bool
	}{
		{
			name:        "default token and items converted",
			token:       "",
			responses:   []*wcpoppy.Poppy{poppyRecord(poppyCustomerID)},
			expectToken: "2026-01-01 00:00:00.000000",
			expectRes:   []*wcpoppy.WebhookMessage{poppyRecord(poppyCustomerID).ConvertWebhookMessage()},
		},
		{
			name:        "given token is used and the empty result is an empty list",
			token:       "2026-02-02 00:00:00.000000",
			responses:   nil,
			expectToken: "2026-02-02 00:00:00.000000",
			expectRes:   []*wcpoppy.WebhookMessage{},
		},
		{
			name:        "request error",
			token:       "t",
			rpcErr:      errors.New("boom"),
			expectToken: "t",
			expectErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, mockUtil := poppyHandler(mc)
			ctx := context.Background()

			if tt.token == "" {
				mockUtil.EXPECT().TimeGetCurTime().Return("2026-01-01 00:00:00.000000")
			}

			// customer scope and the deleted rows are forced by the service
			filters := map[wcpoppy.Field]any{
				wcpoppy.FieldCustomerID: poppyCustomerID,
				wcpoppy.FieldDeleted:    false,
			}
			mockReq.EXPECT().WebchatV1PoppyList(ctx, tt.expectToken, uint64(10), filters).Return(tt.responses, tt.rpcErr)

			res, err := h.WebchatPoppyList(ctx, a, 10, tt.token)
			if tt.expectErr {
				if err == nil {
					t.Fatalf("Wrong match. expect: error, got: ok")
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_WebchatPoppyCreate(t *testing.T) {
	a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin)

	tests := []struct {
		name string

		sessionFlowID uuid.UUID
		messageFlowID uuid.UUID

		// flows the service is expected to read, in order
		flowReads []*fmflow.Flow
		flowErrs  []error

		expectCreate bool
		createErr    error

		expectErr error
	}{
		{
			name:          "both flows of the own customer",
			sessionFlowID: poppySessionFlowID,
			messageFlowID: poppyMessageFlowID,
			flowReads:     []*fmflow.Flow{poppyFlow(poppyCustomerID, poppySessionFlowID), poppyFlow(poppyCustomerID, poppyMessageFlowID)},
			flowErrs:      []error{nil, nil},
			expectCreate:  true,
		},
		{
			name:         "no flows are not read",
			expectCreate: true,
		},
		{
			name:          "session flow of another customer",
			sessionFlowID: poppySessionFlowID,
			flowReads:     []*fmflow.Flow{poppyFlow(poppyOtherCustomerID, poppySessionFlowID)},
			flowErrs:      []error{nil},
			expectErr:     serviceerrors.ErrPermissionDenied,
		},
		{
			name:          "message flow of another customer",
			sessionFlowID: poppySessionFlowID,
			messageFlowID: poppyMessageFlowID,
			flowReads:     []*fmflow.Flow{poppyFlow(poppyCustomerID, poppySessionFlowID), poppyFlow(poppyOtherCustomerID, poppyMessageFlowID)},
			flowErrs:      []error{nil, nil},
			expectErr:     serviceerrors.ErrPermissionDenied,
		},
		{
			name:          "unknown session flow",
			sessionFlowID: poppySessionFlowID,
			flowReads:     []*fmflow.Flow{nil},
			flowErrs:      []error{serviceerrors.ErrNotFound},
			expectErr:     serviceerrors.ErrNotFound,
		},
		{
			name:         "typed error of the stored resource is passed on",
			expectCreate: true,
			createErr:    serviceerrors.ErrInvalidArgument,
			expectErr:    serviceerrors.ErrInvalidArgument,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, _ := poppyHandler(mc)
			ctx := context.Background()
			domains := []string{"example.com"}

			ids := []uuid.UUID{}
			if tt.sessionFlowID != uuid.Nil {
				ids = append(ids, tt.sessionFlowID)
			}
			if tt.messageFlowID != uuid.Nil {
				ids = append(ids, tt.messageFlowID)
			}
			var prev *gomock.Call
			for i, id := range ids {
				if i >= len(tt.flowReads) {
					break
				}
				c := mockReq.EXPECT().FlowV1FlowGet(ctx, id).Return(tt.flowReads[i], tt.flowErrs[i])
				if prev != nil {
					c.After(prev)
				}
				prev = c
			}

			if tt.expectCreate {
				var resp *wcpoppy.Poppy
				if tt.createErr == nil {
					resp = poppyRecord(poppyCustomerID)
				}
				mockReq.EXPECT().WebchatV1PoppyCreate(ctx, poppyCustomerID, "n", "acme-support", "o", "d", domains, tt.sessionFlowID, tt.messageFlowID).Return(resp, tt.createErr)
			}

			res, err := h.WebchatPoppyCreate(ctx, a, "n", "acme-support", "o", "d", domains, tt.sessionFlowID, tt.messageFlowID)
			if tt.expectErr != nil {
				if !errors.Is(err, tt.expectErr) {
					t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			expectRes := poppyRecord(poppyCustomerID).ConvertWebhookMessage()
			if !reflect.DeepEqual(res, expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expectRes, res)
			}
		})
	}
}

func Test_WebchatPoppyUpdate(t *testing.T) {
	a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerManager)
	inactive := wcpoppy.StatusInactive
	blocked := []string{"https://agent.example.com/client.json"}
	empty := []string{}

	deleted := poppyRecord(poppyCustomerID)
	tmDelete := poppyRecordTime()
	deleted.TMDelete = &tmDelete

	tests := []struct {
		name string

		preRead    *wcpoppy.Poppy
		preReadErr error

		sessionFlowID uuid.UUID
		messageFlowID uuid.UUID
		flows         map[uuid.UUID]*fmflow.Flow

		status  *wcpoppy.Status
		blocked *[]string

		expectUpdate bool
		expectErr    error
	}{
		{
			name:          "update with every argument forwarded",
			preRead:       poppyRecord(poppyCustomerID),
			sessionFlowID: poppySessionFlowID,
			messageFlowID: poppyMessageFlowID,
			flows: map[uuid.UUID]*fmflow.Flow{
				poppySessionFlowID: poppyFlow(poppyCustomerID, poppySessionFlowID),
				poppyMessageFlowID: poppyFlow(poppyCustomerID, poppyMessageFlowID),
			},
			status:       &inactive,
			blocked:      &blocked,
			expectUpdate: true,
		},
		{
			name:         "nil status and nil blocked list are forwarded as nil (kept)",
			preRead:      poppyRecord(poppyCustomerID),
			expectUpdate: true,
		},
		{
			name:         "an empty blocked list is forwarded as an empty list (cleared)",
			preRead:      poppyRecord(poppyCustomerID),
			blocked:      &empty,
			expectUpdate: true,
		},
		{
			name:       "unknown poppy: no flow read and no update",
			preReadErr: serviceerrors.ErrNotFound,
			// a foreign flow is given on purpose: the poppy is checked first
			sessionFlowID: poppySessionFlowID,
			expectErr:     serviceerrors.ErrNotFound,
		},
		{
			name:      "pre-read returns another customer's poppy",
			preRead:   poppyRecord(poppyOtherCustomerID),
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:      "pre-read returns a deleted poppy",
			preRead:   deleted,
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:          "session flow of another customer",
			preRead:       poppyRecord(poppyCustomerID),
			sessionFlowID: poppySessionFlowID,
			flows:         map[uuid.UUID]*fmflow.Flow{poppySessionFlowID: poppyFlow(poppyOtherCustomerID, poppySessionFlowID)},
			expectErr:     serviceerrors.ErrPermissionDenied,
		},
		{
			name:          "message flow of another customer",
			preRead:       poppyRecord(poppyCustomerID),
			messageFlowID: poppyMessageFlowID,
			flows:         map[uuid.UUID]*fmflow.Flow{poppyMessageFlowID: poppyFlow(poppyOtherCustomerID, poppyMessageFlowID)},
			expectErr:     serviceerrors.ErrPermissionDenied,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, _ := poppyHandler(mc)
			ctx := context.Background()
			domains := []string{"example.com"}

			pre := mockReq.EXPECT().WebchatV1PoppyGet(ctx, poppyCustomerID, poppyID).Return(tt.preRead, tt.preReadErr)

			if tt.preReadErr == nil && tt.preRead.CustomerID == poppyCustomerID && tt.preRead.TMDelete == nil {
				prev := pre
				for _, id := range []uuid.UUID{tt.sessionFlowID, tt.messageFlowID} {
					if id == uuid.Nil {
						continue
					}
					prev = mockReq.EXPECT().FlowV1FlowGet(ctx, id).Return(tt.flows[id], nil).After(prev)
					if tt.flows[id].CustomerID != poppyCustomerID {
						break
					}
				}
			}

			if tt.expectUpdate {
				mockReq.EXPECT().WebchatV1PoppyUpdate(ctx, poppyCustomerID, poppyID, "n", "o", "d", domains, tt.sessionFlowID, tt.messageFlowID, tt.status, tt.blocked, wcpoppy.SignInChange{}).Return(poppyRecord(poppyCustomerID), nil).After(pre)
			}

			res, err := h.WebchatPoppyUpdate(ctx, a, poppyID, "n", "o", "d", domains, tt.sessionFlowID, tt.messageFlowID, tt.status, tt.blocked, wcpoppy.SignInChange{})
			if tt.expectErr != nil {
				if !errors.Is(err, tt.expectErr) {
					t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			expectRes := poppyRecord(poppyCustomerID).ConvertWebhookMessage()
			if !reflect.DeepEqual(res, expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expectRes, res)
			}
		})
	}
}

func Test_WebchatPoppyUpdate_requestError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, mockReq, _ := poppyHandler(mc)
	ctx := context.Background()
	a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin)

	mockReq.EXPECT().WebchatV1PoppyGet(ctx, poppyCustomerID, poppyID).Return(poppyRecord(poppyCustomerID), nil)
	mockReq.EXPECT().WebchatV1PoppyUpdate(ctx, poppyCustomerID, poppyID, "n", "o", "d", []string(nil), uuid.Nil, uuid.Nil, (*wcpoppy.Status)(nil), (*[]string)(nil), wcpoppy.SignInChange{}).Return(nil, serviceerrors.ErrInvalidArgument)

	if _, err := h.WebchatPoppyUpdate(ctx, a, poppyID, "n", "o", "d", nil, uuid.Nil, uuid.Nil, nil, nil, wcpoppy.SignInChange{}); !errors.Is(err, serviceerrors.ErrInvalidArgument) {
		t.Errorf("Wrong match. expect: %v, got: %v", serviceerrors.ErrInvalidArgument, err)
	}
}

func Test_WebchatPoppyDelete(t *testing.T) {
	a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerAdmin)

	tmDelete := poppyRecordTime()
	deletedRecord := poppyRecord(poppyCustomerID)
	deletedRecord.TMDelete = &tmDelete

	preDeleted := poppyRecord(poppyCustomerID)
	preDeleted.TMDelete = &tmDelete

	tests := []struct {
		name string

		preRead    *wcpoppy.Poppy
		preReadErr error
		deleteErr  error

		expectDelete bool
		expectRes    *wcpoppy.WebhookMessage
		expectErr    error
	}{
		{
			name:         "deleted: the returned record carries tm_delete",
			preRead:      poppyRecord(poppyCustomerID),
			expectDelete: true,
			expectRes:    deletedRecord.ConvertWebhookMessage(),
		},
		{
			name:       "unknown poppy",
			preReadErr: serviceerrors.ErrNotFound,
			expectErr:  serviceerrors.ErrNotFound,
		},
		{
			name:      "pre-read returns another customer's poppy",
			preRead:   poppyRecord(poppyOtherCustomerID),
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:      "pre-read returns a deleted poppy",
			preRead:   preDeleted,
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:         "request error",
			preRead:      poppyRecord(poppyCustomerID),
			expectDelete: true,
			deleteErr:    serviceerrors.ErrInternal,
			expectErr:    serviceerrors.ErrInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq, _ := poppyHandler(mc)
			ctx := context.Background()

			pre := mockReq.EXPECT().WebchatV1PoppyGet(ctx, poppyCustomerID, poppyID).Return(tt.preRead, tt.preReadErr)
			if tt.expectDelete {
				var resp *wcpoppy.Poppy
				if tt.deleteErr == nil {
					resp = deletedRecord
				}
				mockReq.EXPECT().WebchatV1PoppyDelete(ctx, poppyCustomerID, poppyID).Return(resp, tt.deleteErr).After(pre)
			}

			res, err := h.WebchatPoppyDelete(ctx, a, poppyID)
			if tt.expectErr != nil {
				if !errors.Is(err, tt.expectErr) {
					t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

// Test_WebchatPoppy_signInAdmin verifies that the administration calls reach webchat-manager only
// for a configuration of the customer.
func Test_WebchatPoppy_signInAdmin(t *testing.T) {
	a := poppyAgent(poppyCustomerID, amagent.PermissionCustomerManager)
	ctx := context.Background()

	for name, record := range map[string]*wcpoppy.Poppy{
		"own":              poppyRecord(poppyCustomerID),
		"another customer": poppyRecord(poppyOtherCustomerID),
	} {
		t.Run(name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, mockReq, _ := poppyHandler(mc)
			own := record.CustomerID == poppyCustomerID

			mockReq.EXPECT().WebchatV1PoppyGet(ctx, poppyCustomerID, poppyID).Return(record, nil).Times(2)
			if own {
				mockReq.EXPECT().WebchatV1PoppySigningKeyRotate(ctx, poppyCustomerID, poppyID, true).Return(&wcsignin.KeyRotation{KID: "k"}, nil)
				mockReq.EXPECT().WebchatV1PoppyGrantsRevoke(ctx, poppyCustomerID, poppyID).Return(&wcsignin.GrantsRevocation{Revoked: 2}, nil)
			}

			rotation, errRotate := h.WebchatPoppySigningKeyRotate(ctx, a, poppyID, true)
			revocation, errRevoke := h.WebchatPoppyGrantsRevoke(ctx, a, poppyID)
			if !own {
				if !errors.Is(errRotate, serviceerrors.ErrNotFound) || !errors.Is(errRevoke, serviceerrors.ErrNotFound) {
					t.Errorf("Wrong errors. got: %v, %v", errRotate, errRevoke)
				}
				return
			}
			if errRotate != nil || errRevoke != nil || rotation.KID != "k" || revocation.Revoked != 2 {
				t.Errorf("Wrong results. got: %v, %v, %v, %v", rotation, errRotate, revocation, errRevoke)
			}
		})
	}
}
