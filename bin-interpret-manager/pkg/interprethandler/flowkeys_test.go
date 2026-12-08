package interprethandler

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cerrors "monorepo/bin-common-handler/models/errors"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

// ---------------------------------------------------------------------------
// the flow keys (AC15): the order, the conflicts, the stale holders, the legacy rows
// ---------------------------------------------------------------------------

// keyedRow is a new session on the origin call that has not taken its keys yet.
func keyedRow(id uuid.UUID, call uuid.UUID, peer uuid.UUID, direction interpret.Direction) *interpret.Interpret {
	r := testRow(interpret.StatusInitiating)
	r.ID = id
	r.CallID = call
	r.PeerCallID = peer
	r.Direction = direction

	return r
}

var (
	idHolder = tid(150) // the session that holds a flow key
	idNew    = tid(151)
)

func Test_acquireFlows_staleHolder(t *testing.T) {
	boom := errors.New("db down")
	deleted := testNow.Add(-time.Hour)

	tests := []struct {
		name string

		holderRow *interpret.Interpret // nil: the holder has no row
		age       time.Duration
		getErr    error

		expectTaken bool
	}{
		{name: "an ended holder is stale", holderRow: testRow(interpret.StatusEnded), expectTaken: true},
		{name: "a failed holder is stale", holderRow: testRow(interpret.StatusFailed), expectTaken: true},
		{name: "a soft deleted holder is stale", holderRow: func() *interpret.Interpret {
			r := testRow(interpret.StatusEnding)
			r.TMDelete = &deleted
			return r
		}(), expectTaken: true},
		{name: "a progressing holder is live", holderRow: testRow(interpret.StatusProgressing)},
		{name: "an initiating holder is live", holderRow: testRow(interpret.StatusInitiating)},
		{name: "an ending holder is live (its cleanup releases the key)", holderRow: testRow(interpret.StatusEnding)},
		{name: "a holder without a row is live while the key is young", age: 59 * time.Second},
		{name: "a holder without a row at the age limit is live", age: flowStaleAge},
		{name: "a holder without a row is stale when the key is old", age: flowStaleAge + time.Second, expectTaken: true},
		{name: "the last resort of the lifetime", age: 5 * time.Hour, expectTaken: true},
		{name: "an error while reading the holder is a conflict", holderRow: testRow(interpret.StatusEnded), getErr: boom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t)
			if tt.holderRow != nil {
				tt.holderRow.ID = idHolder
				dfx.fdb.rows[idHolder] = tt.holderRow
			}
			dfx.fc.preloadFlow(idOriginCall, idPeerCall, idHolder, tt.age)
			if tt.getErr != nil {
				dfx.fdb.getErr = func(int) error { return tt.getErr }
			}

			row := keyedRow(idNew, idOriginCall, idPeerCall, interpret.DirectionOut)
			err := dfx.h.acquireFlows(context.Background(), row)

			holder, _ := dfx.fc.flowHolder(idOriginCall, idPeerCall)
			if tt.expectTaken {
				if err != nil || holder != idNew {
					t.Errorf("Wrong match. expect: taken over, got: %v, holder: %s", err, holder)
				}
				return
			}
			assertErr(t, err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")
			if holder != idHolder {
				t.Errorf("Wrong match. the key of a live holder must stay, got: %s", holder)
			}
		})
	}
}

// The same session that takes its key again is accepted and keeps it.
func Test_acquireFlows_sameSessionIsAccepted(t *testing.T) {
	dfx := newDirFixture(t)
	row := keyedRow(idNew, idOriginCall, idPeerCall, interpret.DirectionBoth)

	for i := 0; i < 2; i++ {
		if err := dfx.h.acquireFlows(context.Background(), row); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}
	if dfx.fc.flowCount() != 2 {
		t.Errorf("Wrong match. expect 2 keys, got: %d", dfx.fc.flowCount())
	}
}

