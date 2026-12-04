package servicehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/dbhandler"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmcall "monorepo/bin-call-manager/models/call"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

var (
	testInterpretCustomerID = uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	testInterpretOtherID    = uuid.FromStringOrNil("9a2b3c4d-8e5f-11ee-97b2-cfe7337b701c")
	testInterpretID         = uuid.FromStringOrNil("3f6c8d2a-5b1e-4a7c-9d0f-2e4b6a8c0d11")
	testInterpretCallID     = uuid.FromStringOrNil("a1b2c3d4-e5f6-7890-abcd-ef1234567890")
)

func testInterpretAgent(customerID uuid.UUID, perm amagent.Permission) *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"), CustomerID: customerID},
		Permission: perm,
	})
}

func Test_InterpretCreate(t *testing.T) {
	opts := interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES"}

	tests := []struct {
		name string

		agent *auth.AuthIdentity
		call  *cmcall.Call

		expectRequest bool
		expectErr     error
	}{
		{
			name:          "normal",
			agent:         testInterpretAgent(testInterpretCustomerID, amagent.PermissionCustomerAdmin),
			call:          &cmcall.Call{Identity: commonidentity.Identity{ID: testInterpretCallID, CustomerID: testInterpretCustomerID}},
			expectRequest: true,
		},
		{
			name:      "the call of another customer",
			agent:     testInterpretAgent(testInterpretCustomerID, amagent.PermissionCustomerAdmin),
			call:      &cmcall.Call{Identity: commonidentity.Identity{ID: testInterpretCallID, CustomerID: testInterpretOtherID}},
			expectErr: serviceerrors.ErrPermissionDenied,
		},
		{
			name:      "no admin or manager permission",
			agent:     testInterpretAgent(testInterpretCustomerID, amagent.PermissionNone),
			call:      &cmcall.Call{Identity: commonidentity.Identity{ID: testInterpretCallID, CustomerID: testInterpretCustomerID}},
			expectErr: serviceerrors.ErrPermissionDenied,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq, dbHandler: dbhandler.NewMockDBHandler(mc)}
			ctx := context.Background()

			mockReq.EXPECT().CallV1CallGet(ctx, testInterpretCallID).Return(tt.call, nil)
			if tt.expectRequest {
				mockReq.EXPECT().InterpretV1InterpretCreate(ctx, tt.call.CustomerID, uuid.Nil, testInterpretCallID, opts).Return(&interpret.Interpret{
					Identity: commonidentity.Identity{ID: testInterpretID, CustomerID: tt.call.CustomerID},
					Status:   interpret.StatusProgressing,
				}, nil)
			}

			res, err := h.InterpretCreate(ctx, tt.agent, testInterpretCallID, opts)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectRequest && (res == nil || res.ID != testInterpretID) {
				t.Errorf("Wrong result. got: %v", res)
			}
		})
	}
}

func Test_InterpretCreate_deletedCall(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq, dbHandler: dbhandler.NewMockDBHandler(mc)}
	ctx := context.Background()

	now := new(time.Time)
	*now = time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	mockReq.EXPECT().CallV1CallGet(ctx, testInterpretCallID).Return(&cmcall.Call{
		Identity: commonidentity.Identity{ID: testInterpretCallID, CustomerID: testInterpretCustomerID},
		TMDelete: now,
	}, nil)

	_, err := h.InterpretCreate(ctx, testInterpretAgent(testInterpretCustomerID, amagent.PermissionCustomerAdmin), testInterpretCallID, interpret.Options{})
	if !errors.Is(err, serviceerrors.ErrStateInvalid) {
		t.Errorf("Wrong match. expect: ErrStateInvalid, got: %v", err)
	}
}

func Test_InterpretGetStopDeleteUtterances_ownership(t *testing.T) {
	tests := []struct {
		name string

		customerID uuid.UUID
		perm       amagent.Permission
		expectErr  error
	}{
		{name: "owner admin", customerID: testInterpretCustomerID, perm: amagent.PermissionCustomerAdmin},
		{name: "owner manager", customerID: testInterpretCustomerID, perm: amagent.PermissionCustomerManager},
		{name: "another customer", customerID: testInterpretOtherID, perm: amagent.PermissionCustomerAdmin, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "no permission", customerID: testInterpretCustomerID, perm: amagent.PermissionNone, expectErr: serviceerrors.ErrPermissionDenied},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &serviceHandler{reqHandler: mockReq, dbHandler: mockDB}
			ctx := context.Background()
			agent := testInterpretAgent(testInterpretCustomerID, tt.perm)

			target := &interpret.Interpret{Identity: commonidentity.Identity{ID: testInterpretID, CustomerID: tt.customerID}}
			ok := tt.expectErr == nil
			mockReq.EXPECT().InterpretV1InterpretGet(ctx, testInterpretID).Return(target, nil).Times(4)
			if ok {
				mockReq.EXPECT().InterpretV1InterpretStop(ctx, testInterpretID).Return(target, nil)
				mockReq.EXPECT().InterpretV1InterpretDelete(ctx, testInterpretID).Return(target, nil)
				mockReq.EXPECT().InterpretV1UtteranceList(ctx, testInterpretID, "2026-12-04T00:00:00.000000Z", uint64(10)).Return([]utterance.Utterance{{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("9a8b7c6d-5e4f-4321-8765-0fedcba98765")}}}, nil)
			}

			if _, err := h.InterpretGet(ctx, agent, testInterpretID); !errors.Is(err, tt.expectErr) {
				t.Errorf("Get. expect: %v, got: %v", tt.expectErr, err)
			}
			if _, err := h.InterpretStop(ctx, agent, testInterpretID); !errors.Is(err, tt.expectErr) {
				t.Errorf("Stop. expect: %v, got: %v", tt.expectErr, err)
			}
			if _, err := h.InterpretDelete(ctx, agent, testInterpretID); !errors.Is(err, tt.expectErr) {
				t.Errorf("Delete. expect: %v, got: %v", tt.expectErr, err)
			}
			res, err := h.InterpretUtteranceList(ctx, agent, testInterpretID, 10, "2026-12-04T00:00:00.000000Z")
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Utterances. expect: %v, got: %v", tt.expectErr, err)
			}
			if ok && len(res) != 1 {
				t.Errorf("Utterances. expect 1, got: %d", len(res))
			}
		})
	}
}

func Test_InterpretList(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{reqHandler: mockReq, dbHandler: dbhandler.NewMockDBHandler(mc)}
	ctx := context.Background()

	// the customer filter always comes from the identity, never from the request
	filters := map[interpret.Field]any{interpret.FieldCustomerID: testInterpretCustomerID, interpret.FieldDeleted: false}
	mockReq.EXPECT().InterpretV1InterpretList(ctx, "2026-12-04T00:00:00.000000Z", uint64(10), filters).Return([]interpret.Interpret{
		{Identity: commonidentity.Identity{ID: testInterpretID, CustomerID: testInterpretCustomerID}},
	}, nil)

	res, err := h.InterpretList(ctx, testInterpretAgent(testInterpretCustomerID, amagent.PermissionCustomerManager), 10, "2026-12-04T00:00:00.000000Z")
	if err != nil || len(res) != 1 {
		t.Fatalf("Wrong match. res: %v, err: %v", res, err)
	}

	if _, err := h.InterpretList(ctx, testInterpretAgent(testInterpretCustomerID, amagent.PermissionNone), 10, "x"); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Wrong match. expect: ErrPermissionDenied, got: %v", err)
	}
}
