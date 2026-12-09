package streaminghandler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-tts-manager/models/message"
	"monorepo/bin-tts-manager/models/streaming"
)

// The local TTS provider (Piper) runs in a sidecar container (bin-tts-manager/scripts/localtts):
//
//	POST /v1/synthesize {"text":..., "language":..., "voice":...}
//	  -> 200 raw PCM16 little endian mono 16 kHz; 400 (unknown voice, language not served, empty
//	     text); 503 (busy)
//
// The sidecar resamples from 22.05 kHz to 16 kHz, so the audio goes out as slin16 frames, like the
// ElevenLabs audio.
const (
	defaultPiperAudioChBuffer = 64

	// piperSynthesizeTimeout bounds one synthesis request.
	piperSynthesizeTimeout = 10 * time.Second

	// piperMaxAudioBytes bounds the audio of one request (about 17 minutes at 16 kHz).
	piperMaxAudioBytes = 32 << 20
)

// PiperConfig holds the state of one local TTS streaming session.
type PiperConfig struct {
	Streaming *streaming.Streaming

	Ctx    context.Context
	Cancel context.CancelFunc

	ConnAst     *websocket.Conn
	ConnAstDone chan struct{} // closed when Asterisk WebSocket disconnects

	Message *message.Message

	// audioCh receives PCM audio chunks from SayAdd calls
	audioCh chan []byte

	// mu serializes sending on audioCh with closing it. closed is guarded by mu. Callers cancel
	// Ctx before taking mu so a sender blocked on a full channel is always released.
	mu     sync.Mutex
	closed bool

	// muMsg guards Message.TotalMessage, Message.TotalCount and Message.Finish.
	muMsg sync.Mutex
}

type piperHandler struct {
	reqHandler    requesthandler.RequestHandler
	notifyHandler notifyhandler.NotifyHandler

	endpoint string
	client   *http.Client
}

// NewPiperHandler returns the streamer of the local TTS sidecar at the endpoint.
// piperChunkSize is a multiple of the 640 byte frame, so that only the last frame of the audio can be short.
const piperChunkSize = frameSizeSlin16 * 6

func NewPiperHandler(reqHandler requesthandler.RequestHandler, notifyHandler notifyhandler.NotifyHandler, endpoint string) streamer {
	return &piperHandler{
		reqHandler:    reqHandler,
		notifyHandler: notifyHandler,
		endpoint:      endpoint,
		client:        &http.Client{Timeout: piperSynthesizeTimeout},
	}
}

// localTTSBaseURL returns the endpoint as an http(s) URL without a trailing slash.
func localTTSBaseURL(endpoint string) string {
	e := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if strings.HasPrefix(e, "http://") || strings.HasPrefix(e, "https://") {
		return e
	}

	return "http://" + e
}

func (h *piperHandler) Init(ctx context.Context, st *streaming.Streaming) (any, error) {
	if h.endpoint == "" {
		return nil, fmt.Errorf("the local TTS endpoint is not configured")
	}

	cfCtx, cancel := context.WithCancel(context.Background())
	res := &PiperConfig{
		Streaming:   st,
		Ctx:         cfCtx,
		Cancel:      cancel,
		ConnAst:     st.ConnAst,
		ConnAstDone: st.ConnAstDone,
		Message: &message.Message{
			Identity: commonidentity.Identity{
				ID:         st.MessageID,
				CustomerID: st.CustomerID,
			},
			StreamingID: st.ID,
		},
		audioCh: make(chan []byte, defaultPiperAudioChBuffer),
	}

	h.notifyHandler.PublishEvent(cfCtx, message.EventTypeInitiated, res.Message) //nolint:contextcheck // the session context outlives the request by design and is cancelled on session teardown

	return res, nil
}

func (h *piperHandler) Run(vendorConfig any) error {
	cf, ok := vendorConfig.(*PiperConfig)
	if !ok || cf == nil {
		return fmt.Errorf("vendorConfig is not a *PiperConfig or is nil")
	}

	log := logrus.WithFields(logrus.Fields{
		"func":         "piperHandler.Run",
		"streaming_id": cf.Streaming.ID,
	})

	go h.runProcess(cf)

	select {
	case <-cf.Ctx.Done():
	case <-cf.ConnAstDone:
		log.Infof("Asterisk WebSocket disconnected, tearing down the local TTS session")
	}
	cf.Cancel()

	return nil
}

func (h *piperHandler) runProcess(cf *PiperConfig) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "piperHandler.runProcess",
		"streaming_id": cf.Streaming.ID,
	})

	h.notifyHandler.PublishEvent(cf.Ctx, message.EventTypePlayStarted, cf.messageSnapshot())

	defer func() {
		cf.Cancel()
		h.notifyHandler.PublishEvent(cf.Ctx, message.EventTypePlayFinished, cf.messageSnapshot())
	}()

	for {
		select {
		case <-cf.Ctx.Done():
			return

		case audioData, ok := <-cf.audioCh:
			if !ok {
				return
			}

			if len(audioData) == 0 {
				continue
			}

			if errWrite := websocketWrite(cf.Ctx, cf.ConnAst, audioData, frameSizeSlin16); errWrite != nil {
				log.Errorf("Could not write audio to asterisk: %v", errWrite)
				return
			}
		}
	}
}

