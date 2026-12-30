package speakinghandler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cerrors "monorepo/bin-common-handler/models/errors"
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

var errTestDB = errors.New("test db failure")

type testMocks struct {
	db        *dbhandler.MockDBHandler
	streaming *streaminghandler.MockStreamingHandler
	notify    *notifyhandler.MockNotifyHandler
	req       *requesthandler.MockRequestHandler
	handler   *speakingHandler
}

func newTestMocks(mc *gomock.Controller) *testMocks {
	m := &testMocks{
		db:        dbhandler.NewMockDBHandler(mc),
		streaming: streaminghandler.NewMockStreamingHandler(mc),
		notify:    notifyhandler.NewMockNotifyHandler(mc),
	}
	passthroughResolve(m.streaming)
	m.req = requesthandler.NewMockRequestHandler(mc)
	m.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).Return(&cmcall.Call{}, nil).AnyTimes()
	m.handler = &speakingHandler{
		requestHandler:   m.req,
		db:               m.db,
		streamingHandler: m.streaming,
		notifyHandler:    m.notify,
		podID:            "test-pod",
	}
	return m
}

func Test_Create_lookupFailure(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := newTestMocks(mc)

	// No SpeakingCreate expectation: a failed lookup must stop before creating a record.
	m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, errTestDB)

	res, err := m.handler.Create(context.Background(), uuid.Must(uuid.NewV4()), streaming.ReferenceTypeCall, uuid.Must(uuid.NewV4()), "en-US", "", "", streaming.DirectionIncoming)
	if res != nil || !errors.Is(err, errTestDB) {
		t.Errorf("Wrong result. res: %v, err: %v", res, err)
	}
	if err != nil && !strings.Contains(err.Error(), "could not check existing sessions") {
		t.Errorf("Wrong error message: %v", err)
	}
}

func Test_Create_concurrentRecheck(t *testing.T) {
	// The new session id is random (v4), so the competing ids are chosen to be
	// always lower (all zero) or always higher (all f) than it.
	lowerID := uuid.Nil
	higherID := uuid.FromStringOrNil("ffffffff-ffff-ffff-ffff-ffffffffffff")

	tests := []struct {
		name string

		recheck    []*speaking.Speaking
		recheckErr error

		expectBackOff bool
	}{
		{
			name:          "active session with a lower id wins",
			recheck:       []*speaking.Speaking{{Identity: commonidentity.Identity{ID: lowerID}, Status: speaking.StatusActive}},
			expectBackOff: true,
		},
		{
			name:          "initiating session with a lower id wins",
			recheck:       []*speaking.Speaking{{Identity: commonidentity.Identity{ID: lowerID}, Status: speaking.StatusInitiating}},
			expectBackOff: true,
		},
		{
			name:    "active session with a higher id loses",
			recheck: []*speaking.Speaking{{Identity: commonidentity.Identity{ID: higherID}, Status: speaking.StatusActive}},
		},
		{
			name:    "stopped session with a lower id is ignored",
			recheck: []*speaking.Speaking{{Identity: commonidentity.Identity{ID: lowerID}, Status: speaking.StatusStopped}},
		},
		{
			name:       "recheck failure does not block the creation",
			recheckErr: errTestDB,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			m := newTestMocks(mc)

			ctx := context.Background()
			customerID := uuid.Must(uuid.NewV4())
			referenceID := uuid.Must(uuid.NewV4())

			gomock.InOrder(
				m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return([]*speaking.Speaking{}, nil),
				m.db.EXPECT().SpeakingCreate(gomock.Any(), gomock.Any()).Return(nil),
				m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return(tt.recheck, tt.recheckErr),
			)

			if tt.expectBackOff {
				m.db.EXPECT().SpeakingUpdate(gomock.Any(), gomock.Any(), map[speaking.Field]any{speaking.FieldStatus: speaking.StatusStopped}).Return(nil)

				res, err := m.handler.Create(ctx, customerID, streaming.ReferenceTypeCall, referenceID, "en-US", "", "", streaming.DirectionIncoming)
				if res != nil || err == nil || !strings.Contains(err.Error(), "concurrent session creation detected") {
					t.Errorf("Wrong result. res: %v, err: %v", res, err)
				}
				return
			}

			stored := &speaking.Speaking{Status: speaking.StatusActive}
			m.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), customerID, streaming.ReferenceTypeCall, referenceID, "en-US", string(streaming.VendorNameElevenlabs), "", streaming.DirectionIncoming).Return(&streaming.Streaming{}, nil)
			m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), gomock.Any(), []speaking.Status{speaking.StatusInitiating}, speaking.StatusActive).Return(true, nil)
			m.db.EXPECT().SpeakingGet(gomock.Any(), gomock.Any()).Return(stored, nil)
			m.notify.EXPECT().PublishEvent(gomock.Any(), speaking.EventTypeSpeakingStarted, gomock.Eq(stored))

			res, err := m.handler.Create(ctx, customerID, streaming.ReferenceTypeCall, referenceID, "en-US", "", "", streaming.DirectionIncoming)
			if err != nil || res != stored {
				t.Errorf("Wrong result. res: %v, err: %v", res, err)
			}
		})
	}
}