// The keys are taken in the canonical order, a failure of a later key gives the earlier one back (a loser holds
// nothing), and a cache error is an error, not a conflict.
func Test_acquireFlows_orderAndRollback(t *testing.T) {
	boom := errors.New("redis down")

	t.Run("the keys are taken in sorted order", func(t *testing.T) {
		for _, call := range []struct{ call, peer uuid.UUID }{{idOriginCall, idPeerCall}, {idPeerCall, idOriginCall}} {
			dfx := newDirFixture(t)
			row := keyedRow(idNew, call.call, call.peer, interpret.DirectionBoth)
			if err := dfx.h.acquireFlows(context.Background(), row); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			want := flowKeysOf(row)
			if len(dfx.fc.flowAcquires) != 2 || dfx.fc.flowAcquires[0] != want[0] || dfx.fc.flowAcquires[1] != want[1] {
				t.Errorf("Wrong match. expect order: %v, got: %v", want, dfx.fc.flowAcquires)
			}
			// the first key is (origin, peer) for both rows: they contend on the same key
			if dfx.fc.flowAcquires[0] != (flowKey{idOriginCall, idPeerCall}) {
				t.Errorf("Wrong match. the first key: %v", dfx.fc.flowAcquires[0])
			}
		}
	})

	t.Run("a conflict on the second key gives the first one back", func(t *testing.T) {
		dfx := newDirFixture(t)
		dfx.fdb.rows[idHolder] = testRow(interpret.StatusProgressing)
		dfx.fdb.rows[idHolder].ID = idHolder
		dfx.fc.preloadFlow(idPeerCall, idOriginCall, idHolder, 0)

		row := keyedRow(idNew, idOriginCall, idPeerCall, interpret.DirectionBoth)
		err := dfx.h.acquireFlows(context.Background(), row)
		assertErr(t, err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")

		if _, ok := dfx.fc.flowHolder(idOriginCall, idPeerCall); ok {
			t.Errorf("Wrong match. the first key was not given back")
		}
		if v, _ := dfx.fc.flowHolder(idPeerCall, idOriginCall); v != idHolder {
			t.Errorf("Wrong match. the key of the holder must stay, got: %s", v)
		}
	})

	t.Run("a cache error on the second key gives the first one back and is no conflict", func(t *testing.T) {
		dfx := newDirFixture(t)
		dfx.fc.flowAcquireErr = func(k flowKey) error {
			if k == (flowKey{idPeerCall, idOriginCall}) {
				return boom
			}
			return nil
		}

		row := keyedRow(idNew, idOriginCall, idPeerCall, interpret.DirectionBoth)
		err := dfx.h.acquireFlows(context.Background(), row)
		if !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
		if dfx.fc.flowCount() != 0 {
			t.Errorf("Wrong match. keys are left: %d", dfx.fc.flowCount())
		}
	})

	t.Run("a row without a peer call takes no key", func(t *testing.T) {
		dfx := newDirFixture(t)
		row := keyedRow(idNew, idOriginCall, uuid.Nil, interpret.DirectionBoth)
		if err := dfx.h.acquireFlows(context.Background(), row); err != nil || len(dfx.fc.flowAcquires) != 0 {
			t.Errorf("Wrong match. expect: nothing, got: %v, %v", err, dfx.fc.flowAcquires)
		}
	})
}

// A session that was created before the flow keys existed holds no key: the fallback reads the progressing sessions of
// the peer call from the database.
func Test_acquireFlows_legacyFallback(t *testing.T) {
	// the sessions of the peer call (idPeerCall): the flow of an out session there is (peer, origin)
	legacy := func(direction interpret.Direction, status interpret.Status) *interpret.Interpret {
		r := testPeerRowMedia(status)
		r.ID = idHolder
		r.Direction = direction

		return r
	}

	tests := []struct {
		name string

		other     *interpret.Interpret
		holdsKeys bool // the other session holds all its flow keys (a new session)
		listErr   error

		direction interpret.Direction

		expectConflict bool
	}{
		{name: "an old out row blocks an in row on the other call (the same flow)", other: legacy("", interpret.StatusProgressing), direction: interpret.DirectionIn, expectConflict: true},
		{name: "an old out row blocks a both row", other: legacy("", interpret.StatusProgressing), direction: interpret.DirectionBoth, expectConflict: true},
		{name: "an old out row does not block an out row (the opposite flow)", other: legacy("", interpret.StatusProgressing), direction: interpret.DirectionOut},
		{name: "an explicit out row is judged the same way", other: legacy(interpret.DirectionOut, interpret.StatusProgressing), direction: interpret.DirectionIn, expectConflict: true},
		{name: "a legacy in row blocks an out row", other: legacy(interpret.DirectionIn, interpret.StatusProgressing), direction: interpret.DirectionOut, expectConflict: true},
		{name: "a legacy in row does not block an in row", other: legacy(interpret.DirectionIn, interpret.StatusProgressing), direction: interpret.DirectionIn},
		{name: "a starting row is judged by the keys, not here", other: legacy("", interpret.StatusStarting), direction: interpret.DirectionIn},
		{name: "an initiating row is judged by the keys, not here", other: legacy("", interpret.StatusInitiating), direction: interpret.DirectionIn},
		{name: "a row that holds all its keys is judged by the keys", other: legacy(interpret.DirectionOut, interpret.StatusProgressing), holdsKeys: true, direction: interpret.DirectionOut},
		{name: "a row that lost one of its keys is a legacy row again", other: legacy(interpret.DirectionBoth, interpret.StatusProgressing), direction: interpret.DirectionOut, expectConflict: true},
		{name: "no other row", direction: interpret.DirectionBoth},
		{name: "a database error is an error, not a conflict", other: legacy("", interpret.StatusProgressing), listErr: errors.New("db down"), direction: interpret.DirectionIn},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t)
			if tt.other != nil {
				dfx.fdb.rows[tt.other.ID] = tt.other
				if tt.holdsKeys {
					dfx.fc.holdKeys(tt.other)
				}
				if tt.name == "a row that lost one of its keys is a legacy row again" {
					// a both row on the peer call that holds only one of its two keys
					dfx.fc.preloadFlow(idPeerCall, idOriginCall, tt.other.ID, 0)
				}
			}
			if tt.listErr != nil {
				// the list is the only database read of the fallback
				dfx.fdb.rows = map[uuid.UUID]*interpret.Interpret{}
			}

			row := keyedRow(idNew, idOriginCall, idPeerCall, tt.direction)

			var err error
			if tt.listErr != nil {
				fx := newFixture(t)
				fx.useFakeCache()
				fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return(nil, tt.listErr)
				err = fx.h.acquireFlows(context.Background(), row)
				if !errors.Is(err, tt.listErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.listErr, err)
				}
				return
			}
			err = dfx.h.acquireFlows(context.Background(), row)

			if !tt.expectConflict {
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}
			assertErr(t, err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")
			// the keys that the new row took are given back
			for _, k := range flowKeysOf(row) {
				if v, ok := dfx.fc.flowHolder(k.speaker, k.listener); ok && v == idNew {
					t.Errorf("Wrong match. the key %v of the rejected row was not given back", k)
				}
			}
		})
	}
}

