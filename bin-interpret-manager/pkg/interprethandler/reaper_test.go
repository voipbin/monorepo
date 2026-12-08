package interprethandler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
)

func Test_Run_stopsWithTheContext(t *testing.T) {
	fx := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		fx.h.Run(ctx)
		close(done)
	}()
	waitDone(t, done)
}

// expectNoUnboundRows expects the bind retry scan of the reaper, with no row.
func (fx *fixture) expectNoUnboundRows() {
	fx.db.EXPECT().InterpretListUnbound(gomock.Any(), uint64(unboundRetryLimit)).Return(nil, nil)
}

func Test_reapOnce(t *testing.T) {
	stuckBefore := testNow.Add(-stuckTimeout)

	t.Run("candidate query uses the limits of the reaper", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), stuckBefore, testNow, testNow.Add(-pendingTimeout)).Return(&interpret.ReapCandidates{}, nil)
		fx.expectNoUnboundRows()
		fx.h.reapOnce(context.Background())
	})

	t.Run("candidate error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("db down"))
		fx.h.reapOnce(context.Background())
	})

	t.Run("stuck starting session ends with start_failed", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusStarting)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{Stuck: []*interpret.Interpret{row}}, nil)
		fx.expectNoUnboundRows()
		fx.db.EXPECT().InterpretClaimStuck(gomock.Any(), idSession, stuckBefore).Return(true, nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonStartFailed,
			map[interpret.Field]any{interpret.FieldErrorMessage: "the start did not finish"}).Return(false, nil)
		fx.h.reapOnce(context.Background())
	})

	t.Run("stuck ending session is cleaned up again", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusEnding)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{Stuck: []*interpret.Interpret{row}}, nil)
		fx.expectNoUnboundRows()
		fx.db.EXPECT().InterpretClaimStuck(gomock.Any(), idSession, stuckBefore).Return(true, nil)
		done := make(chan struct{})
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*interpret.Interpret, error) {
			onceCloser(done)()
			return testRow(interpret.StatusEnded), nil // already finished: the cleanup is a no-op
		})
		fx.h.reapOnce(context.Background())
		waitDone(t, done)
	})

	t.Run("stuck session that another replica claimed is skipped", func(t *testing.T) {
		fx := newFixture(t)
		cands := &interpret.ReapCandidates{Stuck: []*interpret.Interpret{testRow(interpret.StatusEnding), testRow(interpret.StatusStarting)}}
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(cands, nil)
		fx.expectNoUnboundRows()
		gomock.InOrder(
			fx.db.EXPECT().InterpretClaimStuck(gomock.Any(), idSession, stuckBefore).Return(false, nil),
			fx.db.EXPECT().InterpretClaimStuck(gomock.Any(), idSession, stuckBefore).Return(false, errors.New("db down")),
		)
		fx.h.reapOnce(context.Background())
	})

	t.Run("initiating session that was never answered", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{Initiating: []*interpret.Interpret{testRow(interpret.StatusInitiating)}}, nil)
		fx.expectNoUnboundRows()
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonStartFailed,
			map[interpret.Field]any{interpret.FieldErrorMessage: "the calls were not answered in time"}).Return(false, nil)
		fx.h.reapOnce(context.Background())
	})

	t.Run("rotation that another replica leased is left alone", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{RotateDue: []*interpret.Interpret{testRow(interpret.StatusProgressing)}}, nil)
		fx.expectNoUnboundRows()
		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(false, nil)
		fx.h.reapOnce(context.Background())
	})
}

