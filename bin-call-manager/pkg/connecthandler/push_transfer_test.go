package connecthandler_test

import (
	"context"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

func (w *world) legConnect(direct bool) (*connectFixture, uuid.UUID) {
	w.t.Helper()
	c := w.newConnect(direct)
	leg := w.addLeg(uuid.Must(uuid.NewV4()), c.flowID, c.master.ID, uuid.Nil, commonaddress.Address{Type: commonaddress.TypeSIP, Target: "sip:someone@test"})
	w.connect.h.Start(w.ctx, c.master.ID, c.flowID, []uuid.UUID{leg.ID}, nil)
	w.wait()
	return c, leg.ID
}

func (w *world) pushSession(c *connectFixture) uuid.UUID {
	w.t.Helper()
	s := &pushring.Session{
		ID:            uuid.Must(uuid.NewV4()),
		CustomerID:    w.customerID,
		ConfbridgeID:  c.confbridge.ID,
		MasterCallID:  c.master.ID,
		FlowID:        c.flowID,
		State:         pushring.StateRinging,
		SIPRegistered: true,
	}
	if err := w.cache.PushRingSessionCreate(w.ctx, s); err != nil {
		w.t.Fatalf("could not create the session. err: %v", err)
	}
	return s.ID
}

func (w *world) withPushRing(t *testing.T) *pushringhandler.MockPushRingHandler {
	push := pushringhandler.NewMockPushRingHandler(gomock.NewController(t))
	w.connect = wireConnectWith(w, w.req, push)
	return push
}

func Test_Scenario_pushRing(t *testing.T) {
	t.Run("a ringing window keeps the caller, and the end of every push releases it", func(t *testing.T) {
		w := newWorld(t)
		push := w.withPushRing(t)
		c, leg := w.legConnect(false)
		sessionID := w.pushSession(c)

		w.end(leg, ari.ChannelCauseCallRejected)
		w.checkNotReleased(t, c)

		if _, err := w.cache.PushRingFailed(w.ctx, sessionID); err != nil {
			t.Fatalf("err: %v", err)
		}
		push.EXPECT().Close(gomock.Any(), sessionID).Return(nil)
		w.connect.h.LegEnded(w.ctx, c.flowID) // the push ring handler tells it
		w.wait()

		if !w.released(c) {
			t.Errorf("the connect was not released")
		}
	})

	t.Run("the pushes failed before the last leg ended, and the direct caller is ended before the session is closed", func(t *testing.T) {
		w := newWorld(t)
		push := w.withPushRing(t)
		c, leg := w.legConnect(true)
		sessionID := w.pushSession(c)
		if _, err := w.cache.PushRingFailed(w.ctx, sessionID); err != nil {
			t.Fatalf("err: %v", err)
		}
		w.connect.h.LegEnded(w.ctx, c.flowID)
		w.wait()
		w.checkNotReleased(t, c)

		push.EXPECT().Close(gomock.Any(), sessionID).DoAndReturn(func(context.Context, uuid.UUID) error {
			if got := w.masterHangups(c); len(got) != 1 {
				t.Errorf("the session was closed before the caller was ended. hangups: %v", got)
			}
			return nil
		})
		w.end(leg, ari.ChannelCauseUserBusy)

		w.checkResponse(t, c, ari.ChannelCauseUserBusy)
	})

	t.Run("a closed window belongs to the push ring logic", func(t *testing.T) {
		w := newWorld(t)
		w.withPushRing(t)
		c, leg := w.legConnect(true)
		sessionID := w.pushSession(c)
		if _, err := w.cache.PushRingClose(w.ctx, sessionID); err != nil {
			t.Fatalf("err: %v", err)
		}

		w.end(leg, ari.ChannelCauseUserBusy)
		w.checkNotReleased(t, c)
	})
}

// An attended transfer rings the transferee into the confbridge of the connect.
func Test_Scenario_attendedTransfer(t *testing.T) {
	tests := []struct {
		name     string
		flowType fmflow.Type
		released bool
	}{
		{"a pending transfer keeps the confbridge", fmflow.TypeTransfer, false},
		{"another groupcall of the caller does not", fmflow.TypeFlow, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			c, leg := w.legConnect(false)

			f := &fmflow.Flow{
				Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())},
				Type:     tt.flowType,
				Actions: []fmaction.Action{
					{Type: fmaction.TypeConfbridgeJoin, Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{ConfbridgeID: c.confbridge.ID})},
				},
			}
			w.mu.Lock()
			w.flows[f.ID] = f
			w.mu.Unlock()
			if err := w.db.GroupcallCreate(w.ctx, &groupcall.Groupcall{
				Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: w.customerID},
				FlowID:   f.ID,
				Source:   &c.source,
				Status:   groupcall.StatusProgressing,
			}); err != nil {
				t.Fatalf("err: %v", err)
			}

			w.end(leg, ari.ChannelCauseCallRejected)

			if got := w.released(c); got != tt.released {
				t.Errorf("wrong release. expect: %t, got: %t", tt.released, got)
			}
		})
	}
}

