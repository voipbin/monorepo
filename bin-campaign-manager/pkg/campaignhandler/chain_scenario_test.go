package campaignhandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	fmflow "monorepo/bin-flow-manager/models/flow"
	omoutdial "monorepo/bin-outdial-manager/models/outdial"
	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	"go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/models/outplan"
	"monorepo/bin-campaign-manager/pkg/cachehandler"
	"monorepo/bin-campaign-manager/pkg/campaigncallhandler"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
	"monorepo/bin-campaign-manager/pkg/outplanhandler"
)

// chainEnv runs the real handlers over a real database, so that the conditional writes are executed.
// Only the other services are mocked.
type chainEnv struct {
	t   *testing.T
	ctx context.Context
	db  dbhandler.DBHandler
	h   CampaignHandler
	req *requesthandler.MockRequestHandler

	customerID uuid.UUID
	outplanID  uuid.UUID

	mu       sync.Mutex
	executes []uuid.UUID
	events   map[string]int

	outdials map[uuid.UUID]*omoutdial.Outdial

	// cache keeps what was written, unless cacheFrozen makes it stale
	cache       map[uuid.UUID]campaign.Campaign
	cacheFrozen bool

	// hooks of the database and of the other services
	fail         map[string]error
	onDB         map[string]func()
	onOutdialGet func(id uuid.UUID) error
	onTargets    func(id uuid.UUID) error
	onExecute    func(id uuid.UUID) error

	// contacts left to dial per contact list
	targets map[uuid.UUID][]omoutdialtarget.OutdialTarget
}

func newChainEnv(t *testing.T) *chainEnv {
	t.Helper()

	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	files, err := filepath.Glob("../../scripts/database_scripts/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("could not find the schema. err: %v", err)
	}
	for _, f := range files {
		contents, errRead := os.ReadFile(f)
		if errRead != nil {
			t.Fatalf("could not read the schema. err: %v", errRead)
		}
		if _, errExec := sqlDB.Exec(string(contents)); errExec != nil {
			t.Fatalf("could not load the schema. err: %v", errExec)
		}
	}

	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	e := &chainEnv{
		t:          t,
		ctx:        context.Background(),
		customerID: uuid.Must(uuid.NewV4()),
		outplanID:  uuid.Must(uuid.NewV4()),
		events:     map[string]int{},
		outdials:   map[uuid.UUID]*omoutdial.Outdial{},
		cache:      map[uuid.UUID]campaign.Campaign{},
		fail:       map[string]error{},
		onDB:       map[string]func(){},
		targets:    map[uuid.UUID][]omoutdialtarget.OutdialTarget{},
	}
	cache.EXPECT().CampaignGet(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID) (*campaign.Campaign, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			c, ok := e.cache[id]
			if !ok {
				return nil, errors.New("miss")
			}
			return &c, nil
		}).AnyTimes()
	cache.EXPECT().CampaignSet(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, c *campaign.Campaign) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.cacheFrozen {
				return errors.New("cache down")
			}
			e.cache[c.ID] = *c
			return nil
		}).AnyTimes()
	cache.EXPECT().CampaigncallGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("miss")).AnyTimes()
	cache.EXPECT().CampaigncallSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	cache.EXPECT().OutplanGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("miss")).AnyTimes()
	cache.EXPECT().OutplanSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	req := requesthandler.NewMockRequestHandler(mc)
	notify := notifyhandler.NewMockNotifyHandler(mc)
	db := &faultDB{DBHandler: dbhandler.NewHandler(sqlDB, cache), e: e}
	e.db = db

	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Do(
		func(_ context.Context, _ uuid.UUID, eventType string, data any) {
			c, ok := data.(*campaign.Campaign)
			if !ok {
				return
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			e.events[eventType+"/"+c.ID.String()]++
		}).AnyTimes()

	req.EXPECT().OutdialV1OutdialtargetGetsAvailable(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID, _, _, _, _, _, _ int) ([]omoutdialtarget.OutdialTarget, error) {
			if e.onTargets != nil {
				if err := e.onTargets(id); err != nil {
					return nil, err
				}
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			return append([]omoutdialtarget.OutdialTarget{}, e.targets[id]...), nil
		}).AnyTimes()
	req.EXPECT().OutdialV1OutdialGet(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID) (*omoutdial.Outdial, error) {
			if e.onOutdialGet != nil {
				if err := e.onOutdialGet(id); err != nil {
					return nil, err
				}
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			od, ok := e.outdials[id]
			if !ok {
				return nil, errors.New("not found")
			}
			return od, nil
		}).AnyTimes()
	req.EXPECT().CampaignV1CampaignExecute(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID, _ int) error {
			if e.onExecute != nil {
				if err := e.onExecute(id); err != nil {
					return err
				}
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			e.executes = append(e.executes, id)
			return nil
		}).AnyTimes()

	outplans := outplanhandler.NewOutplanHandler(db, req, notify)
	campaigncalls := campaigncallhandler.NewCampaigncallHandler(db, req, notify)
	e.h = NewCampaignHandler(db, req, notify, campaigncalls, outplans)
	e.req = req

	if errCreate := db.OutplanCreate(e.ctx, &outplan.Outplan{
		Identity:     commonidentity.Identity{ID: e.outplanID, CustomerID: e.customerID},
		Source:       &commonaddress.Address{Type: commonaddress.TypeSIP, Target: "source@test.invalid"},
		MaxTryCount0: 1,
	}); errCreate != nil {
		t.Fatalf("could not create the outplan. err: %v", errCreate)
	}

	return e
}

