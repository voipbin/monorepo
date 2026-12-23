package servicehandler

import (
	"context"
	"sync"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

const (
	// defaults of the event stream
	poppyStreamLifetimeDefault             = 5 * time.Minute
	poppyStreamIdleDefault                 = 15 * time.Second
	poppyStreamLimitDefault                = 256
	poppyStreamLimitPerClientDefault       = 64
	poppyStreamLimitPerConversationDefault = 4
	// how often an open stream of a signed in request reads its grant again
	poppyStreamRecheckDefault = 30 * time.Second
)

// PoppyStreamSink writes the blocks of an event stream. Every call writes one block and flushes it.
type PoppyStreamSink interface {
	Event(ev *cvpoppy.Event) error
	Working(working bool) error
	Comment() error
}

// poppyStreamSettings are the lifetime, the idle interval and the limits of the event streams.
// A zero value is the default.
type poppyStreamSettings struct {
	lifetime             time.Duration
	idle                 time.Duration
	limit                int
	limitPerClient       int
	limitPerConversation int
	recheck              time.Duration
}

func (s poppyStreamSettings) withDefaults() poppyStreamSettings {
	if s.lifetime <= 0 {
		s.lifetime = poppyStreamLifetimeDefault
	}
	if s.idle <= 0 {
		s.idle = poppyStreamIdleDefault
	}
	if s.limit <= 0 {
		s.limit = poppyStreamLimitDefault
	}
	if s.limitPerClient <= 0 {
		s.limitPerClient = poppyStreamLimitPerClientDefault
	}
	if s.limitPerConversation <= 0 {
		s.limitPerConversation = poppyStreamLimitPerConversationDefault
	}

	if s.recheck <= 0 {
		s.recheck = poppyStreamRecheckDefault
	}

	return s
}

// poppyStreams counts the open event streams of this process. The zero value is ready to use.
type poppyStreams struct {
	mu              sync.Mutex
	total           int
	perClient       map[string]int
	perConversation map[uuid.UUID]int
	stopping        bool
	stop            chan struct{}
	group           sync.WaitGroup
}

// init makes the maps and the stop channel. The caller holds the lock.
func (r *poppyStreams) init() {
	if r.stop != nil {
		return
	}
	r.stop = make(chan struct{})
	r.perClient = map[string]int{}
	r.perConversation = map[uuid.UUID]int{}
}

// acquire takes one place for a stream. It returns the channel that is closed when the process stops and
// the function that releases the place.
func (r *poppyStreams) acquire(s poppyStreamSettings, clientID string, conversationID uuid.UUID) (<-chan struct{}, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.init()

	if r.stopping {
		poppymetrics.StreamRejected(poppymetrics.StreamRejectedStopping)
		return nil, nil, poppy.ErrStreamStopping
	}
	if r.total >= s.limit || r.perClient[clientID] >= s.limitPerClient || r.perConversation[conversationID] >= s.limitPerConversation {
		poppymetrics.StreamRejected(poppymetrics.StreamRejectedLimit)
		return nil, nil, poppy.ErrStreamLimit
	}

	r.total++
	r.perClient[clientID]++
	r.perConversation[conversationID]++
	r.group.Add(1)
	poppymetrics.StreamOpened()

	release := func() {
		r.mu.Lock()
		defer r.mu.Unlock()

		r.total--
		r.perClient[clientID]--
		if r.perClient[clientID] <= 0 {
			delete(r.perClient, clientID)
		}
		r.perConversation[conversationID]--
		if r.perConversation[conversationID] <= 0 {
			delete(r.perConversation, conversationID)
		}
		poppymetrics.StreamClosed()
		r.group.Done()
	}

	return r.stop, release, nil
}

// shutdown refuses new streams, tells the running ones to end and waits for them until ctx is done.
func (r *poppyStreams) shutdown(ctx context.Context) {
	r.mu.Lock()
	r.init()
	if !r.stopping {
		r.stopping = true
		close(r.stop)
	}
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.group.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
	}
}

// PoppyStreamShutdown ends the open event streams and refuses new ones. It waits until they ended or ctx is done.
func (h *serviceHandler) PoppyStreamShutdown(ctx context.Context) {
	h.poppyStreams.shutdown(ctx)
}

// poppyStream is one open event stream.
type poppyStream struct {
	sink PoppyStreamSink
	ctx  context.Context
	stop <-chan struct{}
	end  time.Time
	idle time.Duration

	lastWrite    time.Time
	working      bool
	workingKnown bool
}

