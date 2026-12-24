package servicehandler

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppysession"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

// recordSink records the blocks of a stream as short texts.
type recordSink struct {
	mu     sync.Mutex
	blocks []string
	fail   string // the block that returns an error
	after  func(block string)
}

func (r *recordSink) add(block string) error {
	r.mu.Lock()
	r.blocks = append(r.blocks, block)
	r.mu.Unlock()
	if r.after != nil {
		r.after(block)
	}
	if block == r.fail {
		return errors.New("write failed")
	}

	return nil
}

func (r *recordSink) Event(ev *cvpoppy.Event) error { return r.add(ev.ID) }
func (r *recordSink) Working(w bool) error          { return r.add(fmt.Sprintf("working:%v", w)) }
func (r *recordSink) Comment() error                { return r.add("comment") }

func (r *recordSink) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string{}, r.blocks...)
}

func streamList(cursor string, working, hasMore, closed bool, ids ...string) *cvpoppy.EventList {
	res := &cvpoppy.EventList{Cursor: cursor, Working: working, HasMore: hasMore, Closed: closed, Events: []*cvpoppy.Event{}}
	for _, id := range ids {
		res.Events = append(res.Events, &cvpoppy.Event{ID: id, Type: cvpoppy.EventTypeMessage})
	}

	return res
}

func newStreamHandler(mc *gomock.Controller) (*serviceHandler, *requesthandler.MockRequestHandler) {
	mockReq := requesthandler.NewMockRequestHandler(mc)

	return &serviceHandler{reqHandler: mockReq, poppyPollInterval: time.Millisecond}, mockReq
}

func expectReads(mockReq *requesthandler.MockRequestHandler, a *poppy.Access, cursors []string, lists []*cvpoppy.EventList) {
	calls := []any{}
	for i := range lists {
		calls = append(calls, mockReq.EXPECT().
			ConversationV1PoppyConversationEventList(gomock.Any(), poppyOwner(a), testConversationID, cursors[i], cvpoppy.EventListSizeMax).
			Return(lists[i], nil))
	}
	gomock.InOrder(calls...)
}

func assertStreamsReleased(t *testing.T, h *serviceHandler) {
	t.Helper()

	r := &h.poppyStreams
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.total != 0 || len(r.perClient) != 0 || len(r.perConversation) != 0 {
		t.Errorf("Wrong match. places are not released: %d, %v, %v", r.total, r.perClient, r.perConversation)
	}
}

