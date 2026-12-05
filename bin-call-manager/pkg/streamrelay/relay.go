package streamrelay

import (
	"context"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

const (
	// astWriteDeadline bounds every single write to the Asterisk socket.
	astWriteDeadline = 2 * time.Second
	// custWriteDeadline bounds every single write to the customer socket.
	custWriteDeadline = 5 * time.Second
	// pingInterval is how often both sockets are pinged.
	pingInterval = 20 * time.Second
	// pingWriteDeadline bounds a single ping write.
	pingWriteDeadline = 2 * time.Second
	// readDeadline is renewed by any frame or pong on both sockets.
	readDeadline = 60 * time.Second
	// customerMessageMaxBytes bounds a single customer message (gorilla's ErrReadLimit).
	customerMessageMaxBytes = 64 * 1024
	// playbackQueueMaxBytes bounds queued-but-not-yet-played audio (about 30s of slin 8kHz).
	playbackQueueMaxBytes = 480 * 1024
	// playbackLeadDuration is how far ahead of real time the writer paces frames.
	playbackLeadDuration = 100 * time.Millisecond
	// markUnansweredMax bounds the number of outstanding marks tracked at once.
	markUnansweredMax = 64
)

// asterisk plain-text control commands/events (chan_websocket default control format).
const (
	astCmdFlushMedia = "FLUSH_MEDIA"
	astCmdMarkMedia  = "MARK_MEDIA"

	astEvtMarkProcessed = "MEDIA_MARK_PROCESSED"
	astEvtError         = "ERROR"
)

// stopWriteDeadline bounds the final "stop" write to the customer (and the close frame).
const stopWriteDeadline = 2 * time.Second

// Config carries everything the Relay needs for one stream. ReferenceID and Custom are
// echoed in the "start" message. Run returns after both sockets are closed and every
// goroutine of the stream has exited, so the caller runs its own cleanup after Run.
type Config struct {
	StreamID        string
	ReferenceType   ReferenceType
	ReferenceID     string
	MediaMode       MediaMode
	DirectionListen Direction
	DirectionSpeak  Direction
	Custom          string
}

// queueItem is one entry of the playback queue: a whole frame of FrameBytes, or a mark
// (markID set) that is written to Asterisk only after every frame queued before it.
type queueItem struct {
	frame  []byte
	markID string
}

// Relay moves audio and control messages between one Asterisk chan_websocket connection
// and one customer websocket connection, implementing the protocol in message.go.
// Lock order: astMu then markMu, or custMu then markMu. astMu and custMu are never held
// together, so there is no cycle between them.
type Relay struct {
	cfg Config
	log *logrus.Entry

	ast  *websocket.Conn
	cust *websocket.Conn

	astMu  sync.Mutex // guards the playback queue, the carry buffer, the play clock and writes to ast
	custMu sync.Mutex // guards writes to cust
	markMu sync.Mutex // guards the mark id<->name map

	queue      []queueItem // whole frames and marks, oldest first
	wake       chan struct{}
	queueBytes int
	carry      []byte // partial frame waiting for more audio or a mark
	clock      time.Time
	clockSet   bool

	markSeq   int
	markOrder []string          // ids in the order they were queued, oldest first
	markName  map[string]string // id -> customer-given name

	closeOnce sync.Once
	closed    chan struct{}
	errCount  int

	wg sync.WaitGroup
}

// New creates a Relay over an already-connected Asterisk channel and customer connection.
// Both connections must already be past their handshake (DialAsterisk/DialCustomer).
func New(ast, cust *websocket.Conn, cfg Config) *Relay {
	return &Relay{
		cfg:      cfg,
		log:      logrus.WithFields(logrus.Fields{"func": "streamrelay", "stream_id": cfg.StreamID}),
		ast:      ast,
		cust:     cust,
		markName: make(map[string]string),
		closed:   make(chan struct{}),
		wake:     make(chan struct{}, 1),
	}
}

// Run sends the "start" message, then runs the relay until either side closes, an error
// occurs, or ctx is done. It blocks until every goroutine of the stream has exited and
// both sockets are closed, then returns. It is safe to call Run exactly once.
func (r *Relay) Run(ctx context.Context) {
	defer r.shutdown(StopReasonEnded, false)

	start := StartMessage{
		Event:         EventStart,
		StreamID:      r.cfg.StreamID,
		ReferenceType: r.cfg.ReferenceType,
		ReferenceID:   r.cfg.ReferenceID,
		MediaMode:     r.cfg.MediaMode,
		Format:        DefaultFormat,
		Direction:     DirectionPair{Listen: r.cfg.DirectionListen, Speak: r.cfg.DirectionSpeak},
		Custom:        r.cfg.Custom,
	}
	if err := r.writeCustomerJSON(start); err != nil {
		r.log.Errorf("Could not send the start message. err: %v", err)
		return
	}

	r.wg.Add(4)
	go r.runAsteriskReader()
	go r.runCustomerReader()
	go r.runWriter()
	go func() {
		defer r.wg.Done()
		select {
		case <-ctx.Done():
			r.shutdown(StopReasonEnded, true)
		case <-r.closed:
		}
	}()

	r.wg.Wait()
}

// Close ends the stream from the caller's side (e.g. external_media_stop, call hangup).
func (r *Relay) Close() {
	r.shutdown(StopReasonEnded, true)
}

// shutdown ends the stream once; the first caller wins. When sendStop is true the customer
// is told why (a "stop" message and a close frame, each with a short deadline); it is false
// when the customer closed first or a write to the customer already failed.
func (r *Relay) shutdown(reason StopReason, sendStop bool) {
	r.closeOnce.Do(func() {
		close(r.closed)
		_ = r.ast.Close()
		if sendStop {
			_ = r.writeCustomerRaw(websocket.TextMessage, mustMarshal(StopMessage{Event: EventStop, Reason: reason}), stopWriteDeadline)
			_ = r.cust.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(stopWriteDeadline))
		}
		_ = r.cust.Close()
	})
}

