package interprethandler

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
	"monorepo/bin-interpret-manager/pkg/translatehandler"
)

// tid returns a fixed test uuid of the given number.
func tid(n int) uuid.UUID {
	return uuid.FromStringOrNil(fmt.Sprintf("a0000000-0000-4000-8000-%012x", n))
}

// list of the fixed test ids
var (
	idCustomer   = tid(1)
	idSession    = tid(2)
	idOriginCall = tid(3)
	idPeerCall   = tid(4)
	idConfbridge = tid(5)
	idActiveflow = tid(6)
	idOriginTr   = tid(7)
	idPeerTr     = tid(8)
	idOriginSpk  = tid(9)
	idPeerSpk    = tid(10)
	idHost       = tid(11)
	idInSpk      = tid(12)
	idInTr       = tid(13)
)

var testNow = time.Date(2026, time.December, 4, 10, 0, 0, 0, time.UTC)

// fixture holds the handler under test and its mocks.
type fixture struct {
	t *testing.T
	h *interpretHandler

	req       *requesthandler.MockRequestHandler
	notify    *notifyhandler.MockNotifyHandler
	util      *utilhandler.MockUtilHandler
	db        *dbhandler.MockDBHandler
	cache     *cachehandler.MockCacheHandler
	translate *translatehandler.MockTranslateHandler

	now time.Time
}

func newFixture(t *testing.T) *fixture {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	fx := &fixture{
		t:         t,
		req:       requesthandler.NewMockRequestHandler(mc),
		notify:    notifyhandler.NewMockNotifyHandler(mc),
		util:      utilhandler.NewMockUtilHandler(mc),
		db:        dbhandler.NewMockDBHandler(mc),
		cache:     cachehandler.NewMockCacheHandler(mc),
		translate: translatehandler.NewMockTranslateHandler(mc),
		now:       testNow,
	}
	fx.h = &interpretHandler{
		reqHandler:       fx.req,
		notifyHandler:    fx.notify,
		utilHandler:      fx.util,
		db:               fx.db,
		cache:            fx.cache,
		translateHandler: fx.translate,

		maxSessions:   10,
		keyConfigured: func() bool { return true },
		now:           func() time.Time { return fx.now },
	}

	return fx
}

// testRow returns a session row of the given status with the common ids.
func testRow(status interpret.Status) *interpret.Interpret {
	return &interpret.Interpret{
		Identity:     commonidentity.Identity{ID: idSession, CustomerID: idCustomer},
		ActiveflowID: idActiveflow,
		ConfbridgeID: idConfbridge,
		CallID:       idOriginCall,
		PeerCallID:   idPeerCall,
		Language:     "en-US",
		PeerLanguage: "es-ES",
		Status:       status,
	}
}

// testRowMedia returns a progressing session row with the media ids.
func testRowMedia(status interpret.Status) *interpret.Interpret {
	r := testRow(status)
	r.TranscribeID = idOriginTr
	r.SpeakingID = idOriginSpk
	r.SpeakingPodID = "pod-a"
	tm := testNow.Add(-time.Minute)
	r.TMStart = &tm

	return r
}

// testPeerRowMedia returns the progressing session of the peer call: the speaker is the other call of
// the connect, with its own transcribe and speaking.
func testPeerRowMedia(status interpret.Status) *interpret.Interpret {
	r := testRowMedia(status)
	r.CallID = idPeerCall
	r.PeerCallID = idOriginCall
	r.Language = "es-ES"
	r.PeerLanguage = "en-US"
	r.SpeakingID = idPeerSpk
	r.SpeakingPodID = "pod-b"

	return r
}

// assertErr checks the status and the reason of a typed error.
func assertErr(t *testing.T, err error, status cerrors.Status, reason string) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("Wrong match. expect: typed error %s/%s, got: %v", status, reason, err)
	}
	if ve.Status != status || ve.Reason != reason {
		t.Errorf("Wrong match. expect: %s/%s, got: %s/%s", status, reason, ve.Status, ve.Reason)
	}
}

// waitDone waits for the channel with a safety timeout (not a sleep: it returns as soon as it is closed).
func waitDone(t *testing.T, ch <-chan struct{}) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wrong match. the background work did not finish")
	}
}

