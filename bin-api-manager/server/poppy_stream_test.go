package server

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"monorepo/bin-api-manager/lib/logmask"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/servicehandler"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

const eventsPath = convBase + "/" + convID + "/events"

var streamHeader = map[string]string{"Accept": "text/event-stream"}

func Test_poppyWantsStream(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		expect bool
	}{
		{"none", nil, false},
		{"json", []string{"application/json"}, false},
		{"wildcard", []string{"*/*"}, false},
		{"text wildcard", []string{"text/*"}, false},
		{"event stream", []string{"text/event-stream"}, true},
		{"upper case with parameters", []string{"Text/Event-Stream; charset=utf-8"}, true},
		{"second entry", []string{"application/json, text/event-stream"}, true},
		{"second line", []string{"application/json", "text/event-stream"}, true},
		{"quality above zero", []string{"text/event-stream;q=0.1"}, true},
		{"quality zero", []string{"text/event-stream;q=0"}, false},
		{"quality zero with decimals", []string{"text/event-stream; q=0.000"}, false},
		{"malformed quality", []string{"text/event-stream;q=x"}, false},
		{"another type with the prefix", []string{"text/event-streams"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := poppyWantsStream(tt.values); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func writeSample(sink servicehandler.PoppyStreamSink) {
	_ = sink.Working(true)
	_ = sink.Event(&cvpoppy.Event{ID: "evt_1", Type: cvpoppy.EventTypeMessage, CreatedAt: "t1", Message: &cvpoppy.Message{Text: "a\nb <c>"}})
	_ = sink.Comment()
}

const sampleStream = "event: working\ndata: {\"working\":true}\n\n" +
	"id: evt_1\ndata: {\"id\":\"evt_1\",\"type\":\"message\",\"created_at\":\"t1\",\"message\":{\"text\":\"a\\nb \\u003cc\\u003e\"}}\n\n" +
	": keep-alive\n\n"

func Test_PoppyConversation_stream(t *testing.T) {
	list := &cvpoppy.EventList{ConversationID: convID, Events: []*cvpoppy.Event{}, Cursor: "c2", Handoff: "none", Responder: "agent"}
	id := uuid.FromStringOrNil(convID)

	tests := []struct {
		name    string
		query   string
		lastIDs []string

		streamErr    error
		expectCursor string // cursor of the stream
		jsonWait     time.Duration

		expectStatus int
		expectType   string
		expectBody   string
	}{
		{name: "framing and headers", expectStatus: 200, expectType: "text/event-stream", expectBody: sampleStream},
		{name: "cursor", query: "?cursor=c1&wait=10", expectCursor: "c1", expectStatus: 200, expectType: "text/event-stream", expectBody: sampleStream},
		{name: "last event id wins", query: "?cursor=c1", lastIDs: []string{"c9"}, expectCursor: "c9", expectStatus: 200, expectType: "text/event-stream", expectBody: sampleStream},
		{name: "empty last event id", query: "?cursor=c1", lastIDs: []string{""}, expectCursor: "c1", expectStatus: 200, expectType: "text/event-stream", expectBody: sampleStream},
		{name: "last event id of 256 bytes", lastIDs: []string{strings.Repeat("a", 256)}, expectCursor: strings.Repeat("a", 256), expectStatus: 200, expectType: "text/event-stream", expectBody: sampleStream},
		{name: "limit answers JSON with the wait and the cursor", query: "?cursor=c1&wait=10", lastIDs: []string{"c9"}, streamErr: poppy.ErrStreamLimit, expectCursor: "c9", jsonWait: 10 * time.Second, expectStatus: 200, expectType: "application/json"},
		{name: "stopping answers JSON at once", query: "?wait=10", streamErr: poppy.ErrStreamStopping, jsonWait: 0, expectStatus: 200, expectType: "application/json"},
		{name: "unknown conversation", streamErr: cvpoppy.ErrNotFound(), expectStatus: 404, expectType: "application/json", expectBody: "conversation_not_found"},
		{name: "invalid cursor", streamErr: cvpoppy.ErrInvalidCursor(), expectStatus: 400, expectType: "application/json", expectBody: "invalid_cursor"},
		{name: "service failure", streamErr: errors.New("broken"), expectStatus: 500, expectType: "application/json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)
			mockSvc.EXPECT().PoppyConversationEventStream(gomock.Any(), convAccess, id, tt.expectCursor, gomock.Any()).
				DoAndReturn(func(_ context.Context, _ *poppy.Access, _ uuid.UUID, _ string, sink servicehandler.PoppyStreamSink) error {
					if tt.streamErr == nil {
						writeSample(sink)
					}
					return tt.streamErr
				})
			if errors.Is(tt.streamErr, poppy.ErrStreamLimit) || errors.Is(tt.streamErr, poppy.ErrStreamStopping) {
				mockSvc.EXPECT().PoppyConversationEventList(gomock.Any(), convAccess, id, tt.expectCursor, tt.jsonWait).Return(list, nil)
			}

			req := httptest.NewRequest("GET", eventsPath+tt.query, nil)
			req.Header.Set("Accept", "text/event-stream")
			for _, v := range tt.lastIDs {
				req.Header.Add("Last-Event-ID", v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tt.expectStatus {
				t.Fatalf("Wrong status. expect: %d, got: %d. body: %s", tt.expectStatus, w.Code, w.Body.String())
			}
			if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, tt.expectType) {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectType, ct)
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Wrong match. expect: no-store, got: %s", cc)
			}
			if tt.expectType == "text/event-stream" {
				if w.Body.String() != tt.expectBody {
					t.Errorf("Wrong match. expect: %q, got: %q", tt.expectBody, w.Body.String())
				}
				if v := w.Header().Get("X-Accel-Buffering"); v != "no" {
					t.Errorf("Wrong match. expect: no, got: %s", v)
				}
			} else if !strings.Contains(w.Body.String(), tt.expectBody) {
				t.Errorf("Wrong match. expect: %s in %s", tt.expectBody, w.Body.String())
			}
		})
	}
}

func Test_PoppyConversation_streamRefused(t *testing.T) {
	tests := []struct {
		name    string
		lastIDs []string
		expect  string
	}{
		{"repeated last event id", []string{"a", "b"}, "invalid_cursor"},
		{"oversized last event id", []string{strings.Repeat("a", 257)}, "invalid_cursor"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSvc := servicehandler.NewMockServiceHandler(mc)
			r := convEngine(mockSvc, passThrough)
			mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil)

			req := httptest.NewRequest("GET", eventsPath, nil)
			req.Header.Set("Accept", "text/event-stream")
			for _, v := range tt.lastIDs {
				req.Header.Add("Last-Event-ID", v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest || convJSON(t, w)["error"] != tt.expect {
				t.Errorf("Wrong match. expect: 400 %s, got: %d %s", tt.expect, w.Code, w.Body.String())
			}
		})
	}
}

// A stream that ended before its first block still answers as a stream; an event id with a line break is
// not written.
func Test_PoppyConversation_streamEdges(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	r := convEngine(mockSvc, passThrough)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil).Times(2)
	gomock.InOrder(
		mockSvc.EXPECT().PoppyConversationEventStream(gomock.Any(), convAccess, gomock.Any(), "", gomock.Any()).Return(nil),
		mockSvc.EXPECT().PoppyConversationEventStream(gomock.Any(), convAccess, gomock.Any(), "", gomock.Any()).
			DoAndReturn(func(_ context.Context, _ *poppy.Access, _ uuid.UUID, _ string, sink servicehandler.PoppyStreamSink) error {
				for _, bad := range []string{"a\nb", "a\rb"} {
					if err := sink.Event(&cvpoppy.Event{ID: bad}); err == nil {
						t.Errorf("Wrong match. the id %q was written", bad)
					}
				}
				return nil
			}),
	)

	for range 2 {
		w := convDo(r, "GET", eventsPath, "", streamHeader)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/event-stream" || w.Body.String() != "" {
			t.Errorf("Wrong match. expect: empty stream, got: %d %s %q", w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
	}
}

// flushFailWriter is a response writer whose flush fails.
type flushFailWriter struct{ *httptest.ResponseRecorder }

func (flushFailWriter) FlushError() error { return errors.New("flush failed") }

func Test_poppyStreamWriter_flushError(t *testing.T) {
	c, _ := gin.CreateTestContext(flushFailWriter{httptest.NewRecorder()})
	c.Request = httptest.NewRequest("GET", eventsPath, nil)

	if err := NewPoppyPublicServer(nil).newPoppyStreamWriter(c).Comment(); err == nil {
		t.Errorf("Wrong match. the flush error is lost")
	}
}

// A block whose request ended is reported as failed even when the writer took it.
func Test_poppyStreamWriter_requestEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", eventsPath, nil).WithContext(ctx)

	if err := NewPoppyPublicServer(nil).newPoppyStreamWriter(c).Comment(); !errors.Is(err, context.Canceled) {
		t.Errorf("Wrong match. expect: canceled, got: %v", err)
	}
}

type netConner struct {
	net.Conn
	under net.Conn
}

func (n netConner) NetConn() net.Conn { return n.under }

type closeRecorder struct {
	net.Conn
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}

// A TLS connection is closed below TLS.
func Test_closeStalledConn(t *testing.T) {
	outer, under := &closeRecorder{}, &closeRecorder{}

	closeStalledConn(netConner{Conn: outer, under: under})
	if outer.closed || !under.closed {
		t.Errorf("Wrong match. expect: only the connection below is closed, got: %v, %v", outer.closed, under.closed)
	}

	plain := &closeRecorder{}
	closeStalledConn(plain)
	if !plain.closed {
		t.Errorf("Wrong match. expect: closed")
	}
}

func Test_newPoppyStreamWriter_defaults(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	w := NewPoppyPublicServer(nil).newPoppyStreamWriter(c)
	if w.writeTimeout != 10*time.Second || w.stallTimeout != time.Minute {
		t.Errorf("Wrong match. expect: 10s and 1m, got: %v, %v", w.writeTimeout, w.stallTimeout)
	}
}

// streamServer starts a real TLS server with the server value of the API and the global middlewares.
type streamServer struct {
	ts   *httptest.Server
	mock *servicehandler.MockServiceHandler
	done chan time.Duration // the time each stream handler took
}

func newStreamServer(
	t *testing.T,
	mc *gomock.Controller,
	h2 bool,
	writeTimeout, stallTimeout time.Duration,
	smallBuffers bool,
	serverOptions ...func(*http.Server),
) *streamServer {
	t.Helper()

	mockSvc := servicehandler.NewMockServiceHandler(mc)
	mockSvc.EXPECT().PoppyConversationAccess(gomock.Any(), poppyPublicSlug, gomock.Any()).Return(convAccess, nil).AnyTimes()

	app := gin.New()
	app.Use(logmask.Middlewares(nil, io.Discard, io.Discard)...)
	app.Use(middleware.RequestID())
	app.Use(cors.New(cors.Config{AllowOrigins: []string{"*"}, AllowMethods: []string{"GET"}}))
	public := NewPoppyPublicServer(mockSvc)
	public.streamWriteTimeout = writeTimeout
	public.streamStallTimeout = stallTimeout

	res := &streamServer{mock: mockSvc, done: make(chan time.Duration, 10)}
	timed := func(c *gin.Context) {
		start := time.Now()
		c.Next()
		res.done <- time.Since(start)
	}
	public.RegisterConversationRoutes(app.Group("", timed), middleware.RateLimit("poppy_stream_test", 100, 100))
	app.GET("/large", func(c *gin.Context) {
		c.Data(http.StatusOK, "application/octet-stream", make([]byte, 8<<20))
	})

	ts := httptest.NewUnstartedServer(app)
	ts.EnableHTTP2 = h2
	ts.Config.ConnContext = NewHTTPServer("", app).ConnContext
	for _, option := range serverOptions {
		option(ts.Config)
	}
	if smallBuffers {
		ts.Listener = smallBufferListener{ts.Listener}
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	res.ts = ts

	return res
}

type smallBufferListener struct{ net.Listener }

func (l smallBufferListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(4 << 10)
	}

	return c, err
}

func (s *streamServer) expectStream(fn func(ctx context.Context, sink servicehandler.PoppyStreamSink)) {
	s.mock.EXPECT().PoppyConversationEventStream(gomock.Any(), convAccess, gomock.Any(), "", gomock.Any()).
		DoAndReturn(func(ctx context.Context, _ *poppy.Access, _ uuid.UUID, _ string, sink servicehandler.PoppyStreamSink) error {
			fn(ctx, sink)
			return nil
		})
}

func (s *streamServer) get(t *testing.T, ctx context.Context, client *http.Client, baseURL string) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+eventsPath, nil)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })

	return res
}

