package connecthandler_test

import (
	"slices"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gofrs/uuid"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/confbridge"
)

func (w *world) agent(addresses ...commonaddress.Address) commonaddress.Address {
	id := uuid.Must(uuid.NewV4())
	w.mu.Lock()
	defer w.mu.Unlock()
	w.agents[id] = &amagent.Agent{
		Identity:  commonidentity.Identity{ID: id, CustomerID: w.customerID},
		Addresses: addresses,
		Status:    amagent.StatusAvailable,
	}
	return commonaddress.Address{Type: commonaddress.TypeAgent, Target: id.String()}
}

func (w *world) checkNotReleased(t *testing.T, c *connectFixture) {
	t.Helper()
	if w.released(c) {
		t.Errorf("the connect was released while it still has to wait")
	}
	if got := w.masterHangups(c); len(got) != 0 {
		t.Errorf("the caller was hung up. causes: %v", got)
	}
}

func (w *world) checkResponse(t *testing.T, c *connectFixture, cause ari.ChannelCause) {
	t.Helper()
	if !w.released(c) {
		t.Errorf("the connect was not released")
	}
	// two judgements which run at the same time may both end the caller. That is harmless as long as they agree.
	got := w.masterHangups(c)
	if len(got) == 0 || slices.ContainsFunc(got, func(g ari.ChannelCause) bool { return g != cause }) {
		t.Errorf("wrong hang up of the caller. expect: %d, got: %v", cause, got)
	}
}

func (w *world) judge(c *connectFixture) {
	w.t.Helper()
	if err := w.connect.h.Judge(w.ctx, c.flowID); err != nil {
		w.t.Fatalf("could not judge. err: %v", err)
	}
}

// The response of a direct call tells why nothing answered: busy, else declined, else no answer.
func Test_Scenario_response(t *testing.T) {
	tests := []struct {
		name   string
		causes []ari.ChannelCause
		expect ari.ChannelCause
	}{
		{"busy", []ari.ChannelCause{ari.ChannelCauseUserBusy}, ari.ChannelCauseUserBusy},
		{"declined", []ari.ChannelCause{ari.ChannelCauseCallRejected}, ari.ChannelCauseNormalClearing},
		{"no answer", []ari.ChannelCause{ari.ChannelCauseNoAnswer}, ari.ChannelCauseNoAnswer},
		{"other failure", []ari.ChannelCause{ari.ChannelCauseNetworkOutOfOrder}, ari.ChannelCauseNoAnswer},
		{"busy wins", []ari.ChannelCause{ari.ChannelCauseCallRejected, ari.ChannelCauseUserBusy, ari.ChannelCauseNoAnswer}, ari.ChannelCauseUserBusy},
		{"declined wins over no answer", []ari.ChannelCause{ari.ChannelCauseNoAnswer, ari.ChannelCauseCallRejected}, ari.ChannelCauseNormalClearing},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			c := w.newConnect(true)
			legs := w.dial(c, len(tt.causes), w.extension(len(tt.causes)))

			for i, cause := range tt.causes {
				w.checkNotReleased(t, c)
				w.end(legs[i], cause)
			}

			w.checkResponse(t, c, tt.expect)
		})
	}
}

// An agent is dialed through a chain of groupcalls.
func Test_Scenario_agent(t *testing.T) {
	t.Run("nested groupcall", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(true)
		legs := w.dial(c, 2, w.agent(w.extension(1), w.extension(1)))

		w.end(legs[0], ari.ChannelCauseUserBusy)
		w.awaitGroupcall() // the agent groupcall is told by the ended extension groupcall
		w.wait()
		w.checkNotReleased(t, c)

		w.end(legs[1], ari.ChannelCauseNoAnswer)
		w.awaitGroupcall()
		w.wait()
		w.checkResponse(t, c, ari.ChannelCauseUserBusy)
	})

	t.Run("nothing to ring", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(true)
		w.dial(c, 0, w.agent())
		w.checkResponse(t, c, ari.ChannelCauseNoAnswer)
	})
}

func Test_Scenario_directLegs(t *testing.T) {
	sip := commonaddress.Address{Type: commonaddress.TypeSIP, Target: "sip:someone@test"}

	// the legs are created by the create calls request itself, so they are added here and recorded as the request
	// records them.
	setup := func(t *testing.T, count int) (*world, *connectFixture, []uuid.UUID) {
		w := newWorld(t)
		c := w.newConnect(false)
		legs := []uuid.UUID{}
		for range count {
			legs = append(legs, w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, sip).ID)
		}
		w.connect.h.Start(w.ctx, c.master.ID, c.flowID, legs, nil, 0)
		w.wait()
		return w, c, legs
	}

	t.Run("single leg", func(t *testing.T) {
		w, c, legs := setup(t, 1)
		w.checkNotReleased(t, c)
		w.end(legs[0], ari.ChannelCauseCallRejected)
		if !w.released(c) {
			t.Errorf("the connect was not released")
		}
	})

	t.Run("several destinations", func(t *testing.T) {
		w, c, legs := setup(t, 2)
		w.end(legs[0], ari.ChannelCauseUserBusy)
		w.checkNotReleased(t, c)
		w.end(legs[1], ari.ChannelCauseUserBusy)
		if !w.released(c) {
			t.Errorf("the connect was not released")
		}
	})

	t.Run("a destination whose channel could not be created stays dialing and is not waited for", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		left := w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, sip)
		if err := w.db.CallSetStatus(w.ctx, left.ID, call.StatusDialing); err != nil {
			t.Fatalf("could not set the status. err: %v", err)
		}
		leg := w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, sip)
		w.connect.h.Start(w.ctx, c.master.ID, c.flowID, []uuid.UUID{leg.ID}, nil, 0)
		w.wait()

		w.end(leg.ID, ari.ChannelCauseUserBusy)
		if !w.released(c) {
			t.Errorf("the connect was not released")
		}
	})

	t.Run("a leg ended before the record was written", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		leg := w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, sip)
		w.end(leg.ID, ari.ChannelCauseUserBusy)
		w.checkNotReleased(t, c)

		w.connect.h.Start(w.ctx, c.master.ID, c.flowID, []uuid.UUID{leg.ID}, nil, 0)
		w.wait()
		if !w.released(c) {
			t.Errorf("the connect was not released")
		}
	})

	t.Run("a tel leg which dials the next route keeps the caller", func(t *testing.T) {
		w, c, legs := setup(t, 1)
		if err := w.db.CallSetStatus(w.ctx, legs[0], call.StatusDialing); err != nil {
			t.Fatalf("could not set the status. err: %v", err)
		}
		w.judge(c)
		w.checkNotReleased(t, c)
	})

	t.Run("a request without connect records nothing", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		if _, _, err := w.callH.CreateCallsOutgoing(w.ctx, w.customerID, c.flowID, c.master.ID, c.source, []commonaddress.Address{w.extension(1)}, false, false, "", nil, nil, 0); err != nil {
			t.Fatalf("could not create the calls. err: %v", err)
		}
		leg := <-w.created
		w.wait()
		w.end(leg, ari.ChannelCauseCallRejected)
		w.checkNotReleased(t, c)
	})
}