func Test_PoppyConversationEventStream_blocks(t *testing.T) {
	tests := []struct {
		name    string
		cursor  string
		cursors []string
		lists   []*cvpoppy.EventList
		expect  []string
	}{
		{
			name:    "events then working, closed ends the stream",
			cursors: []string{""},
			lists:   []*cvpoppy.EventList{streamList("e2", false, false, true, "e1", "e2")},
			expect:  []string{"e1", "e2", "working:false"},
		},
		{
			name:    "resume from the cursor, working only when it changes",
			cursor:  "e1",
			cursors: []string{"e1", "e1", "e2", "e3"},
			lists: []*cvpoppy.EventList{
				streamList("e1", true, false, false),
				streamList("e2", true, false, false, "e2"),
				streamList("e3", false, false, false, "e3"),
				streamList("e4", false, false, true, "e4"),
			},
			expect: []string{"working:true", "e2", "e3", "working:false", "e4"},
		},
		{
			name:    "false is held back while there are more events",
			cursors: []string{"", "e1", "e2"},
			lists: []*cvpoppy.EventList{
				streamList("e1", false, true, false, "e1"),
				streamList("e2", false, true, false, "e2"),
				streamList("e3", false, false, true, "e3"),
			},
			expect: []string{"e1", "e2", "e3", "working:false"},
		},
		{
			name:    "a true working is written with more events to read",
			cursors: []string{"", "e1"},
			lists: []*cvpoppy.EventList{
				streamList("e1", true, true, false, "e1"),
				streamList("e2", false, false, true, "e2"),
			},
			expect: []string{"e1", "working:true", "e2", "working:false"},
		},
		{
			name:    "closed with more events reads them all",
			cursors: []string{"", "e1"},
			lists: []*cvpoppy.EventList{
				streamList("e1", false, true, true, "e1"),
				streamList("e2", false, false, true, "e2"),
			},
			expect: []string{"e1", "e2", "working:false"},
		},
		{
			name:    "has more without events waits and keeps the cursor",
			cursor:  "e1",
			cursors: []string{"e1", "e1"},
			lists: []*cvpoppy.EventList{
				streamList("", false, true, false),
				streamList("e2", false, false, true, "e2"),
			},
			expect: []string{"e2", "working:false"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq := newStreamHandler(mc)
			a := newTestAccess()
			expectReads(mockReq, a, tt.cursors, tt.lists)

			sink := &recordSink{}
			if err := h.PoppyConversationEventStream(context.Background(), a, testConversationID, tt.cursor, sink); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if got := sink.got(); !reflect.DeepEqual(got, tt.expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
			assertStreamsReleased(t, h)
		})
	}
}

// Every event that is appended while the stream reads is written once and in order.
func Test_PoppyConversationEventStream_appendedWhileRead(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, mockReq := newStreamHandler(mc)
	a := newTestAccess()

	const total = 250
	stored := []string{}
	mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), poppyOwner(a), testConversationID, gomock.Any(), cvpoppy.EventListSizeMax).
		DoAndReturn(func(_ context.Context, _ cvpoppy.Owner, _ uuid.UUID, cursor string, size int) (*cvpoppy.EventList, error) {
			for i := 0; i < 70 && len(stored) < total; i++ {
				stored = append(stored, fmt.Sprintf("e%d", len(stored)))
			}

			after := 0
			for i, id := range stored {
				if id == cursor {
					after = i + 1
				}
			}
			page := stored[after:]
			hasMore := len(page) > 30
			if hasMore {
				page = page[:30]
			}
			next := cursor
			if len(page) > 0 {
				next = page[len(page)-1]
			}
			closed := len(stored) == total

			return streamList(next, false, hasMore, closed, page...), nil
		}).AnyTimes()

	sink := &recordSink{}
	if err := h.PoppyConversationEventStream(context.Background(), a, testConversationID, "", sink); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := []string{}
	for i := 0; i < total; i++ {
		expect = append(expect, fmt.Sprintf("e%d", i))
	}
	expect = append(expect, "working:false")
	if got := sink.got(); !reflect.DeepEqual(got, expect) {
		t.Errorf("Wrong match. expect: %d blocks, got: %d: %v", len(expect), len(got), got)
	}
}

func Test_PoppyConversationEventStream_errors(t *testing.T) {
	t.Run("an error of the first read writes nothing and takes no place", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h, mockReq := newStreamHandler(mc)
		expect := cvpoppy.ErrNotFound()
		mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, "", cvpoppy.EventListSizeMax).Return(nil, expect)

		sink := &recordSink{}
		err := h.PoppyConversationEventStream(context.Background(), newTestAccess(), testConversationID, "", sink)
		if !errors.Is(err, expect) || len(sink.got()) != 0 {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", expect, err, sink.got())
		}
		assertStreamsReleased(t, h)
	})

	t.Run("an error of a later read ends the stream", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h, mockReq := newStreamHandler(mc)
		gomock.InOrder(
			mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, "", cvpoppy.EventListSizeMax).Return(streamList("e1", false, false, false, "e1"), nil),
			mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, "e1", cvpoppy.EventListSizeMax).Return(nil, errors.New("broken")),
		)

		sink := &recordSink{}
		if err := h.PoppyConversationEventStream(context.Background(), newTestAccess(), testConversationID, "", sink); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if expect := []string{"e1", "working:false"}; !reflect.DeepEqual(sink.got(), expect) {
			t.Errorf("Wrong match. expect: %v, got: %v", expect, sink.got())
		}
		assertStreamsReleased(t, h)
	})

	for _, fail := range []string{"e1", "working:true", "comment"} {
		t.Run("a failed write of "+fail+" ends the stream", func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq := newStreamHandler(mc)
			h.poppyStreamSettings.idle = time.Nanosecond
			mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, gomock.Any(), cvpoppy.EventListSizeMax).
				Return(streamList("e1", true, false, false, "e1"), nil).MinTimes(1).MaxTimes(2)

			sink := &recordSink{fail: fail}
			if err := h.PoppyConversationEventStream(context.Background(), newTestAccess(), testConversationID, "", sink); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			got := sink.got()
			if got[len(got)-1] != fail {
				t.Errorf("Wrong match. a block was written after the failed one: %v", got)
			}
			assertStreamsReleased(t, h)
		})
	}
}

