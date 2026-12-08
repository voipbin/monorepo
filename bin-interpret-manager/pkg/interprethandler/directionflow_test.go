package interprethandler

import (
	"context"
	"errors"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmstreaming "monorepo/bin-transcribe-manager/models/streaming"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
)

// ---------------------------------------------------------------------------
// the rotation of every flow
// ---------------------------------------------------------------------------

// rotateFixture is a progressing both session whose transcribes are old enough to be renewed.
func newRotateFixture(t *testing.T, outDue bool, inDue bool) (*dirFixture, *interpret.Interpret) {
	t.Helper()

	dfx := newDirFixture(t, tid(601), tid(602))

	row := testBothRowMedia(interpret.StatusProgressing)
	due := testNow.Add(-time.Second)
	later := testNow.Add(time.Hour)
	row.TMRotate, row.InTMRotate = &later, &later
	if outDue {
		row.TMRotate = &due
	}
	if inDue {
		row.InTMRotate = &due
	}
	row.TranscribeGeneration = 3
	row.InTranscribeGeneration = 7
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	// both streams are as old as the rotation age
	old := &cachehandler.TranscribeValue{Session: row.ID, State: cachehandler.TranscribeStateActive, SinceMilli: testNow.Add(-rotationAge).UnixMilli()}
	dfx.fc.mu.Lock()
	dfx.fc.transcribes[idOriginTr] = old
	dfx.fc.transcribesIn[idInTr] = old
	dfx.fc.mu.Unlock()

	return dfx, row
}

func Test_rotate_bothFlows(t *testing.T) {
	dfx, row := newRotateFixture(t, true, true)
	// the owner alternates per flow: the out stream was started by the system customer, the in stream by the other
	dfx.fm.trOwner[idOriginTr] = cucustomer.IDInterpretManager
	dfx.fm.trOwner[idInTr] = cucustomer.IDInterpretManagerRotate

	dfx.h.rotate(context.Background(), row)

	if got := dfx.fdb.leaseLog(); len(got) != 2 || got[0] != interpret.FlowOut || got[1] != interpret.FlowIn {
		t.Errorf("Wrong match. leased flows: %v", got)
	}

	// the successors: the out one on the call, the in one on the join channel of the call, direction in, and no one
	// names the peer call
	if len(dfx.fm.starts) != 2 {
		t.Fatalf("Wrong match. expect: 2 successors, got: %+v", dfx.fm.starts)
	}
	if dfx.fm.starts[0] != (startRecord{tid(601), cucustomer.IDInterpretManagerRotate, idOriginCall, "en-US", tmtranscribe.ReferenceTypeCall, tmtranscribe.DirectionIn}) {
		t.Errorf("Wrong match. out successor: %+v", dfx.fm.starts[0])
	}
	if dfx.fm.starts[1] != (startRecord{tid(602), cucustomer.IDInterpretManager, idOriginCall, "es-ES", tmtranscribe.ReferenceTypeCallJoin, tmtranscribe.DirectionIn}) {
		t.Errorf("Wrong match. in successor: %+v", dfx.fm.starts[1])
	}

	got := dfx.fdb.get(row.ID)
	next := testNow.Add(rotationAge)
	if got.TranscribeID != tid(601) || got.PrevTranscribeID != idOriginTr || got.TranscribeGeneration != 4 || got.TMRotate == nil || !got.TMRotate.Equal(next) {
		t.Errorf("Wrong match. out flow: %+v", got)
	}
	if got.InTranscribeID != tid(602) || got.InPrevTranscribeID != idInTr || got.InTranscribeGeneration != 8 || got.InTMRotate == nil || !got.InTMRotate.Equal(next) {
		t.Errorf("Wrong match. in flow: %+v", got)
	}

	// the keys of each flow are in its own key space
	if v, ok := dfx.fc.transcribe(tid(601)); !ok || v.State != cachehandler.TranscribeStateActive {
		t.Errorf("Wrong match. the out successor key: %+v, %v", v, ok)
	}
	if v, ok := dfx.fc.transcribeIn(tid(602)); !ok || v.State != cachehandler.TranscribeStateActive {
		t.Errorf("Wrong match. the in successor key: %+v, %v", v, ok)
	}
	if _, ok := dfx.fc.transcribeIn(tid(601)); ok {
		t.Errorf("Wrong match. the out successor must not have an in key")
	}
	if _, ok := dfx.fc.transcribe(tid(602)); ok {
		t.Errorf("Wrong match. the in successor must not have an out key")
	}
	if v, ok := dfx.fc.transcribe(idOriginTr); !ok || v.State != cachehandler.TranscribeStateRetiring {
		t.Errorf("Wrong match. the old out stream must be retiring: %+v, %v", v, ok)
	}
	if v, ok := dfx.fc.transcribeIn(idInTr); !ok || v.State != cachehandler.TranscribeStateRetiring {
		t.Errorf("Wrong match. the old in stream must be retiring: %+v, %v", v, ok)
	}
}