// campaign creates a campaign with its own contacts. It is stopped unless mod says otherwise.
func (e *chainEnv) campaign(mod func(c *campaign.Campaign)) uuid.UUID {
	e.t.Helper()

	c := &campaign.Campaign{
		Identity:  commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: e.customerID},
		Type:      campaign.TypeCall,
		Status:    campaign.StatusStop,
		Execute:   campaign.ExecuteStop,
		EndHandle: campaign.EndHandleStop,
		OutplanID: e.outplanID,
		OutdialID: uuid.Must(uuid.NewV4()),
	}
	if mod != nil {
		mod(c)
	}
	if c.OutdialID != uuid.Nil {
		e.mu.Lock()
		e.outdials[c.OutdialID] = &omoutdial.Outdial{
			Identity:   commonidentity.Identity{ID: c.OutdialID, CustomerID: c.CustomerID},
			CampaignID: c.ID,
		}
		e.mu.Unlock()
	}
	if err := e.db.CampaignCreate(e.ctx, c); err != nil {
		e.t.Fatalf("could not create the campaign. err: %v", err)
	}

	return c.ID
}

// running creates a campaign that is running and points to next.
func (e *chainEnv) running(next uuid.UUID, mod func(c *campaign.Campaign)) uuid.UUID {
	return e.campaign(func(c *campaign.Campaign) {
		c.Status = campaign.StatusRun
		c.Execute = campaign.ExecuteRun
		c.NextCampaignID = next
		if mod != nil {
			mod(c)
		}
	})
}

func (e *chainEnv) get(id uuid.UUID) *campaign.Campaign {
	e.t.Helper()

	c, err := e.db.CampaignGet(e.ctx, id)
	if err != nil {
		e.t.Fatalf("could not get the campaign. err: %v", err)
	}
	return c
}

func (e *chainEnv) assertState(id uuid.UUID, status campaign.Status, execute campaign.Execute) {
	e.t.Helper()

	c, err := e.db.CampaignGetFromDB(e.ctx, id)
	if err != nil {
		e.t.Fatalf("could not get the campaign. err: %v", err)
	}
	if c.Status != status || c.Execute != execute {
		e.t.Errorf("wrong state. expect: %s/%s, got: %s/%s", status, execute, c.Status, c.Execute)
	}
}

func (e *chainEnv) executeCount(id uuid.UUID) int {
	e.mu.Lock()
	defer e.mu.Unlock()

	res := 0
	for _, v := range e.executes {
		if v == id {
			res++
		}
	}
	return res
}

func (e *chainEnv) eventCount(eventType string, id uuid.UUID) int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.events[eventType+"/"+id.String()]
}

// faultDB runs the real queries. A test can make one of them fail, or act right before it.
type faultDB struct {
	dbhandler.DBHandler
	e *chainEnv
}

func (d *faultDB) before(name string) error {
	d.e.mu.Lock()
	hook := d.e.onDB[name]
	err := d.e.fail[name]
	d.e.mu.Unlock()

	if hook != nil {
		d.e.mu.Lock()
		delete(d.e.onDB, name)
		d.e.mu.Unlock()
		hook()
	}
	return err
}

func (d *faultDB) CampaignGetFromDB(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	if err := d.before("get"); err != nil {
		return nil, err
	}
	return d.DBHandler.CampaignGetFromDB(ctx, id)
}

func (d *faultDB) CampaignUpdateEnd(ctx context.Context, id uuid.UUID, outdialID uuid.UUID) (bool, error) {
	if err := d.before("end"); err != nil {
		return false, err
	}
	return d.DBHandler.CampaignUpdateEnd(ctx, id, outdialID)
}

func (d *faultDB) CampaignUpdateStart(ctx context.Context, id uuid.UUID, from []campaign.Status) (bool, error) {
	if err := d.before("start"); err != nil {
		return false, err
	}
	return d.DBHandler.CampaignUpdateStart(ctx, id, from)
}

