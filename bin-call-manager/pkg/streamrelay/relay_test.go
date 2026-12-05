package streamrelay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeAsterisk is a test double for the Asterisk chan_websocket media endpoint: the
// server side (asteriskSide) sends MEDIA_START on connect and lets the test read/write
// binary frames and plain text commands as "Asterisk" would. conn is the dialed client
// connection object given to the Relay (DialAsterisk's result) -- a distinct object from
// asteriskSide, because gorilla/websocket allows only one concurrent reader and one
// concurrent writer per connection object, and Relay owns conn's read/write loops.
type fakeAsterisk struct {
	srv          *httptest.Server
	conn         *websocket.Conn // given to the Relay
	asteriskSide *websocket.Conn // used by the test to act as "Asterisk"

	mu       sync.Mutex
	textCmds []string
	binCount int
	events   []string // ordered: "BIN" for a binary frame, "TXT:<text>" for a text command
}

func newFakeAsterisk(t *testing.T) *fakeAsterisk {
	t.Helper()
	fa := &fakeAsterisk{}

	upgrader := websocket.Upgrader{Subprotocols: []string{AsteriskWebsocketSubprotocol}}
	readyCh := make(chan *websocket.Conn, 1)

	fa.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("fake asterisk upgrade failed: %v", err)
			return
		}
		if errWrite := conn.WriteMessage(websocket.TextMessage, []byte("MEDIA_START")); errWrite != nil {
			t.Errorf("fake asterisk could not send MEDIA_START: %v", errWrite)
			return
		}
		readyCh <- conn

		for {
			mt, data, errRead := conn.ReadMessage()
			if errRead != nil {
				return
			}
			switch mt {
			case websocket.TextMessage:
				fa.mu.Lock()
				fa.textCmds = append(fa.textCmds, string(data))
				fa.events = append(fa.events, "TXT:"+string(data))
				fa.mu.Unlock()
			case websocket.BinaryMessage:
				fa.mu.Lock()
				fa.binCount++
				fa.events = append(fa.events, "BIN")
				fa.mu.Unlock()
			}
		}
	}))

	t.Cleanup(fa.srv.Close)

	wsURL := "ws" + strings.TrimPrefix(fa.srv.URL, "http") + "/media"
	conn, err := DialAsterisk(context.Background(), wsURL)
	if err != nil {
		t.Fatalf("DialAsterisk failed: %v", err)
	}
	fa.conn = conn // the relay's connection to "asterisk"

	select {
	case fa.asteriskSide = <-readyCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for fake asterisk upgrade")
	}

	return fa
}

func (fa *fakeAsterisk) sendBinary(t *testing.T, data []byte) {
	t.Helper()
	if err := fa.asteriskSide.WriteMessage(websocket.BinaryMessage, data); err != nil {
		t.Fatalf("fake asterisk could not send binary: %v", err)
	}
}

func (fa *fakeAsterisk) sendText(t *testing.T, text string) {
	t.Helper()
	if err := fa.asteriskSide.WriteMessage(websocket.TextMessage, []byte(text)); err != nil {
		t.Fatalf("fake asterisk could not send text: %v", err)
	}
}

func (fa *fakeAsterisk) textCommands() []string {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	return append([]string{}, fa.textCmds...)
}

func (fa *fakeAsterisk) binaryCount() int {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	return fa.binCount
}

// fakeCustomer is a test double for the customer side of the relay.
type fakeCustomer struct {
	srv       *httptest.Server
	conn      *websocket.Conn // the relay's side (server-accepted connection)
	relaySide *websocket.Conn // this test's side (the dialed client connection)
}

func newFakeCustomer(t *testing.T) *fakeCustomer {
	t.Helper()
	fc := &fakeCustomer{}

	upgrader := websocket.Upgrader{}
	connCh := make(chan *websocket.Conn, 1)

	fc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("fake customer upgrade failed: %v", err)
			return
		}
		connCh <- conn
	}))
	t.Cleanup(fc.srv.Close)

	wsURL := "ws" + strings.TrimPrefix(fc.srv.URL, "http") + "/"
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	clientConn, _, err := dialer.Dial(wsURL, nil) //nolint:bodyclose // gorilla/websocket: the handshake response body does not need to be closed by the caller
	if err != nil {
		t.Fatalf("could not dial fake customer server: %v", err)
	}
	// the relay drives clientConn directly (as if it were the customer connection it dialed);
	// the server-side conn is what this test reads/writes as "the customer".
	select {
	case serverConn := <-connCh:
		fc.conn = serverConn
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for fake customer upgrade")
	}
	fc.relaySide = clientConn
	return fc
}

func readJSONTimeout(t *testing.T, conn *websocket.Conn, timeout time.Duration, v interface{}) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("could not read message: %v", err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("could not unmarshal %s: %v", data, err)
	}
}