// signalWriter wakes the writer after something was queued.
func (r *Relay) signalWriter() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// -- Asterisk -> customer (no buffering; backpressure is the customer's write deadline) --

func (r *Relay) runAsteriskReader() {
	defer r.wg.Done()
	defer r.shutdown(StopReasonEnded, true)

	_ = r.ast.SetReadDeadline(time.Now().Add(readDeadline))
	r.ast.SetPongHandler(func(string) error {
		return r.ast.SetReadDeadline(time.Now().Add(readDeadline))
	})

	r.wg.Add(1)
	go r.runPingLoop(r.ast, &r.astMu)

	for {
		select {
		case <-r.closed:
			return
		default:
		}

		mt, data, err := r.ast.ReadMessage()
		if err != nil {
			return
		}
		_ = r.ast.SetReadDeadline(time.Now().Add(readDeadline))

		switch mt {
		case websocket.BinaryMessage:
			if r.cfg.DirectionListen == DirectionNone {
				continue
			}
			if err := r.sendAudioToCustomer(data); err != nil {
				r.log.Debugf("Could not write audio to the customer. err: %v", err)
				r.shutdown(StopReasonError, false)
				return
			}

		case websocket.TextMessage:
			r.handleAsteriskEvent(string(data))

		default:
			// ignore
		}
	}
}

func (r *Relay) sendAudioToCustomer(pcm []byte) error {
	switch r.cfg.MediaMode {
	case MediaModeBinary:
		return r.writeCustomerRaw(websocket.BinaryMessage, pcm, custWriteDeadline)
	default:
		msg := MediaMessage{Event: EventMedia, Payload: base64.StdEncoding.EncodeToString(pcm)}
		return r.writeCustomerJSON(msg)
	}
}

