package transcribehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/models/transcript"
	"monorepo/bin-transcribe-manager/pkg/dbhandler"
	"monorepo/bin-transcribe-manager/pkg/transcripthandler"
)

var (
	asyncTranscribeID = uuid.FromStringOrNil("7a000000-0000-11f0-0000-000000000001")
	asyncCustomerID   = uuid.FromStringOrNil("7a000000-0000-11f0-0000-000000000002")
	asyncRecordingID  = uuid.FromStringOrNil("7a000000-0000-11f0-0000-000000000003")
)

type recordingMocks struct {
	db         *dbhandler.MockDBHandler
	notify     *notifyhandler.MockNotifyHandler
	transcript *transcripthandler.MockTranscriptHandler
	util       *utilhandler.MockUtilHandler
	req        *requesthandler.MockRequestHandler
}

func newRecordingHandler(t *testing.T) (*transcribeHandler, recordingMocks) {
	mc := gomock.NewController(t)
	m := recordingMocks{
		db:         dbhandler.NewMockDBHandler(mc),
		notify:     notifyhandler.NewMockNotifyHandler(mc),
		transcript: transcripthandler.NewMockTranscriptHandler(mc),
		util:       utilhandler.NewMockUtilHandler(mc),
		req:        requesthandler.NewMockRequestHandler(mc),
	}
	return &transcribeHandler{
		utilHandler:       m.util,
		reqHandler:        m.req,
		db:                m.db,
		notifyHandler:     m.notify,
		transcriptHandler: m.transcript,
		recordingSlots:    make(chan struct{}, 1),
	}, m
}

// shorten sets a limit for the duration of the test.
func shorten(t *testing.T, limit *time.Duration, d time.Duration) {
	old := *limit
	*limit = d
	t.Cleanup(func() { *limit = old })
}

func newRecordingTranscribe(status transcribe.Status) *transcribe.Transcribe {
	return &transcribe.Transcribe{
		Identity:      commonidentity.Identity{ID: asyncTranscribeID, CustomerID: asyncCustomerID},
		ReferenceType: transcribe.ReferenceTypeRecording,
		ReferenceID:   asyncRecordingID,
		Status:        status,
		Language:      "en-US",
	}
}

// expectClose expects the final status change of the transcribe and returns a channel that is
// closed when its event is published.
func expectClose(m recordingMocks, status transcribe.Status, eventType string) chan struct{} {
	published := make(chan struct{})
	res := newRecordingTranscribe(status)
	m.db.EXPECT().TranscribeUpdateStatusIfProgressing(gomock.Any(), asyncTranscribeID, status).Return(true, nil)
	m.db.EXPECT().TranscribeGet(gomock.Any(), asyncTranscribeID).Return(res, nil)
	m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), asyncCustomerID, eventType, res).Do(
		func(context.Context, uuid.UUID, string, notifyhandler.WebhookMessage) { close(published) })
	return published
}

func expectNoTranscripts(m recordingMocks) {
	m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return([]*transcript.Transcript{}, nil)
}

func waitFor(t *testing.T, c chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
}

func assertNotCompleted(t *testing.T, err error) {
	t.Helper()
	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) || ve.Status != cerrors.StatusFailedPrecondition || ve.Reason != "TRANSCRIBE_NOT_COMPLETED" {
		t.Errorf("Wrong match. expect: TRANSCRIBE_NOT_COMPLETED, got: %v", err)
	}
}

func expectCreateRecording(m recordingMocks) {
	m.db.EXPECT().TranscribeGetByCustomerIDAndReferenceIDAndLanguage(gomock.Any(), asyncCustomerID, asyncRecordingID, "en-US").Return(nil, dbhandler.ErrNotFound)
	m.db.EXPECT().TranscribeCreate(gomock.Any(), gomock.Any()).Return(nil)
	m.db.EXPECT().TranscribeGet(gomock.Any(), asyncTranscribeID).Return(newRecordingTranscribe(transcribe.StatusProgressing), nil)
	m.req.EXPECT().FlowV1VariableSetVariable(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), asyncCustomerID, transcribe.EventTypeTranscribeCreated, gomock.Any())
}

