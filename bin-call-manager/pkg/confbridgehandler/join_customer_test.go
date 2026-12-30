package confbridgehandler

import (
	"context"
	"errors"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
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
		activeflow           *fmactiveflow.Activeflow
		activeflowErr        error

		expectErr error
	}{
		{"confbridge of another customer", ownerOtherID, ownerActiveflowID, nil, nil, dbhandler.ErrNotFound},
		{"ai confbridge of another customer", cucustomer.IDAIManager, ownerActiveflowID, &fmactiveflow.Activeflow{Identity: commonidentity.Identity{CustomerID: ownerOtherID}}, nil, dbhandler.ErrNotFound},
		{"ai confbridge without activeflow", cucustomer.IDAIManager, uuid.Nil, nil, nil, dbhandler.ErrNotFound},
		{"ai confbridge whose activeflow cannot be read", cucustomer.IDAIManager, ownerActiveflowID, nil, errBoom, errBoom},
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
				Identity:     commonidentity.Identity{ID: ownerConfbridgeID, CustomerID: tt.confbridgeCustomerID},
				ActiveflowID: tt.activeflowID,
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