func Test_rotate(t *testing.T) {
	t.Run("lease error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(false, errors.New("db down"))
		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	t.Run("session left progressing before the rotation", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusEnding), nil)
		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	t.Run("read error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, errors.New("db down"))
		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	// the old transcribe is stopped in the background after the overlap, those calls are allowed
	allowRetire := func(fx *fixture) {
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), gomock.Any()).Return(nil, requesthandler.ErrNotFound).AnyTimes()
		fx.cache.EXPECT().TranscribeDelete(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	}

	t.Run("the transcribe is renewed and the next rotation is a full period away", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		row := testRowMedia(interpret.StatusProgressing)
		row.TranscribeGeneration = 3
		since := testNow.Add(-rotationAge).UnixMilli()

		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{Session: idSession, SinceMilli: since}, nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(3)
		// strict: only the call of the session is named
		fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), cucustomer.IDInterpretManagerRotate, uuid.Nil, uuid.Nil, gomock.Any(), idOriginCall, "en-US", gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
		fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, 3, tid(601), idOriginTr, testNow.Add(rotationAge)).Return(true, nil)
		allowRetire(fx)

		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	t.Run("the STT provider of the session is kept by the new stream", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		row := testRowMedia(interpret.StatusProgressing)
		row.STTProvider = "moonshine"
		since := testNow.Add(-rotationAge).UnixMilli()

		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{Session: idSession, SinceMilli: since}, nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(3)
		fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), cucustomer.IDInterpretManagerRotate, uuid.Nil, uuid.Nil, gomock.Any(), idOriginCall, "en-US", gomock.Any(), tmtranscribe.ProviderMoonshine, gomock.Any()).Return(nil, nil)
		fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, gomock.Any(), tid(601), idOriginTr, gomock.Any()).Return(true, nil)
		allowRetire(fx)

		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	t.Run("a session with no STT provider rotates with the default order", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		since := testNow.Add(-rotationAge).UnixMilli()

		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusProgressing), nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{Session: idSession, SinceMilli: since}, nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(3)
		fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), cucustomer.IDInterpretManagerRotate, uuid.Nil, uuid.Nil, gomock.Any(), idOriginCall, "en-US", gomock.Any(), tmtranscribe.ProviderEmpty, gomock.Any()).Return(nil, nil)
		fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, gomock.Any(), tid(601), idOriginTr, gomock.Any()).Return(true, nil)
		allowRetire(fx)

		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	t.Run("a failed start of the new stream keeps the old one", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusProgressing), nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{SinceMilli: testNow.Add(-rotationAge).UnixMilli()}, nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), gomock.Any()).Return(nil)
		fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("duplicate"))
		fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tid(601)).Return(nil)

		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})

	t.Run("a superseded rotation is not an error", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		fx.db.EXPECT().InterpretRotateLease(gomock.Any(), idSession, interpret.FlowOut, testNow, testNow.Add(rotationRetry)).Return(true, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusProgressing), nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{SinceMilli: testNow.Add(-rotationAge).UnixMilli()}, nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), gomock.Any()).Return(nil).Times(2)
		fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
		fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, 0, tid(601), idOriginTr, gomock.Any()).Return(false, nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), tid(601)).Return(nil, requesthandler.ErrNotFound)
		fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tid(601)).Return(nil)

		fx.h.rotate(context.Background(), testRow(interpret.StatusProgressing))
	})
}

