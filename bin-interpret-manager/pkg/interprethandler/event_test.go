package interprethandler

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmstreaming "monorepo/bin-transcribe-manager/models/streaming"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
)

// expectSessionOfCall makes the call resolve to the row.
func (fx *fixture) expectSessionOfCall(callID uuid.UUID, row *interpret.Interpret) {
	fx.cache.EXPECT().CallSessionGet(gomock.Any(), callID).Return(row.ID, nil)
	fx.db.EXPECT().InterpretGet(gomock.Any(), row.ID).Return(row, nil)
}

// expectSessionsOfConfbridge makes the confbridge set resolve to the rows.
func (fx *fixture) expectSessionsOfConfbridge(cbID uuid.UUID, rows ...*interpret.Interpret) {
	ids := []uuid.UUID{}
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), cbID).Return(ids, nil)
	fx.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), cbID).Return([]uuid.UUID{}, nil).AnyTimes()
	for _, row := range rows {
		fx.db.EXPECT().InterpretGet(gomock.Any(), row.ID).Return(row, nil)
	}
}

// expectSessionOfConfbridge makes the confbridge resolve to the one row.
func (fx *fixture) expectSessionOfConfbridge(cbID uuid.UUID, row *interpret.Interpret) {
	fx.expectSessionsOfConfbridge(cbID, row)
}

// expectEndOf expects the transition of the session to ending with the reason. The compare and set is
// answered with "lost" so that no background cleanup starts and the test stays deterministic.
func (fx *fixture) expectEndOf(id uuid.UUID, reason interpret.EndReason) {
	fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), id,
		[]interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing},
		interpret.StatusEnding, reason, gomock.Any()).Return(false, nil)
}

// expectEnd expects the end of the test session.
func (fx *fixture) expectEnd(reason interpret.EndReason) {
	fx.expectEndOf(idSession, reason)
}

// expectNoUnbound expects the lookup of the unbound peer rows of the call, with no rows.
func (fx *fixture) expectNoUnbound(callID uuid.UUID) {
	fx.db.EXPECT().InterpretListUnboundByPeerCall(gomock.Any(), callID).Return(nil, nil)
}

// testUnboundRow returns a peer row that waits for its call: no call, the origin call as the reference.
func testUnboundRow(id uuid.UUID) *interpret.Interpret {
	r := testRow(interpret.StatusInitiating)
	r.ID = id
	r.CallID = uuid.Nil
	r.PeerCallID = idOriginCall
	r.Language = "es-ES"
	r.PeerLanguage = "en-US"

	return r
}

