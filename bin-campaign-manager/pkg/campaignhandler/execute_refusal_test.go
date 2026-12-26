package campaignhandler

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/models/outplan"
)

func callManagerError(reason string) error {
	return cerrors.PermissionDenied(commonoutline.ServiceNameCallManager, reason, "refused")
}

// Contact A is refused on every attempt. The campaign goes on with contact B, A is
// retried until its tries are used up, and then the campaign ends.
func Test_Execute_refusedContact_continues(t *testing.T) {
	tel := func(s string) *commonaddress.Address {
		return &commonaddress.Address{Type: commonaddress.TypeTel, Target: s}
	}

	tests := []struct {
		name        string
		destination *commonaddress.Address
		callError   error // returned by call-manager for contact A
		wantCalls   []string
	}{
		{
			name:        "destination not whitelisted",
			destination: tel("number-a"),
			callError:   callManagerError(cmcall.ReasonDestinationNotWhitelisted),
			wantCalls:   []string{"number-a", "number-b", "number-a"},
		},
		{
			name:        "a sip address is sent to call-manager",
			destination: &commonaddress.Address{Type: commonaddress.TypeSIP, Target: "sip-a"},
			callError:   callManagerError(cmcall.ReasonDestinationNotWhitelisted),
			wantCalls:   []string{"sip-a", "number-b", "sip-a"},
		},
		{
			name:        "no route available, wrapped",
			destination: tel("number-a"),
			callError:   fmt.Errorf("wrapped: %w", callManagerError(cmcall.ReasonNoRouteAvailable)),
			wantCalls:   []string{"number-a", "number-b", "number-a"},
		},
		{
			name:        "address type that can not be called is not sent to call-manager",
			destination: &commonaddress.Address{Type: commonaddress.TypeEmail, Target: "address-a"},
			wantCalls:   []string{"number-b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := uuid.FromStringOrNil("d1000000-0000-4000-8000-000000000001")
			c := campaign.Campaign{
				Identity:  commonidentity.Identity{ID: id},
				Status:    campaign.StatusRun,
				Type:      campaign.TypeCall,
				EndHandle: campaign.EndHandleStop,
			}
			targets := []*omoutdialtarget.OutdialTarget{
				{ID: uuid.FromStringOrNil("d1000000-0000-4000-8000-00000000000a"), Status: omoutdialtarget.StatusIdle, Destination0: tt.destination},
				{ID: uuid.FromStringOrNil("d1000000-0000-4000-8000-00000000000b"), Status: omoutdialtarget.StatusIdle, Destination0: tel("number-b")},
			}
			plan := &outplan.Outplan{Source: &commonaddress.Address{}, MaxTryCount0: 2}

			mc := gomock.NewController(t)
			h, m := newExecuteTestHandler(mc)
			ctx := context.Background()

			created := map[uuid.UUID]*omoutdialtarget.OutdialTarget{}
			calls := []string{}
			fails := 0
			scheduled, stopped := 0, false

			m.db.EXPECT().CampaignGetFromDB(ctx, id).DoAndReturn(func(context.Context, uuid.UUID) (*campaign.Campaign, error) {
				res := c
				return &res, nil
			}).AnyTimes()
			m.db.EXPECT().CampaignUpdateExecute(ctx, id, campaign.ExecuteStop).DoAndReturn(func(context.Context, uuid.UUID, campaign.Execute) error {
				stopped = true
				return errors.New("end of the stop chain for this test")
			}).AnyTimes()
			m.outplan.EXPECT().Get(ctx, gomock.Any()).Return(plan, nil).AnyTimes()
			m.util.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return uuid.Must(uuid.NewV4()) }).AnyTimes()
			m.util.EXPECT().TimeGetCurTime().Return("2026-01-01 00:00:00.000000").AnyTimes()
			m.campaigncall.EXPECT().ListOngoingByCampaignID(ctx, id, gomock.Any(), uint64(1)).Return(nil, nil).AnyTimes()

			// the outdial returns the least recently tried target first
			m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, gomock.Any(), 2, 0, 0, 0, 0, 1).DoAndReturn(
				func(context.Context, uuid.UUID, int, int, int, int, int, int) ([]omoutdialtarget.OutdialTarget, error) {
					for i, target := range targets {
						if target.Status != omoutdialtarget.StatusIdle || target.TryCount0 >= 2 {
							continue
						}
						targets = append(append(targets[:i:i], targets[i+1:]...), target)
						return []omoutdialtarget.OutdialTarget{*target}, nil
					}
					return nil, nil
				}).AnyTimes()
			m.campaigncall.EXPECT().Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				campaigncall.ReferenceTypeCall, gomock.Any(), gomock.Any(), gomock.Any(), 0, gomock.Any()).DoAndReturn(
				func(_ context.Context, _, _, _, _, targetID, _, _, _ uuid.UUID, _ campaigncall.ReferenceType, _ uuid.UUID, _, _ *commonaddress.Address, _, tryCount int) (*campaigncall.Campaigncall, error) {
					cc := &campaigncall.Campaigncall{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}}
					for _, target := range targets {
						if target.ID == targetID {
							target.TryCount0 = tryCount
							target.Status = omoutdialtarget.StatusProgressing
							created[cc.ID] = target
						}
					}
					return cc, nil
				}).AnyTimes()
			m.campaigncall.EXPECT().Done(ctx, gomock.Any(), campaigncall.ResultFail).DoAndReturn(
				func(_ context.Context, ccID uuid.UUID, _ campaigncall.Result) (*campaigncall.Campaigncall, error) {
					created[ccID].Status = omoutdialtarget.StatusIdle
					fails++
					return nil, nil
				}).AnyTimes()
			m.req.EXPECT().CallV1CallCreateWithID(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _, _, _, _, _ uuid.UUID, _, destination *commonaddress.Address, _ uuid.UUID, _, _ bool, _ string, _ map[string]any, _ map[string]string, _ int) (*cmcall.Call, error) {
					calls = append(calls, destination.Target)
					if destination.Target == "number-b" {
						// B answers and hangs up
						targets[len(targets)-1].Status = omoutdialtarget.StatusDone
						for _, target := range targets {
							if target.Destination0.Target == "number-b" {
								target.Status = omoutdialtarget.StatusDone
							}
						}
						return &cmcall.Call{}, nil
					}
					return nil, tt.callError
				}).AnyTimes()
			m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, gomock.Any()).DoAndReturn(func(context.Context, uuid.UUID, int) error {
				scheduled++
				return nil
			}).AnyTimes()

			// run the self scheduling chain until nothing schedules it again
			for runs := 0; runs < 10 && !stopped; runs++ {
				before := scheduled
				h.Execute(ctx, id)
				if scheduled == before {
					break
				}
			}

			if !stopped {
				t.Errorf("expected the campaign to end")
			}
			if !reflect.DeepEqual(calls, tt.wantCalls) {
				t.Errorf("wrong calls. expect: %v, got: %v", tt.wantCalls, calls)
			}
			if fails != 2 {
				t.Errorf("expected both attempts of contact A to fail, got: %d", fails)
			}
		})
	}
}

