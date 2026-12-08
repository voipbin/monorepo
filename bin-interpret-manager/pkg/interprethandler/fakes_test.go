package interprethandler

import (
	"context"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"sort"
	"sync"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
)

// mkCall returns a call of the test customer that is joined to the test confbridge.
func mkCall(id uuid.UUID, status cmcall.Status) *cmcall.Call {
	return &cmcall.Call{
		Identity:     commonidentity.Identity{ID: id, CustomerID: idCustomer},
		Status:       status,
		ConfbridgeID: idConfbridge,
	}
}

// cbConnect returns a progressing connect confbridge with the given channel to call map.
func cbConnect(ids map[string]uuid.UUID) *cmconfbridge.Confbridge {
	return &cmconfbridge.Confbridge{
		Identity:       commonidentity.Identity{ID: idConfbridge, CustomerID: idCustomer},
		Type:           cmconfbridge.TypeConnect,
		Status:         cmconfbridge.StatusProgressing,
		ChannelCallIDs: ids,
	}
}

// cbPair returns the connect confbridge of the origin and the peer call.
func cbPair() *cmconfbridge.Confbridge {
	return cbConnect(map[string]uuid.UUID{"ch-origin": idOriginCall, "ch-peer": idPeerCall})
}

// stubPair answers the call and confbridge reads of call-manager with the given values.
func (fx *fixture) stubPair(origin *cmcall.Call, peer *cmcall.Call, cb *cmconfbridge.Confbridge) {
	var mu sync.Mutex
	calls := map[uuid.UUID]*cmcall.Call{}
	if origin != nil {
		calls[origin.ID] = origin
	}
	if peer != nil {
		calls[peer.ID] = peer
	}

	fx.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmcall.Call, error) {
		mu.Lock()
		defer mu.Unlock()
		c, ok := calls[id]
		if !ok {
			return nil, requesthandler.ErrNotFound
		}
		cp := *c

		return &cp, nil
	}).AnyTimes()

	fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*cmconfbridge.Confbridge, error) {
		if cb == nil {
			return nil, requesthandler.ErrNotFound
		}

		return cb, nil
	}).AnyTimes()
}

// ---------------------------------------------------------------------------
// fake cache: the session keys and the transcribe keys
// ---------------------------------------------------------------------------

type fakeCache struct {
	mu            sync.Mutex
	calls         map[uuid.UUID]uuid.UUID
	confbridges   map[uuid.UUID]map[uuid.UUID]bool
	confbridgeDir map[uuid.UUID]map[uuid.UUID]bool
	transcribes   map[uuid.UUID]*cachehandler.TranscribeValue
	transcribesIn map[uuid.UUID]*cachehandler.TranscribeValue
	failResets    int
	setErr        func(n int) error
	sets          int

	// the flow keys. flowAge is the age that FlowSessionAge reports for a key (0 when not set). flowAcquireHook runs
	// before an acquire with the lock released, to interleave another actor.
	flows           map[flowKey]uuid.UUID
	flowAge         map[flowKey]time.Duration
	flowAcquireErr  func(k flowKey) error
	flowAcquireHook func(k flowKey)
	flowAcquires    []flowKey
	flowReleases    []flowKey
}