func Test_rotateTranscribe(t *testing.T) {
	boom := errors.New("boom")
	next := testNow.Add(rotationRetry)

	// ageValue returns the key value of a transcribe of the given age
	ageValue := func(age time.Duration) *cachehandler.TranscribeValue {
		return &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.Add(-age).UnixMilli()}
	}

	t.Run("a stream renewed in this round is left alone", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(100*time.Second), nil)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("just under the renewal age is left alone", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge-30*time.Second-time.Millisecond), nil)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("at the renewal age the stream is renewed", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge-30*time.Second), nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
		err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next)
		if !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})

	t.Run("a stream older than the provider allows ends the session", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationGiveUp), nil)
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonFailure,
			map[interpret.Field]any{interpret.FieldErrorMessage: "the speech recognition could not be renewed"}).Return(false, nil)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); err == nil {
			t.Errorf("Wrong match. expect: error")
		}
	})

	t.Run("one second before the give up age is still renewed", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationGiveUp-time.Second), nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("cache error is returned", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("a lost key is treated as due", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("a stale predecessor is stopped first", func(t *testing.T) {
		fx := newFixture(t)
		row := testRowMedia(interpret.StatusProgressing)
		row.PrevTranscribeID = tid(33)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge), nil)
		gomock.InOrder(
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), tid(33)).Return(nil, requesthandler.ErrNotFound),
			fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tid(33)).Return(nil),
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom),
		)
		if err := rotateOut(fx.h, row, next); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	for _, tt := range []struct {
		name  string
		owner uuid.UUID
		want  uuid.UUID
	}{
		{"owner of the first stream alternates to the second system customer", cucustomer.IDInterpretManager, cucustomer.IDInterpretManagerRotate},
		{"owner of the second stream alternates back", cucustomer.IDInterpretManagerRotate, cucustomer.IDInterpretManager},
		{"unknown owner starts with the first system customer", tid(80), cucustomer.IDInterpretManager},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(tid(601))
			fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge), nil)
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: tt.owner}, nil)
			fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), gomock.Any()).Return(nil)
			fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), tt.want, uuid.Nil, uuid.Nil, gomock.Any(), idOriginCall, "en-US", gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom)
			fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tid(601)).Return(nil)

			if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); !errors.Is(err, boom) {
				t.Errorf("Wrong match. got: %v", err)
			}
		})
	}

	t.Run("the key of the successor is written before the stream starts", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge), nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		want := &cachehandler.TranscribeValue{
			Session: idSession, State: cachehandler.TranscribeStateActive,
			SinceMilli: testNow.UnixMilli(), SwitchAtMilli: testNow.Add(pendingBoundary).UnixMilli(),
		}
		gomock.InOrder(
			fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), want).Return(nil),
			fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, boom),
			fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tid(601)).Return(nil),
		)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("the key of the successor cannot be written", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(tid(601))
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge), nil)
		fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), gomock.Any()).Return(boom)
		if err := rotateOut(fx.h, testRowMedia(interpret.StatusProgressing), next); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	for _, tt := range []struct {
		name      string
		ok        bool
		commitErr error
	}{
		{"commit lost: the session ended or another replica won", false, nil},
		{"commit error is handled like a lost commit", false, boom},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(tid(601))
			row := testRowMedia(interpret.StatusProgressing)
			row.TranscribeGeneration = 7
			fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(ageValue(rotationAge), nil)
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
			fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), gomock.Any()).Return(nil).Times(2)
			fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
			fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, 7, tid(601), idOriginTr, next).Return(tt.ok, tt.commitErr)
			// the new stream is not needed: stopped and its key removed, the old one stays untouched
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), tid(601)).Return(nil, requesthandler.ErrNotFound)
			fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tid(601)).Return(nil)

			err := rotateOut(fx.h, row, next)
			expect := tt.commitErr
			if expect == nil {
				expect = errRotateSuperseded
			}
			if !errors.Is(err, expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", expect, err)
			}
		})
	}

	for _, tt := range []struct {
		name string
		row  *interpret.Interpret
		old  uuid.UUID
		call uuid.UUID
		lang string
	}{
		{"success of the session of the origin call", testRowMedia(interpret.StatusProgressing), idOriginTr, idOriginCall, "en-US"},
		{"success of the session of the peer call", func() *interpret.Interpret {
			r := testPeerRowMedia(interpret.StatusProgressing)
			r.TranscribeID = idPeerTr

			return r
		}(), idPeerTr, idPeerCall, "es-ES"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(tid(601))
			row := tt.row
			row.TranscribeGeneration = 2
			old := ageValue(rotationAge + time.Second)

			fx.cache.EXPECT().TranscribeGet(gomock.Any(), tt.old).Return(old, nil)
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), tt.old).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)
			switchAt := testNow.Add(rotationOverlap).UnixMilli()
			gomock.InOrder(
				// until the start returns, the boundary is the latest it can be
				fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.UnixMilli(), SwitchAtMilli: testNow.Add(pendingBoundary).UnixMilli()}).Return(nil),
				fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), cucustomer.IDInterpretManagerRotate, uuid.Nil, uuid.Nil, gomock.Any(), tt.call, tt.lang, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil),
				// the boundary follows the moment the new stream is live
				fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.UnixMilli(), SwitchAtMilli: switchAt}).Return(nil),
				fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, 2, tid(601), tt.old, next).Return(true, nil),
				// the old stream keeps its start time and gets only the finals up to the boundary
				fx.cache.EXPECT().TranscribeSet(gomock.Any(), tt.old, &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateRetiring, SinceMilli: old.SinceMilli, SwitchAtMilli: switchAt}).Return(nil),
			)
			// the old stream is stopped in the background after the overlap
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), tt.old).Return(nil, requesthandler.ErrNotFound).AnyTimes()
			fx.cache.EXPECT().TranscribeDelete(gomock.Any(), tt.old).Return(nil).AnyTimes()

			if err := rotateOut(fx.h, row, next); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_reconcileOne(t *testing.T) {
	tests := []struct {
		name string

		call   *cmcall.Call
		getErr error

		expectEnd bool
	}{
		{name: "call is gone", getErr: requesthandler.ErrNotFound, expectEnd: true},
		{name: "call read error is not a reason to end", getErr: errors.New("rpc timeout")},
		{name: "call hung up", call: mkCall(idOriginCall, cmcall.StatusHangup), expectEnd: true},
		{name: "call terminating", call: mkCall(idOriginCall, cmcall.StatusTerminating), expectEnd: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// strict: only the call of the session is read. A read of the peer call fails the test
			fx := newFixture(t)
			fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(tt.call, tt.getErr)
			if tt.expectEnd {
				fx.expectEnd(interpret.EndReasonCallHangup)
			}

			fx.h.reconcileOne(context.Background(), testRowMedia(interpret.StatusProgressing))
		})
	}

	t.Run("a peer call that is gone or hung up does not end the session (the structure events decide)", func(t *testing.T) {
		fx := newFixture(t)
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(mkCall(idOriginCall, cmcall.StatusProgressing), nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusProgressing), nil).Times(2)
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idOriginCall, idSession).Return(true, nil)
		fx.cache.EXPECT().FlowSessionAcquire(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(true, nil)
		fx.cache.EXPECT().ConfbridgeSetAdd(gomock.Any(), idConfbridge, idSession).Return(nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{}, nil)

		fx.h.reconcileOne(context.Background(), testRowMedia(interpret.StatusProgressing))
	})

	t.Run("a flushed cache is rebuilt from the row (the call column)", func(t *testing.T) {
		fx := newFixture(t)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusProgressing), nil).Times(2)
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idOriginCall, idSession).Return(true, nil)
		fx.cache.EXPECT().FlowSessionAcquire(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(true, nil)
		fx.cache.EXPECT().ConfbridgeSetAdd(gomock.Any(), idConfbridge, idSession).Return(nil)
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), idOriginTr, &cachehandler.TranscribeValue{
			Session: idSession, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.UnixMilli(),
		}).Return(nil)

		fx.h.reconcileOne(context.Background(), testRowMedia(interpret.StatusProgressing))
	})

	t.Run("a row without transcribe id rebuilds no transcribe key", func(t *testing.T) {
		fx := newFixture(t)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil).Times(2)
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idOriginCall, idSession).Return(true, nil)
		fx.cache.EXPECT().FlowSessionAcquire(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(true, nil)
		fx.cache.EXPECT().ConfbridgeSetAdd(gomock.Any(), idConfbridge, idSession).Return(nil)

		fx.h.reconcileOne(context.Background(), testRow(interpret.StatusProgressing))
	})
}