func Test_rotate_onlyTheDueFlow(t *testing.T) {
	tests := []struct {
		name   string
		outDue bool
		inDue  bool

		expectLeases []interpret.Flow
		expectCalls  []string
	}{
		{"only the in flow is due", false, true, []interpret.Flow{interpret.FlowIn}, []string{"es-ES"}},
		{"only the out flow is due", true, false, []interpret.Flow{interpret.FlowOut}, []string{"en-US"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx, row := newRotateFixture(t, tt.outDue, tt.inDue)
			// the first successor id is the one of the flow that is due
			dfx.h.rotate(context.Background(), row)

			if got := dfx.fdb.leaseLog(); len(got) != 1 || got[0] != tt.expectLeases[0] {
				t.Errorf("Wrong match. expect leases: %v, got: %v", tt.expectLeases, got)
			}
			if len(dfx.fm.starts) != 1 || dfx.fm.starts[0].language != tt.expectCalls[0] {
				t.Errorf("Wrong match. starts: %+v", dfx.fm.starts)
			}

			got := dfx.fdb.get(row.ID)
			if tt.inDue && (got.InTranscribeGeneration != 8 || got.TranscribeGeneration != 3 || got.TranscribeID != idOriginTr) {
				t.Errorf("Wrong match. only the in flow may change: %+v", got)
			}
			if tt.outDue && (got.TranscribeGeneration != 4 || got.InTranscribeGeneration != 7 || got.InTranscribeID != idInTr) {
				t.Errorf("Wrong match. only the out flow may change: %+v", got)
			}
		})
	}
}

// A rotation that was superseded ends only the attempt of that flow: the other flow is renewed.
func Test_rotate_supersededFlowDoesNotStopTheOther(t *testing.T) {
	dfx, row := newRotateFixture(t, true, true)

	// another replica commits the out rotation while this one starts its successor
	dfx.fm.startErr = func(n int) error {
		if n == 0 {
			dfx.fdb.mutate(row.ID, func(r *interpret.Interpret) { r.TranscribeGeneration++ })
		}
		return nil
	}

	dfx.h.rotate(context.Background(), row)

	got := dfx.fdb.get(row.ID)
	if got.TranscribeID != idOriginTr || got.TranscribeGeneration != 4 {
		t.Errorf("Wrong match. the superseded out flow must not be committed: %+v", got)
	}
	if got.InTranscribeID != tid(602) || got.InTranscribeGeneration != 8 {
		t.Errorf("Wrong match. the in flow must be renewed: %+v", got)
	}
	// the successor that was not needed is stopped
	if !containsID(dfx.fm.stoppedTr, tid(601)) {
		t.Errorf("Wrong match. the unused out successor must be stopped: %v", dfx.fm.stoppedTr)
	}
}

// A flow whose successor cannot be started is logged, the other flow is renewed.
func Test_rotate_failedFlowDoesNotStopTheOther(t *testing.T) {
	dfx, row := newRotateFixture(t, true, true)
	dfx.fm.startErr = func(n int) error { return failAt(n, 0, errors.New("rpc timeout")) }

	dfx.h.rotate(context.Background(), row)

	got := dfx.fdb.get(row.ID)
	if got.TranscribeID != idOriginTr {
		t.Errorf("Wrong match. the out flow must not change: %+v", got)
	}
	if got.InTranscribeID != tid(602) {
		t.Errorf("Wrong match. the in flow must be renewed: %+v", got)
	}
}