// Create rejects a row that conflicts with a flow that is already interpreted, and the loser holds nothing.
func Test_Create_flowConflictHoldsNothing(t *testing.T) {
	dfx := newDirFixture(t, idSession, idInTr)
	// an out session on the peer call is running: its flow is (peer, origin)
	other := testPeerRowMedia(interpret.StatusProgressing)
	other.ID = idHolder
	dfx.fdb.rows[other.ID] = other
	dfx.fc.holdKeys(other)

	opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn}
	res, err := dfx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts)
	if res != nil {
		t.Fatalf("Wrong match. expect: nil, got: %+v", res)
	}
	assertErr(t, err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")

	// no row, no media, only the keys of the running session
	if len(dfx.fdb.rows) != 1 || len(dfx.fm.starts) != 0 || len(dfx.fm.speakings) != 0 {
		t.Errorf("Wrong match. rows: %d, starts: %v, speakings: %v", len(dfx.fdb.rows), dfx.fm.starts, dfx.fm.speakings)
	}
	if _, ok := dfx.fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the call key of the loser is held")
	}
	if dfx.fc.flowCount() != 1 {
		t.Errorf("Wrong match. only the key of the running session must be held, got: %d", dfx.fc.flowCount())
	}
	if dfx.fc.confbridgeDirHas(idConfbridge, idSession) {
		t.Errorf("Wrong match. the loser is in the direction set")
	}
}

