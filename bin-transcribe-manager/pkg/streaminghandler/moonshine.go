package streaminghandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/pkg/envsecret"

	"monorepo/bin-transcribe-manager/internal/configkeys"
)

// The local STT provider (Moonshine) runs in a sidecar container. The wire contract with the
// sidecar (bin-transcribe-manager/scripts/localstt):
//
//	GET  /healthz                         -> {"status":"ok","languages":["en","es"],"free_slots":N}
//	WS   /v1/stream?language=<en|es>      -> refused with HTTP 400 (language not served) or 503 (no free slot)
//	     server -> {"type":"ready"} once the stream is started
//	     client -> binary frames (slin 8 kHz mono 16 bit), then {"type":"end"} when the media ended
//	     server -> {"type":"interim"|"final","text":"..."}; every interim is followed by a text final
//	     server -> {"type":"progress","text":""}: about once per second of audio that the model has processed, whether or
//	               not there is any text. It tells that the sidecar is alive while the audio is not a speech.
const (
	moonshineDialTimeout  = 3 * time.Second
	moonshineWriteTimeout = 5 * time.Second

	localSTTHealthTimeout = time.Second
)

// timeouts of the stream; variables so that the tests can shorten them.
var (
	// moonshineReadyTimeout is how long the ready message is awaited after the upgrade.
	moonshineReadyTimeout = 3 * time.Second

	// moonshineEndFlushTimeout is how long the final results are awaited after the media ended.
	moonshineEndFlushTimeout = 2 * time.Second
)

// localSTTLanguages are the base languages that the local provider serves. The sidecar decides
// which of them it has loaded (LOCAL_STT_LANGUAGES); a language outside this list is never sent.
var localSTTLanguages = map[string]bool{"en": true, "es": true}

// localSTTEndpointFromEnv returns the local STT endpoint of the environment, or "" when there is none.
func localSTTEndpointFromEnv() string {
	v, _ := envsecret.Lookup(configkeys.EnvLocalSTTEndpoint)
	return v
}

// baseLanguage returns the lower case language part of a BCP47 or POSIX style tag ("en-US" gives "en").
func baseLanguage(language string) string {
	l := strings.ToLower(strings.TrimSpace(language))
	if i := strings.IndexAny(l, "-_"); i >= 0 {
		l = l[:i]
	}

	return l
}

// localSTTBaseURL returns the endpoint as an http(s) URL without a trailing slash. An endpoint
// without a scheme is taken as http.
func localSTTBaseURL(endpoint string) string {
	e := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	switch {
	case strings.HasPrefix(e, "ws://"):
		return "http://" + strings.TrimPrefix(e, "ws://")
	case strings.HasPrefix(e, "wss://"):
		return "https://" + strings.TrimPrefix(e, "wss://")
	case strings.HasPrefix(e, "http://"), strings.HasPrefix(e, "https://"):
		return e
	default:
		return "http://" + e
	}
}

// localSTTStreamURL returns the websocket URL of the stream endpoint for the language.
func localSTTStreamURL(endpoint string, lang string) string {
	base := localSTTBaseURL(endpoint)
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	default:
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}

	return base + "/v1/stream?language=" + url.QueryEscape(lang)
}

// localSTTHealth is the answer of the sidecar's /healthz.
type localSTTHealth struct {
	Status    string   `json:"status"`
	Languages []string `json:"languages"`
	FreeSlots int      `json:"free_slots"`
}

// localSTTAvailable asks the sidecar whether it serves the language now and has a free stream
// slot. Any failure means "not available".
func (h *streamingHandler) localSTTAvailable(ctx context.Context, language string) bool {
	if h.localSTTEndpoint == "" {
		return false
	}

	lang := baseLanguage(language)
	if !localSTTLanguages[lang] {
		return false
	}

	ctx, cancel := context.WithTimeout(ctx, localSTTHealthTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, localSTTBaseURL(h.localSTTEndpoint)+"/healthz", nil)
	if err != nil {
		return false
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		logrus.WithField("func", "localSTTAvailable").Warnf("The local STT sidecar did not answer. err: %v", err)
		return false
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return false
	}

	var hz localSTTHealth
	if errDecode := json.NewDecoder(res.Body).Decode(&hz); errDecode != nil {
		return false
	}

	if hz.FreeSlots <= 0 {
		return false
	}
	for _, l := range hz.Languages {
		if strings.EqualFold(l, lang) {
			return true
		}
	}

	return false
}