// A both row is rotated through the reaper when either column is due.
func Test_reapOnce_rotatesTheDueFlow(t *testing.T) {
	dfx, row := newRotateFixture(t, false, true)
	dfx.db.EXPECT().InterpretReapCandidates(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&interpret.ReapCandidates{RotateDue: []*interpret.Interpret{row}}, nil)

	dfx.h.reapOnce(context.Background())

	if got := dfx.fdb.leaseLog(); len(got) != 1 || got[0] != interpret.FlowIn {
		t.Errorf("Wrong match. leased flows: %v", got)
	}
}

// ---------------------------------------------------------------------------
// a lost transcribe
// ---------------------------------------------------------------------------

func Test_transcribeLost_perFlow(t *testing.T) {
	prevIn, prevOut := tid(35), tid(36)

	tests := []struct {
		name         string
		transcribeID uuid.UUID
		status       interpret.Status

		expectEnd bool
	}{
		{"the out transcribe of a both row", idOriginTr, interpret.StatusProgressing, true},
		{"the in transcribe of a both row", idInTr, interpret.StatusProgressing, true},
		{"a retired in transcribe that is still marked active is not the stream of the flow", prevIn, interpret.StatusProgressing, false},
		{"a retired out transcribe that is still marked active is not the stream of the flow", prevOut, interpret.StatusProgressing, false},
		{"the row is not progressing", idInTr, interpret.StatusEnding, false},
	}

	for _, tt := range tests {
		for _, via := range []string{"transcribe_done", "streaming_stopped"} {
			t.Run(tt.name+"/"+via, func(t *testing.T) {
				dfx := newDirFixture(t)
				row := testBothRowMedia(tt.status)
				row.PrevTranscribeID = prevOut
				row.InPrevTranscribeID = prevIn
				dfx.fdb.rows[row.ID] = row
				dfx.fc.holdKeys(row)
				dfx.fc.mu.Lock()
				dfx.fc.transcribes[prevOut] = &activeTranscribe
				dfx.fc.transcribesIn[prevIn] = &activeTranscribe
				dfx.fc.mu.Unlock()

				var err error
				if via == "transcribe_done" {
					err = dfx.h.EventTMTranscribeDone(context.Background(), &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: tt.transcribeID}})
				} else {
					err = dfx.h.EventTMStreamingStopped(context.Background(), &tmstreaming.Streaming{TranscribeID: tt.transcribeID})
				}
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}

				if !tt.expectEnd {
					if got := dfx.fdb.get(row.ID); got.Status != tt.status {
						t.Errorf("Wrong match. the row must not end, got: %s", got.Status)
					}
					return
				}

				got := dfx.waitStatus(t, row.ID, interpret.StatusFailed)
				if got.EndReason != interpret.EndReasonFailure {
					t.Errorf("Wrong match. expect: failure, got: %s", got.EndReason)
				}
				// both flows are cleaned up
				if !containsID(dfx.fm.stoppedTr, idOriginTr) || !containsID(dfx.fm.stoppedTr, idInTr) {
					t.Errorf("Wrong match. stopped: %v", dfx.fm.stoppedTr)
				}
			})
		}
	}
}