func (d *faultDB) CampaignUpdateResume(ctx context.Context, id uuid.UUID) (bool, error) {
	if err := d.before("resume"); err != nil {
		return false, err
	}
	return d.DBHandler.CampaignUpdateResume(ctx, id)
}

func (d *faultDB) CampaignUpdateExecuteStopIfNotRun(ctx context.Context, id uuid.UUID) (bool, error) {
	if err := d.before("leave"); err != nil {
		return false, err
	}
	return d.DBHandler.CampaignUpdateExecuteStopIfNotRun(ctx, id)
}

func (d *faultDB) CampaignUpdateStatusStop(ctx context.Context, id uuid.UUID, from []campaign.Status) (bool, error) {
	if err := d.before("stop"); err != nil {
		return false, err
	}
	return d.DBHandler.CampaignUpdateStatusStop(ctx, id, from)
}

func (d *faultDB) CampaignDelete(ctx context.Context, id uuid.UUID) (bool, error) {
	if err := d.before("delete"); err != nil {
		return false, err
	}
	return d.DBHandler.CampaignDelete(ctx, id)
}

func (e *chainEnv) userSetStatus(id uuid.UUID, status campaign.Status) {
	e.t.Helper()
	if _, err := e.h.UpdateStatus(e.ctx, id, status); err != nil {
		e.t.Errorf("could not set the status. status: %s, err: %v", status, err)
	}
}

// ongoing adds a campaigncall that is still dialing.
func (e *chainEnv) ongoing(campaignID uuid.UUID) uuid.UUID {
	e.t.Helper()
	cc := &campaigncall.Campaigncall{
		Identity:   commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: e.customerID},
		CampaignID: campaignID,
		Status:     campaigncall.StatusDialing,
	}
	if err := e.db.CampaigncallCreate(e.ctx, cc); err != nil {
		e.t.Fatalf("could not create the campaigncall. err: %v", err)
	}
	return cc.ID
}

func (e *chainEnv) finishCall(id uuid.UUID) {
	e.t.Helper()
	if err := e.db.CampaigncallUpdateStatus(e.ctx, id, campaigncall.StatusDone); err != nil {
		e.t.Fatalf("could not finish the campaigncall. err: %v", err)
	}
}

func (e *chainEnv) assertStarted(id uuid.UUID, count int) {
	e.t.Helper()
	if got := e.executeCount(id); got != count {
		e.t.Errorf("wrong execute count. expect: %d, got: %d", count, got)
	}
}

func (e *chainEnv) assertEvent(eventType string, id uuid.UUID, count int) {
	e.t.Helper()
	if got := e.eventCount(eventType, id); got != count {
		e.t.Errorf("wrong webhook count. type: %s, expect: %d, got: %d", eventType, count, got)
	}
}

// A campaign that dialed all its contacts starts the next campaign once.
func Test_scenario_nextCampaignStarts(t *testing.T) {
	for _, campaignType := range []campaign.Type{campaign.TypeCall, campaign.TypeFlow} {
		t.Run(string(campaignType), func(t *testing.T) {
			e := newChainEnv(t)
			next := e.campaign(nil)
			first := e.running(next, func(c *campaign.Campaign) { c.Type = campaignType })

			e.h.Execute(e.ctx, first)
			// a repeated execute of the ended campaign starts nothing
			e.h.Execute(e.ctx, first)

			e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
			e.assertState(next, campaign.StatusRun, campaign.ExecuteRun)
			e.assertStarted(next, 1)
			e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
			e.assertEvent(campaign.EventTypeCampaignStatusRun, next, 1)
		})
	}
}

// The campaign waits while a call is ongoing, and starts the next one after it.
func Test_scenario_flowWaitsForItsLastCall(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, func(c *campaign.Campaign) { c.Type = campaign.TypeFlow })
	call := e.ongoing(first)

	e.h.Execute(e.ctx, first)
	e.assertState(first, campaign.StatusRun, campaign.ExecuteRun)
	e.assertStarted(first, 1)
	e.assertStarted(next, 0)

	e.finishCall(call)
	e.h.Execute(e.ctx, first)
	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertStarted(next, 1)
}