// Every other error stops the execution without scheduling the next one.
func Test_Execute_otherDialError_stops(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"insufficient balance", callManagerError(cmcall.ReasonInsufficientBalance)},
		{"identity verification", callManagerError(cmcall.ReasonIdentityVerificationRequired)},
		{"customer not active", callManagerError(cmcall.ReasonCustomerNotActive)},
		{"billing unavailable", callManagerError(cmcall.ReasonBillingUnavailable)},
		{"outbound config unavailable", callManagerError(cmcall.ReasonOutboundConfigUnavailable)},
		{"source not owned", callManagerError(cmcall.ReasonSourceNotOwned)},
		{"source required", callManagerError(cmcall.ReasonSourceRequired)},
		{"default source invalid", callManagerError(cmcall.ReasonDefaultSourceInvalid)},
		{"source lookup failed", callManagerError(cmcall.ReasonSourceLookupFailed)},
		{"timeout", context.DeadlineExceeded},
		{"untyped error", errors.New("the destination type must be sip or tel")},
		{"same reason from another service", cerrors.PermissionDenied(commonoutline.ServiceNameFlowManager, cmcall.ReasonDestinationNotWhitelisted, "refused")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := uuid.FromStringOrNil("d2000000-0000-4000-8000-000000000001")
			c := &campaign.Campaign{Identity: commonidentity.Identity{ID: id}, Status: campaign.StatusRun, Type: campaign.TypeCall}
			target := omoutdialtarget.OutdialTarget{Destination0: &commonaddress.Address{Type: commonaddress.TypeTel, Target: "number-a"}}
			cc := &campaigncall.Campaigncall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("d2000000-0000-4000-8000-000000000002")}}

			mc := gomock.NewController(t)
			h, m := newExecuteTestHandler(mc)
			ctx := context.Background()

			m.db.EXPECT().CampaignGetFromDB(ctx, id).Return(c, nil)
			m.outplan.EXPECT().Get(ctx, gomock.Any()).Return(&outplan.Outplan{Source: &commonaddress.Address{}, MaxTryCount0: 2}, nil)
			m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, gomock.Any(), 2, 0, 0, 0, 0, 1).Return([]omoutdialtarget.OutdialTarget{target}, nil)
			m.util.EXPECT().UUIDCreate().Return(uuid.Nil).Times(2)
			m.campaigncall.EXPECT().Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(cc, nil)
			m.req.EXPECT().CallV1CallCreateWithID(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, tt.err)
			m.campaigncall.EXPECT().Done(ctx, cc.ID, campaigncall.ResultFail).Return(nil, nil)
			// no CampaignV1CampaignExecute is expected
			expectStopAbort(ctx, m, id)

			h.Execute(ctx, id)
		})
	}
}