// The speech events of the in flow are found through the in key.
func Test_EventTMSpeech_inFlow(t *testing.T) {
	dfx := newDirFixture(t)
	row := testBothRowMedia(interpret.StatusProgressing)
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)
	tm := testNow

	dfx.cache.EXPECT().SpeechStartSet(gomock.Any(), idInTr, tm).Return(nil)
	dfx.cache.EXPECT().SpeechEndSet(gomock.Any(), idInTr, tm).Return(nil)

	if err := dfx.h.EventTMSpeechStarted(context.Background(), &tmstreaming.Speech{TranscribeID: idInTr, TMEvent: &tm}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if err := dfx.h.EventTMSpeechEnded(context.Background(), &tmstreaming.Speech{TranscribeID: idInTr, TMEvent: &tm}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// the utterances of every flow
// ---------------------------------------------------------------------------

func Test_EventTMTranscriptCreated_perFlow(t *testing.T) {
	tests := []struct {
		name string

		row          *interpret.Interpret
		transcribeID uuid.UUID

		expectSpeaker  uuid.UUID
		expectListener uuid.UUID
		expectFrom     string
		expectTo       string
		expectSpeaking uuid.UUID
		expectPod      string
		expectEchoRead uuid.UUID
		expectEchoPush uuid.UUID
	}{
		{
			name: "the out flow of a both row: the call speaks, the peer hears",
			row:  testBothRowMedia(interpret.StatusProgressing), transcribeID: idOriginTr,
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectFrom: "en-US", expectTo: "es-ES",
			expectSpeaking: idOriginSpk, expectPod: "pod-a", expectEchoRead: idOriginCall, expectEchoPush: idPeerCall,
		},
		{
			name: "the in flow of a both row: the peer speaks, the call hears, on the in speaking",
			row:  testBothRowMedia(interpret.StatusProgressing), transcribeID: idInTr,
			expectSpeaker: idPeerCall, expectListener: idOriginCall, expectFrom: "es-ES", expectTo: "en-US",
			expectSpeaking: idInSpk, expectPod: "pod-in", expectEchoRead: idPeerCall, expectEchoPush: idOriginCall,
		},
		{
			name: "an in only row",
			row:  testInRowMedia(interpret.StatusProgressing), transcribeID: idInTr,
			expectSpeaker: idPeerCall, expectListener: idOriginCall, expectFrom: "es-ES", expectTo: "en-US",
			expectSpeaking: idInSpk, expectPod: "pod-in", expectEchoRead: idPeerCall, expectEchoPush: idOriginCall,
		},
		{
			name: "a row of the previous image (no direction) is an out row",
			row: func() *interpret.Interpret {
				r := testRowMedia(interpret.StatusProgressing)
				r.Direction = ""
				return r
			}(), transcribeID: idOriginTr,
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectFrom: "en-US", expectTo: "es-ES",
			expectSpeaking: idOriginSpk, expectPod: "pod-a", expectEchoRead: idOriginCall, expectEchoPush: idPeerCall,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t)
			dfx.fdb.rows[tt.row.ID] = tt.row
			dfx.fc.holdKeys(tt.row)

			var created *utterance.Utterance
			var said []string
			var echoPushed []uuid.UUID
			var echoRead []uuid.UUID
			var lockedSpeaking uuid.UUID

			text, translated := "Hello there", "Hola"
			tr := testTranscript(text)
			tr.TranscribeID = tt.transcribeID

			dfx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			dfx.cache.EXPECT().SpeechGet(gomock.Any(), tt.transcribeID).Return(nil, nil, nil)
			dfx.cache.EXPECT().EchoRecent(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) ([]string, error) {
				echoRead = append(echoRead, id)
				return nil, nil
			})
			dfx.translate.EXPECT().Translate(gomock.Any(), text, tt.expectFrom, tt.expectTo).Return(translated, nil)
			dfx.cache.EXPECT().LockAcquire(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (string, bool, error) {
				lockedSpeaking = id
				return "tok", true, nil
			})
			dfx.cache.EXPECT().PlayUntilGet(gomock.Any(), tt.expectSpeaking).Return(time.Time{}, nil)
			dfx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), tt.expectPod, tt.expectSpeaking, translated).DoAndReturn(
				func(_ context.Context, pod string, id uuid.UUID, msg string) (*tmspeaking.Speaking, error) {
					said = append(said, pod+"/"+id.String()+"/"+msg)
					return nil, nil
				})
			dfx.cache.EXPECT().PlayUntilSet(gomock.Any(), tt.expectSpeaking, gomock.Any()).Return(nil)
			dfx.cache.EXPECT().LockRelease(gomock.Any(), tt.expectSpeaking, "tok").Return(nil)
			dfx.cache.EXPECT().EchoPush(gomock.Any(), gomock.Any(), translated).DoAndReturn(func(_ context.Context, id uuid.UUID, _ string) error {
				echoPushed = append(echoPushed, id)
				return nil
			})
			dfx.util.EXPECT().UUIDCreate().Return(tid(400))
			dfx.db.EXPECT().UtteranceCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, u *utterance.Utterance) error {
				cp := *u
				created = &cp
				return nil
			})
			dfx.db.EXPECT().InterpretUsageAdd(gomock.Any(), tt.row.ID, 1, len([]rune(text)), len([]rune(translated)), len([]rune(translated))).Return(nil)

			if err := dfx.h.EventTMTranscriptCreated(context.Background(), tr); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if created == nil {
				t.Fatalf("Wrong match. the utterance was not stored")
			}
			if created.SpeakerCallID != tt.expectSpeaker || created.ListenerCallID != tt.expectListener || created.SpeakerLanguage != tt.expectFrom || created.ListenerLanguage != tt.expectTo {
				t.Errorf("Wrong match. utterance: %+v", created)
			}
			if len(said) != 1 || lockedSpeaking != tt.expectSpeaking {
				t.Errorf("Wrong match. said: %v, locked: %s", said, lockedSpeaking)
			}
			// the echo cache: read for the speaker call, written for the listener call (it spans both flows of a row)
			if len(echoRead) != 1 || echoRead[0] != tt.expectEchoRead || len(echoPushed) != 1 || echoPushed[0] != tt.expectEchoPush {
				t.Errorf("Wrong match. echo read: %v, pushed: %v", echoRead, echoPushed)
			}
		})
	}
}