// synthesize asks the sidecar for the audio of the text. Neither the text nor the body of an
// error answer is logged or put in the error.
func (h *piperHandler) synthesize(ctx context.Context, st *streaming.Streaming, text string) ([]byte, error) {
	body, err := json.Marshal(map[string]string{
		"text":     text,
		"language": st.Language,
		"voice":    st.VoiceID,
	})
	if err != nil {
		return nil, &piperRequestError{err: errors.Wrapf(err, "could not marshal the synthesize request")}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, localTTSBaseURL(h.endpoint)+"/v1/synthesize", bytes.NewReader(body))
	if err != nil {
		return nil, &piperRequestError{err: errors.Wrapf(err, "could not create the synthesize request")}
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := h.client.Do(req)
	if err != nil {
		return nil, errors.Wrapf(err, "could not call the local TTS")
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil, &piperStatusError{status: res.StatusCode}
	}

	audio, err := io.ReadAll(io.LimitReader(res.Body, piperMaxAudioBytes+1))
	if err != nil {
		return nil, errors.Wrapf(err, "could not read the local TTS audio")
	}
	if len(audio) > piperMaxAudioBytes {
		return nil, errPiperAudioTooLong
	}

	return audio, nil
}

func (h *piperHandler) SayAdd(vendorConfig any, text string) error {
	cf, ok := vendorConfig.(*PiperConfig)
	if !ok || cf == nil {
		return fmt.Errorf("vendorConfig is not a *PiperConfig or is nil")
	}

	audio, err := h.synthesize(cf.Ctx, cf.Streaming, text)
	if err != nil {
		if !ctxDone(cf.Ctx) {
			reportSayFailure(cf.Streaming, streaming.VendorNamePiper, classifyPiperError(err))
		}

		return errors.Wrapf(err, "failed to synthesize speech via the local TTS")
	}

	// whole 16 bit samples only; the frames of 20 ms are cut by websocketWrite
	if len(audio)%2 == 1 {
		audio = audio[:len(audio)-1]
	}

	for offset := 0; offset < len(audio); offset += piperChunkSize {
		end := min(offset+piperChunkSize, len(audio))
		chunk := make([]byte, end-offset)
		copy(chunk, audio[offset:end])

		if errSend := cf.send(chunk); errSend != nil {
			return errSend
		}
	}

	cf.muMsg.Lock()
	cf.Message.TotalMessage += text
	cf.Message.TotalCount++
	cf.muMsg.Unlock()

	return nil
}

// send queues one audio chunk. The closed flag and the context are checked under mu, so the
// channel is never written to after it was closed.
func (cf *PiperConfig) send(chunk []byte) error {
	cf.mu.Lock()
	defer cf.mu.Unlock()

	if errCtx := cf.Ctx.Err(); errCtx != nil {
		return errCtx
	}
	if cf.closed {
		return fmt.Errorf("the streaming session is already finished")
	}

	select {
	case cf.audioCh <- chunk:
		return nil
	case <-cf.Ctx.Done():
		return cf.Ctx.Err()
	}
}

// messageSnapshot returns a copy of the message that is safe to publish while other calls keep
// updating the session message.
func (cf *PiperConfig) messageSnapshot() *message.Message {
	cf.muMsg.Lock()
	defer cf.muMsg.Unlock()

	snapshot := *cf.Message
	return &snapshot
}

func (h *piperHandler) SayFlush(vendorConfig any) error {
	cf, ok := vendorConfig.(*PiperConfig)
	if !ok || cf == nil {
		return fmt.Errorf("vendorConfig is not a *PiperConfig or is nil")
	}

	// Drain any pending audio from the channel. mu is not taken: a sender may hold it while
	// waiting for room in the channel.
	for {
		select {
		case _, ok := <-cf.audioCh:
			if !ok {
				return nil
			}
		case <-cf.Ctx.Done():
			return nil
		default:
			return nil
		}
	}
}

func (h *piperHandler) SayStop(vendorConfig any) error {
	cf, ok := vendorConfig.(*PiperConfig)
	if !ok || cf == nil {
		return fmt.Errorf("vendorConfig is not a *PiperConfig or is nil")
	}

	cf.Cancel()
	return nil
}

func (h *piperHandler) SayFinish(vendorConfig any) error {
	cf, ok := vendorConfig.(*PiperConfig)
	if !ok || cf == nil {
		return fmt.Errorf("vendorConfig is not a *PiperConfig or is nil")
	}

	cf.muMsg.Lock()
	cf.Message.Finish = true
	cf.muMsg.Unlock()

	// The queued audio is played out: the channel is closed and runProcess ends (and cancels the
	// session) when it has written the last chunk. A sender blocked on a full channel holds mu and
	// is released by runProcess, or by the context when runProcess has ended.
	cf.mu.Lock()
	defer cf.mu.Unlock()

	if !cf.closed {
		cf.closed = true
		close(cf.audioCh)
	}

	return nil
}
