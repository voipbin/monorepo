package interprethandler

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-interpret-manager/models/interpret"
)

func Test_endAndCleanup_reasons(t *testing.T) {
	tests := []struct {
		name string

		reason  interpret.EndReason
		message string

		expectStatus interpret.Status
	}{
		{"api_stop is ended", interpret.EndReasonAPIStop, "", interpret.StatusEnded},
		{"flow_stop is ended", interpret.EndReasonFlowStop, "", interpret.StatusEnded},
		{"call_hangup is ended", interpret.EndReasonCallHangup, "", interpret.StatusEnded},
		{"structure_changed is ended", interpret.EndReasonStructureChanged, "", interpret.StatusEnded},
		{"failure is failed", interpret.EndReasonFailure, "stream lost", interpret.StatusFailed},
		{"start_failed is failed", interpret.EndReasonStartFailed, "could not start", interpret.StatusFailed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fdb := fx.useFakeDB(testRowMedia(interpret.StatusProgressing))
			fx.useFakeCache()
			fm := fx.useFakeMedia()

			won, err := fx.h.endAndCleanup(context.Background(), idSession, tt.reason, tt.message, true)
			if err != nil || !won {
				t.Fatalf("Wrong match. expect: true, got: %v, %v", won, err)
			}

			row := fdb.get(idSession)
			if row.Status != tt.expectStatus || row.EndReason != tt.reason || row.ErrorMessage != tt.message {
				t.Errorf("Wrong match. expect: %s/%s/%q, got: %s/%s/%q", tt.expectStatus, tt.reason, tt.message, row.Status, row.EndReason, row.ErrorMessage)
			}
			if row.TMEnd == nil {
				t.Errorf("Wrong match. tm_end must be set")
			}
			if ev := fm.eventList(); len(ev) != 1 || ev[0] != interpret.EventTypeInterpretEnded {
				t.Errorf("Wrong match. expect: [interpret_ended], got: %v", ev)
			}
		})
	}
}

// Many triggers of the end at the same time: one wins the compare and set and only that one cleans up.
func Test_endAndCleanup_race(t *testing.T) {
	fx := newFixture(t)
	fdb := fx.useFakeDB(testRowMedia(interpret.StatusProgressing))
	fx.useFakeCache()
	fm := fx.useFakeMedia()

	reasons := []interpret.EndReason{
		interpret.EndReasonAPIStop, interpret.EndReasonCallHangup, interpret.EndReasonStructureChanged,
		interpret.EndReasonFailure, interpret.EndReasonFlowStop, interpret.EndReasonStartFailed,
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	for _, r := range reasons {
		wg.Add(1)
		go func(r interpret.EndReason) {
			defer wg.Done()
			won, err := fx.h.endAndCleanup(context.Background(), idSession, r, "", true)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if won {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}(r)
	}
	wg.Wait()

	if winners != 1 {
		t.Errorf("Wrong match. expect: 1 winner, got: %d", winners)
	}
	if v := fm.volumeOf(idOriginCall); len(v) != 1 || v[0] != 0 {
		t.Errorf("Wrong match. the volume of the session call is restored exactly once, got: %v", v)
	}
	if v := fm.volumeOf(idPeerCall); len(v) != 0 {
		t.Errorf("Wrong match. the peer call must never be touched, got: %v", v)
	}
	if len(fm.stoppedTr) != 1 || len(fm.deletedSpk) != 1 {
		t.Errorf("Wrong match. the media is stopped once. transcribes: %v, speakings: %v", fm.stoppedTr, fm.deletedSpk)
	}
	if ev := fm.eventList(); len(ev) != 1 {
		t.Errorf("Wrong match. expect: one interpret_ended, got: %v", ev)
	}
	row := fdb.get(idSession)
	if !row.Status.IsTerminal() {
		t.Errorf("Wrong match. expect: terminal, got: %s", row.Status)
	}
	// the failed or ended terminal state follows the reason of the single winner
	wantFailed := row.EndReason == interpret.EndReasonFailure || row.EndReason == interpret.EndReasonStartFailed
	if wantFailed != (row.Status == interpret.StatusFailed) {
		t.Errorf("Wrong match. reason %s ended as %s", row.EndReason, row.Status)
	}
}

func Test_endAndCleanup_async(t *testing.T) {
	fx := newFixture(t)
	fdb := fx.useFakeDB(testRowMedia(interpret.StatusProgressing))
	fx.useFakeCache()
	fm := fx.useFakeMedia()
	done := make(chan struct{})
	fm.onEvent = func(string) { onceCloser(done)() }

	won, err := fx.h.endAndCleanup(context.Background(), idSession, interpret.EndReasonAPIStop, "", false)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, %v", won, err)
	}
	waitDone(t, done)

	if row := fdb.get(idSession); row.Status != interpret.StatusEnded {
		t.Errorf("Wrong match. expect: ended, got: %s", row.Status)
	}
}

func Test_endAndCleanup_alreadyEnding(t *testing.T) {
	fx := newFixture(t)
	fdb := fx.useFakeDB(testRowMedia(interpret.StatusEnding))
	fm := fx.useFakeMedia()

	won, err := fx.h.endAndCleanup(context.Background(), idSession, interpret.EndReasonAPIStop, "", true)
	if err != nil || won {
		t.Fatalf("Wrong match. expect: false, got: %v, %v", won, err)
	}
	if fm.countVolume() != 0 || len(fdb.casLog()) != 0 {
		t.Errorf("Wrong match. the loser must do nothing")
	}
}

func Test_endAndCleanup_casError(t *testing.T) {
	fx := newFixture(t)
	boom := errors.New("cas failed")
	fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession,
		[]interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing},
		interpret.StatusEnding, interpret.EndReasonAPIStop, map[interpret.Field]any{}).Return(false, boom)

	won, err := fx.h.endAndCleanup(context.Background(), idSession, interpret.EndReasonAPIStop, "", true)
	if won || !errors.Is(err, boom) {
		t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, won, err)
	}
}