// The text that one flow played to its listener is not interpreted again when the call picks it up: the echo cache
// of the listener of the out flow is the speaker of the in flow only through the phone of that call.
func Test_EventTMTranscriptCreated_inFlowEchoOfTheCallIsRead(t *testing.T) {
	dfx := newDirFixture(t)
	row := testBothRowMedia(interpret.StatusProgressing)
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	tr := testTranscript("Hola, que tal")
	tr.TranscribeID = idInTr
	dfx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
	dfx.cache.EXPECT().SpeechGet(gomock.Any(), idInTr).Return(nil, nil, nil)
	// the in flow reads the echo of the peer call: the text that the out flow played to it
	dfx.cache.EXPECT().EchoRecent(gomock.Any(), idPeerCall).Return([]string{"hola que tal!"}, nil)

	// strict: no translation, no speech
	if err := dfx.h.EventTMTranscriptCreated(context.Background(), tr); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

// The failure of an utterance names the speaker and the listener of its flow.
func Test_utteranceFailed_inFlow(t *testing.T) {
	fx := newFixture(t)
	row := testBothRowMedia(interpret.StatusProgressing)
	fx.expectFailure(utterance.StageTranslate, idPeerCall, idOriginCall, 1)

	fx.h.utteranceFailed(context.Background(), row, directionOf(row, interpret.FlowIn), utterance.StageTranslate, errors.New("provider down"))
}

// ---------------------------------------------------------------------------
// the sweep and the events
// ---------------------------------------------------------------------------

// The in ids are live: a sweep of this image must not stop the media of an in flow.
func Test_sweep_keepsTheMediaOfTheInFlow(t *testing.T) {
	fx := newFixture(t)
	fx.useFakeCache()
	fm := fx.useFakeMedia()
	row := testBothRowMedia(interpret.StatusProgressing)
	row.InPrevTranscribeID = tid(34)
	fx.useFakeDB(row)

	fx.cache.EXPECT().SweepLockAcquire(gomock.Any(), gomock.Any()).Return(true, nil)
	old := testNow.Add(-time.Hour)
	trList := func(id uuid.UUID) tmtranscribe.Transcribe {
		return tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: id}, TMCreate: &old}
	}
	spList := func(id uuid.UUID, pod string) *tmspeaking.Speaking {
		return &tmspeaking.Speaking{Identity: commonidentity.Identity{ID: id}, PodID: pod, TMCreate: &old}
	}
	orphan := tid(52)
	fx.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return(
		[]tmtranscribe.Transcribe{trList(idOriginTr), trList(idInTr), trList(tid(34)), trList(orphan)}, nil)
	fx.req.EXPECT().TranscribeV1TranscribeList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
	fx.req.EXPECT().TTSV1SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return([]*tmspeaking.Speaking{
		spList(idOriginSpk, "pod-a"), spList(idInSpk, "pod-in"), spList(tid(61), "pod-x"),
	}, nil)

	fx.h.sweep(context.Background())

	// only the orphans are stopped, the media of both flows is live
	if got := fm.stoppedTr; len(got) != 1 || got[0] != orphan {
		t.Errorf("Wrong match. expect only the orphan transcribe stopped, got: %v", got)
	}
	if got := fm.deletedSpk; len(got) != 1 || got[0] != tid(61) {
		t.Errorf("Wrong match. expect only the orphan speaking deleted, got: %v", got)
	}
}

