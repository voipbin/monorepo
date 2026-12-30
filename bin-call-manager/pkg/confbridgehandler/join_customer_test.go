package confbridgehandler

import (
	"context"
	"errors"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

var (
	ownerConfbridgeID = uuid.FromStringOrNil("c1c1c1c1-0001-4000-8000-000000000001")
	ownerCallID       = uuid.FromStringOrNil("c1c1c1c1-0001-4000-8000-000000000002")
	ownerActiveflowID = uuid.FromStringOrNil("c1c1c1c1-0001-4000-8000-000000000003")
	ownerCustomerID   = uuid.FromStringOrNil("c1c1c1c1-0001-4000-8000-000000000004")
	ownerOtherID      = uuid.FromStringOrNil("c1c1c1c1-0001-4000-8000-000000000005")
)

// Test_Join_customer_refused verifies that a call does not join a confbridge of another customer.
// The mocks are strict: any bridge or channel request fails the test.
func Test_Join_customer_refused(t *testing.T) {
	errBoom := errors.New("boom")

	tests := []struct {
		name string

		confbridgeCustomerID uuid.UUID
		activeflowID         uuid.UUID
		referenceType        confbridge.ReferenceType
		activeflow           *fmactiveflow.Activeflow
		activeflowErr        error

		expectErr error
	}{
		{"confbridge of another customer", ownerOtherID, ownerActiveflowID, confbridge.ReferenceTypeCall, nil, nil, dbhandler.ErrNotFound},
		{"ai confbridge of another customer", cucustomer.IDAIManager, ownerActiveflowID, confbridge.ReferenceTypeAI, &fmactiveflow.Activeflow{Identity: commonidentity.Identity{CustomerID: ownerOtherID}}, nil, dbhandler.ErrNotFound},
		{"confbridge of another customer without activeflow", ownerOtherID, uuid.Nil, "", nil, nil, dbhandler.ErrNotFound},
		{"ai confbridge without activeflow", cucustomer.IDAIManager, uuid.Nil, confbridge.ReferenceTypeAI, nil, nil, dbhandler.ErrNotFound},
		{"ai confbridge whose activeflow cannot be read", cucustomer.IDAIManager, ownerActiveflowID, confbridge.ReferenceTypeAI, nil, errBoom, errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			ctx := context.Background()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &confbridgeHandler{reqHandler: mockReq, db: mockDB}

			mockDB.EXPECT().ConfbridgeGetFromDB(ctx, ownerConfbridgeID).Return(&confbridge.Confbridge{
				Identity:      commonidentity.Identity{ID: ownerConfbridgeID, CustomerID: tt.confbridgeCustomerID},
				ActiveflowID:  tt.activeflowID,
				ReferenceType: tt.referenceType,
			}, nil)
			mockReq.EXPECT().CallV1CallGet(ctx, ownerCallID).Return(&call.Call{
				Identity: commonidentity.Identity{ID: ownerCallID, CustomerID: ownerCustomerID},
			}, nil)
			if tt.activeflow != nil || tt.activeflowErr != nil {
				mockReq.EXPECT().FlowV1ActiveflowGet(ctx, tt.activeflowID).Return(tt.activeflow, tt.activeflowErr)
			}

			if err := h.Join(ctx, ownerConfbridgeID, ownerCallID); !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

// Test_verifyCallCustomer_allowed verifies the calls which must keep joining.
func Test_verifyCallCustomer_allowed(t *testing.T) {
	// the activeflow of the transferred call differs from the one which created the AI confbridge
	callActiveflowID := uuid.FromStringOrNil("c1c1c1c1-0001-4000-8000-000000000006")

	tests := []struct {
		name                 string
		confbridgeCustomerID uuid.UUID
		callActiveflowID     uuid.UUID
		expectLookup         bool
	}{
		{"own confbridge", ownerCustomerID, ownerActiveflowID, false},
		{"own AI confbridge", cucustomer.IDAIManager, ownerActiveflowID, true},
		{"own AI confbridge joined by a transferred call", cucustomer.IDAIManager, callActiveflowID, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			ctx := context.Background()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &confbridgeHandler{reqHandler: mockReq}
			if tt.expectLookup {
				mockReq.EXPECT().FlowV1ActiveflowGet(ctx, ownerActiveflowID).Return(&fmactiveflow.Activeflow{Identity: commonidentity.Identity{CustomerID: ownerCustomerID}}, nil)
			}

			cb := &confbridge.Confbridge{Identity: commonidentity.Identity{ID: ownerConfbridgeID, CustomerID: tt.confbridgeCustomerID}, ActiveflowID: ownerActiveflowID}
			c := &call.Call{Identity: commonidentity.Identity{ID: ownerCallID, CustomerID: ownerCustomerID}, ActiveflowID: tt.callActiveflowID}
			if err := h.verifyCallCustomer(ctx, cb, c); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// legacyConferenceFilters is the only lookup which decides the customer of a confbridge of an old conference.
var legacyConferenceFilters = map[cfconference.Field]any{cfconference.FieldConfbridgeID: ownerConfbridgeID}

func legacyConferences(customerID, confbridgeID uuid.UUID) []cfconference.Conference {
	return []cfconference.Conference{{Identity: commonidentity.Identity{CustomerID: customerID}, ConfbridgeID: confbridgeID}}
}

// Test_Join_legacyConfbridge_refused verifies that a confbridge without a customer is joined only
// when a conference of the call's customer uses it.
func Test_Join_legacyConfbridge_refused(t *testing.T) {
	errBoom := errors.New("boom")

	tests := []struct {
		name string

		conferences []cfconference.Conference
		listErr     error

		expectErr error
	}{
		{"conference of another customer", legacyConferences(ownerOtherID, ownerConfbridgeID), nil, dbhandler.ErrNotFound},
		{"no conference", []cfconference.Conference{}, nil, dbhandler.ErrNotFound},
		{"conference of another confbridge", legacyConferences(ownerCustomerID, ownerOtherID), nil, dbhandler.ErrNotFound},
		{"conference without a customer", legacyConferences(uuid.Nil, ownerConfbridgeID), nil, dbhandler.ErrNotFound},
		{"conference cannot be read", nil, errBoom, errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			ctx := context.Background()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &confbridgeHandler{reqHandler: mockReq, db: mockDB}

			mockDB.EXPECT().ConfbridgeGetFromDB(ctx, ownerConfbridgeID).Return(&confbridge.Confbridge{
				Identity: commonidentity.Identity{ID: ownerConfbridgeID},
			}, nil)
			mockReq.EXPECT().CallV1CallGet(ctx, ownerCallID).Return(&call.Call{
				Identity: commonidentity.Identity{ID: ownerCallID, CustomerID: ownerCustomerID},
			}, nil)
			mockReq.EXPECT().ConferenceV1ConferenceList(ctx, "", uint64(1), legacyConferenceFilters).Return(tt.conferences, tt.listErr)

			if err := h.Join(ctx, ownerConfbridgeID, ownerCallID); !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

// Test_verifyCallCustomer_legacyConfbridge verifies that the calls of an old conference keep joining.
func Test_verifyCallCustomer_legacyConfbridge(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	ctx := context.Background()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &confbridgeHandler{reqHandler: mockReq}
	mockReq.EXPECT().ConferenceV1ConferenceList(ctx, "", uint64(1), legacyConferenceFilters).Return(legacyConferences(ownerCustomerID, ownerConfbridgeID), nil)

	cb := &confbridge.Confbridge{Identity: commonidentity.Identity{ID: ownerConfbridgeID}}
	c := &call.Call{Identity: commonidentity.Identity{ID: ownerCallID, CustomerID: ownerCustomerID}}
	if err := h.verifyCallCustomer(ctx, cb, c); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