func (r *Relay) handleAsteriskEvent(text string) {
	switch {
	case text == astEvtError || hasPrefix(text, astEvtError+" "):
		r.errCount++
		r.log.Debugf("Asterisk reported an error event. event: %s, total_errors: %d", text, r.errCount)

	case hasPrefix(text, astEvtMarkProcessed+" "):
		id := text[len(astEvtMarkProcessed)+1:]
		r.answerMark(id)

	default:
		// MEDIA_XOFF, MEDIA_XON and the rest are ignored (section 3.7: Asterisk's own
		// flow control is not used; this relay's queue is the real playback buffer).
	}
}

func hasPrefix(s, p string) bool {
	return len(s) >= len(p) && s[:len(p)] == p
}

// -- customer -> Asterisk (one ordered path under astMu) --

func (r *Relay) runCustomerReader() {
	defer r.wg.Done()
	defer r.shutdown(StopReasonEnded, false) // the customer closed (or failed) first: nothing is sent

	r.cust.SetReadLimit(customerMessageMaxBytes)
	_ = r.cust.SetReadDeadline(time.Now().Add(readDeadline))
	r.cust.SetPongHandler(func(string) error {
		return r.cust.SetReadDeadline(time.Now().Add(readDeadline))
	})

	r.wg.Add(1)
	go r.runPingLoop(r.cust, &r.custMu)

	for {
		select {
		case <-r.closed:
			return
		default:
		}

		mt, data, err := r.cust.ReadMessage()
		if err != nil {
			return
		}
		_ = r.cust.SetReadDeadline(time.Now().Add(readDeadline))

		switch mt {
		case websocket.BinaryMessage:
			if r.cfg.MediaMode != MediaModeBinary {
				continue // binary frames from the customer are ignored outside binary mode
			}
			r.handleCustomerAudio(data)

		case websocket.TextMessage:
			r.handleCustomerText(data)

		default:
			// ignore
		}
	}
}

func (r *Relay) handleCustomerText(data []byte) {
	event, err := ParseCustomerEvent(data)
	if err != nil {
		r.log.Debugf("Ignoring an invalid customer message. err: %v", err)
		return
	}

	switch event {
	case EventMedia:
		if r.cfg.MediaMode != MediaModeJSON {
			return // text "media" is ignored outside json mode
		}
		var m MediaMessage
		if errUnmarshal := unmarshal(data, &m); errUnmarshal != nil {
			r.log.Debugf("Ignoring an invalid media message. err: %v", errUnmarshal)
			return
		}
		pcm, errDecode := base64.StdEncoding.DecodeString(m.Payload)
		if errDecode != nil {
			r.log.Debugf("Ignoring a media message with invalid base64. err: %v", errDecode)
			return
		}
		r.handleCustomerAudio(pcm)

	case EventClear:
		r.handleClear()

	case EventMark:
		var m MarkMessage
		if errUnmarshal := unmarshal(data, &m); errUnmarshal != nil || !isValidMarkName(m.Name) {
			r.log.Debugf("Ignoring an invalid mark message.")
			return
		}
		r.handleMarkRequest(m.Name)

	default:
		r.log.Debugf("Ignoring an unknown customer event: %s", event)
	}
}

func (r *Relay) handleCustomerAudio(pcm []byte) {
	if r.cfg.DirectionSpeak == DirectionNone {
		return // speak=none ignores customer audio
	}
	if len(pcm) == 0 {
		return
	}

	r.astMu.Lock()
	overflow := r.queueBytes+len(r.carry)+len(pcm) > playbackQueueMaxBytes
	if !overflow {
		r.carry = append(r.carry, pcm...)
		for len(r.carry) >= FrameBytes {
			frame := make([]byte, FrameBytes)
			copy(frame, r.carry[:FrameBytes])
			r.carry = r.carry[FrameBytes:]
			r.queue = append(r.queue, queueItem{frame: frame})
			r.queueBytes += FrameBytes
		}
	}
	r.astMu.Unlock()

	if overflow {
		r.shutdown(StopReasonError, true)
		return
	}
	r.signalWriter()
}