// onceCloser returns a function that closes the channel once.
func onceCloser(ch chan struct{}) func() {
	var once sync.Once

	return func() { once.Do(func() { close(ch) }) }
}

// ---------------------------------------------------------------------------
// fake database: a small state machine behind the DBHandler mock
// ---------------------------------------------------------------------------

type fakeDB struct {
	mu   sync.Mutex
	rows map[uuid.UUID]*interpret.Interpret
	cas  []string
	fx   *fixture

	// failure hooks. n counts the calls of that method, starting at 0
	getErr    func(n int) error
	updateErr func(n int) error
	casErr    func(to interpret.Status) error
	bindErr   func() error
	createErr func(n int) error
	gets      int
	updates   int
	creates   int

	// onBind runs before the compare-and-set of a bind, with the lock released, to interleave another actor
	onBind    func(id uuid.UUID)
	binds     []uuid.UUID
	bindTries int

	// the flows whose rotation was leased
	leases []interpret.Flow
}

// useFakeDB makes the database mock a compare-and-set state machine over the given rows.
func (fx *fixture) useFakeDB(rows ...*interpret.Interpret) *fakeDB {
	f := &fakeDB{rows: map[uuid.UUID]*interpret.Interpret{}, fx: fx}
	for _, r := range rows {
		c := *r
		f.rows[r.ID] = &c
	}

	fx.db.EXPECT().InterpretGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*interpret.Interpret, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := f.gets
		f.gets++
		if f.getErr != nil {
			if err := f.getErr(n); err != nil {
				return nil, err
			}
		}
		r, ok := f.rows[id]
		if !ok {
			return nil, dbhandler.ErrNotFound
		}
		c := *r

		return &c, nil
	}).AnyTimes()

	fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, r *interpret.Interpret) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := f.creates
		f.creates++
		if f.createErr != nil {
			if err := f.createErr(n); err != nil {
				return err
			}
		}
		c := *r
		f.rows[r.ID] = &c

		return nil
	}).AnyTimes()

	fx.db.EXPECT().InterpretUpdate(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, fields map[interpret.Field]any) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := f.updates
		f.updates++
		if f.updateErr != nil {
			if err := f.updateErr(n); err != nil {
				return err
			}
		}
		applyFields(f.rows[id], fields)

		return nil
	}).AnyTimes()

	fx.db.EXPECT().InterpretBindCall(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, callID uuid.UUID) (bool, error) {
		f.mu.Lock()
		f.bindTries++
		hook := f.onBind
		errFn := f.bindErr
		f.mu.Unlock()
		if hook != nil {
			hook(id)
		}
		if errFn != nil {
			if err := errFn(); err != nil {
				return false, err
			}
		}

		f.mu.Lock()
		defer f.mu.Unlock()
		r, ok := f.rows[id]
		if !ok || r.Status != interpret.StatusInitiating || r.CallID != uuid.Nil {
			return false, nil
		}
		r.CallID = callID
		f.binds = append(f.binds, callID)

		return true, nil
	}).AnyTimes()

	fx.db.EXPECT().InterpretRotateLease(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, kind interpret.Flow, _ time.Time, _ time.Time) (bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.leases = append(f.leases, kind)

			return true, nil
		}).AnyTimes()
	fx.db.EXPECT().InterpretRotateCommit(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID, kind interpret.Flow, generation int, newID uuid.UUID, prevID uuid.UUID, next time.Time) (bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			r, ok := f.rows[id]
			if !ok || r.Status != interpret.StatusProgressing {
				return false, nil
			}
			if kind == interpret.FlowIn {
				if r.InTranscribeGeneration != generation {
					return false, nil
				}
				r.InTranscribeGeneration++
				r.InTranscribeID = newID
				r.InPrevTranscribeID = prevID
				r.InTMRotate = &next

				return true, nil
			}
			if r.TranscribeGeneration != generation {
				return false, nil
			}
			r.TranscribeGeneration++
			r.TranscribeID = newID
			r.PrevTranscribeID = prevID
			r.TMRotate = &next

			return true, nil
		}).AnyTimes()

	// the list that the tests of the flow keys need: the equal filters of the call, the status and the deleted flag
	fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uint64, _ string, filters map[interpret.Field]any) ([]*interpret.Interpret, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			res := []*interpret.Interpret{}
			for _, r := range f.rows {
				if v, ok := filters[interpret.FieldCallID]; ok && r.CallID != v.(uuid.UUID) {
					continue
				}
				if v, ok := filters[interpret.FieldStatus]; ok && r.Status != v.(interpret.Status) {
					continue
				}
				if v, ok := filters[interpret.FieldDeleted]; ok && !v.(bool) && isDeletedRow(r) {
					continue
				}
				c := *r
				res = append(res, &c)
			}
			sort.Slice(res, func(a, b int) bool { return res[a].ID.String() < res[b].ID.String() })

			return res, nil
		}).AnyTimes()

	unbound := func(r *interpret.Interpret) bool {
		return r.Status == interpret.StatusInitiating && r.CallID == uuid.Nil && r.PeerCallID != uuid.Nil
	}
	fx.db.EXPECT().InterpretListUnboundByPeerCall(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, peerCallID uuid.UUID) ([]*interpret.Interpret, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		res := []*interpret.Interpret{}
		for _, r := range f.rows {
			if unbound(r) && r.PeerCallID == peerCallID {
				c := *r
				res = append(res, &c)
			}
		}

		return res, nil
	}).AnyTimes()
	fx.db.EXPECT().InterpretListUnbound(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uint64) ([]*interpret.Interpret, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		res := []*interpret.Interpret{}
		for _, r := range f.rows {
			if unbound(r) {
				c := *r
				res = append(res, &c)
			}
		}

		return res, nil
	}).AnyTimes()

	fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID, from []interpret.Status, to interpret.Status, reason interpret.EndReason, fields map[interpret.Field]any) (bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.casErr != nil {
				if err := f.casErr(to); err != nil {
					return false, err
				}
			}
			r, ok := f.rows[id]
			if !ok {
				return false, dbhandler.ErrNotFound
			}
			match := false
			for _, s := range from {
				if r.Status == s {
					match = true
				}
			}
			if !match {
				return false, nil
			}
			f.cas = append(f.cas, fmt.Sprintf("%s->%s:%s", r.Status, to, reason))
			r.Status = to
			if reason != interpret.EndReasonNone {
				r.EndReason = reason
			}
			applyFields(r, fields)
			now := fx.now
			if to == interpret.StatusProgressing {
				r.TMStart = &now
			}
			if to.IsTerminal() {
				r.TMEnd = &now
			}

			return true, nil
		}).AnyTimes()

	return f
}