func Test_PoppyConversationEventStream_end(t *testing.T) {
	idleList := func() *cvpoppy.EventList { return streamList("", true, false, false) }

	run := func(t *testing.T, h *serviceHandler, ctx context.Context, a *poppy.Access, sink *recordSink) {
		t.Helper()

		done := make(chan error, 1)
		go func() { done <- h.PoppyConversationEventStream(ctx, a, testConversationID, "", sink) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("Wrong match. the stream did not end")
		}
		assertStreamsReleased(t, h)
	}
	setup := func(t *testing.T) (*serviceHandler, *requesthandler.MockRequestHandler) {
		mc := gomock.NewController(t)
		t.Cleanup(mc.Finish)

		return newStreamHandler(mc)
	}
	anyRead := func(mockReq *requesthandler.MockRequestHandler) *gomock.Call {
		return mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, gomock.Any(), cvpoppy.EventListSizeMax)
	}

	t.Run("lifetime", func(t *testing.T) {
		h, mockReq := setup(t)
		h.poppyStreamSettings.lifetime = 50 * time.Millisecond
		anyRead(mockReq).Return(idleList(), nil).MinTimes(1)

		start := time.Now()
		run(t, h, context.Background(), newTestAccess(), &recordSink{})
		if d := time.Since(start); d < 50*time.Millisecond {
			t.Errorf("Wrong match. ended before the lifetime: %v", d)
		}
	})

	t.Run("the lifetime ends a wait for the next poll", func(t *testing.T) {
		h, mockReq := setup(t)
		h.poppyPollInterval = time.Hour
		h.poppyStreamSettings.lifetime = 50 * time.Millisecond
		anyRead(mockReq).Return(idleList(), nil).Times(1)

		run(t, h, context.Background(), newTestAccess(), &recordSink{})
	})

	t.Run("delegation expiry before the lifetime", func(t *testing.T) {
		h, mockReq := setup(t)
		anyRead(mockReq).Return(idleList(), nil).MinTimes(1)

		a := newTestAccess()
		a.DelegationExpiry = time.Now().Add(50 * time.Millisecond)
		run(t, h, context.Background(), a, &recordSink{})
		if time.Now().Before(a.DelegationExpiry) {
			t.Errorf("Wrong match. ended before the expiry")
		}
	})

	t.Run("nothing is written when a read returns past the end", func(t *testing.T) {
		h, mockReq := setup(t)
		h.poppyStreamSettings.lifetime = 500 * time.Millisecond
		gomock.InOrder(
			anyRead(mockReq).Return(idleList(), nil),
			anyRead(mockReq).DoAndReturn(func(context.Context, cvpoppy.Owner, uuid.UUID, string, int) (*cvpoppy.EventList, error) {
				time.Sleep(time.Second)
				return streamList("late", false, false, false, "late"), nil
			}),
		)

		sink := &recordSink{}
		run(t, h, context.Background(), newTestAccess(), sink)
		if expect := []string{"working:true"}; !reflect.DeepEqual(sink.got(), expect) {
			t.Errorf("Wrong match. expect: %v, got: %v", expect, sink.got())
		}
	})

	t.Run("the client is gone and the read in flight is not cancelled", func(t *testing.T) {
		h, mockReq := setup(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		gomock.InOrder(
			anyRead(mockReq).Return(idleList(), nil),
			anyRead(mockReq).DoAndReturn(func(readCtx context.Context, _ cvpoppy.Owner, _ uuid.UUID, _ string, _ int) (*cvpoppy.EventList, error) {
				cancel()
				if readCtx.Err() != nil {
					t.Errorf("Wrong match. the read context is cancelled")
				}
				return streamList("late", false, false, false, "late"), nil
			}),
		)

		sink := &recordSink{}
		run(t, h, ctx, newTestAccess(), sink)
		if expect := []string{"working:true"}; !reflect.DeepEqual(sink.got(), expect) {
			t.Errorf("Wrong match. expect: %v, got: %v", expect, sink.got())
		}
	})

	t.Run("no read follows when the client is gone between two pages", func(t *testing.T) {
		h, mockReq := setup(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		anyRead(mockReq).Return(streamList("e1", true, true, false, "e1"), nil).Times(1)

		sink := &recordSink{after: func(block string) {
			if block == "working:true" {
				cancel()
			}
		}}
		run(t, h, ctx, newTestAccess(), sink)
	})

	t.Run("an idle stream writes comments", func(t *testing.T) {
		h, mockReq := setup(t)
		h.poppyStreamSettings.idle = 20 * time.Millisecond
		h.poppyStreamSettings.lifetime = 150 * time.Millisecond
		anyRead(mockReq).Return(idleList(), nil).MinTimes(1)

		sink := &recordSink{}
		run(t, h, context.Background(), newTestAccess(), sink)
		comments := strings.Count(strings.Join(sink.got(), ","), "comment")
		if comments < 2 || comments > 8 {
			t.Errorf("Wrong match. expect: a comment every 20ms of 150ms, got: %v", sink.got())
		}
	})

	t.Run("shutdown ends running streams", func(t *testing.T) {
		h, mockReq := setup(t)
		h.poppyPollInterval = time.Hour
		anyRead(mockReq).Return(idleList(), nil).Times(2)

		started := make(chan struct{})
		var once sync.Once
		sink := &recordSink{after: func(string) { once.Do(func() { close(started) }) }}
		go func() {
			<-started
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			h.PoppyStreamShutdown(ctx)
		}()
		run(t, h, context.Background(), newTestAccess(), sink)

		// new streams are refused and nothing is written
		refused := &recordSink{}
		err := h.PoppyConversationEventStream(context.Background(), newTestAccess(), testConversationID, "", refused)
		if !errors.Is(err, poppy.ErrStreamStopping) || len(refused.got()) != 0 {
			t.Errorf("Wrong match. expect: stopping, got: %v, %v", err, refused.got())
		}
	})
}

func Test_PoppyConversationEventStream_limits(t *testing.T) {
	conv2 := uuid.FromStringOrNil("1a1b2c3d-4e5f-6a7b-8c9d-0e1f2a3b4c5d")

	tests := []struct {
		name     string
		settings poppyStreamSettings
		held     []struct {
			client string
			conv   uuid.UUID
		}
		expectErr error
	}{
		{"under every limit", poppyStreamSettings{limit: 2, limitPerClient: 2, limitPerConversation: 2}, []struct {
			client string
			conv   uuid.UUID
		}{{testPoppyClientID, testConversationID}}, nil},
		{"instance limit", poppyStreamSettings{limit: 1}, []struct {
			client string
			conv   uuid.UUID
		}{{"https://other.example.org/a.json", conv2}}, poppy.ErrStreamLimit},
		{"agent limit", poppyStreamSettings{limitPerClient: 1}, []struct {
			client string
			conv   uuid.UUID
		}{{testPoppyClientID, conv2}}, poppy.ErrStreamLimit},
		{"conversation limit", poppyStreamSettings{limitPerConversation: 1}, []struct {
			client string
			conv   uuid.UUID
		}{{"https://other.example.org/a.json", testConversationID}}, poppy.ErrStreamLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockReq := newStreamHandler(mc)
			h.poppyStreamSettings = tt.settings
			mockReq.EXPECT().ConversationV1PoppyConversationEventList(gomock.Any(), gomock.Any(), testConversationID, "", cvpoppy.EventListSizeMax).
				Return(streamList("e1", false, false, true, "e1"), nil)

			releases := []func(){}
			for _, held := range tt.held {
				_, release, err := h.poppyStreams.acquire(tt.settings.withDefaults(), held.client, held.conv)
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				releases = append(releases, release)
			}

			sink := &recordSink{}
			err := h.PoppyConversationEventStream(context.Background(), newTestAccess(), testConversationID, "", sink)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if (tt.expectErr != nil) != (len(sink.got()) == 0) {
				t.Errorf("Wrong match. blocks: %v", sink.got())
			}

			for _, release := range releases {
				release()
			}
			assertStreamsReleased(t, h)
		})
	}
}