// handleClear discards the queue and the carry, resets the play clock, flushes Asterisk's
// own buffer, and then (after releasing astMu) answers every outstanding mark in order.
func (r *Relay) handleClear() {
	if r.cfg.DirectionSpeak == DirectionNone {
		return // speak=none: nothing queued, nothing to flush
	}

	r.astMu.Lock()
	r.queue = nil
	r.queueBytes = 0
	r.carry = nil
	r.clockSet = false
	err := r.writeAsteriskText(astCmdFlushMedia)
	r.astMu.Unlock()

	if err != nil {
		r.log.Debugf("Could not send FLUSH_MEDIA. err: %v", err)
	}

	r.answerAllOutstandingMarks()
}

func (r *Relay) handleMarkRequest(name string) {
	r.markMu.Lock()
	if len(r.markOrder) >= markUnansweredMax {
		r.markMu.Unlock()
		r.log.Debugf("Ignoring a mark request: too many outstanding marks. name: %s", name)
		return
	}
	r.markSeq++
	id := fmt.Sprintf("m%d", r.markSeq)
	r.markOrder = append(r.markOrder, id)
	r.markName[id] = name
	r.markMu.Unlock()

	if r.cfg.DirectionSpeak == DirectionNone {
		// nothing is ever queued to Asterisk, so answer at once.
		r.answerMark(id)
		return
	}

	r.astMu.Lock()
	// pad the carry to a whole frame so the tail of an utterance plays before the mark.
	overflow := false
	if len(r.carry) > 0 && len(r.carry) < FrameBytes {
		if r.queueBytes+FrameBytes > playbackQueueMaxBytes {
			overflow = true
		} else {
			frame := make([]byte, FrameBytes) // zero bytes are silence
			copy(frame, r.carry)
			r.carry = nil
			r.queue = append(r.queue, queueItem{frame: frame})
			r.queueBytes += FrameBytes
		}
	}
	if !overflow {
		// the mark is queued behind every frame sent before it and is written to Asterisk
		// by the writer in that order.
		r.queue = append(r.queue, queueItem{markID: id})
	}
	r.astMu.Unlock()

	if overflow {
		r.shutdown(StopReasonError, true)
		return
	}
	r.signalWriter()
}

// answerMark answers one mark by its Asterisk-facing id, if it is still outstanding.
// An id not found in the list (for instance a late answer after a clear) is ignored.
func (r *Relay) answerMark(id string) {
	r.custMu.Lock()
	defer r.custMu.Unlock()

	r.markMu.Lock()
	name, ok := r.markName[id]
	if ok {
		delete(r.markName, id)
		for i, existing := range r.markOrder {
			if existing == id {
				r.markOrder = append(r.markOrder[:i], r.markOrder[i+1:]...)
				break
			}
		}
	}
	r.markMu.Unlock()

	if !ok {
		return
	}

	_ = r.writeCustomerRawLocked(websocket.TextMessage, mustMarshal(MarkMessage{Event: EventMark, Name: name}), custWriteDeadline)
}

// answerAllOutstandingMarks answers, in order, every mark that was queued or sent and
// not yet answered. Asterisk drops its own pending MARK_MEDIA option frames on flush,
// so those answers will never arrive on their own.
func (r *Relay) answerAllOutstandingMarks() {
	r.custMu.Lock()
	defer r.custMu.Unlock()

	r.markMu.Lock()
	ids := r.markOrder
	r.markOrder = nil
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, r.markName[id])
		delete(r.markName, id)
	}
	r.markMu.Unlock()

	for _, name := range names {
		_ = r.writeCustomerRawLocked(websocket.TextMessage, mustMarshal(MarkMessage{Event: EventMark, Name: name}), custWriteDeadline)
	}
}