// ended returns true when no further block may be written.
func (s *poppyStream) ended() bool {
	select {
	case <-s.stop:
		return true
	default:
	}

	return s.ctx.Err() != nil || !time.Now().Before(s.end)
}

// write writes one block unless the stream ended. It returns false when the stream is over.
func (s *poppyStream) write(block func() error) bool {
	if s.ended() {
		return false
	}
	if err := block(); err != nil {
		return false
	}
	s.lastWrite = time.Now()

	return true
}

// writeRead writes the events of a read and then working, when working changed. A false working is held
// back while there are more events to read. It returns false when the stream is over.
func (s *poppyStream) writeRead(res *cvpoppy.EventList) bool {
	for _, ev := range res.Events {
		if !s.write(func() error { return s.sink.Event(ev) }) {
			return false
		}
	}

	changed := !s.workingKnown || s.working != res.Working
	if !changed || (!res.Working && res.HasMore) {
		return true
	}
	if !s.write(func() error { return s.sink.Working(res.Working) }) {
		return false
	}
	s.working, s.workingKnown = res.Working, true

	return true
}

// wait waits one poll interval and writes a comment when the stream was idle. It returns false when
// the stream is over.
func (s *poppyStream) wait(interval time.Duration) bool {
	deadline := time.NewTimer(time.Until(s.end))
	defer deadline.Stop()
	poll := time.NewTimer(interval)
	defer poll.Stop()

	select {
	case <-s.ctx.Done():
		return false
	case <-s.stop:
		return false
	case <-deadline.C:
		return false
	case <-poll.C:
	}

	if time.Since(s.lastWrite) < s.idle {
		return true
	}

	return s.write(s.sink.Comment)
}

// PoppyConversationEventStream writes the events of a conversation after the cursor to the sink, and the
// later ones as they appear, until the conversation is closed, the lifetime, the delegation or the access
// token ends, the grant of the request no longer allows it, the client is gone or the process stops.
//
// A non nil error means that nothing was written: an error of the first read, poppy.ErrStreamLimit or
// poppy.ErrStreamStopping.
func (h *serviceHandler) PoppyConversationEventStream(
	ctx context.Context,
	a *poppy.Access,
	conversationID uuid.UUID,
	cursor string,
	sink PoppyStreamSink,
) error {
	log := logrus.WithFields(logrus.Fields{"func": "PoppyConversationEventStream", "conversation_id": conversationID})
	owner := poppyOwner(a)
	settings := h.poppyStreamSettings.withDefaults()

	// a read is allowed to finish when the client goes away; the RPC has its own timeout
	readCtx := context.WithoutCancel(ctx)
	read := func() (*cvpoppy.EventList, error) {
		return h.reqHandler.ConversationV1PoppyConversationEventList(readCtx, owner, conversationID, cursor, cvpoppy.EventListSizeMax)
	}

	// the first read also proves that the conversation belongs to the caller, before a place is taken
	res, err := read()
	if err != nil {
		return poppyConversationError(a, err)
	}

	stop, release, err := h.poppyStreams.acquire(settings, a.ClientID, conversationID)
	if err != nil {
		return err
	}
	defer release()

	now := time.Now()
	s := &poppyStream{
		sink:      sink,
		ctx:       ctx,
		stop:      stop,
		end:       now.Add(settings.lifetime),
		idle:      settings.idle,
		lastWrite: now,
	}
	if !a.DelegationExpiry.IsZero() && a.DelegationExpiry.Before(s.end) {
		s.end = a.DelegationExpiry
	}
	if a.SignIn != nil && a.TokenExpiry.Before(s.end) {
		s.end = a.TokenExpiry
	}
	checked := now

	for {
		if !s.writeRead(res) {
			return nil
		}
		if res.Cursor != "" {
			cursor = res.Cursor
		}
		if res.Closed && !res.HasMore {
			return nil
		}

		// more events are read at once; otherwise the next read follows after the poll interval
		if (!res.HasMore || len(res.Events) == 0) && !s.wait(h.pollInterval()) {
			return nil
		}
		if s.ended() {
			return nil
		}

		if a.SignIn != nil && time.Since(checked) >= settings.recheck {
			if !h.poppyStillSignedIn(readCtx, a) {
				return nil
			}
			checked = time.Now()
		}

		if res, err = read(); err != nil {
			log.Infof("Could not read the events, ending the stream. err: %v", err)
			return nil
		}
	}
}