func Test_poppyStreamSettings_defaults(t *testing.T) {
	expect := poppyStreamSettings{lifetime: 5 * time.Minute, idle: 15 * time.Second, limit: 256, limitPerClient: 64, limitPerConversation: 4, recheck: 30 * time.Second}
	if got := (poppyStreamSettings{}).withDefaults(); !reflect.DeepEqual(got, expect) {
		t.Errorf("Wrong match. expect: %v, got: %v", expect, got)
	}
}

func Test_poppyStreams_shutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	t.Run("without any stream and twice", func(t *testing.T) {
		r := &poppyStreams{}
		r.shutdown(ctx)
		r.shutdown(ctx)
		if _, _, err := r.acquire(poppyStreamSettings{}.withDefaults(), "c", testConversationID); !errors.Is(err, poppy.ErrStreamStopping) {
			t.Errorf("Wrong match. expect: stopping, got: %v", err)
		}
	})

	t.Run("returns at its context while a stream is open", func(t *testing.T) {
		r := &poppyStreams{}
		_, release, err := r.acquire(poppyStreamSettings{}.withDefaults(), "c", testConversationID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		defer release()

		short, shortCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer shortCancel()
		r.shutdown(short)
		if short.Err() == nil {
			t.Errorf("Wrong match. returned while a stream is open")
		}
	})

	t.Run("concurrent with new streams", func(t *testing.T) {
		r := &poppyStreams{}
		wg := sync.WaitGroup{}
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				stop, release, err := r.acquire(poppyStreamSettings{}.withDefaults(), "c", uuid.Must(uuid.NewV4()))
				if err != nil {
					return
				}
				<-stop
				release()
			}()
		}
		r.shutdown(ctx)
		wg.Wait()
		if ctx.Err() != nil || r.total != 0 {
			t.Errorf("Wrong match. streams are left: %d, %v", r.total, ctx.Err())
		}
	})
}

