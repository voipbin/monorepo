package campaignhandler

import (
	"context"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/models/outplan"
)

// Test_Execute_call_type_dialTimeout: the outplan dial timeout is applied, and a stored out of range
// value falls back to the default without stopping the campaign.
func Test_Execute_call_type_dialTimeout(t *testing.T) {
	id := uuid.FromStringOrNil("b1000000-0000-4000-8000-000000000001")
	customerID := uuid.FromStringOrNil("b1000000-0000-4000-8000-000000000002")
	outplanID := uuid.FromStringOrNil("b1000000-0000-4000-8000-000000000003")
	outdialID := uuid.FromStringOrNil("b1000000-0000-4000-8000-000000000004")
	flowID := uuid.FromStringOrNil("b1000000-0000-4000-8000-000000000006")
	targetID := uuid.FromStringOrNil("b1000000-0000-4000-8000-000000000007")
	callID := uuid.FromStringOrNil("b1000000-0000-4000-8000-0000000000a1")
	activeflowID := uuid.FromStringOrNil("b1000000-0000-4000-8000-0000000000a2")
	ccID := uuid.FromStringOrNil("b1000000-0000-4000-8000-0000000000a3")

	c := &campaign.Campaign{
		Identity:  commonidentity.Identity{ID: id, CustomerID: customerID},
		OutplanID: outplanID,
		OutdialID: outdialID,
		FlowID:    flowID,
		Status:    campaign.StatusRun,
		Type:      campaign.TypeCall,
	}
	plan := &outplan.Outplan{
		Identity:     commonidentity.Identity{ID: outplanID},
		Source:       &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"},
		MaxTryCount1: 3,
	}
	dest := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000003"}
	// the first destination is exhausted, the second one is used as the 2nd try.
	target := omoutdialtarget.OutdialTarget{
		ID:           targetID,
		Destination0: &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000009"},
		TryCount0:    0,
		Destination1: dest,
		TryCount1:    1,
	}
	cc := &campaigncall.Campaigncall{Identity: commonidentity.Identity{ID: ccID, CustomerID: customerID}}

	tests := []struct {
		stored int
		want   int
	}{
		{0, 0},
		{30000, 30000},
		{5000, 5000},
		{120000, 120000},
		{30, 0},
		{1, 0},
		{120001, 0},
		{-1, 0},
	}

	for _, tt := range tests {
		mc := gomock.NewController(t)
		h, m := newExecuteTestHandler(mc)
		ctx := context.Background()

		p := *plan
		p.DialTimeout = tt.stored

		m.db.EXPECT().CampaignGetFromDB(ctx, id).Return(c, nil)
		m.outplan.EXPECT().Get(ctx, outplanID).Return(&p, nil)
		m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, outdialID, 0, 3, 0, 0, 0, 1).Return([]omoutdialtarget.OutdialTarget{target}, nil)
		gomock.InOrder(
			m.util.EXPECT().UUIDCreate().Return(callID),
			m.util.EXPECT().UUIDCreate().Return(activeflowID),
		)
		m.campaigncall.EXPECT().Create(ctx, customerID, id, outplanID, outdialID, targetID, uuid.Nil,
			activeflowID, flowID, campaigncall.ReferenceTypeCall, callID, p.Source, dest, 1, 2).Return(cc, nil)
		m.req.EXPECT().CallV1CallCreateWithID(ctx, callID, customerID, flowID, activeflowID, uuid.Nil, p.Source, dest,
			uuid.Nil, false, false, "", nil, nil, tt.want).Return(&cmcall.Call{Identity: commonidentity.Identity{ID: callID}}, nil)
		m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, 500).Return(nil)

		h.Execute(ctx, id)
		mc.Finish()
	}
}