// -- pacing writer: customer audio -> Asterisk, in real time with a short lead --

func (r *Relay) runWriter() {
	defer r.wg.Done()
	defer r.shutdown(StopReasonEnded, true)

	for {
		r.astMu.Lock()
		if len(r.queue) == 0 {
			r.astMu.Unlock()
			select {
			case <-r.closed:
				return
			case <-r.wake:
			}
			continue
		}

		head := r.queue[0]
		if head.markID != "" {
			r.queue = r.queue[1:]
			err := r.writeAsteriskText(fmt.Sprintf("%s %s", astCmdMarkMedia, head.markID))
			r.astMu.Unlock()
			if err != nil {
				r.log.Debugf("Could not send MARK_MEDIA. err: %v", err)
				r.answerMark(head.markID) // Asterisk will never answer it; answer locally.
				r.shutdown(StopReasonError, true)
				return
			}
			continue
		}

		now := time.Now()
		if r.clockSet && r.clock.Sub(now) > playbackLeadDuration {
			// ahead of real time: sleep outside the lock. The head is not taken out before
			// the sleep, so a clear that runs meanwhile leaves nothing to write.
			wait := r.clock.Sub(now) - playbackLeadDuration
			r.astMu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-r.closed:
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}

		if !r.clockSet || r.clock.Before(now) {
			r.clock = now // new utterance, pause or underrun: restart at now
			r.clockSet = true
		}
		r.queue = r.queue[1:]
		r.queueBytes -= FrameBytes
		err := r.writeAsteriskBinary(head.frame)
		r.clock = r.clock.Add(FrameDuration)
		r.astMu.Unlock()

		if err != nil {
			r.log.Debugf("Could not write audio to asterisk. err: %v", err)
			r.shutdown(StopReasonError, true)
			return
		}
	}
}

// runPingLoop sends a ping on conn every pingInterval until the stream closes.
// It takes mu (the connection's own write-guarding mutex) so a ping never interleaves
// with a data write to the same socket.
func (r *Relay) runPingLoop(conn *websocket.Conn, mu *sync.Mutex) {
	defer r.wg.Done()

	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.closed:
			return
		case <-ticker.C:
		}

		mu.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(pingWriteDeadline))
		err := conn.WriteMessage(websocket.PingMessage, nil)
		mu.Unlock()

		if err != nil {
			return
		}
	}
}

// -- raw socket writes (deadline-bounded, caller already holds the right lock if needed) --

// writeAsteriskBinary and writeAsteriskText must be called with astMu held.
func (r *Relay) writeAsteriskBinary(frame []byte) error {
	_ = r.ast.SetWriteDeadline(time.Now().Add(astWriteDeadline))
	return r.ast.WriteMessage(websocket.BinaryMessage, frame)
}

func (r *Relay) writeAsteriskText(text string) error {
	_ = r.ast.SetWriteDeadline(time.Now().Add(astWriteDeadline))
	return r.ast.WriteMessage(websocket.TextMessage, []byte(text))
}

func (r *Relay) writeCustomerJSON(v interface{}) error {
	r.custMu.Lock()
	defer r.custMu.Unlock()
	return r.writeCustomerRawLocked(websocket.TextMessage, mustMarshal(v), custWriteDeadline)
}

func (r *Relay) writeCustomerRaw(mt int, data []byte, deadline time.Duration) error {
	r.custMu.Lock()
	defer r.custMu.Unlock()
	return r.writeCustomerRawLocked(mt, data, deadline)
}

// writeCustomerRawLocked must be called with custMu held.
func (r *Relay) writeCustomerRawLocked(mt int, data []byte, deadline time.Duration) error {
	_ = r.cust.SetWriteDeadline(time.Now().Add(deadline))
	return r.cust.WriteMessage(mt, data)
}