func Test_startRecording_asyncRespondsBeforeTheTranscriptionCompletes(t *testing.T) {
	h, m := newRecordingHandler(t)
	expectCreateRecording(m)
	m.db.EXPECT().TranscribeGetWithoutCache(gomock.Any(), asyncTranscribeID).Return(newRecordingTranscribe(transcribe.StatusProgressing), nil)

	release := make(chan struct{})
	m.transcript.EXPECT().Recording(gomock.Any(), asyncCustomerID, asyncTranscribeID, asyncRecordingID, "en-US").DoAndReturn(
		func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) ([]*transcript.Transcript, error) {
			<-release
			return []*transcript.Transcript{}, nil
		})
	published := expectClose(m, transcribe.StatusDone, transcribe.EventTypeTranscribeDone)

	res, err := h.startRecording(context.Background(), asyncTranscribeID, false, asyncCustomerID, uuid.Nil, uuid.Nil, asyncRecordingID, "en-US", "", true)
	if err != nil || res.Status != transcribe.StatusProgressing {
		t.Fatalf("Wrong match. expect: a progressing transcribe, got: %v and %v", res, err)
	}

	close(release)
	waitFor(t, published)
}

func Test_startRecording_asyncFailures(t *testing.T) {
	tests := []struct {
		name      string
		recording func(ctx context.Context) ([]*transcript.Transcript, error)
	}{
		{"speech recognition error", func(context.Context) ([]*transcript.Transcript, error) {
			return nil, fmt.Errorf("stt failed")
		}},
		{"panic", func(context.Context) ([]*transcript.Transcript, error) {
			panic("broken")
		}},
		{"over the time limit while saving the transcripts", func(ctx context.Context) ([]*transcript.Transcript, error) {
			<-ctx.Done()
			return []*transcript.Transcript{}, nil
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shorten(t, &recordingWorkTimeout, 20*time.Millisecond)
			h, m := newRecordingHandler(t)
			expectCreateRecording(m)
			m.db.EXPECT().TranscribeGetWithoutCache(gomock.Any(), asyncTranscribeID).Return(newRecordingTranscribe(transcribe.StatusProgressing), nil)
			m.transcript.EXPECT().Recording(gomock.Any(), asyncCustomerID, asyncTranscribeID, asyncRecordingID, "en-US").DoAndReturn(
				func(ctx context.Context, _, _, _ uuid.UUID, _ string) ([]*transcript.Transcript, error) {
					return tt.recording(ctx)
				})
			expectNoTranscripts(m)
			published := expectClose(m, transcribe.StatusFailed, transcribe.EventTypeTranscribeFailed)

			res, err := h.startRecording(context.Background(), asyncTranscribeID, false, asyncCustomerID, uuid.Nil, uuid.Nil, asyncRecordingID, "en-US", "", true)
			if err != nil || res.Status != transcribe.StatusProgressing {
				t.Fatalf("Wrong match. expect: a progressing transcribe, got: %v and %v", res, err)
			}
			waitFor(t, published)
		})
	}
}

func Test_startRecording_existing(t *testing.T) {
	t.Run("async returns the progressing transcribe at once", func(t *testing.T) {
		h, m := newRecordingHandler(t)
		existing := newRecordingTranscribe(transcribe.StatusProgressing)
		m.db.EXPECT().TranscribeGetByCustomerIDAndReferenceIDAndLanguage(gomock.Any(), asyncCustomerID, asyncRecordingID, "en-US").Return(existing, nil)

		res, err := h.startRecording(context.Background(), asyncTranscribeID, false, asyncCustomerID, uuid.Nil, uuid.Nil, asyncRecordingID, "en-US", "", true)
		if err != nil || res != existing {
			t.Errorf("Wrong match. expect: the existing transcribe, got: %v and %v", res, err)
		}
	})

	t.Run("a lookup error does not create a second transcribe", func(t *testing.T) {
		h, m := newRecordingHandler(t)
		m.db.EXPECT().TranscribeGetByCustomerIDAndReferenceIDAndLanguage(gomock.Any(), asyncCustomerID, asyncRecordingID, "en-US").Return(nil, fmt.Errorf("database is gone"))

		res, err := h.startRecording(context.Background(), asyncTranscribeID, false, asyncCustomerID, uuid.Nil, uuid.Nil, asyncRecordingID, "en-US", "", true)
		if err == nil || res != nil {
			t.Errorf("Wrong match. expect: error, got: %v and %v", res, err)
		}
	})
}