func (fx *fixture) useFakeCache() *fakeCache {
	f := &fakeCache{
		calls:         map[uuid.UUID]uuid.UUID{},
		confbridges:   map[uuid.UUID]map[uuid.UUID]bool{},
		confbridgeDir: map[uuid.UUID]map[uuid.UUID]bool{},
		transcribes:   map[uuid.UUID]*cachehandler.TranscribeValue{},
		transcribesIn: map[uuid.UUID]*cachehandler.TranscribeValue{},
		flows:         map[flowKey]uuid.UUID{},
		flowAge:       map[flowKey]time.Duration{},
	}
	c := fx.cache

	c.EXPECT().CallSessionAcquire(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, sid uuid.UUID) (bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if _, ok := f.calls[id]; ok {
			return false, nil
		}
		f.calls[id] = sid

		return true, nil
	}).AnyTimes()
	c.EXPECT().CallSessionGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		sid, ok := f.calls[id]
		if !ok {
			return uuid.Nil, cachehandler.ErrNotFound
		}

		return sid, nil
	}).AnyTimes()
	c.EXPECT().CallSessionRelease(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, sid uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.calls[id] == sid {
			delete(f.calls, id)
		}

		return nil
	}).AnyTimes()

	c.EXPECT().ConfbridgeSetAdd(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, sid uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.confbridges[id] == nil {
			f.confbridges[id] = map[uuid.UUID]bool{}
		}
		f.confbridges[id][sid] = true

		return nil
	}).AnyTimes()
	c.EXPECT().ConfbridgeSetRemove(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, sid uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.confbridges[id], sid)

		return nil
	}).AnyTimes()
	c.EXPECT().ConfbridgeSetMembers(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) ([]uuid.UUID, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		res := []uuid.UUID{}
		for sid := range f.confbridges[id] {
			res = append(res, sid)
		}
		sort.Slice(res, func(a, b int) bool { return res[a].String() < res[b].String() })

		return res, nil
	}).AnyTimes()

	c.EXPECT().TranscribeSet(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, v *cachehandler.TranscribeValue) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := f.sets
		f.sets++
		if f.setErr != nil {
			if err := f.setErr(n); err != nil {
				return err
			}
		}
		cp := *v
		f.transcribes[id] = &cp

		return nil
	}).AnyTimes()
	c.EXPECT().TranscribeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cachehandler.TranscribeValue, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		v, ok := f.transcribes[id]
		if !ok {
			return nil, cachehandler.ErrNotFound
		}
		cp := *v

		return &cp, nil
	}).AnyTimes()
	c.EXPECT().TranscribeDelete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.transcribes, id)

		return nil
	}).AnyTimes()

	c.EXPECT().FailReset(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.failResets++

		return nil
	}).AnyTimes()

	// the direction set and the in transcribe key
	c.EXPECT().ConfbridgeSetDirAdd(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, sid uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.confbridgeDir[id] == nil {
			f.confbridgeDir[id] = map[uuid.UUID]bool{}
		}
		f.confbridgeDir[id][sid] = true

		return nil
	}).AnyTimes()
	c.EXPECT().ConfbridgeSetDirRemove(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, sid uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.confbridgeDir[id], sid)

		return nil
	}).AnyTimes()
	c.EXPECT().ConfbridgeSetDirMembers(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) ([]uuid.UUID, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		res := []uuid.UUID{}
		for sid := range f.confbridgeDir[id] {
			res = append(res, sid)
		}
		sort.Slice(res, func(a, b int) bool { return res[a].String() < res[b].String() })

		return res, nil
	}).AnyTimes()

	c.EXPECT().TranscribeInSet(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, v *cachehandler.TranscribeValue) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		cp := *v
		f.transcribesIn[id] = &cp

		return nil
	}).AnyTimes()
	c.EXPECT().TranscribeInGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cachehandler.TranscribeValue, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		v, ok := f.transcribesIn[id]
		if !ok {
			return nil, cachehandler.ErrNotFound
		}
		cp := *v

		return &cp, nil
	}).AnyTimes()
	c.EXPECT().TranscribeInDelete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.transcribesIn, id)

		return nil
	}).AnyTimes()

	// the flow keys
	c.EXPECT().FlowSessionAcquire(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, speaker uuid.UUID, listener uuid.UUID, sid uuid.UUID) (bool, error) {
		k := flowKey{speaker: speaker, listener: listener}
		f.mu.Lock()
		hook := f.flowAcquireHook
		errFn := f.flowAcquireErr
		f.mu.Unlock()
		if hook != nil {
			hook(k)
		}

		f.mu.Lock()
		defer f.mu.Unlock()
		f.flowAcquires = append(f.flowAcquires, k)
		if errFn != nil {
			if err := errFn(k); err != nil {
				return false, err
			}
		}
		if holder, ok := f.flows[k]; ok && holder != sid {
			return false, nil
		}
		f.flows[k] = sid

		return true, nil
	}).AnyTimes()
	c.EXPECT().FlowSessionGet(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, speaker uuid.UUID, listener uuid.UUID) (uuid.UUID, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		holder, ok := f.flows[flowKey{speaker: speaker, listener: listener}]
		if !ok {
			return uuid.Nil, cachehandler.ErrNotFound
		}

		return holder, nil
	}).AnyTimes()
	c.EXPECT().FlowSessionAge(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, speaker uuid.UUID, listener uuid.UUID) (time.Duration, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		k := flowKey{speaker: speaker, listener: listener}
		if _, ok := f.flows[k]; !ok {
			return 0, cachehandler.ErrNotFound
		}

		return f.flowAge[k], nil
	}).AnyTimes()
	c.EXPECT().FlowSessionRelease(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, speaker uuid.UUID, listener uuid.UUID, sid uuid.UUID) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		k := flowKey{speaker: speaker, listener: listener}
		f.flowReleases = append(f.flowReleases, k)
		if f.flows[k] == sid {
			delete(f.flows, k)
			delete(f.flowAge, k)
		}

		return nil
	}).AnyTimes()

	return f
}

// flowHolder returns the session that holds the flow key.
func (f *fakeCache) flowHolder(speaker uuid.UUID, listener uuid.UUID) (uuid.UUID, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.flows[flowKey{speaker: speaker, listener: listener}]

	return v, ok
}

// flowCount returns how many flow keys are held.
func (f *fakeCache) flowCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.flows)
}