// Nothing is started unless the campaign ended normally and the next campaign can be started.
func Test_scenario_nextCampaignNotStarted(t *testing.T) {
	tests := []struct {
		name  string
		first func(c *campaign.Campaign)
		next  func(c *campaign.Campaign)
		setup func(e *chainEnv, first uuid.UUID, next uuid.UUID)

		expectFirst campaign.Status
	}{
		{
			name:        "the campaign has no contact list",
			first:       func(c *campaign.Campaign) { c.OutdialID = uuid.Nil },
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the contact list is deleted",
			setup: func(e *chainEnv, first uuid.UUID, _ uuid.UUID) {
				now := time.Now()
				e.outdials[e.get(first).OutdialID].TMDelete = &now
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the contact list can not be read",
			setup: func(e *chainEnv, _ uuid.UUID, _ uuid.UUID) {
				e.onOutdialGet = func(uuid.UUID) error { return errors.New("rpc error") }
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the target lookup fails",
			setup: func(e *chainEnv, _ uuid.UUID, _ uuid.UUID) {
				e.onTargets = func(uuid.UUID) error { return errors.New("rpc error") }
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the second target lookup fails",
			setup: func(e *chainEnv, _ uuid.UUID, _ uuid.UUID) {
				count := 0
				e.onTargets = func(uuid.UUID) error {
					count++
					if count == 2 {
						return errors.New("rpc error")
					}
					return nil
				}
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the end can not be written",
			setup: func(e *chainEnv, _ uuid.UUID, _ uuid.UUID) {
				e.fail["end"] = errors.New("db error")
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name:        "the end handle is continue",
			first:       func(c *campaign.Campaign) { c.EndHandle = campaign.EndHandleContinue },
			expectFirst: campaign.StatusRun,
		},
		{
			name: "the customer stopped the campaign before the execution",
			setup: func(e *chainEnv, first uuid.UUID, _ uuid.UUID) {
				e.userSetStatus(first, campaign.StatusStop)
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the customer stops the campaign during the check",
			setup: func(e *chainEnv, first uuid.UUID, _ uuid.UUID) {
				e.onOutdialGet = func(uuid.UUID) error {
					e.onOutdialGet = nil
					e.userSetStatus(first, campaign.StatusStop)
					return nil
				}
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the next campaign is deleted",
			next: func(c *campaign.Campaign) {},
			setup: func(e *chainEnv, _ uuid.UUID, next uuid.UUID) {
				if _, err := e.db.CampaignDelete(e.ctx, next); err != nil {
					e.t.Fatalf("could not delete. err: %v", err)
				}
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the next campaign is of another customer",
			// without resources, so only the customer check can keep it from starting
			next: func(c *campaign.Campaign) {
				c.CustomerID = uuid.Must(uuid.NewV4())
				c.OutplanID = uuid.Nil
				c.OutdialID = uuid.Nil
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the next campaign is stopping",
			next: func(c *campaign.Campaign) {
				c.Status = campaign.StatusStopping
				c.Execute = campaign.ExecuteStop
			},
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the next campaign still has an execution",
			next: func(c *campaign.Campaign) { c.Execute = campaign.ExecuteRun },

			expectFirst: campaign.StatusStop,
		},
		{
			name:        "the next campaign of the next campaign does not exist",
			next:        func(c *campaign.Campaign) { c.NextCampaignID = uuid.Must(uuid.NewV4()) },
			expectFirst: campaign.StatusStop,
		},
		{
			name: "the next campaign can not be read",
			setup: func(e *chainEnv, _ uuid.UUID, _ uuid.UUID) {
				// the first read after the end is the ended campaign itself, the second is the chain walk
				e.onDB["end"] = func() {
					e.onDB["get"] = func() { e.onDB["get"] = func() { e.fail["get"] = errors.New("db error") } }
				}
			},
			expectFirst: campaign.StatusStop,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newChainEnv(t)
			next := e.campaign(tt.next)
			first := e.running(next, tt.first)
			if tt.setup != nil {
				tt.setup(e, first, next)
			}

			e.h.Execute(e.ctx, first)

			e.fail = map[string]error{}
			if got := e.get(first).Status; got != tt.expectFirst {
				t.Errorf("wrong status of the first campaign. expect: %s, got: %s", tt.expectFirst, got)
			}
			e.assertStarted(next, 0)
			e.assertEvent(campaign.EventTypeCampaignStatusRun, next, 0)
		})
	}
}

// A cached row that still says stopped does not end the loop of a restarted campaign.
func Test_scenario_executeWithStaleCache(t *testing.T) {
	e := newChainEnv(t)
	id := e.running(uuid.Nil, nil)
	e.ongoing(id)
	c := e.cache[id]
	c.Status = campaign.StatusStop
	e.cache[id] = c
	e.cacheFrozen = true

	e.h.Execute(e.ctx, id)

	e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
	e.assertStarted(id, 1)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, id, 0)
}

// The end is published once even when the ended campaign can not be read back.
func Test_scenario_endReadFailure(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)
	// the first read after the end is written is the one of the ended campaign
	e.onDB["end"] = func() { e.fail["get"] = errors.New("db error") }

	e.h.Execute(e.ctx, first)

	e.fail = map[string]error{}
	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
	e.assertStarted(next, 0)
}

// A change made while the end is being checked keeps the campaign running.
func Test_scenario_campaignChangedDuringCheck(t *testing.T) {
	tests := []struct {
		name   string
		fields map[campaign.Field]any
	}{
		{"end handle", map[campaign.Field]any{campaign.FieldEndHandle: campaign.EndHandleContinue}},
		{"contact list", map[campaign.Field]any{campaign.FieldOutdialID: uuid.Must(uuid.NewV4())}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newChainEnv(t)
			next := e.campaign(nil)
			first := e.running(next, nil)
			e.onOutdialGet = func(uuid.UUID) error {
				e.onOutdialGet = nil
				return e.db.CampaignUpdate(e.ctx, first, tt.fields)
			}

			e.h.Execute(e.ctx, first)

			e.assertState(first, campaign.StatusRun, campaign.ExecuteRun)
			e.assertStarted(first, 1)
			e.assertStarted(next, 0)
		})
	}
}

// The end of the last call arriving during the check does not end the campaign a second time.
func Test_scenario_lastCallEventDuringCheck(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)
	e.onOutdialGet = func(uuid.UUID) error {
		e.onOutdialGet = nil
		return e.h.EventHandleReferenceCallHungup(e.ctx, first)
	}

	e.h.Execute(e.ctx, first)

	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
	e.assertStarted(next, 1)
}

// A call event never stops a campaign whose execution runs.
func Test_scenario_callEventDuringExecution(t *testing.T) {
	e := newChainEnv(t)
	first := e.running(uuid.Nil, nil)

	if err := e.h.EventHandleReferenceCallHungup(e.ctx, first); err != nil {
		t.Fatalf("could not handle the event. err: %v", err)
	}
	e.assertState(first, campaign.StatusRun, campaign.ExecuteRun)
}

// A stop that arrives after the end changes nothing.
func Test_scenario_userStopAfterEnd(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)

	e.h.Execute(e.ctx, first)
	e.userSetStatus(first, campaign.StatusStop)

	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertEvent(campaign.EventTypeCampaignStatusStop, first, 1)
	e.assertState(next, campaign.StatusRun, campaign.ExecuteRun)
}

// Two campaigns that end with the same next campaign start it once.
func Test_scenario_twoPredecessors(t *testing.T) {
	e := newChainEnv(t)
	next := e.campaign(nil)
	first := e.running(next, nil)
	second := e.running(next, nil)

	// the second one ends right before the first one takes the next campaign
	e.onDB["start"] = func() { e.h.Execute(e.ctx, second) }
	e.h.Execute(e.ctx, first)

	e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
	e.assertState(second, campaign.StatusStop, campaign.ExecuteStop)
	e.assertStarted(next, 1)
	e.assertEvent(campaign.EventTypeCampaignStatusRun, next, 1)
}

// Manual starts that overlap each other or the automatic start run one execution loop.
func Test_scenario_overlappingStarts(t *testing.T) {
	t.Run("a manual start during the automatic start", func(t *testing.T) {
		e := newChainEnv(t)
		next := e.campaign(nil)
		first := e.running(next, nil)
		e.onDB["start"] = func() { e.userSetStatus(next, campaign.StatusRun) }

		e.h.Execute(e.ctx, first)

		e.assertStarted(next, 1)
		e.assertEvent(campaign.EventTypeCampaignStatusRun, next, 1)
	})

	t.Run("a manual start during a manual start", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(nil)
		e.onDB["start"] = func() { e.userSetStatus(id, campaign.StatusRun) }

		e.userSetStatus(id, campaign.StatusRun)

		e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
		e.assertStarted(id, 1)
	})

	t.Run("concurrent manual starts", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(nil)

		wg := sync.WaitGroup{}
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				e.userSetStatus(id, campaign.StatusRun)
			}()
		}
		wg.Wait()

		e.assertStarted(id, 1)
	})
}

