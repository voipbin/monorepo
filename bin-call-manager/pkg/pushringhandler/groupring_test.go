package pushringhandler

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	pmdevice "monorepo/bin-push-manager/models/device"
	pmnotification "monorepo/bin-push-manager/models/notification"
	rmextension "monorepo/bin-registrar-manager/models/extension"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

type groupFixture struct {
	h     *pushRingHandler
	mr    *miniredis.Miniredis
	cache cachehandler.CacheHandler
	req   *requesthandler.MockRequestHandler
	db    *dbhandler.MockDBHandler

	mu    sync.Mutex
	ended []bool // forced flag of every ended ring
}

func newGroupFixture(t *testing.T) *groupFixture {
	mc := gomock.NewController(t)
	mr := miniredis.RunT(t)
	f := &groupFixture{
		mr:    mr,
		cache: cachehandler.NewHandler(mr.Addr(), "", 0),
		req:   requesthandler.NewMockRequestHandler(mc),
		db:    dbhandler.NewMockDBHandler(mc),
	}
	f.h = NewPushRingHandler(f.req, f.db, f.cache).(*pushRingHandler)
	f.h.SetGroupEnded(func(_ context.Context, _ *pushring.GroupRing, forced bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.ended = append(f.ended, forced)
	})
	return f
}

func (f *groupFixture) endedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ended)
}

func Test_HasSession(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	flowID := uuid.Must(uuid.NewV4())

	if f.h.HasSession(ctx, flowID) {
		t.Errorf("no session was created")
	}
	if err := f.cache.PushRingSessionCreate(ctx, &pushring.Session{ID: uuid.Must(uuid.NewV4()), FlowID: flowID}); err != nil {
		t.Fatalf("could not create. err: %v", err)
	}
	if !f.h.HasSession(ctx, flowID) {
		t.Errorf("the session was not found")
	}
	f.mr.Close()
	if !f.h.HasSession(ctx, uuid.Must(uuid.NewV4())) {
		t.Errorf("an unknown state counts as a session")
	}
}

func Test_GroupPrepare(t *testing.T) {
	ctx := context.Background()
	customerID := uuid.Must(uuid.NewV4())
	agentID := uuid.Must(uuid.NewV4())
	extID := uuid.Must(uuid.NewV4())
	agentAddr := commonaddress.Address{Type: commonaddress.TypeAgent, Target: agentID.String()}
	agent := &amagent.Agent{Identity: commonidentity.Identity{ID: agentID, CustomerID: customerID}}
	deleted := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	device := pmdevice.Device{}
	device.ID = uuid.Must(uuid.NewV4())

	tests := []struct {
		name        string
		destination commonaddress.Address
		agent       *amagent.Agent
		agentErr    error
		devices     []pmdevice.Device
		devicesErr  error
		busy        bool
		expect      bool
	}{
		{name: "agent", destination: agentAddr, agent: agent, devices: []pmdevice.Device{device}, expect: true},
		{name: "not an agent or extension", destination: commonaddress.Address{Type: commonaddress.TypeTel}},
		{name: "bad agent id", destination: commonaddress.Address{Type: commonaddress.TypeAgent, Target: "x"}},
		{name: "agent lookup failed", destination: agentAddr, agentErr: errors.New("x")},
		{name: "another customer", destination: agentAddr, agent: &amagent.Agent{Identity: commonidentity.Identity{ID: agentID}}},
		{name: "deleted agent", destination: agentAddr, agent: &amagent.Agent{Identity: agent.Identity, TMDelete: &deleted}},
		{name: "device lookup failed", destination: agentAddr, agent: agent, devicesErr: errors.New("x")},
		{name: "no device", destination: agentAddr, agent: agent},
		{name: "busy agent", destination: agentAddr, agent: agent, devices: []pmdevice.Device{device}, busy: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGroupFixture(t)
			f.req.EXPECT().AgentV1AgentGet(gomock.Any(), agentID).AnyTimes().Return(tt.agent, tt.agentErr)
			f.req.EXPECT().PushV1DeviceList(gomock.Any(), customerID, agentID).AnyTimes().Return(tt.devices, tt.devicesErr)
			if tt.busy {
				if _, err := f.cache.GroupRingCreate(ctx, &pushring.GroupRing{ID: uuid.Must(uuid.NewV4()), AgentID: agentID}); err != nil {
					t.Fatalf("could not create. err: %v", err)
				}
			}
			res := f.h.GroupPrepare(ctx, customerID, tt.destination)
			if (res != nil) != tt.expect {
				t.Errorf("wrong result: %+v", res)
			}
			if res != nil && (res.AgentID != agentID || len(res.Devices) != 1) {
				t.Errorf("wrong candidate: %+v", res)
			}
		})
	}

	t.Run("extension", func(t *testing.T) {
		f := newGroupFixture(t)
		ext := commonaddress.Address{Type: commonaddress.TypeExtension, Target: extID.String()}
		f.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(gomock.Any(), gomock.Any(), customerID, gomock.Any()).Return(agent, nil)
		f.req.EXPECT().PushV1DeviceList(gomock.Any(), customerID, agentID).Return([]pmdevice.Device{device}, nil)
		if res := f.h.GroupPrepare(ctx, customerID, ext); res == nil {
			t.Errorf("expected a candidate")
		}

		f.req.EXPECT().RegistrarV1ExtensionList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return([]rmextension.Extension{}, nil)
		if res := f.h.GroupPrepare(ctx, customerID, commonaddress.Address{Type: commonaddress.TypeExtension, Target: "1000"}); res != nil {
			t.Errorf("expected none")
		}
	})

	t.Run("unknown busy state", func(t *testing.T) {
		f := newGroupFixture(t)
		f.req.EXPECT().AgentV1AgentGet(gomock.Any(), agentID).Return(agent, nil)
		f.req.EXPECT().PushV1DeviceList(gomock.Any(), customerID, agentID).Return([]pmdevice.Device{device}, nil)
		f.mr.Close()
		if res := f.h.GroupPrepare(ctx, customerID, agentAddr); res != nil {
			t.Errorf("expected none")
		}
	})
}