// A hangup of the peer call (a leave) ends a both session that is only in the direction set.
func Test_EventCMConfbridgeLeaved_directionSession(t *testing.T) {
	for _, status := range []interpret.Status{interpret.StatusProgressing, interpret.StatusStarting} {
		t.Run(string(status), func(t *testing.T) {
			dfx := newDirFixture(t)
			row := testBothRowMedia(status)
			dfx.fdb.rows[row.ID] = row
			dfx.fc.holdKeys(row)

			if err := dfx.h.EventCMConfbridgeLeaved(context.Background(), &cmconfbridge.EventConfbridgeLeaved{
				Confbridge: cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}, LeavedCallID: idPeerCall,
			}); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			got := dfx.waitStatus(t, row.ID, interpret.StatusEnded)
			if got.EndReason != interpret.EndReasonStructureChanged {
				t.Errorf("Wrong match. expect: structure_changed, got: %s", got.EndReason)
			}
			if dfx.fc.flowCount() != 0 || dfx.fc.confbridgeDirHas(idConfbridge, row.ID) {
				t.Errorf("Wrong match. keys are left: %d", dfx.fc.flowCount())
			}
		})
	}
}

func Test_EventCMConfbridgeTerminated_directionSession(t *testing.T) {
	dfx := newDirFixture(t)
	row := testInRowMedia(interpret.StatusProgressing)
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	if err := dfx.h.EventCMConfbridgeTerminated(context.Background(), &cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: idConfbridge}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	dfx.waitStatus(t, row.ID, interpret.StatusEnded)
	if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 1 || v[0] != 0 {
		t.Errorf("Wrong match. the join volume must be restored: %v", v)
	}
}

// An initiating in row in the direction set is promoted by the events of the confbridge.
func Test_EventCMCallProgressing_promotesADirectionRow(t *testing.T) {
	dfx := newDirFixture(t, idInTr)
	row := testRow(interpret.StatusInitiating)
	row.Direction = interpret.DirectionIn
	row.VoiceID = "voice-self"
	dfx.fdb.rows[row.ID] = row
	dfx.fc.preload(row.CallID, row.ID)
	dfx.fc.mu.Lock()
	dfx.fc.confbridgeDir[idConfbridge] = map[uuid.UUID]bool{row.ID: true}
	dfx.fc.mu.Unlock()

	done := make(chan struct{})
	dfx.fm.onEvent = func(ev string) {
		if ev == interpret.EventTypeInterpretCreated {
			onceCloser(done)()
		}
	}

	if err := dfx.h.EventCMCallProgressing(context.Background(), mkCall(idOriginCall, cmcall.StatusProgressing)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	waitDone(t, done)

	got := dfx.fdb.get(row.ID)
	if got.Status != interpret.StatusProgressing || got.InTranscribeID != idInTr || got.InTMRotate == nil {
		t.Errorf("Wrong match. got: %+v", got)
	}
}

// ---------------------------------------------------------------------------
// the transcribe lookup
// ---------------------------------------------------------------------------

func Test_sessionByTranscribe_flow(t *testing.T) {
	dfx := newDirFixture(t)
	row := testBothRowMedia(interpret.StatusProgressing)
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	tests := []struct {
		name string
		id   uuid.UUID

		expectFlow interpret.Flow
		expectNone bool
	}{
		{"the old key is the out flow", idOriginTr, interpret.FlowOut, false},
		{"the in key is the in flow", idInTr, interpret.FlowIn, false},
		{"an unknown transcribe", tid(999), "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, value, flow, err := dfx.h.sessionByTranscribe(context.Background(), tt.id)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if tt.expectNone {
				if got != nil || value != nil {
					t.Errorf("Wrong match. expect: nothing, got: %v, %v", got, value)
				}
				return
			}
			if got == nil || got.ID != row.ID || value == nil || flow != tt.expectFlow {
				t.Errorf("Wrong match. got: %v, %v, %s", got, value, flow)
			}
		})
	}

	t.Run("an error of the in key is returned", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("redis down")
		fx.cache.EXPECT().TranscribeGet(gomock.Any(), idInTr).Return(nil, cachehandler.ErrNotFound)
		fx.cache.EXPECT().TranscribeInGet(gomock.Any(), idInTr).Return(nil, boom)

		if _, _, _, err := fx.h.sessionByTranscribe(context.Background(), idInTr); !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v", boom, err)
		}
	})
}