// A restart of a stopping campaign keeps exactly one execution loop, whichever of the two writes first.
func Test_scenario_restartWhileStopping(t *testing.T) {
	stopping := func(e *chainEnv) uuid.UUID {
		return e.campaign(func(c *campaign.Campaign) {
			c.Status = campaign.StatusStopping
			c.Execute = campaign.ExecuteRun
		})
	}

	t.Run("the restart comes first", func(t *testing.T) {
		e := newChainEnv(t)
		id := stopping(e)
		e.ongoing(id)
		e.onDB["leave"] = func() { e.userSetStatus(id, campaign.StatusRun) }

		e.h.Execute(e.ctx, id)

		e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
		// only the loop's own next request
		e.assertStarted(id, 1)
	})

	t.Run("the restart comes first and the cache is stale", func(t *testing.T) {
		e := newChainEnv(t)
		id := stopping(e)
		e.onDB["leave"] = func() {
			e.userSetStatus(id, campaign.StatusRun)
			e.cacheFrozen = true
			c := e.cache[id]
			c.Status = campaign.StatusStopping
			e.cache[id] = c
		}

		e.h.Execute(e.ctx, id)

		e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
		e.assertStarted(id, 1)
	})

	t.Run("the loop leaves first", func(t *testing.T) {
		e := newChainEnv(t)
		id := stopping(e)
		e.ongoing(id)
		e.onDB["resume"] = func() { e.h.Execute(e.ctx, id) }

		e.userSetStatus(id, campaign.StatusRun)

		e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
		e.assertStarted(id, 1)
	})

	t.Run("a restart between the release and the stop is not cancelled", func(t *testing.T) {
		e := newChainEnv(t)
		id := stopping(e)
		e.onDB["stop"] = func() { e.userSetStatus(id, campaign.StatusRun) }

		e.h.Execute(e.ctx, id)

		e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
		e.assertStarted(id, 1)
	})

	t.Run("the release can not be written", func(t *testing.T) {
		e := newChainEnv(t)
		id := stopping(e)
		e.fail["leave"] = errors.New("db error")

		e.h.Execute(e.ctx, id)
		e.assertStarted(id, 1)

		e.fail = map[string]error{}
		e.h.Execute(e.ctx, id)
		e.assertState(id, campaign.StatusStop, campaign.ExecuteStop)
	})

	t.Run("the next execution can not be sent", func(t *testing.T) {
		e := newChainEnv(t)
		id := stopping(e)
		e.fail["leave"] = errors.New("db error")
		e.onExecute = func(uuid.UUID) error { return errors.New("publish error") }

		e.h.Execute(e.ctx, id)

		e.assertState(id, campaign.StatusStop, campaign.ExecuteStop)
	})

	t.Run("a stopping campaign without a loop can be started", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(func(c *campaign.Campaign) { c.Status = campaign.StatusStopping })

		e.userSetStatus(id, campaign.StatusRun)

		e.assertState(id, campaign.StatusRun, campaign.ExecuteRun)
		e.assertStarted(id, 1)
	})
}