// Each case is one reason to keep the caller as it is although the only leg has been rejected.
func Test_Scenario_keep(t *testing.T) {
	leg := commonaddress.Address{Type: commonaddress.TypeSIP, Target: "sip:someone@test"}

	tests := []struct {
		name   string
		change func(w *world, c *connectFixture, legID uuid.UUID)
	}{
		{"a leg was answered before it ended", func(w *world, _ *connectFixture, legID uuid.UUID) {
			if err := w.db.CallSetStatusProgressing(w.ctx, legID); err != nil {
				w.t.Fatalf("err: %v", err)
			}
		}},
		{"the caller is not active anymore", func(w *world, c *connectFixture, _ uuid.UUID) {
			if err := w.db.CallSetStatus(w.ctx, c.master.ID, call.StatusTerminating); err != nil {
				w.t.Fatalf("err: %v", err)
			}
		}},
		{"the caller moved to another action", func(w *world, c *connectFixture, _ uuid.UUID) {
			if err := w.db.CallSetActionAndActionNextHold(w.ctx, c.master.ID, &fmaction.Action{ID: uuid.Must(uuid.NewV4()), Type: fmaction.TypeTalk}, false); err != nil {
				w.t.Fatalf("err: %v", err)
			}
		}},
		{"the confbridge must not auto leave (blind transfer)", func(w *world, c *connectFixture, _ uuid.UUID) {
			if err := w.db.ConfbridgeSetFlags(w.ctx, c.confbridge.ID, []confbridge.Flag{confbridge.FlagNoAutoLeave}); err != nil {
				w.t.Fatalf("err: %v", err)
			}
		}},
		{"the confbridge of a queue", func(w *world, c *connectFixture, _ uuid.UUID) {
			if err := w.db.ConfbridgeUpdate(w.ctx, c.confbridge.ID, map[confbridge.Field]any{confbridge.FieldReferenceType: confbridge.ReferenceTypeQueue}); err != nil {
				w.t.Fatalf("err: %v", err)
			}
		}},
		{"somebody else is in the confbridge", func(w *world, c *connectFixture, _ uuid.UUID) {
			if err := w.db.ConfbridgeUpdate(w.ctx, c.confbridge.ID, map[confbridge.Field]any{confbridge.FieldChannelCallIDs: map[string]uuid.UUID{"other-channel": uuid.Must(uuid.NewV4())}}); err != nil {
				w.t.Fatalf("err: %v", err)
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			c := w.newConnect(true)
			legID := w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, leg).ID
			w.connect.h.Start(w.ctx, c.master.ID, c.flowID, []uuid.UUID{legID}, nil, 0)
			w.wait()

			tt.change(w, c, legID)
			w.end(legID, ari.ChannelCauseCallRejected)

			w.checkNotReleased(t, c)
		})
	}

	t.Run("the caller already reached the join action", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		legID := w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, leg).ID
		w.connect.h.Start(w.ctx, c.master.ID, c.flowID, []uuid.UUID{legID}, nil, 0)
		w.wait()

		if err := w.db.CallSetActionAndActionNextHold(w.ctx, c.master.ID, &fmaction.Action{
			ID:     uuid.Must(uuid.NewV4()),
			Type:   fmaction.TypeConfbridgeJoin,
			Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{ConfbridgeID: c.confbridge.ID}),
		}, false); err != nil {
			t.Fatalf("err: %v", err)
		}
		w.end(legID, ari.ChannelCauseCallRejected)

		if !w.released(c) {
			t.Errorf("the connect was not released")
		}
	})
}

// The same end can be processed again, here or by another replica. The caller is released only once.
func Test_Scenario_repeated(t *testing.T) {
	w := newWorld(t)
	c := w.newConnect(true)
	legs := w.dial(c, 1, w.extension(1))
	w.end(legs[0], ari.ChannelCauseUserBusy)

	// the caller channel is ending: the call is terminating.
	other := wireConnect(w, w.req)
	w.judge(c)
	if err := other.h.Judge(w.ctx, c.flowID); err != nil {
		t.Fatalf("could not judge. err: %v", err)
	}
	w.wait()

	w.checkResponse(t, c, ari.ChannelCauseUserBusy)
}