func Test_runRecording_doesNotRun(t *testing.T) {
	t.Run("no free slot in time", func(t *testing.T) {
		shorten(t, &recordingSlotTimeout, 10*time.Millisecond)
		h, m := newRecordingHandler(t)
		h.recordingSlots <- struct{}{}
		expectNoTranscripts(m)
		expectClose(m, transcribe.StatusFailed, transcribe.EventTypeTranscribeFailed)

		if _, err := h.runRecording(context.Background(), newRecordingTranscribe(transcribe.StatusProgressing)); err == nil {
			t.Errorf("Wrong match. expect: error, got: ok")
		}
	})

	t.Run("the context is over while waiting for a slot", func(t *testing.T) {
		h, m := newRecordingHandler(t)
		h.recordingSlots <- struct{}{}
		expectNoTranscripts(m)
		expectClose(m, transcribe.StatusFailed, transcribe.EventTypeTranscribeFailed)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := h.runRecording(ctx, newRecordingTranscribe(transcribe.StatusProgressing)); err == nil {
			t.Errorf("Wrong match. expect: error, got: ok")
		}
	})

	t.Run("deleted while waiting for a slot", func(t *testing.T) {
		h, m := newRecordingHandler(t)
		deleted := newRecordingTranscribe(transcribe.StatusProgressing)
		deleted.TMDelete = utilhandler.TimeNow()
		m.db.EXPECT().TranscribeGetWithoutCache(gomock.Any(), asyncTranscribeID).Return(deleted, nil)
		// no speech recognition, no status change, no event

		_, err := h.runRecording(context.Background(), newRecordingTranscribe(transcribe.StatusProgressing))
		assertNotCompleted(t, err)
		if len(h.recordingSlots) != 0 {
			t.Errorf("Wrong match. the slot was not released")
		}
	})
}

func Test_runRecording_lostTheStatusChange(t *testing.T) {
	// the transcribe was deleted during the transcription: the saved transcripts are removed, no event
	h, m := newRecordingHandler(t)
	transcriptID := uuid.FromStringOrNil("7a000000-0000-11f0-0000-000000000004")
	m.db.EXPECT().TranscribeGetWithoutCache(gomock.Any(), asyncTranscribeID).Return(newRecordingTranscribe(transcribe.StatusProgressing), nil)
	m.transcript.EXPECT().Recording(gomock.Any(), asyncCustomerID, asyncTranscribeID, asyncRecordingID, "en-US").Return([]*transcript.Transcript{}, nil)
	m.db.EXPECT().TranscribeUpdateStatusIfProgressing(gomock.Any(), asyncTranscribeID, transcribe.StatusDone).Return(false, nil)
	m.db.EXPECT().TranscribeGet(gomock.Any(), asyncTranscribeID).Return(newRecordingTranscribe(transcribe.StatusProgressing), nil)
	m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return([]*transcript.Transcript{{Identity: commonidentity.Identity{ID: transcriptID}}}, nil)
	m.transcript.EXPECT().Delete(gomock.Any(), transcriptID).Return(&transcript.Transcript{}, nil)

	_, err := h.runRecording(context.Background(), newRecordingTranscribe(transcribe.StatusProgressing))
	assertNotCompleted(t, err)
}

func Test_abortRecording_updateFailure(t *testing.T) {
	// the transcribe stays progressing; the sweep closes it later
	h, m := newRecordingHandler(t)
	m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return(nil, fmt.Errorf("list failed"))
	m.db.EXPECT().TranscribeUpdateStatusIfProgressing(gomock.Any(), asyncTranscribeID, transcribe.StatusFailed).Return(false, fmt.Errorf("update failed"))

	h.abortRecording(context.Background(), newRecordingTranscribe(transcribe.StatusProgressing))
}