func Test_Relay_JSONMode_StartMarkClearStop(t *testing.T) {
	ast := newFakeAsterisk(t)
	cust := newFakeCustomer(t)

	cfg := Config{
		StreamID:        "stream-1",
		ReferenceType:   ReferenceTypeCall,
		ReferenceID:     "call-1",
		MediaMode:       MediaModeJSON,
		DirectionListen: DirectionIn,
		DirectionSpeak:  DirectionOut,
		Custom:          "hello",
	}
	relay := New(ast.conn, cust.conn, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		relay.Run(ctx)
		close(done)
	}()

	// 1. the customer must receive "start" first.
	var start StartMessage
	readJSONTimeout(t, cust.relaySide, 2*time.Second, &start)
	if start.Event != EventStart || start.StreamID != "stream-1" || start.Custom != "hello" {
		t.Fatalf("unexpected start message: %+v", start)
	}
	if start.Format != DefaultFormat {
		t.Fatalf("unexpected format: %+v", start.Format)
	}

	// 2. asterisk audio reaches the customer as a base64 "media" message.
	pcmFromAst := []byte("0123456789abcdefghij")
	ast.sendBinary(t, pcmFromAst)
	var media MediaMessage
	readJSONTimeout(t, cust.relaySide, 2*time.Second, &media)
	decoded, err := base64.StdEncoding.DecodeString(media.Payload)
	if err != nil || string(decoded) != string(pcmFromAst) {
		t.Fatalf("unexpected media payload: %v, err: %v", media.Payload, err)
	}

	// 3. customer "mark" is answered once Asterisk acknowledges it.
	markReq := MarkMessage{Event: EventMark, Name: "tts-done"}
	markReqData, _ := json.Marshal(markReq)
	if err := cust.relaySide.WriteMessage(websocket.TextMessage, markReqData); err != nil {
		t.Fatalf("could not send mark request: %v", err)
	}

	// wait for MARK_MEDIA to reach asterisk, then answer it as asterisk would.
	deadline := time.Now().Add(2 * time.Second)
	var markID string
	for time.Now().Before(deadline) {
		for _, cmd := range ast.textCommands() {
			if strings.HasPrefix(cmd, astCmdMarkMedia+" ") {
				markID = strings.TrimPrefix(cmd, astCmdMarkMedia+" ")
			}
		}
		if markID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if markID == "" {
		t.Fatal("asterisk never received MARK_MEDIA")
	}
	ast.sendText(t, astEvtMarkProcessed+" "+markID)

	var markAnswer MarkMessage
	readJSONTimeout(t, cust.relaySide, 2*time.Second, &markAnswer)
	if markAnswer.Event != EventMark || markAnswer.Name != "tts-done" {
		t.Fatalf("unexpected mark answer: %+v", markAnswer)
	}

	// 4. customer "clear" makes asterisk receive FLUSH_MEDIA.
	clearData, _ := json.Marshal(ClearMessage{Event: EventClear})
	if err := cust.relaySide.WriteMessage(websocket.TextMessage, clearData); err != nil {
		t.Fatalf("could not send clear: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		for _, cmd := range ast.textCommands() {
			if cmd == astCmdFlushMedia {
				found = true
			}
		}
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !found {
		t.Fatal("asterisk never received FLUSH_MEDIA after a customer clear")
	}

	// 5. ending the context sends "stop" and tears everything down.
	cancel()
	var stop StopMessage
	readJSONTimeout(t, cust.relaySide, 2*time.Second, &stop)
	if stop.Event != EventStop {
		t.Fatalf("unexpected stop message: %+v", stop)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("relay.Run did not return after Close")
	}
}

func Test_Relay_BinaryMode_AudioPassthrough(t *testing.T) {
	ast := newFakeAsterisk(t)
	cust := newFakeCustomer(t)

	cfg := Config{
		StreamID:        "stream-2",
		ReferenceType:   ReferenceTypeCall,
		ReferenceID:     "call-2",
		MediaMode:       MediaModeBinary,
		DirectionListen: DirectionIn,
		DirectionSpeak:  DirectionOut,
	}
	relay := New(ast.conn, cust.conn, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		relay.Run(ctx)
		close(done)
	}()

	var start StartMessage
	readJSONTimeout(t, cust.relaySide, 2*time.Second, &start)
	if start.MediaMode != MediaModeBinary {
		t.Fatalf("unexpected media mode in start: %s", start.MediaMode)
	}

	pcmFromAst := []byte("binary-mode-audio-01")
	ast.sendBinary(t, pcmFromAst)

	_ = cust.relaySide.SetReadDeadline(time.Now().Add(2 * time.Second))
	mt, data, err := cust.relaySide.ReadMessage()
	if err != nil {
		t.Fatalf("could not read binary audio: %v", err)
	}
	if mt != websocket.BinaryMessage || string(data) != string(pcmFromAst) {
		t.Fatalf("unexpected binary message: type=%d data=%v", mt, data)
	}

	// a whole FrameBytes-sized message from the customer reaches asterisk as one binary frame.
	outbound := make([]byte, FrameBytes)
	for i := range outbound {
		outbound[i] = byte(i % 256)
	}
	if err := cust.relaySide.WriteMessage(websocket.BinaryMessage, outbound); err != nil {
		t.Fatalf("could not write outbound audio: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ast.binaryCount() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ast.binaryCount() == 0 {
		t.Fatal("asterisk never received the paced binary frame")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("relay.Run did not return after Close")
	}
}

func Test_Relay_ListenNone_NoAudioToCustomer(t *testing.T) {
	ast := newFakeAsterisk(t)
	cust := newFakeCustomer(t)

	cfg := Config{
		StreamID:        "stream-3",
		ReferenceType:   ReferenceTypeCall,
		ReferenceID:     "call-3",
		MediaMode:       MediaModeJSON,
		DirectionListen: DirectionNone,
		DirectionSpeak:  DirectionOut,
	}
	relay := New(ast.conn, cust.conn, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		relay.Run(ctx)
		close(done)
	}()

	var start StartMessage
	readJSONTimeout(t, cust.relaySide, 2*time.Second, &start)

	ast.sendBinary(t, []byte("should-not-reach-customer"))

	// nothing else should arrive before the deadline.
	_ = cust.relaySide.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	_, _, err := cust.relaySide.ReadMessage()
	if err == nil {
		t.Fatal("expected a read timeout, but a message arrived")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("relay.Run did not return after Close")
	}
}

func (fa *fakeAsterisk) eventLog() []string {
	fa.mu.Lock()
	defer fa.mu.Unlock()
	return append([]string{}, fa.events...)
}
