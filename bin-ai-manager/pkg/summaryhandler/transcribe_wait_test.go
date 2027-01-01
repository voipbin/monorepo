package summaryhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cmcustomer "monorepo/bin-customer-manager/models/customer"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"monorepo/bin-ai-manager/models/summary"
)

func shortenTranscribeWait(t *testing.T) {
	timeout, interval := transcribeWaitTimeout, transcribeWaitInterval
	transcribeWaitTimeout, transcribeWaitInterval = 50*time.Millisecond, time.Millisecond
	t.Cleanup(func() { transcribeWaitTimeout, transcribeWaitInterval = timeout, interval })
}

func waitTestTranscribe(status tmtranscribe.Status) *tmtranscribe.Transcribe {
	return &tmtranscribe.Transcribe{
		Identity:      commonidentity.Identity{ID: g4TrID, CustomerID: g4CustomerID},
		ReferenceType: tmtranscribe.ReferenceTypeRecording,
		Status:        status,
	}
}

func assertTranscriptionNotCompleted(t *testing.T, err error) {
	t.Helper()
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Status != cerrors.StatusFailedPrecondition || ve.Reason != "TRANSCRIPTION_NOT_COMPLETED" {
		t.Errorf("Wrong match. expect: TRANSCRIPTION_NOT_COMPLETED, got: %v", err)
	}
}

// an incomplete transcription must not produce a summary, and must not overwrite one: no
// transcript is read, no LLM request is made and nothing is written.
func Test_summaryOfIncompleteTranscription(t *testing.T) {
	deleted := waitTestTranscribe(tmtranscribe.StatusDone)
	deleted.TMDelete = utilhandler.TimeNow()

	states := []struct {
		name string
		tr   *tmtranscribe.Transcribe
		err  error
	}{
		{name: "still in progress after the limit", tr: waitTestTranscribe(tmtranscribe.StatusProgressing)},
		{name: "failed", tr: waitTestTranscribe(tmtranscribe.StatusFailed)},
		{name: "deleted", tr: deleted},
		{name: "cannot be read", err: errors.New("rpc failed")},
	}

	paths := []struct {
		name string
		run  func(m *g4Mocks, state *tmtranscribe.Transcribe, errState error) error
	}{
		{"recording start", func(m *g4Mocks, state *tmtranscribe.Transcribe, errState error) error {
			m.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]tmtranscribe.Transcribe{*waitTestTranscribe(tmtranscribe.StatusProgressing)}, nil)
			m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(state, errState).MinTimes(1)
			_, err := m.h.startReferenceTypeRecording(context.Background(), g4CustomerID, uuid.Nil, uuid.Nil, g4RefID, "en-US")
			return err
		}},
		{"recording regenerate", func(m *g4Mocks, state *tmtranscribe.Transcribe, errState error) error {
			sm := g4Summary(summary.ReferenceTypeRecording)
			sm.Status = summary.StatusDone
			sm.Content = "old"
			m.db.EXPECT().SummaryGet(gomock.Any(), g4SummaryID).Return(sm, nil)
			m.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]tmtranscribe.Transcribe{*waitTestTranscribe(tmtranscribe.StatusProgressing)}, nil)
			m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(state, errState).MinTimes(1)
			_, err := m.h.Regenerate(context.Background(), g4SummaryID, "")
			return err
		}},
		{"transcribe reference", func(m *g4Mocks, state *tmtranscribe.Transcribe, errState error) error {
			if errState != nil {
				// the reference type is known, but the state cannot be read while waiting
				first := m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(waitTestTranscribe(tmtranscribe.StatusProgressing), nil)
				m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(nil, errState).After(first)
			} else {
				m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(state, nil).MinTimes(2)
			}
			_, err := m.h.startReferenceTypeTranscribe(context.Background(), g4CustomerID, uuid.Nil, uuid.Nil, g4TrID, "en-US")
			return err
		}},
	}

	for _, p := range paths {
		for _, st := range states {
			t.Run(p.name+"/"+st.name, func(t *testing.T) {
				shortenTranscribeWait(t)
				mc := gomock.NewController(t)
				defer mc.Finish()

				assertTranscriptionNotCompleted(t, p.run(g4New(mc), st.tr, st.err))
			})
		}
	}
}

func Test_checkTranscribeReady_getError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := g4New(mc)
	rpcErr := errors.New("rpc failed")
	m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(nil, rpcErr)

	if err := m.h.checkTranscribeReady(context.Background(), g4TrID); !errors.Is(err, rpcErr) {
		t.Errorf("Wrong match. expect: the rpc error, got: %v", err)
	}
}

