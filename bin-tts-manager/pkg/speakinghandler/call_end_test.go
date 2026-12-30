package speakinghandler

import (
	"context"
	"sync"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"
	"monorepo/bin-tts-manager/pkg/dbhandler"
	"monorepo/bin-tts-manager/pkg/streaminghandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// The tests of this file follow a session over a stored state: they check the stored status and the
// published events, not the calls that lead there.

// memDB keeps the speaking sessions in memory with the semantics of the real dbhandler.
type memDB struct {
	dbhandler.DBHandler

	mu   sync.Mutex
	rows map[uuid.UUID]speaking.Speaking
}

func (m *memDB) now() *time.Time {
	t := time.Now().UTC()
	return &t
}

func (m *memDB) SpeakingCreate(_ context.Context, s *speaking.Speaking) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.TMCreate = m.now()
	m.rows[s.ID] = *s
	return nil
}

func (m *memDB) SpeakingGet(_ context.Context, id uuid.UUID) (*speaking.Speaking, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res, ok := m.rows[id]
	if !ok {
		return nil, dbhandler.ErrNotFound
	}
	return &res, nil
}

func (m *memDB) SpeakingGets(_ context.Context, _ string, _ uint64, filters map[speaking.Field]any) ([]*speaking.Speaking, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := []*speaking.Speaking{}
	for _, row := range m.rows {
		if row.ReferenceID == filters[speaking.FieldReferenceID] {
			tmp := row
			res = append(res, &tmp)
		}
	}
	return res, nil
}

func (m *memDB) SpeakingUpdate(_ context.Context, id uuid.UUID, fields map[speaking.Field]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := m.rows[id]
	if v, ok := fields[speaking.FieldStatus]; ok {
		row.Status = v.(speaking.Status)
	}
	row.TMUpdate = m.now()
	m.rows[id] = row
	return nil
}

func (m *memDB) SpeakingUpdateStatus(_ context.Context, id uuid.UUID, from []speaking.Status, to speaking.Status) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := m.rows[id]
	for _, status := range from {
		if row.Status == status {
			row.Status = to
			row.TMUpdate = m.now()
			m.rows[id] = row
			return true, nil
		}
	}
	return false, nil
}

func (m *memDB) SpeakingGetsByReference(_ context.Context, referenceTypes []streaming.ReferenceType, referenceID uuid.UUID) ([]*speaking.Speaking, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := []*speaking.Speaking{}
	for _, row := range m.rows {
		for _, t := range referenceTypes {
			if row.ReferenceType == t && row.ReferenceID == referenceID && row.Status != speaking.StatusStopped {
				tmp := row
				res = append(res, &tmp)
			}
		}
	}
	return res, nil
}

func (m *memDB) SpeakingDelete(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := m.rows[id]
	row.TMDelete = m.now()
	row.TMUpdate = row.TMDelete
	m.rows[id] = row
	return nil
}

type publishedEvent struct {
	eventType string
	data      speaking.Speaking
}

type world struct {
	db        *memDB
	req       *requesthandler.MockRequestHandler
	streaming *streaminghandler.MockStreamingHandler
	handler   SpeakingHandler

	mu     sync.Mutex
	events []publishedEvent

	call       cmcall.Call
	confbridge cmconfbridge.Confbridge
}

func newWorld(t *testing.T) *world {
	mc := gomock.NewController(t)
	w := &world{
		db:        &memDB{rows: map[uuid.UUID]speaking.Speaking{}},
		req:       requesthandler.NewMockRequestHandler(mc),
		streaming: streaminghandler.NewMockStreamingHandler(mc),
	}
	w.call.ID = uuid.Must(uuid.NewV4())
	w.confbridge.ID = uuid.Must(uuid.NewV4())
	w.confbridge.Status = cmconfbridge.StatusProgressing

	notify := notifyhandler.NewMockNotifyHandler(mc)
	notify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).Do(func(_ context.Context, eventType string, data any) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.events = append(w.events, publishedEvent{eventType: eventType, data: *data.(*speaking.Speaking)})
	}).AnyTimes()

	w.streaming.EXPECT().ResolveProvider(gomock.Any(), gomock.Any()).Return("elevenlabs", false).AnyTimes()
	w.streaming.EXPECT().Stop(gomock.Any(), gomock.Any()).Return(&streaming.Streaming{}, nil).AnyTimes()
	w.streaming.EXPECT().Release(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	w.req.EXPECT().CallV1CallGet(gomock.Any(), w.call.ID).DoAndReturn(func(context.Context, uuid.UUID) (*cmcall.Call, error) {
		res := w.call
		return &res, nil
	}).AnyTimes()
	w.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), w.confbridge.ID).DoAndReturn(func(context.Context, uuid.UUID) (*cmconfbridge.Confbridge, error) {
		res := w.confbridge
		return &res, nil
	}).AnyTimes()

	w.handler = NewSpeakingHandler(w.db, w.req, w.streaming, notify, "pod-a")
	return w
}