// A stale cache does not drop a stop of the customer.
func Test_scenario_stopWithStaleCache(t *testing.T) {
	tests := []struct {
		name    string
		status  campaign.Status
		execute campaign.Execute
	}{
		{"the cache says the execution is stopped", campaign.StatusRun, campaign.ExecuteStop},
		{"the cache says the campaign is stopped", campaign.StatusStop, campaign.ExecuteStop},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newChainEnv(t)
			id := e.running(uuid.Nil, nil)
			c := e.cache[id]
			c.Status = tt.status
			c.Execute = tt.execute
			e.cache[id] = c
			e.cacheFrozen = true

			e.userSetStatus(id, campaign.StatusStop)

			got, err := e.db.CampaignGetFromDB(e.ctx, id)
			if err != nil || got.Status != campaign.StatusStopping {
				t.Errorf("wrong status. expect: stopping, got: %v, err: %v", got, err)
			}
		})
	}
}

// The execution started between the stoppable check and the stop.
func Test_scenario_stopRacingAStart(t *testing.T) {
	e := newChainEnv(t)
	id := e.campaign(func(c *campaign.Campaign) { c.Status = campaign.StatusStopping })
	e.onDB["stop"] = func() { e.userSetStatus(id, campaign.StatusRun) }

	e.userSetStatus(id, campaign.StatusStop)

	e.assertState(id, campaign.StatusStopping, campaign.ExecuteRun)
}

// A start whose request can not be sent leaves the campaign startable.
func Test_scenario_startFailure(t *testing.T) {
	t.Run("manual", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(nil)
		e.onExecute = func(uuid.UUID) error { return errors.New("publish error") }

		if _, err := e.h.UpdateStatus(e.ctx, id, campaign.StatusRun); err == nil {
			t.Error("expected an error")
		}
		e.assertState(id, campaign.StatusStop, campaign.ExecuteStop)

		e.onExecute = nil
		e.userSetStatus(id, campaign.StatusRun)
		e.assertStarted(id, 1)
	})

	t.Run("the started campaign can not be read", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(nil)
		// only the read right after the start fails
		e.onDB["start"] = func() {
			e.fail["get"] = errors.New("db error")
			e.onDB["get"] = func() { delete(e.fail, "get") }
		}

		if _, err := e.h.UpdateStatus(e.ctx, id, campaign.StatusRun); err == nil {
			t.Error("expected an error")
		}
		e.assertStarted(id, 0)
		e.assertState(id, campaign.StatusStop, campaign.ExecuteStop)
	})

	t.Run("automatic", func(t *testing.T) {
		e := newChainEnv(t)
		next := e.campaign(nil)
		first := e.running(next, nil)
		e.onExecute = func(uuid.UUID) error { return errors.New("publish error") }

		e.h.Execute(e.ctx, first)

		e.assertState(first, campaign.StatusStop, campaign.ExecuteStop)
		e.assertState(next, campaign.StatusStop, campaign.ExecuteStop)
	})
}