// The caller of a direct call is ended with the response before anything can move it on, so the later end of its
// activeflow does not replace the response.
func Test_Scenario_order(t *testing.T) {
	t.Run("the response is sent before the confbridge ends", func(t *testing.T) {
		w := newWorld(t)
		c, leg := w.legConnect(true)

		hung := false
		w.connect.h.SetHangup(func(ctx context.Context, id uuid.UUID, cause ari.ChannelCause) error {
			if w.released(c) {
				t.Errorf("the confbridge was terminated before the caller was ended")
			}
			hung = true
			_, err := w.callH.HangingUp(ctx, id, "busy")
			return err
		})
		w.end(leg, ari.ChannelCauseUserBusy)

		if !hung || !w.released(c) {
			t.Errorf("wrong result. hung: %t, released: %t", hung, w.released(c))
		}
	})

	t.Run("a stop of the activeflow afterwards does not hang up again", func(t *testing.T) {
		w := newWorld(t)
		c, leg := w.legConnect(true)
		w.end(leg, ari.ChannelCauseUserBusy)

		if _, err := w.callH.HangingUp(w.ctx, c.master.ID, "normal"); err != nil {
			t.Fatalf("err: %v", err)
		}
		w.checkResponse(t, c, ari.ChannelCauseUserBusy)
	})

	t.Run("a second judgement runs while the first one releases", func(t *testing.T) {
		w := newWorld(t)
		c, leg := w.legConnect(true)

		other := connecthandler.NewConnectHandler(w.req, w.db, w.cache, w.channelH, w.confbH, nil)
		other.SetHangup(func(ctx context.Context, id uuid.UUID, _ ari.ChannelCause) error {
			t.Errorf("the caller was ended twice")
			return nil
		})
		w.connect.h.SetHangup(func(ctx context.Context, id uuid.UUID, _ ari.ChannelCause) error {
			_, err := w.callH.HangingUp(ctx, id, "busy")
			if errJudge := other.Judge(ctx, c.flowID); errJudge != nil {
				t.Errorf("err: %v", errJudge)
			}
			return err
		})
		w.end(leg, ari.ChannelCauseUserBusy)

		if got := w.masterHangups(c); len(got) != 1 {
			t.Errorf("wrong number of hang ups. got: %v", got)
		}
	})

	t.Run("a caller which has not joined cannot join a released connect", func(t *testing.T) {
		w := newWorld(t)
		c, leg := w.legConnect(false)
		w.end(leg, ari.ChannelCauseUserBusy)

		if err := w.confbH.Join(w.ctx, c.confbridge.ID, c.master.ID); err == nil {
			t.Errorf("the join succeeded, so the caller would not move to its next action")
		}
	})

	t.Run("an answer of another leg keeps the connect", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		legs := w.dial(c, 2, w.extension(2))
		if err := w.db.CallSetStatusProgressing(w.ctx, legs[0]); err != nil {
			t.Fatalf("err: %v", err)
		}

		w.end(legs[1], ari.ChannelCauseUserBusy)
		w.checkNotReleased(t, c)
	})

	t.Run("a caller without a master call records nothing", func(t *testing.T) {
		w := newWorld(t)
		c := w.newConnect(false)
		if _, _, err := w.callH.CreateCallsOutgoing(w.ctx, w.customerID, c.flowID, uuid.Nil, c.source, []commonaddress.Address{w.extension(1)}, false, true, "", nil, nil, 0); err != nil {
			t.Fatalf("err: %v", err)
		}
		<-w.created
		w.wait()
		if got, err := w.cache.ConnectWaitGet(w.ctx, c.flowID); err != nil || got != nil {
			t.Errorf("wrong record. got: %v, err: %v", got, err)
		}
	})
}