// Two requests that need the same flow: at least one succeeds (exactly one when they conflict), and a request that
// fails holds nothing. Run with -race.
func Test_Create_flowKeyRace(t *testing.T) {
	tests := []struct {
		name string

		onOrigin interpret.Direction
		onPeer   interpret.Direction

		expectConflict bool
	}{
		{"out on a, in on b: the same flow", interpret.DirectionOut, interpret.DirectionIn, true},
		{"in on a, out on b: the same flow", interpret.DirectionIn, interpret.DirectionOut, true},
		{"both on a, out on b", interpret.DirectionBoth, interpret.DirectionOut, true},
		{"both on a, in on b", interpret.DirectionBoth, interpret.DirectionIn, true},
		{"both on a, both on b", interpret.DirectionBoth, interpret.DirectionBoth, true},
		{"out on a, both on b", interpret.DirectionOut, interpret.DirectionBoth, true},
		{"out on a, out on b: two flows", interpret.DirectionOut, interpret.DirectionOut, false},
		{"in on a, in on b: two flows", interpret.DirectionIn, interpret.DirectionIn, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i := 0; i < 25; i++ {
				fx := newFixture(t)
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
				var counter atomic.Int64
				fx.util.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return tid(2000 + int(counter.Add(1))) }).AnyTimes()
				fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil).AnyTimes()
				fdb := fx.useFakeDB()
				fc := fx.useFakeCache()
				fx.useFakeMedia()

				type result struct {
					row *interpret.Interpret
					err error
				}
				var results [2]result
				var wg sync.WaitGroup
				for n, v := range []struct {
					call      uuid.UUID
					direction interpret.Direction
				}{{idOriginCall, tt.onOrigin}, {idPeerCall, tt.onPeer}} {
					wg.Add(1)
					go func() {
						defer wg.Done()
						opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: v.direction}
						results[n].row, results[n].err = fx.h.Create(context.Background(), idCustomer, idActiveflow, v.call, opts)
					}()
				}
				wg.Wait()

				wins, weight := 0, 0
				for n, r := range results {
					if r.err == nil {
						wins++
						weight += r.row.Direction.Weight()
						continue
					}
					assertErr(t, r.err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")
					// the loser holds nothing: no call key, no row
					call := []uuid.UUID{idOriginCall, idPeerCall}[n]
					if _, ok := fc.callHolder(call); ok {
						t.Fatalf("Wrong match. the loser holds the call key %s", call)
					}
				}

				if wins < 1 {
					t.Fatalf("Wrong match. at least one request must succeed, got: %v / %v", results[0].err, results[1].err)
				}
				if tt.expectConflict && wins != 1 {
					t.Fatalf("Wrong match. exactly one of two conflicting requests must succeed, got: %d", wins)
				}
				if !tt.expectConflict && wins != 2 {
					t.Fatalf("Wrong match. two flows that do not conflict must both succeed, got: %v / %v", results[0].err, results[1].err)
				}
				// the keys that are held are the keys of the winners
				if fc.flowCount() != weight {
					t.Fatalf("Wrong match. expect %d flow keys, got: %d", weight, fc.flowCount())
				}
				if len(fdb.rows) != wins {
					t.Fatalf("Wrong match. expect %d rows, got: %d", wins, len(fdb.rows))
				}
			}
		})
	}
}