func Test_waitRecording(t *testing.T) {
	deleted := newRecordingTranscribe(transcribe.StatusProgressing)
	deleted.TMDelete = utilhandler.TimeNow()

	tests := []struct {
		name string

		next      *transcribe.Transcribe
		nextError error

		expectDone         bool
		expectNotCompleted bool
	}{
		{name: "becomes done", next: newRecordingTranscribe(transcribe.StatusDone), expectDone: true},
		{name: "becomes failed", next: newRecordingTranscribe(transcribe.StatusFailed), expectNotCompleted: true},
		{name: "is deleted", next: deleted, expectNotCompleted: true},
		{name: "still progressing after the limit", next: newRecordingTranscribe(transcribe.StatusProgressing), expectNotCompleted: true},
		{name: "read error", nextError: fmt.Errorf("select failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shorten(t, &recordingWaitInterval, time.Millisecond)
			shorten(t, &recordingWaitTimeout, 50*time.Millisecond)
			h, m := newRecordingHandler(t)
			m.db.EXPECT().TranscribeGetByCustomerIDAndReferenceIDAndLanguage(gomock.Any(), asyncCustomerID, asyncRecordingID, "en-US").Return(newRecordingTranscribe(transcribe.StatusProgressing), nil)
			m.db.EXPECT().TranscribeGetWithoutCache(gomock.Any(), asyncTranscribeID).Return(tt.next, tt.nextError).MinTimes(1)

			res, err := h.startRecording(context.Background(), uuid.Nil, false, asyncCustomerID, uuid.Nil, uuid.Nil, asyncRecordingID, "en-US", "", false)
			if tt.expectDone {
				if err != nil || res.Status != transcribe.StatusDone {
					t.Errorf("Wrong match. expect: done, got: %v and %v", res, err)
				}
				return
			}
			if err == nil || res != nil {
				t.Fatalf("Wrong match. expect: error, got: %v and %v", res, err)
			}
			if tt.expectNotCompleted {
				assertNotCompleted(t, err)
			}
		})
	}
}

func Test_sweepRecordings(t *testing.T) {
	legacy := newRecordingTranscribe(transcribe.StatusProgressing)
	current := newRecordingTranscribe(transcribe.StatusProgressing)
	current.TMUpdate = utilhandler.TimeNow()

	tests := []struct {
		name string

		stale     *transcribe.Transcribe
		changed   bool
		updateErr error

		getErr        error
		expectEvent   bool
		expectCleanup bool
	}{
		{name: "interrupted transcription", stale: current, changed: true, expectEvent: true, expectCleanup: true},
		{name: "left by an earlier version: no event, transcripts kept", stale: legacy, changed: true},
		{name: "closed but not read back: transcripts still removed", stale: current, changed: true, getErr: fmt.Errorf("select failed"), expectCleanup: true},
		{name: "closed by another replica", stale: current},
		{name: "update error", stale: current, updateErr: fmt.Errorf("update failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newRecordingHandler(t)
			m.util.EXPECT().TimeGetCurTimeAdd(-recordingStaleAfter).Return("2027-01-01T00:00:00.000000Z")
			m.db.EXPECT().TranscribeList(gomock.Any(), uint64(100), "2027-01-01T00:00:00.000000Z", map[transcribe.Field]any{
				transcribe.FieldReferenceType: transcribe.ReferenceTypeRecording,
				transcribe.FieldStatus:        transcribe.StatusProgressing,
				transcribe.FieldDeleted:       false,
			}).Return([]*transcribe.Transcribe{tt.stale}, nil)
			m.db.EXPECT().TranscribeUpdateStatusIfProgressing(gomock.Any(), asyncTranscribeID, transcribe.StatusFailed).Return(tt.changed, tt.updateErr)
			if tt.updateErr == nil {
				m.db.EXPECT().TranscribeGet(gomock.Any(), asyncTranscribeID).Return(newRecordingTranscribe(transcribe.StatusFailed), tt.getErr)
			}
			if tt.expectEvent {
				m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), asyncCustomerID, transcribe.EventTypeTranscribeFailed, gomock.Any())
			}
			if tt.expectCleanup {
				expectNoTranscripts(m)
			}

			h.sweepRecordings(context.Background())
		})
	}
}