func Test_reconcileOne_endedInBetween(t *testing.T) {
	// the session ended while the call was read: the keys that the end released are not given back
	for _, name := range []string{"ended", "read error"} {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, nil)
			if name == "ended" {
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusEnded), nil)
			} else {
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, errors.New("db down"))
			}

			fx.h.reconcileOne(context.Background(), testRowMedia(interpret.StatusProgressing))
		})
	}
}

func Test_reconcileOne_endedAfterRestore(t *testing.T) {
	// the end released the keys between the check and the restore: the restored keys are taken back
	fx := newFixture(t)
	fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, nil)
	gomock.InOrder(
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusProgressing), nil),
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRowMedia(interpret.StatusEnded), nil),
	)
	fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idOriginCall, idSession).Return(true, nil)
	fx.cache.EXPECT().FlowSessionAcquire(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(true, nil)
	fx.cache.EXPECT().ConfbridgeSetAdd(gomock.Any(), idConfbridge, idSession).Return(nil)
	fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{}, nil)

	fx.cache.EXPECT().CallSessionRelease(gomock.Any(), idOriginCall, idSession).Return(nil)
	fx.cache.EXPECT().FlowSessionRelease(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(nil)
	fx.cache.EXPECT().ConfbridgeSetRemove(gomock.Any(), idConfbridge, idSession).Return(nil)
	fx.cache.EXPECT().ConfbridgeSetDirRemove(gomock.Any(), idConfbridge, idSession).Return(nil)
	fx.cache.EXPECT().FailReset(gomock.Any(), idSession).Return(nil)
	fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil)

	fx.h.reconcileOne(context.Background(), testRowMedia(interpret.StatusProgressing))
}