// A deleted campaign is not started, and a campaign that was started is not deleted.
func Test_scenario_deleteAndStart(t *testing.T) {
	t.Run("a deleted campaign can not be started", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(nil)
		if _, err := e.db.CampaignDelete(e.ctx, id); err != nil {
			t.Fatalf("could not delete. err: %v", err)
		}

		_, err := e.h.UpdateStatus(e.ctx, id, campaign.StatusRun)
		assertReason(t, err, "CAMPAIGN_NOT_FOUND")
		e.assertStarted(id, 0)
	})

	t.Run("the next campaign is deleted right before it is started", func(t *testing.T) {
		e := newChainEnv(t)
		next := e.campaign(nil)
		first := e.running(next, nil)
		e.onDB["start"] = func() {
			if _, err := e.db.CampaignDelete(e.ctx, next); err != nil {
				t.Errorf("could not delete. err: %v", err)
			}
		}

		e.h.Execute(e.ctx, first)

		e.assertStarted(next, 0)
		e.assertState(next, campaign.StatusStop, campaign.ExecuteStop)
	})

	t.Run("the campaign is started right before it is deleted", func(t *testing.T) {
		e := newChainEnv(t)
		id := e.campaign(nil)
		e.onDB["delete"] = func() { e.userSetStatus(id, campaign.StatusRun) }

		_, err := e.h.Delete(e.ctx, id)
		assertReason(t, err, "CAMPAIGN_NOT_STOPPED")
		if e.get(id).TMDelete != nil {
			t.Error("the running campaign was deleted")
		}
	})
}

func assertReason(t *testing.T, err error, reason string) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Reason != reason {
		t.Errorf("wrong error. expect reason: %s, got: %v", reason, err)
	}
}

