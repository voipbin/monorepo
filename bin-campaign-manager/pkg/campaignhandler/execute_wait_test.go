package campaignhandler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	omoutdial "monorepo/bin-outdial-manager/models/outdial"
	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/models/outplan"
)

// A campaign with the stop end handle and no available target waits while a
// call is ongoing, and ends only when nothing is left.
func Test_Execute_noAvailableTarget(t *testing.T) {
	id := uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001")
	outplanID := uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000002")
	outdialID := uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000003")
	now := "2026-01-01 00:00:00.000000"

	plan := &outplan.Outplan{MaxTryCount0: 3}
	none := []omoutdialtarget.OutdialTarget{}
	one := []omoutdialtarget.OutdialTarget{{ID: uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000004")}}
	ongoing := []*campaigncall.Campaigncall{{}}

	lookup := func(ctx context.Context, m *executeMocks, res []omoutdialtarget.OutdialTarget, err error) *gomock.Call {
		return m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, outdialID, 3, 0, 0, 0, 0, 1).Return(res, err)
	}
	list := func(ctx context.Context, m *executeMocks, res []*campaigncall.Campaigncall, err error) *gomock.Call {
		m.util.EXPECT().TimeGetCurTime().Return(now)
		return m.campaigncall.EXPECT().ListOngoingByCampaignID(ctx, id, now, uint64(1)).Return(res, err)
	}

	expectEnd := func(ctx context.Context, m *executeMocks) {
		ended := &campaign.Campaign{Identity: commonidentity.Identity{ID: id}, Status: campaign.StatusStop, Execute: campaign.ExecuteStop}
		m.req.EXPECT().OutdialV1OutdialGet(ctx, outdialID).Return(&omoutdial.Outdial{}, nil)
		m.db.EXPECT().CampaignUpdateEnd(ctx, id, outdialID).Return(true, nil)
		m.db.EXPECT().CampaignGetFromDB(ctx, id).Return(ended, nil)
		m.notify.EXPECT().PublishWebhookEvent(ctx, ended.CustomerID, campaign.EventTypeCampaignStatusStop, ended)
	}

	tests := []struct {
		name         string
		campaignType campaign.Type
		setup        func(ctx context.Context, m *executeMocks)
	}{
		{
			name: "waits while a call is ongoing",
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil)
				list(ctx, m, ongoing, nil)
				m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, 5000).Return(nil)
			},
		},
		{
			name: "an unknown ongoing state is not none",
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil)
				list(ctx, m, nil, errors.New("db error"))
				m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, 5000).Return(nil)
			},
		},
		{
			name: "looks up once more after the ongoing check and continues",
			setup: func(ctx context.Context, m *executeMocks) {
				first := lookup(ctx, m, none, nil)
				listed := list(ctx, m, nil, nil).After(first)
				lookup(ctx, m, one, nil).After(listed)
				m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, 500).Return(nil)
			},
		},
		{
			name: "ends when nothing is left",
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil).Times(2)
				list(ctx, m, nil, nil)
				expectEnd(ctx, m)
			},
		},
		{
			name: "stops without ending when the contact list is deleted",
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil).Times(2)
				list(ctx, m, nil, nil)
				deleted := time.Now()
				m.req.EXPECT().OutdialV1OutdialGet(ctx, outdialID).Return(&omoutdial.Outdial{TMDelete: &deleted}, nil)
				expectStopAbort(ctx, m, id)
			},
		},
		{
			name: "stops when the second lookup fails",
			setup: func(ctx context.Context, m *executeMocks) {
				first := lookup(ctx, m, none, nil)
				list(ctx, m, nil, nil)
				lookup(ctx, m, nil, errors.New("rpc error")).After(first)
				expectStopAbort(ctx, m, id)
			},
		},
		{
			name: "stops when the next execution cannot be scheduled",
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil)
				list(ctx, m, ongoing, nil)
				m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, 5000).Return(errors.New("publish error"))
				expectStopAbort(ctx, m, id)
			},
		},
		{
			name:         "a flow campaign waits while a call is ongoing",
			campaignType: campaign.TypeFlow,
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil)
				list(ctx, m, ongoing, nil)
				m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, 5000).Return(nil)
			},
		},
		{
			name:         "a flow campaign ends when nothing is left",
			campaignType: campaign.TypeFlow,
			setup: func(ctx context.Context, m *executeMocks) {
				lookup(ctx, m, none, nil).Times(2)
				list(ctx, m, nil, nil)
				expectEnd(ctx, m)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m := newExecuteTestHandler(mc)
			ctx := context.Background()

			c := &campaign.Campaign{
				Identity:  commonidentity.Identity{ID: id},
				OutplanID: outplanID,
				OutdialID: outdialID,
				Status:    campaign.StatusRun,
				Type:      campaign.TypeCall,
				EndHandle: campaign.EndHandleStop,
			}
			if tt.campaignType != "" {
				c.Type = tt.campaignType
			}
			m.db.EXPECT().CampaignGetFromDB(ctx, id).Return(c, nil)
			m.outplan.EXPECT().Get(ctx, outplanID).Return(plan, nil)
			tt.setup(ctx, m)

			h.Execute(ctx, id)
		})
	}
}