func Test_sessionLookups_errors(t *testing.T) {
	boom := errors.New("redis down")

	t.Run("call lookup error", func(t *testing.T) {
		fx := newFixture(t)
		fx.expectNoUnbound(idOriginCall)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, boom)
		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("call without session", func(t *testing.T) {
		fx := newFixture(t)
		fx.expectNoUnbound(idOriginCall)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, cachehandler.ErrNotFound)
		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("row read error", func(t *testing.T) {
		fx := newFixture(t)
		fx.expectNoUnbound(idOriginCall)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(idSession, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)
		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("confbridge lookup error", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return(nil, boom)
		if err := fx.h.EventCMConfbridgeTerminated(context.Background(), &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("confbridge without session", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil)
		fx.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil).AnyTimes()
		if err := fx.h.EventCMConfbridgeTerminated(context.Background(), &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("a member whose row is gone is skipped, a read error is returned", func(t *testing.T) {
		fx := newFixture(t)
		gone := tid(81)
		fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{gone, idSession}, nil)
		fx.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil).AnyTimes()
		fx.db.EXPECT().InterpretGet(gomock.Any(), gone).Return(nil, dbhandler.ErrNotFound)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil)
		fx.expectEnd(interpret.EndReasonStructureChanged)
		if err := fx.h.EventCMConfbridgeTerminated(context.Background(), &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}

		fx2 := newFixture(t)
		fx2.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{idSession}, nil)
		fx2.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil).AnyTimes()
		fx2.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)
		if err := fx2.h.EventCMConfbridgeTerminated(context.Background(), &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

func Test_EventCMCallHangup(t *testing.T) {
	tests := []struct {
		name string

		status   interpret.Status
		expectEn bool
	}{
		{"initiating session of the call", interpret.StatusInitiating, true},
		{"starting", interpret.StatusStarting, true},
		{"progressing", interpret.StatusProgressing, true},
		{"ending is left to its owner", interpret.StatusEnding, false},
		{"ended", interpret.StatusEnded, false},
		{"failed", interpret.StatusFailed, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.expectNoUnbound(idOriginCall)
			fx.expectSessionOfCall(idOriginCall, testRow(tt.status))
			if tt.expectEn {
				fx.expectEnd(interpret.EndReasonCallHangup)
			}

			if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}

	t.Run("a session of an initiating origin is not ended by the hangup of its other call", func(t *testing.T) {
		// the other call holds no key of this session, so the lookup of its session finds nothing
		fx := newFixture(t)
		fx.expectNoUnbound(idPeerCall)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idPeerCall).Return(uuid.Nil, cachehandler.ErrNotFound)
		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idPeerCall, cmcall.StatusHangup)); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("a key holder that is not bound to the call is not ended", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusProgressing)
		row.CallID = tid(55)
		fx.expectNoUnbound(idOriginCall)
		fx.expectSessionOfCall(idOriginCall, row)
		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})
}

// The hangup of the origin call ends the peer rows that wait for their call, also when no session has the
// origin call (interpret_speakers = peer). The lookup of the unbound rows runs before the session lookup.
func Test_EventCMCallHangup_unboundPeerRow(t *testing.T) {
	unbound := testUnboundRow(tid(90))

	t.Run("peer only connect: no session on the origin call", func(t *testing.T) {
		fx := newFixture(t)
		gomock.InOrder(
			fx.db.EXPECT().InterpretListUnboundByPeerCall(gomock.Any(), idOriginCall).Return([]*interpret.Interpret{unbound}, nil),
			fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, cachehandler.ErrNotFound),
		)
		fx.expectEndOf(unbound.ID, interpret.EndReasonCallHangup)

		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("both sessions: the origin session and the unbound peer row end", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretListUnboundByPeerCall(gomock.Any(), idOriginCall).Return([]*interpret.Interpret{unbound}, nil)
		fx.expectEndOf(unbound.ID, interpret.EndReasonCallHangup)
		fx.expectSessionOfCall(idOriginCall, testRow(interpret.StatusInitiating))
		fx.expectEnd(interpret.EndReasonCallHangup)

		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("a failing lookup is returned and the session of the call still ends", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("db down")
		fx.db.EXPECT().InterpretListUnboundByPeerCall(gomock.Any(), idOriginCall).Return(nil, boom)
		fx.expectSessionOfCall(idOriginCall, testRow(interpret.StatusProgressing))
		fx.expectEnd(interpret.EndReasonCallHangup)

		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("a failing end of the unbound row is returned", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("cas failed")
		fx.db.EXPECT().InterpretListUnboundByPeerCall(gomock.Any(), idOriginCall).Return([]*interpret.Interpret{unbound}, nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), unbound.ID, gomock.Any(), interpret.StatusEnding, interpret.EndReasonCallHangup, gomock.Any()).Return(false, boom)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, cachehandler.ErrNotFound)

		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("a session lookup error is returned", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("redis down")
		fx.expectNoUnbound(idOriginCall)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idOriginCall).Return(uuid.Nil, boom)

		if err := fx.h.EventCMCallHangup(context.Background(), mkCall(idOriginCall, cmcall.StatusHangup)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})
}

func Test_EventCMConfbridgeLeaved(t *testing.T) {
	tests := []struct {
		name string

		status   interpret.Status
		leaved   uuid.UUID
		callGet  func(fx *fixture) // how the leaved call is read for the reason
		expect   interpret.EndReason
		expectNo bool
	}{
		{name: "initiating ignores the leave", status: interpret.StatusInitiating, leaved: idOriginCall, expectNo: true},
		{name: "ending ignores the leave", status: interpret.StatusEnding, leaved: idOriginCall, expectNo: true},
		{name: "ended ignores the leave", status: interpret.StatusEnded, leaved: idOriginCall, expectNo: true},
		{name: "a third call that leaves is ignored", status: interpret.StatusProgressing, leaved: tid(50), expectNo: true},
		{
			name: "own call leaves and is hung up", status: interpret.StatusProgressing, leaved: idOriginCall,
			callGet: func(fx *fixture) {
				fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(mkCall(idOriginCall, cmcall.StatusHangup), nil)
			},
			expect: interpret.EndReasonCallHangup,
		},
		{
			name: "peer_call_id leaves and is still up (moved away)", status: interpret.StatusProgressing, leaved: idPeerCall,
			callGet: func(fx *fixture) {
				fx.req.EXPECT().CallV1CallGet(gomock.Any(), idPeerCall).Return(mkCall(idPeerCall, cmcall.StatusProgressing), nil)
			},
			expect: interpret.EndReasonStructureChanged,
		},
		{
			name: "starting session, leaved call cannot be read", status: interpret.StatusStarting, leaved: idPeerCall,
			callGet: func(fx *fixture) {
				fx.req.EXPECT().CallV1CallGet(gomock.Any(), idPeerCall).Return(nil, errors.New("boom"))
			},
			expect: interpret.EndReasonStructureChanged,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.expectSessionOfConfbridge(idConfbridge, testRow(tt.status))
			if !tt.expectNo {
				tt.callGet(fx)
				fx.expectEnd(tt.expect)
			}

			e := &cmconfbridge.EventConfbridgeLeaved{
				Confbridge:   cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}},
				LeavedCallID: tt.leaved,
			}
			if err := fx.h.EventCMConfbridgeLeaved(context.Background(), e); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// One event is applied to every session of the confbridge: the leave of a call of a connect ends both
// sessions (the structure rule), each with its own end, and the early media leg of an initiating
// multi destination connect ends none.
func Test_EventCMConfbridgeLeaved_twoSessions(t *testing.T) {
	originRow := testRow(interpret.StatusProgressing)
	peerRow := testPeerRowMedia(interpret.StatusProgressing)
	peerRow.ID = tid(91)

	leave := func(callID uuid.UUID) *cmconfbridge.EventConfbridgeLeaved {
		return &cmconfbridge.EventConfbridgeLeaved{
			Confbridge:   cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}},
			LeavedCallID: callID,
		}
	}

	t.Run("both running sessions end by the same leave", func(t *testing.T) {
		fx := newFixture(t)
		fx.expectSessionsOfConfbridge(idConfbridge, originRow, peerRow)
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), idPeerCall).Return(mkCall(idPeerCall, cmcall.StatusProgressing), nil).Times(2)
		fx.expectEndOf(originRow.ID, interpret.EndReasonStructureChanged)
		fx.expectEndOf(peerRow.ID, interpret.EndReasonStructureChanged)

		if err := fx.h.EventCMConfbridgeLeaved(context.Background(), leave(idPeerCall)); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("initiating sessions ignore the leave of an early media leg", func(t *testing.T) {
		// strict mocks: no end, no call read. The origin row is initiating and the peer row is unbound
		// and only retries its bind in the background
		fx := newFixture(t)
		o := testRow(interpret.StatusInitiating)
		u := testUnboundRow(tid(92))
		fx.expectSessionsOfConfbridge(idConfbridge, o, u)
		done := make(chan struct{})
		// the bind retry of the unbound row: the row is read again and found bound by someone else
		fx.db.EXPECT().InterpretGet(gomock.Any(), u.ID).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*interpret.Interpret, error) {
			onceCloser(done)()
			return testRow(interpret.StatusProgressing), nil
		})

		if err := fx.h.EventCMConfbridgeLeaved(context.Background(), leave(tid(93))); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
		waitDone(t, done)
	})

	t.Run("a failing end is returned and the other session still ends", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("cas failed")
		fx.expectSessionsOfConfbridge(idConfbridge, originRow, peerRow)
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), idPeerCall).Return(mkCall(idPeerCall, cmcall.StatusProgressing), nil).Times(2)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), originRow.ID, gomock.Any(), interpret.StatusEnding, gomock.Any(), gomock.Any()).Return(false, boom)
		fx.expectEndOf(peerRow.ID, interpret.EndReasonStructureChanged)

		if err := fx.h.EventCMConfbridgeLeaved(context.Background(), leave(idPeerCall)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("lookup error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("redis down")
		fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return(nil, boom)
		if err := fx.h.EventCMConfbridgeLeaved(context.Background(), leave(idPeerCall)); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})
}