func (s *streamServer) waitDone(t *testing.T) time.Duration {
	t.Helper()

	select {
	case d := <-s.done:
		return d
	case <-time.After(10 * time.Second):
		t.Fatalf("Wrong match. the handler did not return")
		return 0
	}
}

func readBlock(t *testing.T, r *bufio.Reader) string {
	t.Helper()

	res := ""
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("Wrong match. the stream ended: %v, read: %q", err, res+line)
		}
		if line == "\n" {
			return res
		}
		res += line
	}
}

var protocols = []struct {
	name  string
	h2    bool
	proto int
}{
	{"HTTP/1.1", false, 1},
	{"HTTP/2", true, 2},
}

// A block arrives while the handler runs, and a stream that is idle longer than the write deadline and than
// the write timeout of the server delivers the next block.
func Test_PoppyStream_server_delivery(t *testing.T) {
	for _, p := range protocols {
		t.Run(p.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// the server write timeout is shorter than the stream
			s := newStreamServer(t, mc, p.h2, 100*time.Millisecond, time.Second, false, func(c *http.Server) {
				c.WriteTimeout = 300 * time.Millisecond
			})
			next := make(chan struct{})
			s.expectStream(func(_ context.Context, sink servicehandler.PoppyStreamSink) {
				_ = sink.Working(true)
				<-next
				time.Sleep(600 * time.Millisecond)
				if err := sink.Working(false); err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			})

			res := s.get(t, context.Background(), s.ts.Client(), s.ts.URL)
			if res.ProtoMajor != p.proto {
				t.Fatalf("Wrong match. expect: HTTP/%d, got: %s", p.proto, res.Proto)
			}
			if res.Header.Get("Content-Encoding") != "" {
				t.Errorf("Wrong match. the stream is encoded")
			}
			r := bufio.NewReader(res.Body)
			if got := readBlock(t, r); got != "event: working\ndata: {\"working\":true}\n" {
				t.Errorf("Wrong match. got: %q", got)
			}
			close(next)
			if got := readBlock(t, r); got != "event: working\ndata: {\"working\":false}\n" {
				t.Errorf("Wrong match. got: %q", got)
			}
			if rest, err := io.ReadAll(r); err != nil || len(rest) != 0 {
				t.Errorf("Wrong match. expect: a normal end, got: %q, %v", rest, err)
			}
		})
	}
}