func applyFields(r *interpret.Interpret, fields map[interpret.Field]any) {
	if r == nil {
		return
	}
	for k, v := range fields {
		switch k {
		case interpret.FieldErrorMessage:
			r.ErrorMessage = v.(string)
		case interpret.FieldPeerCallID:
			r.PeerCallID = v.(uuid.UUID)
		case interpret.FieldTMRotate:
			tm := v.(time.Time)
			r.TMRotate = &tm
		case interpret.FieldInTMRotate:
			tm := v.(time.Time)
			r.InTMRotate = &tm
		case interpret.FieldInTranscribeID:
			r.InTranscribeID = v.(uuid.UUID)
		case interpret.FieldInSpeakingID:
			r.InSpeakingID = v.(uuid.UUID)
		case interpret.FieldInSpeakingPodID:
			r.InSpeakingPodID = v.(string)
		case interpret.FieldTranscribeID:
			r.TranscribeID = v.(uuid.UUID)
		case interpret.FieldSpeakingID:
			r.SpeakingID = v.(uuid.UUID)
		case interpret.FieldSpeakingPodID:
			r.SpeakingPodID = v.(string)
		}
	}
}

func (f *fakeDB) get(id uuid.UUID) *interpret.Interpret {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := *f.rows[id]

	return &c
}

func (f *fakeDB) mutate(id uuid.UUID, fn func(r *interpret.Interpret)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.rows[id])
}

func (f *fakeDB) leaseLog() []interpret.Flow {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]interpret.Flow(nil), f.leases...)
}

func (f *fakeDB) casLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]string(nil), f.cas...)
}