func Test_RunRecordingSweep(t *testing.T) {
	shorten(t, &recordingSweepInterval, time.Millisecond)
	h, m := newRecordingHandler(t)

	ctx, cancel := context.WithCancel(context.Background())
	m.util.EXPECT().TimeGetCurTimeAdd(gomock.Any()).Return("2027-01-01T00:00:00.000000Z").MinTimes(2)
	calls := 0
	m.db.EXPECT().TranscribeList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, uint64, string, map[transcribe.Field]any) ([]*transcribe.Transcribe, error) {
			calls++
			if calls == 2 {
				cancel()
			}
			return nil, fmt.Errorf("select failed")
		}).MinTimes(2)

	done := make(chan struct{})
	go func() {
		h.RunRecordingSweep(ctx)
		close(done)
	}()
	waitFor(t, done)
}

// the sweep must never fail a transcription that is still within its limits
func Test_recordingLimits(t *testing.T) {
	if recordingStaleAfter <= recordingSlotTimeout+recordingWorkTimeout+recordingCleanupTimeout+recordingCloseTimeout {
		t.Errorf("Wrong match. the sweep limit %v is not larger than the limits of a transcription", recordingStaleAfter)
	}
}

func Test_failedIsFinal(t *testing.T) {
	h, m := newRecordingHandler(t)
	failed := newRecordingTranscribe(transcribe.StatusFailed)
	m.db.EXPECT().TranscribeGet(gomock.Any(), asyncTranscribeID).Return(failed, nil).Times(2)

	res, err := h.Stop(context.Background(), asyncTranscribeID)
	if err != nil || res != failed {
		t.Errorf("Wrong match. expect: the failed transcribe, got: %v and %v", res, err)
	}
	// no reference check and no reschedule
	h.HealthCheck(context.Background(), asyncTranscribeID, 0)
}

func Test_Delete_runningRecording(t *testing.T) {
	// transcripts saved while the deletion runs are deleted again after the transcribe is deleted
	h, m := newRecordingHandler(t)
	tr := newRecordingTranscribe(transcribe.StatusProgressing)
	// Delete, and the lookup after the deletion. There is no stream to stop.
	m.db.EXPECT().TranscribeGet(gomock.Any(), asyncTranscribeID).Return(tr, nil).Times(2)
	gomock.InOrder(
		m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return([]*transcript.Transcript{}, nil),
		m.db.EXPECT().TranscribeDelete(gomock.Any(), asyncTranscribeID).Return(nil),
		m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return(nil, fmt.Errorf("list failed")),
	)
	m.notify.EXPECT().PublishEvent(gomock.Any(), transcribe.EventTypeTranscribeDeleted, gomock.Any())

	if _, err := h.Delete(context.Background(), asyncTranscribeID); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_deleteTranscripts_pages(t *testing.T) {
	page := make([]*transcript.Transcript, 1000)
	for i := range page {
		page[i] = &transcript.Transcript{}
	}

	tests := []struct {
		name      string
		deleteErr error
		pages     int
	}{
		{name: "reads until the last page", pages: 2},
		{name: "stops when nothing can be deleted", deleteErr: fmt.Errorf("delete failed"), pages: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newRecordingHandler(t)
			first := m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return(page, nil)
			if tt.pages == 2 {
				m.transcript.EXPECT().List(gomock.Any(), uint64(1000), "", gomock.Any()).Return(page[:1], nil).After(first)
			}
			m.transcript.EXPECT().Delete(gomock.Any(), gomock.Any()).Return(&transcript.Transcript{}, tt.deleteErr).Times(1000 + tt.pages - 1)

			if err := h.deleteTranscripts(context.Background(), asyncTranscribeID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// one process runs at most recordingMaxConcurrent transcriptions.
func Test_NewTranscribeHandler_recordingSlots(t *testing.T) {
	h, ok := NewTranscribeHandler(nil, nil, nil, nil, nil, testHostID).(*transcribeHandler)
	if !ok || cap(h.recordingSlots) != recordingMaxConcurrent || recordingMaxConcurrent != 10 {
		t.Errorf("Wrong match. expect: %d slots", recordingMaxConcurrent)
	}
}