func (f *groupFixture) start(t *testing.T, r *pushring.GroupRing, window time.Duration) bool {
	t.Helper()
	res := f.h.GroupStart(context.Background(), r, []uuid.UUID{uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())}, window)
	f.h.wg.Wait()
	return res
}

func newRing() *pushring.GroupRing {
	return &pushring.GroupRing{
		CustomerID:  uuid.Must(uuid.NewV4()),
		GroupcallID: uuid.Must(uuid.NewV4()),
		AgentID:     uuid.Must(uuid.NewV4()),
		Source:      commonaddress.Address{Target: "+15550000000"},
		Anonymous:   "yes",
	}
}

func Test_GroupStart(t *testing.T) {
	ctx := context.Background()

	t.Run("sends and schedules", func(t *testing.T) {
		f := newGroupFixture(t)
		delays := []int{}
		f.req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
			func(_ context.Context, _ uuid.UUID, delay int) error {
				delays = append(delays, delay)
				if len(delays) == 1 {
					return errors.New("only logged")
				}
				return nil
			})
		var mu sync.Mutex
		data := []map[string]string{}
		f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), pmnotification.KindCallIncoming, gomock.Any()).Times(2).DoAndReturn(
			func(_ context.Context, _, _, _ uuid.UUID, _ pmnotification.Kind, d map[string]string) (*pmnotification.SendResult, error) {
				mu.Lock()
				defer mu.Unlock()
				data = append(data, d)
				if len(data) == 1 {
					return nil, errors.New("unknown result")
				}
				return &pmnotification.SendResult{SentCount: 1}, nil
			})
		r := newRing()
		if !f.start(t, r, 0) {
			t.Fatalf("not started")
		}
		if delays[0] != 60000 || delays[1] != 90000 {
			t.Errorf("wrong delays: %v", delays)
		}
		if data[0]["caller_display"] != "Anonymous" || data[0]["call_id"] != r.ID.String() || data[0]["cancel_key"] != r.ID.String() {
			t.Errorf("wrong data: %v", data[0])
		}
		if f.endedCount() != 0 {
			t.Errorf("an unknown result must not end the ring")
		}

		// the same agent has a ring already.
		second := newRing()
		second.AgentID = r.AgentID
		if f.start(t, second, time.Second) {
			t.Errorf("one ring per agent")
		}

		if f.h.GroupGet(ctx, r.GroupcallID) == nil || f.h.GroupGet(ctx, uuid.Must(uuid.NewV4())) != nil {
			t.Errorf("wrong ring lookup")
		}

		f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), pmnotification.KindCallCancelled, gomock.Any()).Times(2).Return(nil, errors.New("only logged"))
		if !f.h.GroupEnd(ctx, r.GroupcallID) {
			t.Errorf("not ended")
		}
		f.h.wg.Wait()
		if f.h.GroupEnd(ctx, r.GroupcallID) {
			t.Errorf("a ring ends once")
		}
	})

	// the display shows "Anonymous" for "yes" only: "yes_tel" hides the number on tel legs, not here.
	t.Run("yes_tel shows the source", func(t *testing.T) {
		f := newGroupFixture(t)
		f.req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).Return(nil)
		r := newRing()
		r.Anonymous = "yes_tel"
		var mu sync.Mutex
		displays := []string{}
		f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), pmnotification.KindCallIncoming, gomock.Any()).Times(2).DoAndReturn(
			func(_ context.Context, _, _, _ uuid.UUID, _ pmnotification.Kind, d map[string]string) (*pmnotification.SendResult, error) {
				mu.Lock()
				defer mu.Unlock()
				displays = append(displays, d["caller_display"])
				return &pmnotification.SendResult{SentCount: 1}, nil
			})
		if !f.start(t, r, time.Second) {
			t.Fatalf("not started")
		}
		for _, display := range displays {
			if display != r.Source.Target {
				t.Errorf("Wrong caller_display. expect: %s, got: %s", r.Source.Target, display)
			}
		}
	})

	t.Run("no expire request scheduled", func(t *testing.T) {
		f := newGroupFixture(t)
		f.req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).Return(errors.New("x"))
		r := newRing()
		if f.start(t, r, time.Second) {
			t.Errorf("a ring nothing would end must not start")
		}
		if res := f.h.GroupGet(ctx, r.GroupcallID); res == nil || res.State != pushring.GroupStateClosed {
			t.Errorf("the ring must be closed: %+v", res)
		}
	})

	t.Run("every push failed", func(t *testing.T) {
		f := newGroupFixture(t)
		f.req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).Return(nil)
		f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&pmnotification.SendResult{}, nil)
		if !f.start(t, newRing(), time.Second) {
			t.Fatalf("not started")
		}
		if f.endedCount() != 1 {
			t.Errorf("wrong end count: %d", f.endedCount())
		}
	})

	t.Run("ended while the push was on its way", func(t *testing.T) {
		f := newGroupFixture(t)
		r := newRing()
		cancels := 0
		var mu sync.Mutex
		f.req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).Return(nil)
		f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), pmnotification.KindCallIncoming, gomock.Any()).Times(2).DoAndReturn(
			func(ctx context.Context, _, _, _ uuid.UUID, _ pmnotification.Kind, _ map[string]string) (*pmnotification.SendResult, error) {
				_, _ = f.cache.GroupRingClose(ctx, r.ID, false)
				return &pmnotification.SendResult{SentCount: 1}, nil
			})
		f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), pmnotification.KindCallCancelled, gomock.Any()).Times(2).DoAndReturn(
			func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, pmnotification.Kind, map[string]string) (*pmnotification.SendResult, error) {
				mu.Lock()
				defer mu.Unlock()
				cancels++
				return &pmnotification.SendResult{SentCount: 1}, nil
			})
		f.start(t, r, time.Second)
		if cancels != 2 {
			t.Errorf("the cancel must be sent again. count: %d", cancels)
		}
	})

	t.Run("cache unavailable", func(t *testing.T) {
		f := newGroupFixture(t)
		f.mr.Close()
		if f.start(t, newRing(), time.Second) {
			t.Errorf("not expected to start")
		}
		if f.h.GroupGet(ctx, uuid.Must(uuid.NewV4())) != nil {
			t.Errorf("an unreadable ring is no ring")
		}
		if f.h.groupClose(ctx, uuid.Must(uuid.NewV4()), false, uuid.Nil) != nil {
			t.Errorf("nothing to close")
		}
		f.h.groupMasterHangup(ctx, uuid.Must(uuid.NewV4()))
		if err := f.h.groupExpire(ctx, uuid.Must(uuid.NewV4())); err == nil {
			t.Errorf("expected an error")
		}
		if _, err := f.h.groupTicketClaim(ctx, "direct.x"); err != nil {
			t.Errorf("a failed lookup continues with the direct lookup. err: %v", err)
		}
	})
}