// preloadFlow makes the session the holder of the flow key, with the given age.
func (f *fakeCache) preloadFlow(speaker uuid.UUID, listener uuid.UUID, sid uuid.UUID, age time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := flowKey{speaker: speaker, listener: listener}
	f.flows[k] = sid
	f.flowAge[k] = age
}

// confbridgeDirHas tells whether the session is in the direction set of the confbridge.
func (f *fakeCache) confbridgeDirHas(id uuid.UUID, sid uuid.UUID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.confbridgeDir[id][sid]
}

// transcribeIn returns the in flow key value of the transcribe.
func (f *fakeCache) transcribeIn(id uuid.UUID) (*cachehandler.TranscribeValue, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.transcribesIn[id]

	return v, ok
}

func (f *fakeCache) callHolder(id uuid.UUID) (uuid.UUID, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.calls[id]

	return v, ok
}

// confbridgeHas tells whether the session is in the set of the confbridge.
func (f *fakeCache) confbridgeHas(id uuid.UUID, sid uuid.UUID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.confbridges[id][sid]
}

func (f *fakeCache) transcribe(id uuid.UUID) (*cachehandler.TranscribeValue, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.transcribes[id]

	return v, ok
}

func (f *fakeCache) preload(callID uuid.UUID, sid uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[callID] = sid
}

func (f *fakeCache) preloadConfbridge(id uuid.UUID, sid uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.confbridges[id] == nil {
		f.confbridges[id] = map[uuid.UUID]bool{}
	}
	f.confbridges[id][sid] = true
}

// ---------------------------------------------------------------------------
// fake media: transcribe-manager, tts-manager and the volume of call-manager
// ---------------------------------------------------------------------------

type startRecord struct {
	id         uuid.UUID
	customerID uuid.UUID
	callID     uuid.UUID
	language   string
	refType    tmtranscribe.ReferenceType
	direction  tmtranscribe.Direction
}

type speakingRecord struct {
	refType   any
	callID    uuid.UUID
	language  string
	direction any
	provider  string
	voice     string
	id        uuid.UUID
}

type fakeMedia struct {
	mu sync.Mutex

	starts    []startRecord
	speakings []speakingRecord
	volumes   map[uuid.UUID][]float64

	// the volume of the join channel of a call (the in flow)
	joinVolumes map[uuid.UUID][]float64

	startErr      func(n int) error
	speakingErr   func(n int) error
	volumeErr     func(callID uuid.UUID, gain float64) error
	joinVolumeErr func(callID uuid.UUID, gain float64) error
	onVolume      func(callID uuid.UUID, gain float64)

	// the owner (customer) that a transcribe reports, the system customer when not set
	trOwner map[uuid.UUID]uuid.UUID

	stoppedTr  []uuid.UUID
	deletedTr  []uuid.UUID
	stoppedSpk []uuid.UUID
	deletedSpk []uuid.UUID
	events     []string
	onEvent    func(eventType string)
}