func Test_getRecordingTranscripts_waitsForTheTranscriptionInProgress(t *testing.T) {
	newID := uuid.FromStringOrNil("10000000-0000-4000-8000-0000000000b1")
	one := []tmtranscript.Transcript{{Identity: commonidentity.Identity{ID: g4ActiveID}}}

	tests := []struct {
		name        string
		transcripts []tmtranscript.Transcript
		expectNew   bool
	}{
		{name: "uses its transcripts once done", transcripts: one},
		{name: "done without transcripts: a system transcribe is made", expectNew: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shortenTranscribeWait(t)
			mc := gomock.NewController(t)
			defer mc.Finish()
			m := g4New(mc)

			// an older done transcribe without transcripts does not hide the one in progress
			emptyID := uuid.FromStringOrNil("10000000-0000-4000-8000-0000000000b2")
			m.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), map[tmtranscribe.Field]any{
				tmtranscribe.FieldReferenceID:   g4RefID.String(),
				tmtranscribe.FieldReferenceType: tmtranscribe.ReferenceTypeRecording,
				tmtranscribe.FieldDeleted:       false,
			}).Return([]tmtranscribe.Transcribe{
				*waitTestTranscribe(tmtranscribe.StatusProgressing),
				{Identity: commonidentity.Identity{ID: emptyID, CustomerID: g4CustomerID}, Status: tmtranscribe.StatusDone},
			}, nil)
			m.req.EXPECT().TranscribeV1TranscriptList(gomock.Any(), "", uint64(1000), map[tmtranscript.Field]any{
				tmtranscript.FieldDeleted:      false,
				tmtranscript.FieldTranscribeID: emptyID.String(),
			}).Return(nil, nil)

			first := m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(waitTestTranscribe(tmtranscribe.StatusProgressing), nil)
			m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(waitTestTranscribe(tmtranscribe.StatusDone), nil).After(first)
			m.req.EXPECT().TranscribeV1TranscriptList(gomock.Any(), "", uint64(1000), map[tmtranscript.Field]any{
				tmtranscript.FieldDeleted:      false,
				tmtranscript.FieldTranscribeID: g4TrID.String(),
			}).Return(tt.transcripts, nil)

			if tt.expectNew {
				m.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), uuid.Nil, cmcustomer.IDAIManager, uuid.Nil, uuid.Nil,
					tmtranscribe.ReferenceTypeRecording, g4RefID, defaultSTTFallbackLanguage, tmtranscribe.DirectionBoth, tmtranscribe.ProviderEmpty, 300000).
					Return(&tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: newID}, Status: tmtranscribe.StatusDone}, nil)
				m.req.EXPECT().TranscribeV1TranscriptList(gomock.Any(), "", uint64(1000), map[tmtranscript.Field]any{
					tmtranscript.FieldDeleted:      false,
					tmtranscript.FieldTranscribeID: newID.String(),
				}).Return(one, nil)
			}

			res, err := m.h.getRecordingTranscripts(context.Background(), uuid.Nil, g4RefID)
			if err != nil || len(res) != 1 {
				t.Errorf("Wrong match. expect: one transcript, got: %v and %v", res, err)
			}
		})
	}
}

func Test_getRecordingTranscripts_transcriptsOfTheWaitedTranscribeFail(t *testing.T) {
	shortenTranscribeWait(t)
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := g4New(mc)
	rpcErr := errors.New("rpc failed")

	m.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]tmtranscribe.Transcribe{*waitTestTranscribe(tmtranscribe.StatusProgressing)}, nil)
	m.req.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), g4TrID).Return(waitTestTranscribe(tmtranscribe.StatusDone), nil)
	m.req.EXPECT().TranscribeV1TranscriptList(gomock.Any(), "", uint64(1000), gomock.Any()).Return(nil, rpcErr)

	if _, err := m.h.getRecordingTranscripts(context.Background(), uuid.Nil, g4RefID); !errors.Is(err, rpcErr) {
		t.Errorf("Wrong match. expect: the rpc error, got: %v", err)
	}
}

// an older transcribe-manager returns the transcribe that is still progressing: no summary.
func Test_getRecordingTranscripts_newTranscribeNotDone(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := g4New(mc)

	m.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
	m.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), uuid.Nil, cmcustomer.IDAIManager, uuid.Nil, uuid.Nil,
		tmtranscribe.ReferenceTypeRecording, g4RefID, defaultSTTFallbackLanguage, tmtranscribe.DirectionBoth, tmtranscribe.ProviderEmpty, 300000).
		Return(waitTestTranscribe(tmtranscribe.StatusProgressing), nil)

	_, err := m.h.getRecordingTranscripts(context.Background(), uuid.Nil, g4RefID)
	assertTranscriptionNotCompleted(t, err)
}