func Test_Create_afterStart(t *testing.T) {
	ended := time.Now().UTC().Add(-time.Minute)

	tests := []struct {
		name string

		call      *cmcall.Call
		callErr   error
		activated bool
		updateErr error
		getErr    error

		expectAbandon bool
		expectStatus  speaking.Status
		expectErr     bool
		expectPublish bool
	}{
		{name: "active", call: &cmcall.Call{}, activated: true, expectStatus: speaking.StatusActive, expectPublish: true},
		{name: "final lookup failure returns the created record without an event", call: &cmcall.Call{}, activated: true, getErr: errTestDB, expectStatus: speaking.StatusInitiating},
		{name: "unreadable call stops the session", callErr: errTestDB, expectAbandon: true, expectErr: true},
		{name: "unknown call stops the session", callErr: requesthandler.ErrNotFound, expectAbandon: true, expectStatus: speaking.StatusStopped},
		{name: "ended call stops the session", call: &cmcall.Call{TMHangup: &ended}, expectAbandon: true, expectStatus: speaking.StatusStopped},
		{name: "status update failure stops the session", call: &cmcall.Call{}, updateErr: errTestDB, expectAbandon: true, expectErr: true},
		{name: "ended by someone else meanwhile", call: &cmcall.Call{}, expectAbandon: true, expectStatus: speaking.StatusStopped},
		{name: "ended and unreadable record", call: &cmcall.Call{TMHangup: &ended}, getErr: errTestDB, expectAbandon: true, expectStatus: speaking.StatusStopped},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			m := newTestMocks(mc)
			m.req = requesthandler.NewMockRequestHandler(mc)
			m.handler.requestHandler = m.req

			customerID := uuid.Must(uuid.NewV4())
			referenceID := uuid.Must(uuid.NewV4())
			m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return([]*speaking.Speaking{}, nil).Times(2)
			m.db.EXPECT().SpeakingCreate(gomock.Any(), gomock.Any()).Return(nil)
			m.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), customerID, streaming.ReferenceTypeCall, referenceID, "en-US", string(streaming.VendorNameElevenlabs), "voice", streaming.DirectionIncoming).Return(&streaming.Streaming{}, nil)
			m.req.EXPECT().CallV1CallGet(gomock.Any(), referenceID).Return(tt.call, tt.callErr)

			if tt.call != nil && tt.call.TMHangup == nil {
				m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), gomock.Any(), []speaking.Status{speaking.StatusInitiating}, speaking.StatusActive).Return(tt.activated, tt.updateErr)
			}
			if tt.expectAbandon {
				m.streaming.EXPECT().Release(gomock.Any(), gomock.Any()).Return(nil)
				m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), gomock.Any(), []speaking.Status{speaking.StatusInitiating}, speaking.StatusStopped).Return(true, nil)
			}
			if !tt.expectErr {
				if tt.getErr != nil {
					m.db.EXPECT().SpeakingGet(gomock.Any(), gomock.Any()).Return(nil, tt.getErr)
				} else {
					m.db.EXPECT().SpeakingGet(gomock.Any(), gomock.Any()).Return(&speaking.Speaking{Status: tt.expectStatus, VoiceID: "voice"}, nil)
				}
			}
			if tt.expectPublish {
				m.notify.EXPECT().PublishEvent(gomock.Any(), speaking.EventTypeSpeakingStarted, gomock.Any())
			}

			res, err := m.handler.Create(context.Background(), customerID, streaming.ReferenceTypeCall, referenceID, "en-US", "", "voice", streaming.DirectionIncoming)
			if tt.expectErr {
				if err == nil || res != nil {
					t.Errorf("Wrong result. res: %v, err: %v", res, err)
				}
				return
			}
			if err != nil || res == nil {
				t.Fatalf("Wrong result. res: %v, err: %v", res, err)
			}
			if res.Status != tt.expectStatus || res.VoiceID != "voice" {
				t.Errorf("Wrong record. expect status: %s, got: %v", tt.expectStatus, res)
			}
		})
	}
}