// ---------------------------------------------------------------------------
// pure function tests
// ---------------------------------------------------------------------------

func Test_validateOptions(t *testing.T) {
	base := interpret.Options{Language: "en-US", PeerLanguage: "es-ES"}
	with := func(fn func(o *interpret.Options)) interpret.Options {
		o := base
		fn(&o)

		return o
	}

	tests := []struct {
		name string

		opts interpret.Options

		expectReason string
		expectAtt    int
	}{
		{name: "normal", opts: base},
		{name: "unsupported language", opts: with(func(o *interpret.Options) { o.Language = "xx-XX" }), expectReason: "INVALID_LANGUAGE"},
		{name: "empty language", opts: with(func(o *interpret.Options) { o.Language = "" }), expectReason: "INVALID_LANGUAGE"},
		{name: "unsupported peer language", opts: with(func(o *interpret.Options) { o.PeerLanguage = "klingon" }), expectReason: "INVALID_LANGUAGE"},
		{name: "same language", opts: with(func(o *interpret.Options) { o.PeerLanguage = "en-US" }), expectReason: "SAME_LANGUAGE"},
		{name: "provider unsupported", opts: with(func(o *interpret.Options) { o.Provider = "openai" }), expectReason: "INVALID_PROVIDER"},
		{name: "provider elevenlabs", opts: with(func(o *interpret.Options) { o.Provider = "elevenlabs" })},
		{name: "provider aws", opts: with(func(o *interpret.Options) { o.Provider = "aws" })},
		{name: "provider piper (local)", opts: with(func(o *interpret.Options) { o.Provider = "piper" })},
		{name: "stt provider gcp", opts: with(func(o *interpret.Options) { o.STTProvider = "gcp" })},
		{name: "stt provider aws", opts: with(func(o *interpret.Options) { o.STTProvider = "aws" })},
		{name: "stt provider moonshine (local)", opts: with(func(o *interpret.Options) { o.STTProvider = "moonshine" })},
		{name: "stt provider unsupported", opts: with(func(o *interpret.Options) { o.STTProvider = "openai" }), expectReason: "INVALID_STT_PROVIDER"},
		{name: "stt provider is not a tts provider", opts: with(func(o *interpret.Options) { o.STTProvider = "piper" }), expectReason: "INVALID_STT_PROVIDER"},
		{name: "tts provider is not an stt provider", opts: with(func(o *interpret.Options) { o.Provider = "moonshine" }), expectReason: "INVALID_PROVIDER"},
		{name: "voice invalid characters", opts: with(func(o *interpret.Options) { o.PeerVoiceID = "bad voice!" }), expectReason: "INVALID_VOICE"},
		{name: "voice too long", opts: with(func(o *interpret.Options) {
			o.PeerVoiceID = fmt.Sprintf("%0129d", 1)
		}), expectReason: "INVALID_VOICE"},
		{name: "voice max length", opts: with(func(o *interpret.Options) {
			o.PeerVoiceID = fmt.Sprintf("%0128d", 1)
		})},
		{name: "voice allowed charset", opts: with(func(o *interpret.Options) { o.PeerVoiceID = "Voice_1.2:3-x" })},
		{name: "gcp voice matches the peer language", opts: with(func(o *interpret.Options) {
			o.Provider = "gcp"
			o.PeerVoiceID = "es-ES-Standard-B"
		})},
		{name: "gcp voice with the language of the session call", opts: with(func(o *interpret.Options) {
			o.Provider = "gcp"
			o.PeerVoiceID = "en-US-Neural2-A"
		}), expectReason: "INVALID_VOICE"},
		{name: "keep audio default attenuation", opts: with(func(o *interpret.Options) { o.KeepOriginalAudio = true }), expectAtt: 12},
		{name: "keep audio attenuation min", opts: with(func(o *interpret.Options) {
			o.KeepOriginalAudio = true
			o.OriginalAttenuationDB = 6
		}), expectAtt: 6},
		{name: "keep audio attenuation max", opts: with(func(o *interpret.Options) {
			o.KeepOriginalAudio = true
			o.OriginalAttenuationDB = 40
		}), expectAtt: 40},
		{name: "keep audio attenuation below min", opts: with(func(o *interpret.Options) {
			o.KeepOriginalAudio = true
			o.OriginalAttenuationDB = 5
		}), expectReason: "INVALID_ATTENUATION"},
		{name: "keep audio attenuation above max", opts: with(func(o *interpret.Options) {
			o.KeepOriginalAudio = true
			o.OriginalAttenuationDB = 41
		}), expectReason: "INVALID_ATTENUATION"},
		{name: "keep audio negative attenuation", opts: with(func(o *interpret.Options) {
			o.KeepOriginalAudio = true
			o.OriginalAttenuationDB = -10
		}), expectReason: "INVALID_ATTENUATION"},
		{name: "delete mode ignores the attenuation", opts: with(func(o *interpret.Options) { o.OriginalAttenuationDB = 99 }), expectAtt: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := validateOptions(tt.opts)
			if tt.expectReason != "" {
				assertErr(t, err, cerrors.StatusInvalidArgument, tt.expectReason)
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.OriginalAttenuationDB != tt.expectAtt {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectAtt, res.OriginalAttenuationDB)
			}
		})
	}
}