// An execution that cannot dial because of the campaign type stops.
func Test_Execute_unsupportedType(t *testing.T) {
	id := uuid.FromStringOrNil("c3000000-0000-4000-8000-000000000001")

	mc := gomock.NewController(t)
	defer mc.Finish()

	h, m := newExecuteTestHandler(mc)
	ctx := context.Background()

	c := &campaign.Campaign{Identity: commonidentity.Identity{ID: id}, Status: campaign.StatusRun}
	target := omoutdialtarget.OutdialTarget{Destination0: &commonaddress.Address{Type: commonaddress.TypeTel, Target: "number-a"}}

	m.db.EXPECT().CampaignGetFromDB(ctx, id).Return(c, nil)
	m.outplan.EXPECT().Get(ctx, gomock.Any()).Return(&outplan.Outplan{MaxTryCount0: 1}, nil)
	m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, gomock.Any(), 1, 0, 0, 0, 0, 1).Return([]omoutdialtarget.OutdialTarget{target}, nil)
	expectStopAbort(ctx, m, id)

	h.Execute(ctx, id)
}

// A call campaign whose outplan has no source stops before it creates a
// campaigncall or requests a call.
func Test_Execute_noSource(t *testing.T) {
	id := uuid.FromStringOrNil("c4000000-0000-4000-8000-000000000001")

	mc := gomock.NewController(t)
	defer mc.Finish()

	h, m := newExecuteTestHandler(mc)
	ctx := context.Background()

	c := &campaign.Campaign{Identity: commonidentity.Identity{ID: id}, Status: campaign.StatusRun, Type: campaign.TypeCall}
	target := omoutdialtarget.OutdialTarget{Destination0: &commonaddress.Address{Type: commonaddress.TypeTel, Target: "number-a"}}

	m.db.EXPECT().CampaignGetFromDB(ctx, id).Return(c, nil)
	m.outplan.EXPECT().Get(ctx, gomock.Any()).Return(&outplan.Outplan{MaxTryCount0: 1}, nil)
	m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, gomock.Any(), 1, 0, 0, 0, 0, 1).Return([]omoutdialtarget.OutdialTarget{target}, nil)
	expectStopAbort(ctx, m, id)

	h.Execute(ctx, id)
}

// retryScenario runs the execution against one contact with a single number.
// The mocks keep the state the outdial and campaigncall services would keep.
type retryScenario struct {
	campaign campaign.Campaign
	target   omoutdialtarget.OutdialTarget
	ongoing  bool
	stopped  bool
	released bool
	dials    []int // try count of each call
}