func Test_EventCMConfbridgeTerminated(t *testing.T) {
	tests := []struct {
		name   string
		status interpret.Status
		expect bool
	}{
		{"initiating", interpret.StatusInitiating, true},
		{"starting", interpret.StatusStarting, true},
		{"progressing", interpret.StatusProgressing, true},
		{"ending", interpret.StatusEnding, false},
		{"ended", interpret.StatusEnded, false},
		{"failed", interpret.StatusFailed, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.expectSessionOfConfbridge(idConfbridge, testRow(tt.status))
			if tt.expect {
				fx.expectEnd(interpret.EndReasonStructureChanged)
			}

			cb := &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}
			if err := fx.h.EventCMConfbridgeTerminated(context.Background(), cb); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}

	t.Run("every session is ended, the initiating and the unbound one too", func(t *testing.T) {
		fx := newFixture(t)
		o := testRow(interpret.StatusInitiating)
		u := testUnboundRow(tid(94))
		p := testPeerRowMedia(interpret.StatusProgressing)
		p.ID = tid(95)
		fx.expectSessionsOfConfbridge(idConfbridge, o, u, p)
		fx.expectEndOf(o.ID, interpret.EndReasonStructureChanged)
		fx.expectEndOf(u.ID, interpret.EndReasonStructureChanged)
		fx.expectEndOf(p.ID, interpret.EndReasonStructureChanged)

		cb := &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}
		if err := fx.h.EventCMConfbridgeTerminated(context.Background(), cb); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("a failing end is returned and the others still end", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("cas failed")
		a := testRow(interpret.StatusProgressing)
		b := testPeerRowMedia(interpret.StatusProgressing)
		b.ID = tid(96)
		fx.expectSessionsOfConfbridge(idConfbridge, a, b)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), a.ID, gomock.Any(), interpret.StatusEnding, gomock.Any(), gomock.Any()).Return(false, boom)
		fx.expectEndOf(b.ID, interpret.EndReasonStructureChanged)

		cb := &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}
		if err := fx.h.EventCMConfbridgeTerminated(context.Background(), cb); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})
}