func Test_rxGain(t *testing.T) {
	tests := []struct {
		name   string
		keep   bool
		db     int
		expect float64
	}{
		{"delete mode", false, 0, -10000},
		{"delete mode ignores db", false, 20, -10000},
		{"keep 6 dB", true, 6, -2},
		{"keep 12 dB", true, 12, -4},
		{"keep 20 dB", true, 20, -10},
		{"keep 40 dB", true, 40, -100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := rxGain(&interpret.Interpret{KeepOriginalAudio: tt.keep, OriginalAttenuationDB: tt.db})
			if res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_isNotFound(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		expect bool
	}{
		{"nil", nil, false},
		{"requesthandler not found", requesthandler.ErrNotFound, true},
		{"wrapped requesthandler not found", fmt.Errorf("wrap: %w", requesthandler.ErrNotFound), true},
		{"typed not found", cerrors.NotFound("x", "R", "m"), true},
		{"typed invalid", cerrors.InvalidArgument("x", "R", "m"), false},
		{"other", errors.New("boom"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := isNotFound(tt.err); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_errorConstructors(t *testing.T) {
	assertErr(t, errInvalid("A", "m"), cerrors.StatusInvalidArgument, "A")
	assertErr(t, errNotFound("B", "m"), cerrors.StatusNotFound, "B")
	assertErr(t, errPrecondition("C", "m"), cerrors.StatusFailedPrecondition, "C")
	assertErr(t, errConflict("D", "m"), cerrors.StatusAlreadyExists, "D")
	assertErr(t, errExhausted("E", "m"), cerrors.StatusResourceExhausted, "E")
	assertErr(t, errUnavailable("F", "m"), cerrors.StatusUnavailable, "F")
}

func Test_NewInterpretHandler(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	res := NewInterpretHandler(
		requesthandler.NewMockRequestHandler(mc),
		notifyhandler.NewMockNotifyHandler(mc),
		dbhandler.NewMockDBHandler(mc),
		cachehandler.NewMockCacheHandler(mc),
		translatehandler.NewMockTranslateHandler(mc),
		7,
		func() bool { return false },
	)

	h, ok := res.(*interpretHandler)
	if !ok {
		t.Fatalf("Wrong match. expect: *interpretHandler, got: %T", res)
	}
	if h.maxSessions != 7 || h.keyConfigured() || h.now == nil || h.utilHandler == nil {
		t.Errorf("Wrong match. the handler is not wired: %+v", h)
	}
}

func Test_joinedCallIDs(t *testing.T) {
	// the type of ChannelCallIDs is a map, so the ids are deduplicated and sorted
	cb := cbConnect(map[string]uuid.UUID{"ch1": idPeerCall, "ch2": idOriginCall, "ch3": idOriginCall, "ch4": uuid.Nil})
	res := joinedCallIDs(cb)
	if len(res) != 2 || res[0] != idOriginCall || res[1] != idPeerCall {
		t.Errorf("Wrong match. expect: [%s %s], got: %v", idOriginCall, idPeerCall, res)
	}
}