func newRetryScenario(t *testing.T, ctx context.Context) (*campaignHandler, *retryScenario) {
	id := uuid.FromStringOrNil("c2000000-0000-4000-8000-000000000001")
	s := &retryScenario{
		campaign: campaign.Campaign{
			Identity:  commonidentity.Identity{ID: id},
			Status:    campaign.StatusRun,
			Type:      campaign.TypeCall,
			EndHandle: campaign.EndHandleStop,
		},
		target: omoutdialtarget.OutdialTarget{
			ID:           uuid.FromStringOrNil("c2000000-0000-4000-8000-000000000002"),
			Status:       omoutdialtarget.StatusIdle,
			Destination0: &commonaddress.Address{Type: commonaddress.TypeTel, Target: "number-a"},
			Destination1: &commonaddress.Address{Type: commonaddress.TypeTel},
			Destination2: &commonaddress.Address{},
		},
	}
	// an empty source address is passed to the call request as it is
	plan := &outplan.Outplan{Source: &commonaddress.Address{}, MaxTryCount0: 3, MaxTryCount1: 3, MaxTryCount2: 3}

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)
	h, m := newExecuteTestHandler(mc)

	m.db.EXPECT().CampaignGetFromDB(ctx, id).DoAndReturn(func(context.Context, uuid.UUID) (*campaign.Campaign, error) {
		if s.released {
			return nil, errors.New("end of the stop chain for this test")
		}
		c := s.campaign
		return &c, nil
	}).AnyTimes()
	m.db.EXPECT().CampaignUpdateExecute(ctx, id, campaign.ExecuteStop).DoAndReturn(func(context.Context, uuid.UUID, campaign.Execute) error {
		s.stopped = true
		return errors.New("end of the stop chain for this test")
	}).AnyTimes()
	// a campaign that is not to run leaves the loop
	m.db.EXPECT().CampaignUpdateExecuteStopIfNotRun(ctx, id).DoAndReturn(func(context.Context, uuid.UUID) (bool, error) {
		s.stopped = true
		s.released = true
		return true, nil
	}).AnyTimes()
	m.outplan.EXPECT().Get(ctx, gomock.Any()).Return(plan, nil).AnyTimes()
	m.util.EXPECT().UUIDCreate().Return(uuid.Nil).AnyTimes()
	m.util.EXPECT().TimeGetCurTime().Return("2026-01-01 00:00:00.000000").AnyTimes()

	m.req.EXPECT().OutdialV1OutdialtargetGetsAvailable(ctx, gomock.Any(), 3, 3, 3, 0, 0, 1).DoAndReturn(
		func(context.Context, uuid.UUID, int, int, int, int, int, int) ([]omoutdialtarget.OutdialTarget, error) {
			if s.target.Status != omoutdialtarget.StatusIdle || s.target.TryCount0 >= 3 {
				return nil, nil
			}
			return []omoutdialtarget.OutdialTarget{s.target}, nil
		}).AnyTimes()
	m.campaigncall.EXPECT().ListOngoingByCampaignID(ctx, id, gomock.Any(), uint64(1)).DoAndReturn(
		func(context.Context, uuid.UUID, string, uint64) ([]*campaigncall.Campaigncall, error) {
			if s.ongoing {
				return []*campaigncall.Campaigncall{{}}, nil
			}
			return nil, nil
		}).AnyTimes()
	m.campaigncall.EXPECT().Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), s.target.ID, gomock.Any(), gomock.Any(), gomock.Any(),
		campaigncall.ReferenceTypeCall, gomock.Any(), gomock.Any(), s.target.Destination0, 0, gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _, _, _, _, _, _, _ uuid.UUID, _ campaigncall.ReferenceType, _ uuid.UUID, _, _ *commonaddress.Address, _, tryCount int) (*campaigncall.Campaigncall, error) {
			s.dials = append(s.dials, tryCount)
			s.target.TryCount0 = tryCount
			s.target.Status = omoutdialtarget.StatusProgressing
			s.ongoing = true
			return &campaigncall.Campaigncall{}, nil
		}).AnyTimes()
	m.req.EXPECT().CallV1CallCreateWithID(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), 0).Return(&cmcall.Call{}, nil).AnyTimes()
	m.req.EXPECT().CampaignV1CampaignExecute(ctx, id, gomock.Any()).Return(nil).AnyTimes()

	return h, s
}