// A session ended right after its activation still announces its start, as an active session with a
// time that no later stop can be older than.
func Test_Create_endedRightAfterActivation(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := newTestMocks(mc)

	tmCreate := time.Now().UTC().Add(-time.Second)
	tmUpdate := time.Now().UTC()
	stored := &speaking.Speaking{Status: speaking.StatusStopped, TMCreate: &tmCreate, TMUpdate: &tmUpdate}

	m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return([]*speaking.Speaking{}, nil).Times(2)
	m.db.EXPECT().SpeakingCreate(gomock.Any(), gomock.Any()).Return(nil)
	m.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&streaming.Streaming{}, nil)
	m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), gomock.Any(), gomock.Any(), speaking.StatusActive).Return(true, nil)
	m.db.EXPECT().SpeakingGet(gomock.Any(), gomock.Any()).Return(stored, nil)
	m.notify.EXPECT().PublishEvent(gomock.Any(), speaking.EventTypeSpeakingStarted, gomock.Any()).Do(func(_ context.Context, _ string, data any) {
		s := data.(*speaking.Speaking)
		if s.Status != speaking.StatusActive || !s.TMUpdate.Equal(tmCreate) {
			t.Errorf("Wrong event. status: %s, tm_update: %v", s.Status, s.TMUpdate)
		}
	})

	res, err := m.handler.Create(context.Background(), uuid.Must(uuid.NewV4()), streaming.ReferenceTypeCall, uuid.Must(uuid.NewV4()), "en-US", "", "", streaming.DirectionIncoming)
	if err != nil || res.Status != speaking.StatusStopped {
		t.Errorf("Wrong result. res: %v, err: %v", res, err)
	}
}

func Test_Get_errors(t *testing.T) {
	id := uuid.Must(uuid.NewV4())

	t.Run("not found becomes a typed error that keeps the cause", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(nil, dbhandler.ErrNotFound)

		res, err := m.handler.Get(context.Background(), id)
		if res != nil {
			t.Errorf("expected no result, got: %v", res)
		}
		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) {
			t.Fatalf("expected a typed error, got: %v", err)
		}
		if !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("expected the cause to be preserved, got: %v", err)
		}
	})

	t.Run("other errors are returned unchanged", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(nil, errTestDB)

		res, err := m.handler.Get(context.Background(), id)
		var ve *cerrors.VoipbinError
		if res != nil || err != errTestDB || errors.As(err, &ve) {
			t.Errorf("Wrong result. res: %v, err: %v", res, err)
		}
	})
}

func Test_Gets_error(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := newTestMocks(mc)

	filters := map[speaking.Field]any{speaking.FieldDeleted: false}
	m.db.EXPECT().SpeakingGets(gomock.Any(), "token", uint64(10), filters).Return(nil, errTestDB)

	res, err := m.handler.Gets(context.Background(), "token", 10, filters)
	if res != nil || err != errTestDB {
		t.Errorf("Wrong result. res: %v, err: %v", res, err)
	}
}