// The three save paths refuse a chain that loops and a next campaign that is not available.
func Test_scenario_saveNextCampaign(t *testing.T) {
	// chain: a -> b -> c, and x <-> y that was saved before the check existed
	type ids struct{ a, b, c, x, y, deleted, other uuid.UUID }
	setup := func(e *chainEnv) ids {
		res := ids{}
		res.c = e.campaign(nil)
		res.b = e.campaign(func(v *campaign.Campaign) { v.NextCampaignID = res.c })
		res.a = e.campaign(func(v *campaign.Campaign) { v.NextCampaignID = res.b })
		res.x = e.campaign(nil)
		res.y = e.campaign(func(v *campaign.Campaign) { v.NextCampaignID = res.x })
		if err := e.db.CampaignUpdateNextCampaignID(e.ctx, res.x, res.y); err != nil {
			e.t.Fatalf("could not update. err: %v", err)
		}
		res.deleted = e.campaign(nil)
		if _, err := e.db.CampaignDelete(e.ctx, res.deleted); err != nil {
			e.t.Fatalf("could not delete. err: %v", err)
		}
		res.other = e.campaign(func(v *campaign.Campaign) { v.CustomerID = uuid.Must(uuid.NewV4()) })
		return res
	}

	tests := []struct {
		name string
		id   func(v ids) uuid.UUID
		next func(v ids) uuid.UUID

		expectLoop    bool
		expectRefused bool
	}{
		{name: "itself", id: func(v ids) uuid.UUID { return v.a }, next: func(v ids) uuid.UUID { return v.a }, expectLoop: true},
		{name: "back to the previous one", id: func(v ids) uuid.UUID { return v.b }, next: func(v ids) uuid.UUID { return v.a }, expectLoop: true},
		{name: "back to the head", id: func(v ids) uuid.UUID { return v.c }, next: func(v ids) uuid.UUID { return v.a }, expectLoop: true},
		{name: "into an existing loop", id: func(v ids) uuid.UUID { return v.c }, next: func(v ids) uuid.UUID { return v.x }, expectLoop: true},
		{name: "a deleted campaign", id: func(v ids) uuid.UUID { return v.c }, next: func(v ids) uuid.UUID { return v.deleted }, expectRefused: true},
		{name: "a campaign of another customer", id: func(v ids) uuid.UUID { return v.c }, next: func(v ids) uuid.UUID { return v.other }, expectRefused: true},
		{name: "a missing campaign", id: func(v ids) uuid.UUID { return v.c }, next: func(ids) uuid.UUID { return uuid.Must(uuid.NewV4()) }, expectRefused: true},
		{name: "a chain without a loop", id: func(v ids) uuid.UUID { return v.a }, next: func(v ids) uuid.UUID { return v.c }},
		{name: "no next campaign", id: func(v ids) uuid.UUID { return v.a }, next: func(ids) uuid.UUID { return uuid.Nil }},
	}

	paths := map[string]func(e *chainEnv, id uuid.UUID, next uuid.UUID) error{
		"next_campaign_id": func(e *chainEnv, id uuid.UUID, next uuid.UUID) error {
			_, err := e.h.UpdateNextCampaignID(e.ctx, id, next)
			return err
		},
		"resource_info": func(e *chainEnv, id uuid.UUID, next uuid.UUID) error {
			e.req.EXPECT().FlowV1FlowUpdateActions(gomock.Any(), gomock.Any(), gomock.Any()).Return(&fmflow.Flow{}, nil).AnyTimes()
			e.req.EXPECT().OutdialV1OutdialUpdateCampaignID(gomock.Any(), gomock.Any(), gomock.Any()).Return(&omoutdial.Outdial{}, nil).AnyTimes()
			c := e.get(id)
			_, err := e.h.UpdateResourceInfo(e.ctx, id, c.OutplanID, c.OutdialID, c.QueueID, next)
			return err
		},
	}

	for pathName, path := range paths {
		for _, tt := range tests {
			t.Run(pathName+"/"+tt.name, func(t *testing.T) {
				e := newChainEnv(t)
				v := setup(e)
				id, next := tt.id(v), tt.next(v)
				before := e.get(id).NextCampaignID

				err := path(e, id, next)

				var ve *cerrors.VoipbinError
				switch {
				case tt.expectLoop:
					assertReason(t, err, "CAMPAIGN_CHAIN_LOOP")
					if errors.As(err, &ve) && ve.Status != cerrors.StatusInvalidArgument {
						t.Errorf("wrong status. got: %s", ve.Status)
					}
				case tt.expectRefused:
					// one untyped error for all three, which the listen handler answers with 400
					if err == nil || errors.As(err, &ve) || err.Error() != "could not pass the resource validation" {
						t.Errorf("wrong error. got: %v", err)
					}
				case err != nil:
					t.Errorf("could not save. err: %v", err)
				}

				expect := before
				if err == nil {
					expect = next
				}
				if got := e.get(id).NextCampaignID; got != expect {
					t.Errorf("wrong next campaign. expect: %s, got: %s", expect, got)
				}
			})
		}
	}

	// a new campaign can not close a loop by itself, but it can lead into one
	createTests := []struct {
		name   string
		next   func(v ids, id uuid.UUID) uuid.UUID
		reason string
	}{
		{name: "itself", next: func(_ ids, id uuid.UUID) uuid.UUID { return id }, reason: "CAMPAIGN_CHAIN_LOOP"},
		{name: "into an existing loop", next: func(v ids, _ uuid.UUID) uuid.UUID { return v.x }, reason: "CAMPAIGN_CHAIN_LOOP"},
		{name: "a campaign of another customer", next: func(v ids, _ uuid.UUID) uuid.UUID { return v.other }},
	}
	for _, tt := range createTests {
		t.Run("create/"+tt.name, func(t *testing.T) {
			e := newChainEnv(t)
			v := setup(e)
			id := uuid.Must(uuid.NewV4())
			e.req.EXPECT().FlowV1FlowCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

			_, err := e.h.Create(e.ctx, id, e.customerID, campaign.TypeCall, "name", "detail", nil, 0,
				campaign.EndHandleStop, e.outplanID, uuid.Nil, uuid.Nil, tt.next(v, id))
			if tt.reason != "" {
				assertReason(t, err, tt.reason)
			} else if err == nil {
				t.Error("expected an error")
			}
		})
	}
}

// A loop that was saved anyway is not followed.
func Test_scenario_loopAtStart(t *testing.T) {
	e := newChainEnv(t)
	c := e.campaign(nil)
	b := e.campaign(func(v *campaign.Campaign) { v.NextCampaignID = c })
	if err := e.db.CampaignUpdateNextCampaignID(e.ctx, c, b); err != nil {
		t.Fatalf("could not update. err: %v", err)
	}
	a := e.running(b, nil)

	e.h.Execute(e.ctx, a)

	e.assertState(a, campaign.StatusStop, campaign.ExecuteStop)
	e.assertStarted(b, 0)
}

// The walk along the chain has an end.
func Test_validateCampaignChain_length(t *testing.T) {
	mc := gomock.NewController(t)
	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &campaignHandler{db: mockDB}
	ctx := context.Background()

	mockDB.EXPECT().CampaignGetFromDB(ctx, gomock.Any()).DoAndReturn(
		func(context.Context, uuid.UUID) (*campaign.Campaign, error) {
			return &campaign.Campaign{NextCampaignID: uuid.Must(uuid.NewV4())}, nil
		}).Times(maxCampaignChainLength)

	err := h.validateCampaignChain(ctx, uuid.Must(uuid.NewV4()), uuid.Nil, uuid.Must(uuid.NewV4()))
	if err == nil || errors.Is(err, errCampaignChainLoop) {
		t.Errorf("wrong error. got: %v", err)
	}
}