// callFailed ends the ongoing call as campaigncallHandler.Done does.
func (s *retryScenario) callFailed() {
	s.target.Status = omoutdialtarget.StatusIdle
	s.ongoing = false
}

func Test_Execute_scenario_retryUntilUsedUp(t *testing.T) {
	ctx := context.Background()
	h, s := newRetryScenario(t, ctx)

	for try := 1; try <= 3; try++ {
		h.Execute(ctx, s.campaign.ID) // dials
		h.Execute(ctx, s.campaign.ID) // during the call: waits
		if s.stopped || len(s.dials) != try {
			t.Fatalf("try %d: expected a waiting campaign. stopped: %v, dials: %v", try, s.stopped, s.dials)
		}
		s.callFailed()
	}

	h.Execute(ctx, s.campaign.ID)
	if !s.stopped {
		t.Errorf("expected the campaign to stop after the last try")
	}
	if !reflect.DeepEqual(s.dials, []int{1, 2, 3}) {
		t.Errorf("wrong calls. got: %v", s.dials)
	}
}

func Test_Execute_scenario_userStopDuringCall(t *testing.T) {
	ctx := context.Background()
	h, s := newRetryScenario(t, ctx)

	h.Execute(ctx, s.campaign.ID)
	s.campaign.Status = campaign.StatusStopping
	s.callFailed()
	h.Execute(ctx, s.campaign.ID)

	if !s.stopped || len(s.dials) != 1 {
		t.Errorf("expected a stop without a retry. stopped: %v, dials: %v", s.stopped, s.dials)
	}
}

// Slots without a number are skipped; the order and the per slot limits stay.
func Test_getTargetDestination_blankSlots(t *testing.T) {
	number := func(s string) *commonaddress.Address {
		return &commonaddress.Address{Type: commonaddress.TypeTel, Target: s}
	}
	blank := &commonaddress.Address{}
	typeOnly := &commonaddress.Address{Type: commonaddress.TypeTel}
	plan := &outplan.Outplan{MaxTryCount0: 2, MaxTryCount1: 2, MaxTryCount2: 2, MaxTryCount3: 2, MaxTryCount4: 2}

	tests := []struct {
		name         string
		destinations [5]*commonaddress.Address
		expect       []int // slot of each selection until none is left
	}{
		{"one number", [5]*commonaddress.Address{number("a"), blank, typeOnly, nil, blank}, []int{0, 0}},
		{"two numbers", [5]*commonaddress.Address{number("a"), number("b")}, []int{0, 0, 1, 1}},
		{"five numbers", [5]*commonaddress.Address{number("a"), number("b"), number("c"), number("d"), number("e")}, []int{0, 0, 1, 1, 2, 2, 3, 3, 4, 4}},
		{"empty first and middle slots", [5]*commonaddress.Address{typeOnly, number("b"), blank, number("d")}, []int{1, 1, 3, 3}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &campaignHandler{}
			d := tt.destinations
			target := &omoutdialtarget.OutdialTarget{Destination0: d[0], Destination1: d[1], Destination2: d[2], Destination3: d[3], Destination4: d[4]}
			tries := []*int{&target.TryCount0, &target.TryCount1, &target.TryCount2, &target.TryCount3, &target.TryCount4}

			selected := []int{}
			for range 11 {
				destination, index, tryCount := h.getTargetDestination(context.Background(), target, plan)
				if destination == nil {
					break
				}
				if destination != d[index] {
					t.Fatalf("wrong destination of slot %d: %v", index, destination)
				}
				selected = append(selected, index)
				*tries[index] = tryCount
			}

			if !reflect.DeepEqual(selected, tt.expect) {
				t.Errorf("wrong order. expect: %v, got: %v", tt.expect, selected)
			}
		})
	}
}