// startQuiet starts a ring whose pushes are accepted and returns it with the ticket of each device.
func (f *groupFixture) startQuiet(t *testing.T, r *pushring.GroupRing) []string {
	t.Helper()
	var mu sync.Mutex
	tickets := []string{}
	f.req.EXPECT().CallV1PushRingExpire(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).Return(nil)
	f.req.EXPECT().PushV1NotificationSend(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(
		func(_ context.Context, _, _, _ uuid.UUID, kind pmnotification.Kind, d map[string]string) (*pmnotification.SendResult, error) {
			mu.Lock()
			defer mu.Unlock()
			if kind == pmnotification.KindCallIncoming {
				a := d["join_address"]
				tickets = append(tickets, a[len("sip:"):len("sip:")+ticketLen])
			}
			return &pmnotification.SendResult{SentCount: 1}, nil
		})
	if !f.start(t, r, time.Minute) {
		t.Fatalf("not started")
	}
	return tickets
}

func Test_GroupClaimAndFinish(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	r := newRing()
	tickets := f.startQuiet(t, r)

	claim, err := f.h.TicketClaim(ctx, tickets[0])
	if err != nil || claim == nil || claim.Group == nil || claim.CallID == uuid.Nil {
		t.Fatalf("could not claim. claim: %v, err: %v", claim, err)
	}
	if _, errClaim := f.h.TicketClaim(ctx, tickets[1]); errClaim != pushring.ErrTicketRefused {
		t.Errorf("a ring takes one claim. err: %v", errClaim)
	}
	if f.h.GroupEnd(ctx, r.GroupcallID) {
		t.Errorf("a claimed ring is left to the accept")
	}
	if !f.h.GroupFinish(ctx, claim.Group, true) || f.h.GroupFinish(ctx, claim.Group, false) {
		t.Errorf("the accept closes the ring once")
	}
	f.h.wg.Wait()
	if res, errClaim := f.h.TicketClaim(ctx, tickets[1]); res != nil || errClaim != nil {
		t.Errorf("a gone ticket is no ticket. res: %v, err: %v", res, errClaim)
	}
}

func Test_groupExpire(t *testing.T) {
	ctx := context.Background()

	t.Run("unknown id", func(t *testing.T) {
		f := newGroupFixture(t)
		if err := f.h.Expire(ctx, uuid.Must(uuid.NewV4())); err != nil || f.endedCount() != 0 {
			t.Errorf("wrong result. err: %v", err)
		}
	})

	t.Run("open ring ends", func(t *testing.T) {
		f := newGroupFixture(t)
		r := newRing()
		f.startQuiet(t, r)
		if err := f.h.Expire(ctx, r.ID); err != nil {
			t.Fatalf("could not expire. err: %v", err)
		}
		f.h.wg.Wait()
		if f.endedCount() != 1 || f.ended[0] {
			t.Errorf("wrong end: %v", f.ended)
		}

		// the redundant expire request repeats the evaluation of the groupcall.
		if err := f.h.Expire(ctx, r.ID); err != nil {
			t.Fatalf("could not expire. err: %v", err)
		}
		if f.endedCount() != 2 || f.ended[1] {
			t.Errorf("wrong end: %v", f.ended)
		}
	})

	t.Run("claim left alone, then taken as interrupted", func(t *testing.T) {
		f := newGroupFixture(t)
		r := newRing()
		tickets := f.startQuiet(t, r)
		if _, err := f.h.TicketClaim(ctx, tickets[0]); err != nil {
			t.Fatalf("could not claim. err: %v", err)
		}
		if err := f.h.Expire(ctx, r.ID); err != nil || f.endedCount() != 0 {
			t.Errorf("the claim must be left alone. err: %v", err)
		}
		f.h.SetClock(func() time.Time { return time.Now().Add(2 * time.Minute) })
		if err := f.h.Expire(ctx, r.ID); err != nil {
			t.Fatalf("could not expire. err: %v", err)
		}
		f.h.wg.Wait()
		if f.endedCount() != 1 || !f.ended[0] {
			t.Errorf("wrong end: %v", f.ended)
		}
	})
}

func Test_groupMasterHangup(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	r := newRing()
	r.MasterCallID = uuid.Must(uuid.NewV4())
	f.startQuiet(t, r)

	f.h.CallHangup(ctx, &call.Call{Identity: commonidentity.Identity{ID: r.MasterCallID}})
	f.h.CallHangup(ctx, &call.Call{Identity: commonidentity.Identity{ID: r.MasterCallID}})
	f.h.wg.Wait()
	if f.endedCount() != 1 {
		t.Errorf("wrong end count: %d", f.endedCount())
	}
}

func Test_ContactRefused(t *testing.T) {
	ctx := context.Background()
	f := newGroupFixture(t)
	r := newRing()
	f.startQuiet(t, r)

	child := uuid.Must(uuid.NewV4())
	f.db.EXPECT().GroupcallGet(gomock.Any(), child).Return(&groupcall.Groupcall{MasterGroupcallID: r.GroupcallID}, nil)
	f.h.ContactRefused(ctx, child)
	if res := f.h.GroupGet(ctx, r.GroupcallID); res == nil || !res.Refused {
		t.Errorf("the ring was not marked: %+v", res)
	}

	unknown := uuid.Must(uuid.NewV4())
	f.db.EXPECT().GroupcallGet(gomock.Any(), unknown).Return(nil, errors.New("x"))
	f.h.ContactRefused(ctx, unknown)

	noRing := uuid.Must(uuid.NewV4())
	f.db.EXPECT().GroupcallGet(gomock.Any(), noRing).Return(&groupcall.Groupcall{}, nil)
	f.h.ContactRefused(ctx, noRing)
}
