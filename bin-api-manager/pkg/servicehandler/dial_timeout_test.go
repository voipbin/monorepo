package servicehandler

import (
	"context"
	"errors"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	cmcall "monorepo/bin-call-manager/models/call"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/dbhandler"
)

var (
	dialTimeoutCustomerID = uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c")
	dialTimeoutFlowID     = uuid.FromStringOrNil("2c45d0b8-efc4-11ea-9a45-4f30fc2e0b02")
)

func dialTimeoutAgent() *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"), CustomerID: dialTimeoutCustomerID},
		Permission: amagent.PermissionCustomerAdmin,
	})
}

// Test_Create_invalidDialTimeout: rejected before the temporary flow or anything else is created.
func Test_Create_invalidDialTimeout(t *testing.T) {
	check := func(t *testing.T, err error) {
		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Reason != cmcall.ReasonInvalidDialTimeout || ve.Status != cerrors.StatusInvalidArgument {
			t.Errorf("Wrong error: %v", err)
		}
	}
	actions := []fmaction.Action{{Type: fmaction.TypeAnswer}}
	source := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000001"}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "+821100000002"}}

	for _, v := range []int{-1, 30, 4999, 120001} {
		mc := gomock.NewController(t)
		// no expectation: no lookup and no resource creation.
		h := &serviceHandler{
			reqHandler: requesthandler.NewMockRequestHandler(mc),
			dbHandler:  dbhandler.NewMockDBHandler(mc),
		}

		_, _, err := h.CallCreate(context.Background(), dialTimeoutAgent(), uuid.Nil, actions, &source, destinations, "", nil, v)
		check(t, err)

		_, err = h.GroupcallCreate(context.Background(), dialTimeoutAgent(), source, destinations, uuid.Nil, actions, cmgroupcall.RingMethodRingAll, cmgroupcall.AnswerMethodHangupOthers, v)
		check(t, err)
		mc.Finish()
	}
}

func Test_Create_forwardsDialTimeout(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &serviceHandler{
		reqHandler: mockReq,
		dbHandler:  dbhandler.NewMockDBHandler(mc),
	}
	ctx := context.Background()
	source := commonaddress.Address{Type: commonaddress.TypeSIP, Target: "alice@example.com"}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "bob@example.com"}}
	flow := &fmflow.Flow{Identity: commonidentity.Identity{ID: dialTimeoutFlowID, CustomerID: dialTimeoutCustomerID}}

	mockReq.EXPECT().FlowV1FlowGet(ctx, dialTimeoutFlowID).Return(flow, nil)
	mockReq.EXPECT().CallV1CallsCreate(ctx, dialTimeoutCustomerID, dialTimeoutFlowID, uuid.Nil, &source, destinations, false, false, "", nil, nil, 30500).Return([]*cmcall.Call{}, []*cmgroupcall.Groupcall{}, nil)
	if _, _, err := h.CallCreate(ctx, dialTimeoutAgent(), dialTimeoutFlowID, nil, &source, destinations, "", nil, 30500); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockReq.EXPECT().CallV1GroupcallCreate(ctx, uuid.Nil, dialTimeoutCustomerID, dialTimeoutFlowID, source, destinations, uuid.Nil, uuid.Nil, cmgroupcall.RingMethodRingAll, cmgroupcall.AnswerMethodHangupOthers, "", nil, 30500).Return(&cmgroupcall.Groupcall{}, nil)
	if _, err := h.GroupcallCreate(ctx, dialTimeoutAgent(), source, destinations, dialTimeoutFlowID, nil, cmgroupcall.RingMethodRingAll, cmgroupcall.AnswerMethodHangupOthers, 30500); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}