func Test_Stop_failures(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	active := &speaking.Speaking{Identity: commonidentity.Identity{ID: id}, ReferenceType: streaming.ReferenceTypeCall, Status: speaking.StatusActive, PodID: "test-pod"}

	t.Run("status update failure is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(active, nil)
		m.streaming.EXPECT().Release(gomock.Any(), id).Return(nil)
		m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), id, statusesNotStopped, speaking.StatusStopped).Return(false, errTestDB)

		res, err := m.handler.Stop(context.Background(), id)
		if res != nil || !errors.Is(err, errTestDB) {
			t.Errorf("Wrong result. res: %v, err: %v", res, err)
		}
	})

	t.Run("lookup failure after the update still publishes the stop", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		m.streaming.EXPECT().Release(gomock.Any(), id).Return(errTestDB).Times(2)
		gomock.InOrder(
			m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(active, nil),
			m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), id, statusesNotStopped, speaking.StatusStopped).Return(true, nil),
			m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(nil, errTestDB),
		)
		m.notify.EXPECT().PublishEvent(gomock.Any(), speaking.EventTypeSpeakingStopped, gomock.Any())

		res, err := m.handler.Stop(context.Background(), id)
		if err != nil || res.Status != speaking.StatusStopped || res.TMUpdate == nil {
			t.Errorf("Wrong result. res: %v, err: %v", res, err)
		}
	})

	// nothing is changed when the end of the reference is not known
	for _, how := range []string{"stop", "delete"} {
		t.Run("unreadable reference fails the "+how, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			m := newTestMocks(mc)
			m.req = requesthandler.NewMockRequestHandler(mc)
			m.handler.requestHandler = m.req

			m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(active, nil)
			m.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).Return(nil, errTestDB)

			var res *speaking.Speaking
			var err error
			if how == "stop" {
				res, err = m.handler.Stop(context.Background(), id)
			} else {
				res, err = m.handler.Delete(context.Background(), id)
			}
			if res != nil || !errors.Is(err, errTestDB) {
				t.Errorf("Wrong result. res: %v, err: %v", res, err)
			}
		})
	}
}

func Test_EndByReference_failures(t *testing.T) {
	referenceID := uuid.Must(uuid.NewV4())
	types := []streaming.ReferenceType{streaming.ReferenceTypeCall}

	t.Run("list failure is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		m.db.EXPECT().SpeakingGetsByReference(gomock.Any(), types, referenceID).Return(nil, errTestDB)

		if err := m.handler.EndByReference(context.Background(), types, referenceID, nil); !errors.Is(err, errTestDB) {
			t.Errorf("Wrong match. expect: errTestDB, got: %v", err)
		}
	})

	t.Run("a failed session does not keep the others, and the event is retried", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		first := &speaking.Speaking{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}}
		second := &speaking.Speaking{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}}
		m.db.EXPECT().SpeakingGetsByReference(gomock.Any(), types, referenceID).Return([]*speaking.Speaking{first, second}, nil)
		m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), first.ID, statusesNotStopped, speaking.StatusStopped).Return(false, errTestDB)
		// ended by someone else: neither published nor released
		m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), second.ID, statusesNotStopped, speaking.StatusStopped).Return(false, nil)
		m.db.EXPECT().SpeakingGet(gomock.Any(), second.ID).Return(second, nil)

		if err := m.handler.EndByReference(context.Background(), types, referenceID, nil); !errors.Is(err, errTestDB) {
			t.Errorf("Wrong match. expect: errTestDB, got: %v", err)
		}
	})
}

func Test_Delete_failures(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	found := &speaking.Speaking{Identity: commonidentity.Identity{ID: id}, Status: speaking.StatusStopped}

	t.Run("delete failure is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(found, nil)
		m.db.EXPECT().SpeakingDelete(gomock.Any(), id).Return(errTestDB)

		res, err := m.handler.Delete(context.Background(), id)
		if res != nil || !errors.Is(err, errTestDB) {
			t.Errorf("Wrong result. res: %v, err: %v", res, err)
		}
	})

	t.Run("lookup failure after the delete returns the earlier record", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		m := newTestMocks(mc)

		gomock.InOrder(
			m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(found, nil),
			m.db.EXPECT().SpeakingDelete(gomock.Any(), id).Return(nil),
			m.db.EXPECT().SpeakingGet(gomock.Any(), id).Return(nil, errTestDB),
		)

		res, err := m.handler.Delete(context.Background(), id)
		if err != nil || res != found {
			t.Errorf("Wrong result. res: %v, err: %v", res, err)
		}
	})
}