func Test_endAndCleanup_messageStored(t *testing.T) {
	fx := newFixture(t)
	fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonFailure,
		map[interpret.Field]any{interpret.FieldErrorMessage: "msg"}).Return(false, nil)

	won, err := fx.h.endAndCleanup(context.Background(), idSession, interpret.EndReasonFailure, "msg", true)
	if won || err != nil {
		t.Errorf("Wrong match. got: %v, %v", won, err)
	}
}

func Test_cleanup(t *testing.T) {
	t.Run("get error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("get failed")
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)

		if err := fx.h.cleanup(context.Background(), idSession); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	for _, st := range []interpret.Status{interpret.StatusEnded, interpret.StatusFailed} {
		t.Run("terminal "+string(st)+" is a no-op", func(t *testing.T) {
			// strict mocks: nothing but the read
			fx := newFixture(t)
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(st), nil)

			if err := fx.h.cleanup(context.Background(), idSession); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}

	t.Run("volume restore failure stops before the end so the reaper retries", func(t *testing.T) {
		fx := newFixture(t)
		fdb := fx.useFakeDB(testRowMedia(interpret.StatusEnding))
		fx.useFakeCache()
		fm := fx.useFakeMedia()
		boom := errors.New("call-manager down")
		fm.volumeErr = func(_ uuid.UUID, _ float64) error { return boom }

		err := fx.h.cleanup(context.Background(), idSession)
		if !errors.Is(err, boom) {
			t.Fatalf("Wrong match. expect: %v, got: %v", boom, err)
		}
		if row := fdb.get(idSession); row.Status != interpret.StatusEnding {
			t.Errorf("Wrong match. expect: ending, got: %s", row.Status)
		}
		if len(fm.stoppedTr) != 0 || len(fm.deletedSpk) != 0 || len(fm.eventList()) != 0 {
			t.Errorf("Wrong match. nothing may be stopped before the volume is restored")
		}
	})

	t.Run("volume of a call that is gone counts as restored", func(t *testing.T) {
		fx := newFixture(t)
		fdb := fx.useFakeDB(testRowMedia(interpret.StatusEnding))
		fx.useFakeCache()
		fm := fx.useFakeMedia()
		fm.volumeErr = func(_ uuid.UUID, _ float64) error { return requesthandler.ErrNotFound }

		if err := fx.h.cleanup(context.Background(), idSession); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if row := fdb.get(idSession); row.Status != interpret.StatusEnded {
			t.Errorf("Wrong match. expect: ended, got: %s", row.Status)
		}
	})

	t.Run("running it twice does the work once", func(t *testing.T) {
		fx := newFixture(t)
		fdb := fx.useFakeDB(testRowMedia(interpret.StatusEnding))
		fx.useFakeCache()
		fm := fx.useFakeMedia()

		for i := 0; i < 2; i++ {
			if err := fx.h.cleanup(context.Background(), idSession); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
		}
		if fm.countVolume() != 1 || len(fm.eventList()) != 1 {
			t.Errorf("Wrong match. volume calls: %d, events: %v", fm.countVolume(), fm.eventList())
		}
		if row := fdb.get(idSession); row.Status != interpret.StatusEnded {
			t.Errorf("Wrong match. got: %s", row.Status)
		}
	})

	t.Run("retired and previous transcribes are stopped too", func(t *testing.T) {
		fx := newFixture(t)
		row := testRowMedia(interpret.StatusEnding)
		row.PrevTranscribeID = tid(31)
		fx.useFakeDB(row)
		fx.useFakeCache()
		fm := fx.useFakeMedia()

		if err := fx.h.cleanup(context.Background(), idSession); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if len(fm.stoppedTr) != 2 || len(fm.deletedTr) != 2 {
			t.Errorf("Wrong match. expect: 2 stops and deletes, got: %v, %v", fm.stoppedTr, fm.deletedTr)
		}
	})

	t.Run("speaking without a pod is deleted but not stopped", func(t *testing.T) {
		fx := newFixture(t)
		row := testRowMedia(interpret.StatusEnding)
		row.SpeakingPodID = ""
		fx.useFakeDB(row)
		fx.useFakeCache()
		fm := fx.useFakeMedia()

		if err := fx.h.cleanup(context.Background(), idSession); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if len(fm.stoppedSpk) != 0 || len(fm.deletedSpk) != 1 || fm.deletedSpk[0] != idOriginSpk {
			t.Errorf("Wrong match. stopped: %v, deleted: %v", fm.stoppedSpk, fm.deletedSpk)
		}
	})

	t.Run("a session whose start was lost has no media ids", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusEnding)
		row.PeerCallID = uuid.Nil
		fx.useFakeDB(row)
		fx.useFakeCache()
		fm := fx.useFakeMedia()

		if err := fx.h.cleanup(context.Background(), idSession); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if fm.countVolume() != 1 || len(fm.stoppedTr) != 0 || len(fm.deletedSpk) != 0 {
			t.Errorf("Wrong match. volume calls: %d", fm.countVolume())
		}
	})

	t.Run("media errors do not stop the cleanup", func(t *testing.T) {
		// transcribe get, speaking stop and speaking delete answer with errors: the session still finishes
		fx := newFixture(t)
		fdb := fx.useFakeDB(testRowMedia(interpret.StatusEnding))
		fx.useFakeCache()
		fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		fx.req.EXPECT().TTSV1SpeakingStop(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		fx.req.EXPECT().TTSV1SpeakingDelete(gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))
		fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretEnded, gomock.Any())

		if err := fx.h.cleanup(context.Background(), idSession); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if row := fdb.get(idSession); row.Status != interpret.StatusEnded {
			t.Errorf("Wrong match. got: %s", row.Status)
		}
	})
	t.Run("finish cas lost publishes nothing", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusEnding)
		row.PeerCallID = uuid.Nil
		fx.useFakeCache()
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, []interpret.Status{interpret.StatusEnding}, interpret.StatusEnded, interpret.EndReasonNone, nil).Return(false, nil)

		if err := fx.h.cleanup(context.Background(), idSession); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("finish cas error", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusEnding)
		row.PeerCallID = uuid.Nil
		fx.useFakeCache()
		boom := errors.New("cas failed")
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnded, gomock.Any(), nil).Return(false, boom)

		if err := fx.h.cleanup(context.Background(), idSession); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("get after finish error", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusEnding)
		row.PeerCallID = uuid.Nil
		fx.useFakeCache()
		boom := errors.New("get failed")
		gomock.InOrder(
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil),
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom),
		)
		fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, 0.0).Return(nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnded, gomock.Any(), nil).Return(true, nil)

		if err := fx.h.cleanup(context.Background(), idSession); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})
}