// started creates a session through the handler.
func (w *world) started(t *testing.T, referenceType streaming.ReferenceType, referenceID uuid.UUID) *speaking.Speaking {
	w.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), gomock.Any(), referenceType, referenceID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&streaming.Streaming{}, nil)
	res, err := w.handler.Create(context.Background(), uuid.Must(uuid.NewV4()), referenceType, referenceID, "en-US", "", "", streaming.DirectionIncoming)
	if err != nil {
		t.Fatalf("Could not create. err: %v", err)
	}
	return res
}

// stored puts a session that another instance created some time ago.
func (w *world) stored(podID string, tmCreate time.Time) *speaking.Speaking {
	s := speaking.Speaking{
		Identity:      commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: uuid.Must(uuid.NewV4())},
		ReferenceType: streaming.ReferenceTypeCall,
		ReferenceID:   w.call.ID,
		Status:        speaking.StatusActive,
		PodID:         podID,
		TMCreate:      &tmCreate,
		TMUpdate:      &tmCreate,
	}
	w.db.rows[s.ID] = s
	return &s
}

func (w *world) status(t *testing.T, id uuid.UUID) speaking.Status {
	res, err := w.db.SpeakingGet(context.Background(), id)
	if err != nil {
		t.Fatalf("Could not get. err: %v", err)
	}
	return res.Status
}

// stoppedEvents returns the published speaking_stopped events of the session.
func (w *world) stoppedEvents(id uuid.UUID) []speaking.Speaking {
	w.mu.Lock()
	defer w.mu.Unlock()
	res := []speaking.Speaking{}
	for _, e := range w.events {
		if e.eventType == speaking.EventTypeSpeakingStopped && e.data.ID == id {
			res = append(res, e.data)
		}
	}
	return res
}

// checkEndedAt checks that the session is stopped with one event whose use ends at tmEnd.
func (w *world) checkEndedAt(t *testing.T, id uuid.UUID, tmEnd time.Time) {
	t.Helper()
	if status := w.status(t, id); status != speaking.StatusStopped {
		t.Errorf("Wrong status. expect: stopped, got: %s", status)
	}
	events := w.stoppedEvents(id)
	if len(events) != 1 {
		t.Fatalf("Wrong number of speaking_stopped. expect: 1, got: %d", len(events))
	}
	if events[0].TMUpdate == nil || !events[0].TMUpdate.Equal(tmEnd) || events[0].TMEnd == nil || !events[0].TMEnd.Equal(tmEnd) {
		t.Errorf("Wrong end of the use. expect: %v, got tm_update: %v, tm_end: %v", tmEnd, events[0].TMUpdate, events[0].TMEnd)
	}
}

func ago(d time.Duration) time.Time {
	return time.Now().UTC().Add(-d)
}

func Test_CallEnd_endsSession(t *testing.T) {
	for _, referenceType := range []streaming.ReferenceType{streaming.ReferenceTypeCall, streaming.ReferenceTypeCallJoin} {
		t.Run(string(referenceType), func(t *testing.T) {
			w := newWorld(t)
			s := w.started(t, referenceType, w.call.ID)

			// tm_end is after the start of the session and before the event is processed
			time.Sleep(time.Millisecond)
			tmEnd := time.Now().UTC()
			time.Sleep(time.Millisecond)
			w.call.TMHangup = &tmEnd

			types := []streaming.ReferenceType{streaming.ReferenceTypeCall, streaming.ReferenceTypeCallJoin}
			for range 2 { // a redelivered event changes nothing
				if err := w.handler.EndByReference(context.Background(), types, w.call.ID, &tmEnd); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
			}
			// a stop after the end, as a client sends it, adds nothing
			if _, err := w.handler.Stop(context.Background(), s.ID); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			w.checkEndedAt(t, s.ID, tmEnd)
		})
	}
}

func Test_ConfbridgeEnd_endsSession(t *testing.T) {
	w := newWorld(t)
	s := w.started(t, streaming.ReferenceTypeConfbridge, w.confbridge.ID)
	time.Sleep(time.Millisecond)
	tmEnd := time.Now().UTC()
	time.Sleep(time.Millisecond)

	if err := w.handler.EndByReference(context.Background(), []streaming.ReferenceType{streaming.ReferenceTypeConfbridge}, w.confbridge.ID, &tmEnd); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	w.checkEndedAt(t, s.ID, tmEnd)
}

// An instance of the earlier version deletes a session without stopping it. The end of the
// reference that follows bills up to the deletion only.
func Test_CallEnd_deletedSession_endsAtDeletion(t *testing.T) {
	tmDelete := ago(30 * time.Minute)
	tmHangup := ago(time.Minute)

	w := newWorld(t)
	s := w.stored("pod-a", ago(time.Hour))
	row := w.db.rows[s.ID]
	row.TMDelete = &tmDelete
	w.db.rows[s.ID] = row

	if err := w.handler.EndByReference(context.Background(), []streaming.ReferenceType{streaming.ReferenceTypeCall}, w.call.ID, &tmHangup); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	w.checkEndedAt(t, s.ID, tmDelete)
}