// passthroughResolve makes the streaming handler mock answer ResolveProvider as the real one does
// for a provider that is not the local one: the provider is returned unchanged.
func passthroughResolve(m *streaminghandler.MockStreamingHandler) {
	m.EXPECT().ResolveProvider(gomock.Any(), gomock.Any()).DoAndReturn(
		func(provider, _ string) (string, bool) { return provider, false }).AnyTimes()
}

// A request for the local provider that the streaming handler replaces is stored and started with
// the effective provider, and the voice id of the local provider is dropped.
func Test_Create_localProviderFallbackIsStoredAsEffective(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := newTestMocks(mc)
	m.streaming = streaminghandler.NewMockStreamingHandler(mc)
	m.handler.streamingHandler = m.streaming

	ctx := context.Background()
	customerID := uuid.Must(uuid.NewV4())
	referenceID := uuid.Must(uuid.NewV4())

	m.streaming.EXPECT().ResolveProvider("piper", "ko-KR").Return("elevenlabs", true)
	m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return([]*speaking.Speaking{}, nil).Times(2)
	m.db.EXPECT().SpeakingCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s *speaking.Speaking) error {
		if s.Provider != "elevenlabs" || s.VoiceID != "" {
			t.Errorf("Wrong record. expect: elevenlabs and no voice, got: %s %q", s.Provider, s.VoiceID)
		}
		return nil
	})
	m.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), customerID, streaming.ReferenceTypeCall, referenceID, "ko-KR", "elevenlabs", "", streaming.DirectionIncoming).Return(&streaming.Streaming{}, nil)
	stored := &speaking.Speaking{Status: speaking.StatusActive}
	m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), gomock.Any(), gomock.Any(), speaking.StatusActive).Return(true, nil)
	m.db.EXPECT().SpeakingGet(gomock.Any(), gomock.Any()).Return(stored, nil)
	m.notify.EXPECT().PublishEvent(gomock.Any(), speaking.EventTypeSpeakingStarted, gomock.Eq(stored))

	if _, err := m.handler.Create(ctx, customerID, streaming.ReferenceTypeCall, referenceID, "ko-KR", "piper", "en_US-ljspeech-medium", streaming.DirectionIncoming); err != nil {
		t.Errorf("Wrong result. err: %v", err)
	}
}

// piper that stays piper is passed through with its voice.
func Test_Create_localProviderKept(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	m := newTestMocks(mc)
	m.streaming = streaminghandler.NewMockStreamingHandler(mc)
	m.handler.streamingHandler = m.streaming

	customerID := uuid.Must(uuid.NewV4())
	referenceID := uuid.Must(uuid.NewV4())

	m.streaming.EXPECT().ResolveProvider("piper", "en-US").Return("piper", false)
	m.db.EXPECT().SpeakingGets(gomock.Any(), "", uint64(100), gomock.Any()).Return([]*speaking.Speaking{}, nil).Times(2)
	m.db.EXPECT().SpeakingCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s *speaking.Speaking) error {
		if s.Provider != "piper" || s.VoiceID != "en_US-ljspeech-medium" {
			t.Errorf("Wrong record. got: %s %q", s.Provider, s.VoiceID)
		}
		return nil
	})
	m.streaming.EXPECT().StartWithID(gomock.Any(), gomock.Any(), customerID, streaming.ReferenceTypeCall, referenceID, "en-US", "piper", "en_US-ljspeech-medium", streaming.DirectionIncoming).Return(&streaming.Streaming{}, nil)
	stored := &speaking.Speaking{Status: speaking.StatusActive}
	m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), gomock.Any(), gomock.Any(), speaking.StatusActive).Return(true, nil)
	m.db.EXPECT().SpeakingGet(gomock.Any(), gomock.Any()).Return(stored, nil)
	m.notify.EXPECT().PublishEvent(gomock.Any(), speaking.EventTypeSpeakingStarted, gomock.Eq(stored))

	if _, err := m.handler.Create(context.Background(), customerID, streaming.ReferenceTypeCall, referenceID, "en-US", "piper", "en_US-ljspeech-medium", streaming.DirectionIncoming); err != nil {
		t.Errorf("Wrong result. err: %v", err)
	}
}