func Test_reconcile(t *testing.T) {
	filters := map[interpret.Field]any{interpret.FieldStatus: interpret.StatusProgressing, interpret.FieldDeleted: false}

	t.Run("list error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), "", filters).Return(nil, errors.New("db down"))
		fx.h.reconcile(context.Background())
	})

	t.Run("short page ends the scan", func(t *testing.T) {
		fx := newFixture(t)
		// a failed lookup is not a gone call: the row is kept
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("rpc timeout")).AnyTimes()
		fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), "", filters).Return([]*interpret.Interpret{testRow(interpret.StatusProgressing)}, nil)
		fx.h.reconcile(context.Background())
	})

	t.Run("pages are limited to ten", func(t *testing.T) {
		fx := newFixture(t)
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("rpc timeout")).AnyTimes() // the calls cannot be read: rows are skipped cheaply
		page := make([]*interpret.Interpret, 100)
		for i := range page {
			r := testRow(interpret.StatusProgressing)
			r.ID = tid(3000 + i)
			tm := testNow.Add(-time.Duration(i) * time.Second)
			r.TMCreate = &tm
			page[i] = r
		}
		token := page[99].TMCreate.UTC().Format("2006-01-02T15:04:05.000000Z")
		gomock.InOrder(
			fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), "", filters).Return(page, nil),
			fx.db.EXPECT().InterpretList(gomock.Any(), uint64(100), token, filters).Return(page, nil).Times(9),
		)
		fx.h.reconcile(context.Background())
	})
}

func Test_sweep(t *testing.T) {
	old := testNow.Add(-sweepOrphanAge - time.Minute)
	young := testNow.Add(-time.Minute)

	trList := func(id uuid.UUID, tm *time.Time) tmtranscribe.Transcribe {
		return tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: id}, TMCreate: tm}
	}
	spList := func(id uuid.UUID, pod string, tm *time.Time) *tmspeaking.Speaking {
		return &tmspeaking.Speaking{Identity: commonidentity.Identity{ID: id}, PodID: pod, TMCreate: tm}
	}

	// the database is asked for every live status
	expectLive := func(fx *fixture, live *interpret.Interpret) {
		for _, st := range []interpret.Status{interpret.StatusStarting, interpret.StatusProgressing, interpret.StatusEnding} {
			rows := []*interpret.Interpret{}
			if st == interpret.StatusProgressing && live != nil {
				rows = append(rows, live)
			}
			fx.db.EXPECT().InterpretList(gomock.Any(), uint64(1000), "", map[interpret.Field]any{interpret.FieldStatus: st}).Return(rows, nil)
		}
	}

	t.Run("another replica holds the sweep", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), sweepInterval-reapInterval).Return(false, nil)
		fx.h.sweep(context.Background())
	})

	t.Run("lock error", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), gomock.Any()).Return(false, errors.New("redis down"))
		fx.h.sweep(context.Background())
	})

	t.Run("list error stops before anything is removed", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), gomock.Any()).Return(true, nil)
		fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("db down"))
		fx.h.sweep(context.Background())
	})

	t.Run("orphans are removed, live and young media are kept", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), sweepInterval-reapInterval).Return(true, nil)
		live := testRowMedia(interpret.StatusProgressing)
		live.PrevTranscribeID = tid(41)
		expectLive(fx, live)

		orphanA, orphanB, orphanC := tid(51), tid(52), tid(53)
		fx.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), map[tmtranscribe.Field]any{
			tmtranscribe.FieldCustomerID: cucustomer.IDInterpretManager, tmtranscribe.FieldStatus: tmtranscribe.StatusProgressing, tmtranscribe.FieldDeleted: false,
		}).Return([]tmtranscribe.Transcribe{
			trList(idOriginTr, &old), // live
			trList(tid(41), &old),    // live previous
			trList(orphanA, &old),    // orphan
			trList(orphanB, &young),  // too young: it may be in the middle of a start
			trList(tid(54), nil),     // no create time: never touched
		}, nil)
		fx.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), map[tmtranscribe.Field]any{
			tmtranscribe.FieldCustomerID: cucustomer.IDInterpretManagerRotate, tmtranscribe.FieldStatus: tmtranscribe.StatusProgressing, tmtranscribe.FieldDeleted: false,
		}).Return([]tmtranscribe.Transcribe{trList(orphanC, &old)}, nil)
		for _, id := range []uuid.UUID{orphanA, orphanC} {
			fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), id).Return(nil, requesthandler.ErrNotFound)
			// the sweep does not know the flow of an orphan: both keys are removed
			fx.cache.EXPECT().TranscribeDelete(gomock.Any(), id).Return(nil)
			fx.cache.EXPECT().TranscribeInDelete(gomock.Any(), id).Return(nil)
		}

		fx.req.EXPECT().TTSV1SpeakingGets(gomock.Any(), "", uint64(100), map[tmspeaking.Field]any{
			tmspeaking.FieldCustomerID: cucustomer.IDInterpretManager, tmspeaking.FieldDeleted: false,
		}).Return([]*tmspeaking.Speaking{
			spList(idOriginSpk, "pod-a", &old), // live
			spList(tid(61), "pod-x", &old),     // orphan with a pod: stopped and deleted
			spList(tid(62), "", &old),          // orphan without a pod: deleted only
			spList(tid(63), "pod-y", &young),   // too young
			spList(tid(64), "pod-z", nil),      // no create time
		}, nil)
		fx.req.EXPECT().TTSV1SpeakingStop(gomock.Any(), "pod-x", tid(61)).Return(nil, nil)
		fx.req.EXPECT().TTSV1SpeakingDelete(gomock.Any(), tid(61)).Return(nil, nil)
		fx.req.EXPECT().TTSV1SpeakingDelete(gomock.Any(), tid(62)).Return(nil, nil)

		fx.h.sweep(context.Background())
	})

	t.Run("a failing transcribe list does not stop the other owner or the speakings", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), gomock.Any()).Return(true, nil)
		expectLive(fx, nil)
		fx.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, errors.New("rpc timeout")).Times(2)
		fx.req.EXPECT().TTSV1SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
		fx.h.sweep(context.Background())
	})

	t.Run("speaking list error", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), gomock.Any()).Return(true, nil)
		expectLive(fx, nil)
		fx.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil).Times(2)
		fx.req.EXPECT().TTSV1SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, errors.New("rpc timeout"))
		fx.h.sweep(context.Background())
	})
}