// The deterministic interleaving of two both requests: the winner holds the first key when the loser asks for it, the
// loser fails on the first key and holds nothing, and the winner takes the second key.
func Test_Create_flowKeyRace_loserHoldsNothing(t *testing.T) {
	fx := newFixture(t)
	fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
	var counter atomic.Int64
	fx.util.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID { return tid(2000 + int(counter.Add(1))) }).AnyTimes()
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil).AnyTimes()
	fdb := fx.useFakeDB()
	fc := fx.useFakeCache()
	fx.useFakeMedia()

	first, second := flowKey{idOriginCall, idPeerCall}, flowKey{idPeerCall, idOriginCall}
	opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth}

	var loserErr error
	var loserRow *interpret.Interpret
	var once sync.Once
	// the winner is about to take the second key: it holds the first one. The loser runs now.
	fc.flowAcquireHook = func(k flowKey) {
		if k != second {
			return
		}
		once.Do(func() {
			loserRow, loserErr = fx.h.Create(context.Background(), idCustomer, idActiveflow, idPeerCall, opts)
		})
	}

	winner, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts)
	if err != nil || winner == nil || winner.Status != interpret.StatusProgressing {
		t.Fatalf("Wrong match. the winner must succeed, got: %v, %v", winner, err)
	}
	if loserRow != nil {
		t.Fatalf("Wrong match. the loser must fail, got: %+v", loserRow)
	}
	assertErr(t, loserErr, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")

	for _, k := range []flowKey{first, second} {
		if v, ok := fc.flowHolder(k.speaker, k.listener); !ok || v != winner.ID {
			t.Errorf("Wrong match. the key %v must be held by the winner, got: %s, %v", k, v, ok)
		}
	}
	if _, ok := fc.callHolder(idPeerCall); ok {
		t.Errorf("Wrong match. the loser holds the call key")
	}
	if len(fdb.rows) != 1 {
		t.Errorf("Wrong match. expect 1 row, got: %d", len(fdb.rows))
	}
}

// ---------------------------------------------------------------------------
// the keys of a row whose peer call is not known when it is created
// ---------------------------------------------------------------------------

// The origin row of a connect knows its call only. The flow keys are taken after the transition to starting, before
// the media, when the peer call is persisted.
func Test_tryPromote_takesTheFlowKeysAfterTheTransition(t *testing.T) {
	for _, direction := range []interpret.Direction{interpret.DirectionOut, interpret.DirectionIn, interpret.DirectionBoth} {
		t.Run(string(direction), func(t *testing.T) {
			dfx := newDirFixture(t, idSession, idOriginTr, idInTr)
			dfx.stubCalls(cbPair(), mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing))

			opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: direction}
			rows, err := dfx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &opts, nil)
			if err != nil || len(rows) != 1 {
				t.Fatalf("Wrong match. expect: one row, got: %v, %v", rows, err)
			}
			if rows[0].Status != interpret.StatusProgressing || rows[0].PeerCallID != idPeerCall {
				t.Fatalf("Wrong match. got: %s, peer: %s", rows[0].Status, rows[0].PeerCallID)
			}
			if dfx.fc.flowCount() != direction.Weight() {
				t.Errorf("Wrong match. expect %d flow keys, got: %d", direction.Weight(), dfx.fc.flowCount())
			}
			// nothing was taken at the creation: the creation knows the origin call only
			if got := dfx.fc.flowAcquires; len(got) != direction.Weight() {
				t.Errorf("Wrong match. the keys are taken once, got: %v", got)
			}
		})
	}
}