func Test_EventCMCallProgressing_and_Joined(t *testing.T) {
	cb := &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}
	joined := &cmconfbridge.EventConfbridgeJoined{Confbridge: *cb, JoinedCallID: idOriginCall}
	progressing := mkCall(idOriginCall, cmcall.StatusProgressing)

	run := map[string]func(h *interpretHandler) error{
		"call progressing": func(h *interpretHandler) error { return h.EventCMCallProgressing(context.Background(), progressing) },
		"confbridge joined": func(h *interpretHandler) error {
			return h.EventCMConfbridgeJoined(context.Background(), joined)
		},
	}

	for name, fn := range run {
		t.Run(name+" promotes an initiating session in the background", func(t *testing.T) {
			fx := newFixture(t)
			fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{idSession}, nil)
			fx.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil).AnyTimes()
			done := make(chan struct{})
			finish := onceCloser(done)
			gomock.InOrder(
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusInitiating), nil),
				// the promotion reads the row again and finds it already promoted by another replica
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*interpret.Interpret, error) {
					finish()
					return testRow(interpret.StatusProgressing), nil
				}),
			)

			if err := fn(fx.h); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			waitDone(t, done)
		})

		t.Run(name+" tries to bind an unbound peer row in the background", func(t *testing.T) {
			fx := newFixture(t)
			u := testUnboundRow(tid(97))
			fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{u.ID}, nil)
			fx.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil).AnyTimes()
			done := make(chan struct{})
			finish := onceCloser(done)
			gomock.InOrder(
				fx.db.EXPECT().InterpretGet(gomock.Any(), u.ID).Return(u, nil),
				fx.db.EXPECT().InterpretGet(gomock.Any(), u.ID).Return(u, nil),
				// only one call is joined: the condition does not hold and nothing is bound
				fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), idConfbridge).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*cmconfbridge.Confbridge, error) {
					finish()
					return cbConnect(map[string]uuid.UUID{"a": idOriginCall}), nil
				}),
			)

			if err := fn(fx.h); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			waitDone(t, done)
		})

		t.Run(name+" ignores a session that is not initiating", func(t *testing.T) {
			fx := newFixture(t)
			fx.expectSessionOfConfbridge(idConfbridge, testRow(interpret.StatusProgressing))
			if err := fn(fx.h); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})

		t.Run(name+" ignores a confbridge without session", func(t *testing.T) {
			fx := newFixture(t)
			fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil)
			fx.cache.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), idConfbridge).Return([]uuid.UUID{}, nil).AnyTimes()
			if err := fn(fx.h); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})

		t.Run(name+" returns the lookup error", func(t *testing.T) {
			fx := newFixture(t)
			boom := errors.New("redis down")
			fx.cache.EXPECT().ConfbridgeSetMembers(gomock.Any(), idConfbridge).Return(nil, boom)
			if err := fn(fx.h); !errors.Is(err, boom) {
				t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
			}
		})
	}

	t.Run("call progressing without confbridge does nothing", func(t *testing.T) {
		fx := newFixture(t)
		c := mkCall(idOriginCall, cmcall.StatusProgressing)
		c.ConfbridgeID = uuid.Nil
		if err := fx.h.EventCMCallProgressing(context.Background(), c); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

func Test_transcribeLost(t *testing.T) {
	active := &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive}
	retiring := &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateRetiring}

	tests := []struct {
		name string

		value  *cachehandler.TranscribeValue
		status interpret.Status

		call *cmcall.Call // the session call as call-manager reports it. nil: it cannot be read

		expect interpret.EndReason // empty: no end
	}{
		{name: "active transcribe stopped, call fine", value: active, status: interpret.StatusProgressing,
			call: mkCall(idOriginCall, cmcall.StatusProgressing), expect: interpret.EndReasonFailure},
		{name: "call hung up first", value: active, status: interpret.StatusProgressing,
			call: mkCall(idOriginCall, cmcall.StatusHangup), expect: interpret.EndReasonCallHangup},
		{name: "call cannot be read", value: active, status: interpret.StatusProgressing, expect: interpret.EndReasonFailure},
		{name: "retiring transcribe is ignored", value: retiring, status: interpret.StatusProgressing},
		{name: "starting session is ignored", value: active, status: interpret.StatusStarting},
		{name: "ending session is ignored", value: active, status: interpret.StatusEnding},
		{name: "ended session is ignored", value: active, status: interpret.StatusEnded},
	}

	events := map[string]func(h *interpretHandler) error{
		"transcribe done": func(h *interpretHandler) error {
			return h.EventTMTranscribeDone(context.Background(), &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: idOriginTr}})
		},
		"streaming stopped": func(h *interpretHandler) error {
			return h.EventTMStreamingStopped(context.Background(), &tmstreaming.Streaming{TranscribeID: idOriginTr})
		},
	}

	for evName, fn := range events {
		for _, tt := range tests {
			t.Run(evName+" "+tt.name, func(t *testing.T) {
				fx := newFixture(t)
				fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(tt.value, nil)
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(tt.status), nil)

				if tt.expect != "" {
					// strict mock: only the session call is read, never the peer call
					if tt.call != nil {
						fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(tt.call, nil)
					} else {
						fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(nil, errors.New("boom"))
					}
					fx.expectEnd(tt.expect)
				}

				if err := fn(fx.h); err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			})
		}
	}

	t.Run("a retired predecessor that is still marked active is ignored", func(t *testing.T) {
		fx := newFixture(t)
		row := testRowMedia(interpret.StatusProgressing)
		row.TranscribeID = tid(70) // the successor
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(active, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		if err := fx.h.EventTMTranscribeDone(context.Background(), &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: idOriginTr}}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("unknown transcribe is ignored", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		fx.cache.EXPECT().TranscribeInGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		if err := fx.h.EventTMTranscribeDone(context.Background(), &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: idOriginTr}}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("cache error is returned", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("redis down")
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
		if err := fx.h.EventTMStreamingStopped(context.Background(), &tmstreaming.Streaming{TranscribeID: idOriginTr}); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("row read error is returned", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("db down")
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(active, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)
		if err := fx.h.EventTMStreamingStopped(context.Background(), &tmstreaming.Streaming{TranscribeID: idOriginTr}); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

func Test_EventTMSpeech(t *testing.T) {
	at := testNow.Add(-2 * time.Second)
	value := &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive}

	t.Run("started with the event time", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(value, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil)
		fx.cache.EXPECT().SpeechStartSet(gomock.Any(), idOriginTr, at).Return(nil)

		if err := fx.h.EventTMSpeechStarted(context.Background(), &tmstreaming.Speech{TranscribeID: idOriginTr, TMEvent: &at}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("ended with the event time", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(value, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil)
		fx.cache.EXPECT().SpeechEndSet(gomock.Any(), idOriginTr, at).Return(nil)

		if err := fx.h.EventTMSpeechEnded(context.Background(), &tmstreaming.Speech{TranscribeID: idOriginTr, TMEvent: &at}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("without event time the receive time is used", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(value, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil)
		before := time.Now()
		fx.cache.EXPECT().SpeechStartSet(gomock.Any(), idOriginTr, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, tm time.Time) error {
			if tm.Before(before) || tm.After(time.Now()) {
				t.Errorf("Wrong match. the time must be about now, got: %v", tm)
			}
			return nil
		})

		if err := fx.h.EventTMSpeechStarted(context.Background(), &tmstreaming.Speech{TranscribeID: idOriginTr}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("unknown transcribe", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		fx.cache.EXPECT().TranscribeInGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		if err := fx.h.EventTMSpeechStarted(context.Background(), &tmstreaming.Speech{TranscribeID: idOriginTr}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		fx.cache.EXPECT().TranscribeInGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		if err := fx.h.EventTMSpeechEnded(context.Background(), &tmstreaming.Speech{TranscribeID: idOriginTr}); err != nil {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("cache error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("redis down")
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
		if err := fx.h.EventTMSpeechEnded(context.Background(), &tmstreaming.Speech{TranscribeID: idOriginTr}); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

func Test_EventCUCustomerDeleted(t *testing.T) {
	customer := &cucustomer.Customer{ID: idCustomer}
	filters := map[interpret.Field]any{interpret.FieldCustomerID: idCustomer, interpret.FieldDeleted: false}

	t.Run("active sessions are ended and every session is deleted", func(t *testing.T) {
		fx := newFixture(t)
		rows := []*interpret.Interpret{}
		for i, st := range []interpret.Status{interpret.StatusProgressing, interpret.StatusEnding, interpret.StatusEnded, interpret.StatusInitiating} {
			r := testRow(st)
			r.ID = tid(200 + i)
			rows = append(rows, r)
		}
		fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), "", filters).Return(rows, nil)

		// only the progressing and initiating sessions are ended. ending and ended are left alone
		for _, r := range []*interpret.Interpret{rows[0], rows[3]} {
			fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), r.ID, gomock.Any(), interpret.StatusEnding, interpret.EndReasonAPIStop, gomock.Any()).Return(false, nil)
		}
		for _, r := range rows {
			fx.db.EXPECT().InterpretDelete(gomock.Any(), r.ID).Return(nil)
			fx.db.EXPECT().InterpretGet(gomock.Any(), r.ID).Return(r, nil)
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretDeleted, r)
		}

		if err := fx.h.EventCUCustomerDeleted(context.Background(), customer); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("list error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("db down")
		fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom)
		if err := fx.h.EventCUCustomerDeleted(context.Background(), customer); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("a failing end and a failing delete do not stop the rest", func(t *testing.T) {
		fx := newFixture(t)
		a, b := testRow(interpret.StatusProgressing), testRow(interpret.StatusEnded)
		a.ID, b.ID = tid(210), tid(211)
		fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return([]*interpret.Interpret{a, b}, nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), a.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(false, errors.New("cas failed"))
		fx.db.EXPECT().InterpretDelete(gomock.Any(), a.ID).Return(errors.New("delete failed"))
		fx.db.EXPECT().InterpretDelete(gomock.Any(), b.ID).Return(nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), b.ID).Return(b, nil)
		fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretDeleted, b)

		if err := fx.h.EventCUCustomerDeleted(context.Background(), customer); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("pages", func(t *testing.T) {
		fx := newFixture(t)
		page1 := make([]*interpret.Interpret, 100)
		base := testNow
		for i := range page1 {
			r := testRow(interpret.StatusEnded)
			r.ID = tid(1000 + i)
			tm := base.Add(-time.Duration(i) * time.Second)
			r.TMCreate = &tm
			page1[i] = r
		}
		last := page1[99].TMCreate
		page2 := []*interpret.Interpret{testRow(interpret.StatusEnded)}
		page2[0].ID = tid(2000)

		token := last.Format("2006-01-02T15:04:05.000000Z")
		gomock.InOrder(
			fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), "", filters).Return(page1, nil),
			fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), token, filters).Return(page2, nil),
		)
		fx.db.EXPECT().InterpretDelete(gomock.Any(), gomock.Any()).Return(nil).Times(101)
		fx.db.EXPECT().InterpretGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*interpret.Interpret, error) {
			r := testRow(interpret.StatusEnded)
			r.ID = id
			return r, nil
		}).Times(101)
		fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretDeleted, gomock.Any()).Times(101)

		if err := fx.h.EventCUCustomerDeleted(context.Background(), customer); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})
}

func Test_eventTime(t *testing.T) {
	at := testNow
	if got := eventTime(&tmstreaming.Speech{TMEvent: &at}); !got.Equal(at) {
		t.Errorf("Wrong match. expect: %v, got: %v", at, got)
	}
	if got := eventTime(&tmstreaming.Speech{}); time.Since(got) > time.Minute || time.Since(got) < 0 {
		t.Errorf("Wrong match. expect: about now, got: %v", got)
	}
	_ = fmt.Sprint()
}