// A peer row that was never bound has no call: its end touches no call and no media at all.
func Test_cleanup_unboundPeerRow(t *testing.T) {
	fx := newFixture(t)
	row := testRow(interpret.StatusEnding)
	row.CallID = uuid.Nil // strict request mock: any call-manager, transcribe or tts request fails the test
	fdb := fx.useFakeDB(row)
	fc := fx.useFakeCache()
	fc.preloadConfbridge(idConfbridge, idSession)
	fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretEnded, gomock.Any())

	if err := fx.h.cleanup(context.Background(), idSession); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got := fdb.get(idSession); got.Status != interpret.StatusEnded {
		t.Errorf("Wrong match. expect: ended, got: %s", got.Status)
	}
	if fc.confbridgeHas(idConfbridge, idSession) {
		t.Errorf("Wrong match. the session must leave the confbridge set")
	}
}

// The end releases the own call key and the own place in the confbridge set, never the key of another session.
func Test_cleanup_releasesOwnKeysOnly(t *testing.T) {
	other := tid(77)

	fx := newFixture(t)
	fx.useFakeDB(testRowMedia(interpret.StatusEnding))
	fc := fx.useFakeCache()
	fc.preload(idOriginCall, idSession)
	fc.preload(idPeerCall, other)
	fc.preloadConfbridge(idConfbridge, idSession)
	fc.preloadConfbridge(idConfbridge, other)
	fx.useFakeMedia()

	if err := fx.h.cleanup(context.Background(), idSession); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, ok := fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the own call key must be released")
	}
	if v, _ := fc.callHolder(idPeerCall); v != other {
		t.Errorf("Wrong match. the key of the other call must stay, got: %s", v)
	}
	if fc.confbridgeHas(idConfbridge, idSession) || !fc.confbridgeHas(idConfbridge, other) {
		t.Errorf("Wrong match. only the own member of the confbridge set is removed")
	}
}