// localSTTMessage is a text message of the sidecar.
type localSTTMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// moonshineRun runs one stt stream on the local sidecar. It returns an error whenever the stream
// could not be started (the language is not served, the endpoint is not reachable, the sidecar
// refused the upgrade, no ready message), so that the supervisor goes on to the next handler.
// After the ready message any end of the stream returns nil.
func (h *streamingHandler) moonshineRun(ctx context.Context, sess *sttSession) error {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "moonshineRun",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
		"language":      st.Language,
	})

	if h.localSTTEndpoint == "" {
		return fmt.Errorf("local STT provider not initialized")
	}

	lang := baseLanguage(st.Language)
	if !localSTTLanguages[lang] {
		log.Infof("The local STT does not serve the language. Falling back. language: %s", st.Language)
		return fmt.Errorf("the local STT does not serve the language: %s", st.Language)
	}

	dialer := websocket.Dialer{HandshakeTimeout: moonshineDialTimeout}
	conn, resp, err := dialer.DialContext(ctx, localSTTStreamURL(h.localSTTEndpoint, lang), nil)
	code := 0
	if resp != nil {
		code = resp.StatusCode
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if err != nil {
		log.Warnf("Could not open the local STT stream. http_status: %d, err: %v", code, err)
		return errors.Wrapf(err, "could not open the local STT stream. http_status: %d", code)
	}
	defer func() { _ = conn.Close() }()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// a blocked read, including the wait for the ready message, ends when the stream is cancelled
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	if errReady := waitMoonshineReady(conn); errReady != nil {
		log.Warnf("The local STT stream did not become ready. err: %v", errReady)
		return errReady
	}

	runStreamLoops(ctx,
		func() { h.moonshineProcessResult(ctx, cancel, sess, conn) },
		func() { h.moonshineProcessMedia(ctx, cancel, sess, conn) },
	)
	log.Debugf("Finished the local STT process. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)

	return nil
}

// waitMoonshineReady reads the ready message that the sidecar sends when the stream is started.
func waitMoonshineReady(conn *websocket.Conn) error {
	if err := conn.SetReadDeadline(time.Now().Add(moonshineReadyTimeout)); err != nil {
		return err
	}

	msgType, data, err := conn.ReadMessage()
	if err != nil {
		return errors.Wrapf(err, "no ready message from the local STT")
	}
	if msgType != websocket.TextMessage {
		return fmt.Errorf("the first message of the local STT is not text")
	}

	var m localSTTMessage
	if errJSON := json.Unmarshal(data, &m); errJSON != nil || m.Type != "ready" {
		return fmt.Errorf("the first message of the local STT is not ready")
	}

	return conn.SetReadDeadline(time.Time{})
}

// moonshineProcessResult hands the interim and final results of the sidecar to the result processor.
func (h *streamingHandler) moonshineProcessResult(ctx context.Context, cancel context.CancelFunc, sess *sttSession, conn *websocket.Conn) {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "moonshineProcessResult",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})
	defer cancel()

	for {
		if ctx.Err() != nil {
			return
		}

		msgType, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil || sess.isMediaClosed() {
				log.Debugf("The local STT result stream has finished. err: %v", err)
				return
			}

			log.Warnf("The local STT result stream ended unexpectedly. err: %v", err)
			return
		}

		if msgType != websocket.TextMessage {
			continue
		}

		var m localSTTMessage
		if errJSON := json.Unmarshal(data, &m); errJSON != nil {
			log.Warnf("Could not parse a message of the local STT. err: %v", errJSON)
			continue
		}

		switch m.Type {
		case "interim":
			sess.rp.process(ctx, sttResult{isFinal: false, message: m.Text})
		case "final":
			sess.rp.process(ctx, sttResult{isFinal: true, message: m.Text})
		case "progress":
			sess.det.observeProgress(time.Now())
		}
	}
}

// moonshineProcessMedia sends the media frames of the session to the sidecar. When the media has
// ended, it tells the sidecar so, and waits a short time for the last results.
func (h *streamingHandler) moonshineProcessMedia(ctx context.Context, cancel context.CancelFunc, sess *sttSession, conn *websocket.Conn) {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "moonshineProcessMedia",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			return

		case data, ok := <-sess.frames:
			if !ok {
				log.Infof("The media has ended. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)

				_ = conn.SetWriteDeadline(time.Now().Add(moonshineWriteTimeout))
				if errEnd := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"end"}`)); errEnd != nil {
					log.Warnf("Could not send the end message. err: %v", errEnd)
					return
				}

				select {
				case <-ctx.Done():
				case <-time.After(moonshineEndFlushTimeout):
				}

				return
			}

			_ = conn.SetWriteDeadline(time.Now().Add(moonshineWriteTimeout))
			if errSend := conn.WriteMessage(websocket.BinaryMessage, data); errSend != nil {
				if ctx.Err() == nil {
					log.Warnf("Could not send audio data to the local STT. err: %v", errSend)
				}
				return
			}
		}
	}
}