func Test_runEvery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var runs atomic.Int32
	done := make(chan struct{})
	go func() {
		(&interpretHandler{}).runEvery(ctx, 2*time.Millisecond, func(context.Context) {
			if runs.Add(1) == 3 {
				cancel()
			}
		})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. the loop did not stop with the context")
	}
	if runs.Load() < 3 {
		t.Errorf("Wrong match. expect: at least 3 runs, got: %d", runs.Load())
	}
}

// pendingBoundary is the boundary of a new stream whose start has not returned yet.
var pendingBoundary = time.Duration(transcribeStartTimeout)*time.Millisecond + rotationOverlap

// The boundary of the rotation follows the moment that the new stream is live, so a slow start does not
// leave a gap between the two streams.
func Test_rotateTranscribe_boundaryFollowsSlowStart(t *testing.T) {
	fx := newFixture(t)
	fx.sequenceUUIDs(tid(601))
	next := testNow.Add(rotationRetry)
	row := testRowMedia(interpret.StatusProgressing)

	fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(&cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.Add(-rotationAge).UnixMilli()}, nil)
	fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(&tmtranscribe.Transcribe{CustomerID: cucustomer.IDInterpretManager}, nil)

	startDone := testNow.Add(8 * time.Second)
	final := &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.UnixMilli(), SwitchAtMilli: startDone.Add(rotationOverlap).UnixMilli()}
	gomock.InOrder(
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), gomock.Any()).Return(nil),
		fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), tid(601), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _, _, _, _ uuid.UUID, _ tmtranscribe.ReferenceType, _ uuid.UUID, _ string, _ tmtranscribe.Direction, _ tmtranscribe.Provider, _ int) (*tmtranscribe.Transcribe, error) {
				fx.now = startDone
				return nil, nil
			}),
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), tid(601), final).Return(nil),
		fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), idSession, interpret.FlowOut, 0, tid(601), idOriginTr, next).Return(true, nil),
		fx.cache.EXPECT().TranscribeSet(gomock.Any(), idOriginTr, gomock.Any()).Return(nil),
	)
	fx.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), idOriginTr).Return(nil, requesthandler.ErrNotFound).AnyTimes()
	fx.cache.EXPECT().TranscribeDelete(gomock.Any(), idOriginTr).Return(nil).AnyTimes()

	if err := rotateOut(fx.h, row, next); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_reconcileOne_callKeyHeldByAnotherSession_warns(t *testing.T) {
	fx := newFixture(t)
	fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, nil)
	fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusProgressing), nil).Times(2)
	fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idOriginCall, idSession).Return(false, nil)
	fx.cache.EXPECT().FlowSessionAcquire(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(true, nil)
	fx.cache.EXPECT().ConfbridgeSetAdd(gomock.Any(), idConfbridge, idSession).Return(nil)

	hook := logtest.NewGlobal()
	defer hook.Reset()

	fx.h.reconcileOne(context.Background(), testRow(interpret.StatusProgressing))

	found := false
	for _, e := range hook.AllEntries() {
		if e.Level == logrus.WarnLevel && e.Data["interpret_id"] == idSession {
			found = true
		}
	}
	if !found {
		t.Errorf("Wrong match. expect a warning with the interpret id, got: %v", hook.AllEntries())
	}
}