func Test_stopTranscribe(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name string

		id    uuid.UUID
		setup func(fx *fixture)
	}{
		{
			name:  "nil id does nothing",
			id:    uuid.Nil,
			setup: func(fx *fixture) {},
		},
		{
			name: "get not found only drops the key",
			id:   idOriginTr,
			setup: func(fx *fixture) {
				fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, requesthandler.ErrNotFound)
				fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil)
			},
		},
		{
			name: "get error only drops the key",
			id:   idOriginTr,
			setup: func(fx *fixture) {
				fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
				fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil)
			},
		},
		{
			name: "stop with the host of the transcribe, then delete",
			id:   idOriginTr,
			setup: func(fx *fixture) {
				fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(testTranscribe(idOriginTr), nil)
				gomock.InOrder(
					fx.req.EXPECT().TranscribeV1TranscribeStop(gomock.Any(), idHost, idOriginTr).Return(nil, nil),
					fx.req.EXPECT().TranscribeV1TranscribeDelete(gomock.Any(), idOriginTr).Return(nil, nil),
					fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil),
				)
			},
		},
		{
			name: "stop and delete errors do not stop the key removal",
			id:   idOriginTr,
			setup: func(fx *fixture) {
				fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(testTranscribe(idOriginTr), nil)
				fx.req.EXPECT().TranscribeV1TranscribeStop(gomock.Any(), idHost, idOriginTr).Return(nil, boom)
				fx.req.EXPECT().TranscribeV1TranscribeDelete(gomock.Any(), idOriginTr).Return(nil, boom)
				fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil)
			},
		},
		{
			name: "stop and delete not found",
			id:   idOriginTr,
			setup: func(fx *fixture) {
				fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(testTranscribe(idOriginTr), nil)
				fx.req.EXPECT().TranscribeV1TranscribeStop(gomock.Any(), idHost, idOriginTr).Return(nil, requesthandler.ErrNotFound)
				fx.req.EXPECT().TranscribeV1TranscribeDelete(gomock.Any(), idOriginTr).Return(nil, requesthandler.ErrNotFound)
				fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			tt.setup(fx)

			fx.h.stopTranscribe(context.Background(), tt.id, interpret.FlowOut)
		})
	}
}