func Test_tryPromote_flowKeyFailureEndsTheRow(t *testing.T) {
	boom := errors.New("redis down")

	tests := []struct {
		name  string
		setup func(dfx *dirFixture)
	}{
		{"another live session holds the flow", func(dfx *dirFixture) {
			other := testPeerRowMedia(interpret.StatusProgressing)
			other.ID = idHolder
			other.Direction = interpret.DirectionIn // its flow is (origin, peer): the out flow of the new row
			dfx.fdb.rows[other.ID] = other
			dfx.fc.preloadFlow(idOriginCall, idPeerCall, idHolder, 0)
		}},
		{"a cache error", func(dfx *dirFixture) {
			dfx.fc.flowAcquireErr = func(flowKey) error { return boom }
		}},
		{"a legacy session of the peer call", func(dfx *dirFixture) {
			// the flow of an old row of the peer call is (peer, origin): the in flow of the new row is the same
			other := testPeerRowMedia(interpret.StatusProgressing)
			other.ID = idHolder
			other.Direction = ""
			dfx.fdb.rows[other.ID] = other
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t, idSession, idOriginTr, idInTr)
			dfx.stubCalls(cbPair(), mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing))
			tt.setup(dfx)
			tm := testNow
			dfx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()

			direction := interpret.DirectionOut
			if tt.name == "a legacy session of the peer call" {
				direction = interpret.DirectionIn
			}
			opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: direction}
			rows, err := dfx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &opts, nil)
			if err != nil || len(rows) != 1 {
				t.Fatalf("Wrong match. expect: one row, got: %v, %v", rows, err)
			}

			// the row ends start_failed and its cleanup releases what it took, before any media was created
			got := dfx.fdb.get(rows[0].ID)
			if got.Status != interpret.StatusFailed || got.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", got.Status, got.EndReason)
			}
			if len(dfx.fm.starts) != 0 || len(dfx.fm.speakings) != 0 {
				t.Errorf("Wrong match. no media must be created. starts: %v, speakings: %v", dfx.fm.starts, dfx.fm.speakings)
			}
			if _, ok := dfx.fc.callHolder(idOriginCall); ok {
				t.Errorf("Wrong match. the call key is left")
			}
			if v, ok := dfx.fc.flowHolder(idOriginCall, idPeerCall); ok && v != idHolder {
				t.Errorf("Wrong match. a key of the rejected row is left: %s", v)
			}
			if v, ok := dfx.fc.flowHolder(idPeerCall, idOriginCall); ok && v != idHolder {
				t.Errorf("Wrong match. a key of the rejected row is left: %s", v)
			}
			if dfx.fc.confbridgeHas(idConfbridge, got.ID) || dfx.fc.confbridgeDirHas(idConfbridge, got.ID) {
				t.Errorf("Wrong match. the row is left in an event set")
			}
		})
	}
}

// A hangup that ends the row after the transition and before the keys are taken: the fence of the start finds it and
// the cleanup releases the keys that were taken in between.
func Test_tryPromote_endedBeforeTheKeys(t *testing.T) {
	dfx := newDirFixture(t, idSession, idOriginTr)
	dfx.stubCalls(cbPair(), mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing))
	lateCleanupBackoff = time.Millisecond
	t.Cleanup(func() { lateCleanupBackoff = 3 * time.Second })

	var once sync.Once
	dfx.fc.flowAcquireHook = func(flowKey) {
		once.Do(func() {
			dfx.fdb.mutate(idSession, func(r *interpret.Interpret) { r.Status = interpret.StatusEnded })
		})
	}

	opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES"}
	if _, err := dfx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &opts, nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if dfx.fc.flowCount() != 0 {
		t.Errorf("Wrong match. the keys of an ended row are left: %d", dfx.fc.flowCount())
	}
	if _, ok := dfx.fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the call key is left")
	}
	if v := dfx.fm.volumeOf(idOriginCall); len(v) == 0 || v[len(v)-1] != 0 {
		t.Errorf("Wrong match. the volume must end restored, got: %v", v)
	}
}

// The unbound peer row of an old flow-manager takes its flow key in tryBind, when its call is known.
func Test_tryBind_takesTheFlowKey(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))

	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	// the flow of the row (an out row) is from its call to the origin call
	if v, ok := b.fc.flowHolder(idAnswer, idOriginCall); !ok || v != b.row.ID {
		t.Errorf("Wrong match. the flow key: %s, %v", v, ok)
	}
	if b.fc.flowCount() != 1 {
		t.Errorf("Wrong match. expect 1 flow key, got: %d", b.fc.flowCount())
	}
}

func Test_tryBind_flowConflictFailsTheBind(t *testing.T) {
	b := newBindFixture(t, map[string]uuid.UUID{"o": idOriginCall, "a": idAnswer}, answered(idOriginCall), answered(idAnswer))

	// a live session on the origin call with an in flow: from the answering call to the origin call
	other := testRowMedia(interpret.StatusProgressing)
	other.ID = idHolder
	other.CallID = idOriginCall
	other.PeerCallID = idAnswer
	other.Direction = interpret.DirectionIn
	b.fdb.rows[other.ID] = other
	b.fc.preloadFlow(idAnswer, idOriginCall, other.ID, 0)

	if err := b.bind(t); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	got := b.fdb.get(b.row.ID)
	if got.Status != interpret.StatusFailed || got.EndReason != interpret.EndReasonStartFailed {
		t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", got.Status, got.EndReason)
	}
	if len(b.fm.starts) != 0 {
		t.Errorf("Wrong match. no media must be created: %v", b.fm.starts)
	}
	if v, _ := b.fc.flowHolder(idAnswer, idOriginCall); v != other.ID {
		t.Errorf("Wrong match. the key of the live session must stay, got: %s", v)
	}
	if _, ok := b.fc.callHolder(idAnswer); ok {
		t.Errorf("Wrong match. the call key of the failed row is left")
	}
}