// writeUntilError writes large events until a write fails.
func writeUntilError(sink servicehandler.PoppyStreamSink) {
	ev := &cvpoppy.Event{ID: "evt_big", Message: &cvpoppy.Message{Text: strings.Repeat("a", 64<<10)}}
	for range 100000 {
		if err := sink.Event(ev); err != nil {
			return
		}
	}
}

// A client that does not read the stream ends the handler by the write deadline.
func Test_PoppyStream_server_streamNotRead(t *testing.T) {
	for _, p := range protocols {
		t.Run(p.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// the stall timer is out of the way: the write deadline alone ends the stream
			s := newStreamServer(t, mc, p.h2, 200*time.Millisecond, time.Hour, false)
			s.expectStream(func(_ context.Context, sink servicehandler.PoppyStreamSink) { writeUntilError(sink) })

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_ = s.get(t, ctx, s.ts.Client(), s.ts.URL)

			if d := s.waitDone(t); d > 8*time.Second {
				t.Errorf("Wrong match. the handler took %v", d)
			}
		})
	}
}

// stallingProxy forwards a connection and stops reading from the server when stall is closed.
func stallingProxy(t *testing.T, target string, stall <-chan struct{}) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var mu sync.Mutex
	conns := []net.Conn{}
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})

	go func() {
		client, errAccept := l.Accept()
		if errAccept != nil {
			return
		}
		server, errDial := net.Dial("tcp", target)
		if errDial != nil {
			return
		}
		if tc, ok := server.(*net.TCPConn); ok {
			_ = tc.SetReadBuffer(4 << 10)
		}
		mu.Lock()
		conns = append(conns, client, server)
		mu.Unlock()

		go func() { _, _ = io.Copy(server, client) }()

		buf := make([]byte, 4<<10)
		for {
			select {
			case <-stall:
				return
			default:
			}
			n, errRead := server.Read(buf)
			if errRead != nil {
				return
			}
			if _, errWrite := client.Write(buf[:n]); errWrite != nil {
				return
			}
		}
	}()

	return "https://" + l.Addr().String()
}