// useFakeMedia stubs the media requests and the webhook publisher.
func (fx *fixture) useFakeMedia() *fakeMedia {
	m := &fakeMedia{volumes: map[uuid.UUID][]float64{}, joinVolumes: map[uuid.UUID][]float64{}, trOwner: map[uuid.UUID]uuid.UUID{}}
	r := fx.req

	r.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID, customerID uuid.UUID, _ uuid.UUID, _ uuid.UUID, refType tmtranscribe.ReferenceType, refID uuid.UUID, lang string, dir tmtranscribe.Direction, _ tmtranscribe.Provider, _ int) (*tmtranscribe.Transcribe, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			n := len(m.starts)
			m.starts = append(m.starts, startRecord{id: id, customerID: customerID, callID: refID, language: lang, refType: refType, direction: dir})
			if m.startErr != nil {
				if err := m.startErr(n); err != nil {
					return nil, err
				}
			}

			return &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: id}}, nil
		}).AnyTimes()

	r.EXPECT().TTSV1SpeakingCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, refType ttsstreaming.ReferenceType, refID uuid.UUID, lang string, provider string, voice string, dir any) (*tmspeaking.Speaking, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			n := len(m.speakings)
			if m.speakingErr != nil {
				if err := m.speakingErr(n); err != nil {
					m.speakings = append(m.speakings, speakingRecord{refType: refType, callID: refID})
					return nil, err
				}
			}
			id := idOriginSpk
			pod := "pod-a"
			if refID == idPeerCall {
				id = idPeerSpk
				pod = "pod-b"
			}
			if refType == ttsstreaming.ReferenceTypeCall {
				// the speaking of the in flow, on the call itself
				id = idInSpk
				pod = "pod-in"
			}
			m.speakings = append(m.speakings, speakingRecord{refType: refType, callID: refID, language: lang, provider: provider, voice: voice, id: id, direction: dir})

			return &tmspeaking.Speaking{Identity: commonidentity.Identity{ID: id}, PodID: pod}, nil
		}).AnyTimes()

	r.EXPECT().CallV1CallVolumeSet(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, callID uuid.UUID, gain float64) error {
		m.mu.Lock()
		m.volumes[callID] = append(m.volumes[callID], gain)
		hook := m.onVolume
		errFn := m.volumeErr
		m.mu.Unlock()

		if hook != nil {
			hook(callID, gain)
		}
		if errFn != nil {
			return errFn(callID, gain)
		}

		return nil
	}).AnyTimes()

	r.EXPECT().CallV1CallJoinVolumeSet(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, callID uuid.UUID, gain float64) error {
		m.mu.Lock()
		m.joinVolumes[callID] = append(m.joinVolumes[callID], gain)
		errFn := m.joinVolumeErr
		m.mu.Unlock()

		if errFn != nil {
			return errFn(callID, gain)
		}

		return nil
	}).AnyTimes()

	r.EXPECT().TranscribeV1TranscribeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*tmtranscribe.Transcribe, error) {
		m.mu.Lock()
		owner := m.trOwner[id]
		m.mu.Unlock()

		return &tmtranscribe.Transcribe{Identity: commonidentity.Identity{ID: id, CustomerID: owner}, HostID: idHost}, nil
	}).AnyTimes()
	r.EXPECT().TranscribeV1TranscribeStop(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, id uuid.UUID) (*tmtranscribe.Transcribe, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.stoppedTr = append(m.stoppedTr, id)

		return &tmtranscribe.Transcribe{}, nil
	}).AnyTimes()
	r.EXPECT().TranscribeV1TranscribeDelete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*tmtranscribe.Transcribe, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.deletedTr = append(m.deletedTr, id)

		return &tmtranscribe.Transcribe{}, nil
	}).AnyTimes()
	r.EXPECT().TTSV1SpeakingStop(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, id uuid.UUID) (*tmspeaking.Speaking, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.stoppedSpk = append(m.stoppedSpk, id)

		return &tmspeaking.Speaking{}, nil
	}).AnyTimes()
	r.EXPECT().TTSV1SpeakingDelete(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*tmspeaking.Speaking, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.deletedSpk = append(m.deletedSpk, id)

		return &tmspeaking.Speaking{}, nil
	}).AnyTimes()

	fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Do(func(_ context.Context, _ uuid.UUID, eventType string, _ any) {
		m.mu.Lock()
		m.events = append(m.events, eventType)
		hook := m.onEvent
		m.mu.Unlock()
		if hook != nil {
			hook(eventType)
		}
	}).AnyTimes()

	return m
}

func (m *fakeMedia) volumeOf(id uuid.UUID) []float64 {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]float64(nil), m.volumes[id]...)
}

func (m *fakeMedia) joinVolumeOf(id uuid.UUID) []float64 {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]float64(nil), m.joinVolumes[id]...)
}

func (m *fakeMedia) eventList() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]string(nil), m.events...)
}

func (m *fakeMedia) countVolume() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, v := range m.volumes {
		n += len(v)
	}

	return n
}

// sequenceUUIDs makes UUIDCreate return the given ids one after the other.
func (fx *fixture) sequenceUUIDs(ids ...uuid.UUID) {
	var mu sync.Mutex
	i := 0
	fx.util.EXPECT().UUIDCreate().DoAndReturn(func() uuid.UUID {
		mu.Lock()
		defer mu.Unlock()
		if i >= len(ids) {
			return tid(900 + i)
		}
		id := ids[i]
		i++

		return id
	}).AnyTimes()
}

// testSpeaking returns the answer of a speaking create.
func testSpeaking(id uuid.UUID, pod string) *tmspeaking.Speaking {
	return &tmspeaking.Speaking{Identity: commonidentity.Identity{ID: id}, PodID: pod}
}

// stubCalls answers the call and confbridge reads of call-manager with the given calls.
func (fx *fixture) stubCalls(cb *cmconfbridge.Confbridge, calls ...*cmcall.Call) {
	byID := map[uuid.UUID]*cmcall.Call{}
	for _, c := range calls {
		byID[c.ID] = c
	}

	fx.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmcall.Call, error) {
		c, ok := byID[id]
		if !ok {
			return nil, requesthandler.ErrNotFound
		}
		cp := *c

		return &cp, nil
	}).AnyTimes()
	fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*cmconfbridge.Confbridge, error) {
		if cb == nil {
			return nil, requesthandler.ErrNotFound
		}

		return cb, nil
	}).AnyTimes()
}

// rotateOut renews the transcribe of the out flow of the row.
func rotateOut(h *interpretHandler, row *interpret.Interpret, next time.Time) error {
	return h.rotateTranscribe(context.Background(), row, flowOf(row, interpret.FlowOut), next)
}