// reconcile takes the flow keys of a progressing row again after a flushed cache, like the call key.
func Test_reconcileOne_restoresTheKeysOfEveryFlow(t *testing.T) {
	tests := []struct {
		name string
		row  *interpret.Interpret

		expectDir bool
	}{
		{"out", testRowMedia(interpret.StatusProgressing), false},
		{"in", testInRowMedia(interpret.StatusProgressing), true},
		{"both", testBothRowMedia(interpret.StatusProgressing), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t)
			dfx.fdb.rows[tt.row.ID] = tt.row

			dfx.h.reconcileOne(context.Background(), tt.row)

			if v, _ := dfx.fc.callHolder(idOriginCall); v != tt.row.ID {
				t.Errorf("Wrong match. the call key: %s", v)
			}
			if dfx.fc.flowCount() != tt.row.Direction.Weight() {
				t.Errorf("Wrong match. expect %d flow keys, got: %d", tt.row.Direction.Weight(), dfx.fc.flowCount())
			}
			if dfx.fc.confbridgeHas(idConfbridge, tt.row.ID) == tt.expectDir || dfx.fc.confbridgeDirHas(idConfbridge, tt.row.ID) != tt.expectDir {
				t.Errorf("Wrong match. the event set is wrong for %s", tt.name)
			}
			for _, f := range flowsOf(tt.row) {
				var ok bool
				if f.kind == interpret.FlowIn {
					_, ok = dfx.fc.transcribeIn(f.transcribeID)
				} else {
					_, ok = dfx.fc.transcribe(f.transcribeID)
				}
				if !ok {
					t.Errorf("Wrong match. the transcribe key of the %s flow was not restored", f.kind)
				}
			}
		})
	}

	t.Run("a key of another live session is a warning, the key stays", func(t *testing.T) {
		dfx := newDirFixture(t)
		row := testBothRowMedia(interpret.StatusProgressing)
		dfx.fdb.rows[row.ID] = row
		dfx.fc.preloadFlow(idOriginCall, idPeerCall, idHolder, 0)

		dfx.h.reconcileOne(context.Background(), row)

		if v, _ := dfx.fc.flowHolder(idOriginCall, idPeerCall); v != idHolder {
			t.Errorf("Wrong match. the key of another session is not taken over, got: %s", v)
		}
		if v, _ := dfx.fc.flowHolder(idPeerCall, idOriginCall); v != row.ID {
			t.Errorf("Wrong match. the other key is restored, got: %s", v)
		}
	})

	t.Run("a cache error does not stop the other keys", func(t *testing.T) {
		dfx := newDirFixture(t)
		row := testBothRowMedia(interpret.StatusProgressing)
		dfx.fdb.rows[row.ID] = row
		dfx.fc.flowAcquireErr = func(k flowKey) error {
			if k == (flowKey{idOriginCall, idPeerCall}) {
				return errors.New("redis down")
			}
			return nil
		}

		dfx.h.reconcileOne(context.Background(), row)
		if v, _ := dfx.fc.flowHolder(idPeerCall, idOriginCall); v != row.ID {
			t.Errorf("Wrong match. the second key must be restored, got: %s", v)
		}
	})
}

// ---------------------------------------------------------------------------
// waiting for the background work of the handler
// ---------------------------------------------------------------------------

// waitStatus waits until the row reaches the status (the cleanup of an event runs in the background).
func (dfx *dirFixture) waitStatus(t *testing.T, id uuid.UUID, status interpret.Status) *interpret.Interpret {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := dfx.fdb.get(id); got.Status == status {
			return got
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("Wrong match. the row %s did not reach %s, got: %s", id, status, dfx.fdb.get(id).Status)

	return nil
}