// A client that reads nothing from the connection ends the handler too: in HTTP/2 the write deadline of the
// stream does not free a write that waits for the connection, the stall timer does.
func Test_PoppyStream_server_connectionNotRead(t *testing.T) {
	for _, p := range protocols {
		t.Run(p.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			s := newStreamServer(t, mc, p.h2, 300*time.Millisecond, time.Second, true)
			stall := make(chan struct{})
			s.expectStream(func(_ context.Context, sink servicehandler.PoppyStreamSink) {
				_ = sink.Working(true)
				<-stall
				time.Sleep(100 * time.Millisecond)
				writeUntilError(sink)
			})

			u, _ := url.Parse(s.ts.URL)
			proxy := stallingProxy(t, u.Host, stall)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			res := s.get(t, ctx, s.ts.Client(), proxy)
			if res.ProtoMajor != p.proto {
				t.Fatalf("Wrong match. expect: HTTP/%d, got: %s", p.proto, res.Proto)
			}
			_ = readBlock(t, bufio.NewReader(res.Body))
			close(stall)

			if d := s.waitDone(t); d > 8*time.Second {
				t.Errorf("Wrong match. the handler took %v", d)
			}
		})
	}
}

// The connection is usable after a stream: no deadline and no stall timer is left on it.
func Test_PoppyStream_server_keepAlive(t *testing.T) {
	for _, p := range protocols {
		t.Run(p.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			s := newStreamServer(t, mc, p.h2, 100*time.Millisecond, 200*time.Millisecond, false)
			s.expectStream(func(_ context.Context, sink servicehandler.PoppyStreamSink) { writeSample(sink) })

			res := s.get(t, context.Background(), s.ts.Client(), s.ts.URL)
			if body, err := io.ReadAll(res.Body); err != nil || string(body) != sampleStream {
				t.Fatalf("Wrong match. expect: %q, got: %q, %v", sampleStream, body, err)
			}
			time.Sleep(400 * time.Millisecond)

			reused := false
			ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
				GotConn: func(i httptrace.GotConnInfo) { reused = i.Reused },
			})
			req, _ := http.NewRequestWithContext(ctx, "GET", s.ts.URL+"/large", nil)
			res2, err := s.ts.Client().Do(req)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			defer func() { _ = res2.Body.Close() }()

			// a slow reader of a large answer that is no stream is not cut off
			n := 0
			buf := make([]byte, 1<<20)
			for {
				read, errRead := io.ReadFull(res2.Body, buf)
				n += read
				if errRead != nil {
					break
				}
				time.Sleep(50 * time.Millisecond) // 8 reads take longer than the stall timer
			}
			if !reflect.DeepEqual([]any{reused, n}, []any{true, 8 << 20}) {
				t.Errorf("Wrong match. expect: the same connection and the whole body, got: %v, %d", reused, n)
			}
		})
	}
}