func Test_PoppyConversationAccess_delegationExpiry(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	state := newServingState(testPoppyPathID, []string{"example.com"})
	expiry := time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)

	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockSession := poppysession.NewMockVerifier(mc)
	h := &serviceHandler{reqHandler: mockReq, poppySession: mockSession}
	ctx := context.Background()

	mockReq.EXPECT().WebchatV1PoppyPublicState(gomock.Any(), testPoppyID).Return(state, nil)
	mockSession.EXPECT().Verify(ctx, gomock.Any()).Return(&poppysession.Claims{ClientID: testPoppyClientID, UserID: "user-1", SessionID: "sid-1", DelegationExpiry: expiry}, nil)

	res, err := h.PoppyConversationAccess(ctx, testPoppyPathID, newTestSessionInput())
	if err != nil || !res.DelegationExpiry.Equal(expiry) {
		t.Errorf("Wrong match. expect: %v, got: %v, %v", expiry, res, err)
	}
}

type eventSink struct {
	recordSink
	events []*cvpoppy.Event
}

func (s *eventSink) Event(ev *cvpoppy.Event) error {
	s.events = append(s.events, ev)

	return s.recordSink.Event(ev)
}

// The state event of an agent who joined is written to the stream like any other event.
func Test_PoppyConversationEventStream_stateEvent(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h, mockReq := newStreamHandler(mc)
	a := newTestAccess()

	joined := cvpoppy.NewStateEvent(cvpoppy.HandoffNone, cvpoppy.ResponderHuman, false)
	joined.ID = "e1"
	list := streamList("e1", false, false, true)
	list.Events = []*cvpoppy.Event{joined}
	expectReads(mockReq, a, []string{""}, []*cvpoppy.EventList{list})

	sink := &eventSink{}
	if err := h.PoppyConversationEventStream(context.Background(), a, testConversationID, "", sink); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if expect := []*cvpoppy.Event{joined}; !reflect.DeepEqual(sink.events, expect) {
		t.Errorf("Wrong match. expect: %v, got: %v", expect, sink.events)
	}
}