// A stop or delete that arrives after the call ended bills up to the end of the call only.
func Test_LateStopAndDelete_endAtCallEnd(t *testing.T) {
	tmCreate := ago(time.Hour)
	tmHangup := ago(30 * time.Minute)

	t.Run("stop", func(t *testing.T) {
		w := newWorld(t)
		s := w.stored("pod-a", tmCreate)
		w.call.TMHangup = &tmHangup

		if _, err := w.handler.Stop(context.Background(), s.ID); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		w.checkEndedAt(t, s.ID, tmHangup)
	})

	t.Run("delete", func(t *testing.T) {
		w := newWorld(t)
		s := w.stored("pod-a", tmCreate)
		w.call.TMHangup = &tmHangup

		if _, err := w.handler.Delete(context.Background(), s.ID); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		w.checkEndedAt(t, s.ID, tmHangup)
	})

	t.Run("confbridge stop", func(t *testing.T) {
		w := newWorld(t)
		s := w.started(t, streaming.ReferenceTypeConfbridge, w.confbridge.ID)
		time.Sleep(time.Millisecond)
		tmEnd := time.Now().UTC()
		time.Sleep(time.Millisecond)
		w.confbridge.Status = cmconfbridge.StatusTerminated
		w.confbridge.TMUpdate = &tmEnd

		if _, err := w.handler.Stop(context.Background(), s.ID); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		w.checkEndedAt(t, s.ID, tmEnd)
	})
}

// A session whose call ends while it is being created is not left active, and is not billed.
func Test_CallEndsDuringCreate(t *testing.T) {
	for _, viaEvent := range []bool{false, true} {
		name := "end seen by the create"
		if viaEvent {
			name = "event processed while the streaming starts"
		}
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			var id uuid.UUID
			w.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(ctx context.Context, sessionID, _ uuid.UUID, _ streaming.ReferenceType, _ uuid.UUID, _, _, _ string, _ streaming.Direction) (*streaming.Streaming, error) {
					id = sessionID
					tmHangup := time.Now().UTC()
					w.call.TMHangup = &tmHangup
					if viaEvent {
						if err := w.handler.EndByReference(ctx, []streaming.ReferenceType{streaming.ReferenceTypeCall}, w.call.ID, &tmHangup); err != nil {
							t.Errorf("Wrong match. expect: ok, got: %v", err)
						}
					}
					return &streaming.Streaming{}, nil
				})

			res, err := w.handler.Create(context.Background(), uuid.Must(uuid.NewV4()), streaming.ReferenceTypeCall, w.call.ID, "en-US", "", "", streaming.DirectionIncoming)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Status != speaking.StatusStopped || w.status(t, id) != speaking.StatusStopped {
				t.Errorf("Wrong status. expect: stopped, got: %s, stored: %s", res.Status, w.status(t, id))
			}
			for _, e := range w.events {
				if e.eventType == speaking.EventTypeSpeakingStarted {
					t.Errorf("speaking_started must not be published")
				}
			}
		})
	}
}

// The instance that created the session is gone: the request to it fails, the session still ends.
func Test_OwnerInstanceGone(t *testing.T) {
	tmCreate := ago(time.Hour)
	tmHangup := ago(time.Minute)

	for _, how := range []string{"call end", "stop", "delete"} {
		t.Run(how, func(t *testing.T) {
			w := newWorld(t)
			s := w.stored("pod-gone", tmCreate)
			w.call.TMHangup = &tmHangup

			asked := make(chan struct{})
			w.req.EXPECT().TTSV1SpeakingStop(gomock.Any(), "pod-gone", s.ID).DoAndReturn(func(context.Context, string, uuid.UUID) (*speaking.Speaking, error) {
				close(asked)
				return nil, context.DeadlineExceeded
			})

			var err error
			switch how {
			case "call end":
				err = w.handler.EndByReference(context.Background(), []streaming.ReferenceType{streaming.ReferenceTypeCall}, w.call.ID, &tmHangup)
			case "stop":
				_, err = w.handler.Stop(context.Background(), s.ID)
			case "delete":
				_, err = w.handler.Delete(context.Background(), s.ID)
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			w.checkEndedAt(t, s.ID, tmHangup)

			select {
			case <-asked:
			case <-time.After(time.Second):
				t.Errorf("The owner was not asked to release the streaming")
			}
		})
	}
}

// A stop during the call ends the use now, as before, and overlapping ends publish once.
func Test_StopDuringCall(t *testing.T) {
	w := newWorld(t)
	s := w.started(t, streaming.ReferenceTypeCall, w.call.ID)

	wg := sync.WaitGroup{}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := w.handler.Stop(context.Background(), s.ID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		}()
	}
	wg.Wait()

	events := w.stoppedEvents(s.ID)
	if len(events) != 1 {
		t.Fatalf("Wrong number of speaking_stopped. expect: 1, got: %d", len(events))
	}
	res, _ := w.db.SpeakingGet(context.Background(), s.ID)
	if events[0].TMEnd != nil || !events[0].TMUpdate.Equal(*res.TMUpdate) {
		t.Errorf("Wrong event. tm_end: %v, tm_update: %v", events[0].TMEnd, events[0].TMUpdate)
	}
}
