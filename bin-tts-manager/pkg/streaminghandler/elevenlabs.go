package streaminghandler

//go:generate mockgen -package streaminghandler -destination ./mock_elevenlabs.go -source elevenlabs.go -build_flags=-mod=mod

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-tts-manager/internal/ttsconfig"
	"monorepo/bin-tts-manager/models/message"
	"monorepo/bin-tts-manager/models/streaming"

	"net/url"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

type ElevenlabsConfig struct {
	Streaming *streaming.Streaming `json:"-"`

	Ctx    context.Context    `json:"-"`
	Cancel context.CancelFunc `json:"-"`

	ConnWebsock *websocket.Conn `json:"-"` // connector between the service and ElevenLabs
	ConnAst     *websocket.Conn `json:"-"` // connector between the service and Asterisk. readonly, the original asterisk connection
	ConnAstDone chan struct{}   `json:"-"` // closed when Asterisk WebSocket disconnects

	Message *message.Message `json:"message,omitempty"` // Current message being synthesized

	muConnWebsock sync.Mutex `json:"-"`

	// hasText is set when real text (not the keepalive blank) was sent in the session; an ambiguous
	// read error of an idle session is a say failure only after that.
	hasText atomic.Bool
}

// ElevenlabsMessage represents the message format sent to ElevenLabs WebSocket API.
// https://elevenlabs.io/docs/api-reference/text-to-speech/v-1-text-to-speech-voice-id-stream-input
type ElevenlabsMessage struct {
	Text                 string `json:"text"`
	TryTriggerGeneration bool   `json:"try_trigger_generation,omitempty"`
	Flush                bool   `json:"flush,omitempty"`
}

type ElevenlabsAlignment struct {
	CharStartTimesMs []int    `json:"charStartTimesMs,omitempty"`
	CharsDurationsMs []int    `json:"charsDurationsMs,omitempty"`
	Chars            []string `json:"chars,omitempty"`
}

type ElevenlabsResponse struct {
	Audio               string              `json:"audio,omitempty"`   // Base64 encoded audio data
	IsFinal             bool                `json:"isFinal,omitempty"` // Indicates if this is the final message in the stream
	NormalizedAlignment ElevenlabsAlignment `json:"normalizedAlignment,omitempty"`
	Alignment           ElevenlabsAlignment `json:"alignment,omitempty"`

	Status string `json:"status,omitempty"` // Status message from the server
	Error  string `json:"error,omitempty"`  // Error message if any
}

const (
	defaultElevenlabsHost    = "api.elevenlabs.io"
	defaultElevenlabsTTSPath = "/v1/text-to-speech/%s/stream-input"

	defaultElevenlabsVoiceID      = "EXAVITQu4vr4xnSDxMaL"   // Default voice ID for ElevenLabs(Rachel)
	defaultElevenlabsModelID      = "eleven_multilingual_v2" // Default model ID for ElevenLabs
	defaultElevenlabsOutputFormat = "pcm_16000"              // PCM S16LE at 16kHz — the minimum raw PCM output from ElevenLabs.

	defaultElevenlabsVoiceIDLength = 20
)

var elevenlabsVoiceIDMap = map[string]string{
	// English
	"english_male":    "21m00Tcm4TlvDq8ikWAM", // Adam
	"english_female":  "EXAVITQu4vr4xnSDxMaL", // Rachel
	"english_neutral": "EXAVITQu4vr4xnSDxMaL", // Rachel

	// Japanese
	"japanese_male":    "Mv8AjrYZCBkdsmDHNwcB", // Ishibashi
	"japanese_female":  "PmgfHCGeS5b7sH90BOOJ", // Fumi
	"japanese_neutral": "PmgfHCGeS5b7sH90BOOJ", // Fumi

	// Chinese
	"chinese_male":    "MI36FIkp9wRP7cpWKPTl", // Evan
	"chinese_female":  "ZL9dtgFhmkTzAHUUtQL8", // Xiao
	"chinese_neutral": "ZL9dtgFhmkTzAHUUtQL8", // Xiao

	// German
	"german_male":    "uM8iMoqaSe1eDaJiWfxf", // Felix
	"german_female":  "nF7t9cuYo0u3kuVI9q4B", // Dana
	"german_neutral": "nF7t9cuYo0u3kuVI9q4B", // Dana

	// French
	"french_male":    "IPgYtHTNLjC7Bq7IPHrm", // Alexandre
	"french_female":  "SmWACbi37pETyxxMhSpc",
	"french_neutral": "SmWACbi37pETyxxMhSpc", //

	// Hindi
	"hindi_male":    "IvLWq57RKibBrqZGpQrC", // Leo
	"hindi_female":  "MF4J4IDTRo0AxOO4dpFR", // Devi
	"hindi_neutral": "MF4J4IDTRo0AxOO4dpFR", // Devi

	// Korean
	"korean_male":    "nbrxrAz3eYm9NgojrmFK", // Minjoon
	"korean_female":  "AW5wrnG1jVizOYY7R1Oo", // Jiyoung
	"korean_neutral": "AW5wrnG1jVizOYY7R1Oo", // Jiyoung

	// Italian
	"italian_male":    "iLVmqjzCGGvqtMCk6vVQ",
	"italian_female":  "b8jhBTcGAq4kQGWmKprT", // Sami
	"italian_neutral": "b8jhBTcGAq4kQGWmKprT", // Sami

	// Spanish (Spain)
	"spanish_male":    "JjHBC66wF58p4ogebCNA", // Eduardo
	"spanish_female":  "UOIqAnmS11Reiei1Ytkc", // Carolina
	"spanish_neutral": "UOIqAnmS11Reiei1Ytkc", // Carolina

	// Portuguese (Brazil)
	"portuguese_male":    "NdHRjGnnDKGnnm2c19le", // Tiago
	"portuguese_female":  "CZD4BJ803C6T0alQxsR7", // Andreia
	"portuguese_neutral": "CZD4BJ803C6T0alQxsR7", // Andreia

	// Dutch
	"dutch_male":    "G53Wkf3yrsXvhoQsmslL", // James
	"dutch_female":  "YUdpWWny7k5yb4QCeweX", // Ruth
	"dutch_neutral": "YUdpWWny7k5yb4QCeweX", // Ruth

	// Russian
	"russian_male":    "qJBO8ZmKp4te7NTtYgzz", // Egor
	"russian_female":  "ymDCYd8puC7gYjxIamPt", //
	"russian_neutral": "ymDCYd8puC7gYjxIamPt", //

	// Arabic
	"arabic_male":    "s83SAGdFTflAwJcAV81K", // Adeeb
	"arabic_female":  "EXAVITQu4vr4xnSDxMaL", // Farah
	"arabic_neutral": "4wf10lgibMnboGJGCLrP", // Farah

	// Polish
	"polish_male":    "H5xTcsAIeS5RAykjz57a", // Alex
	"polish_female":  "W0sqKm1Sfw1EzlCH14FQ", // Beata
	"polish_neutral": "W0sqKm1Sfw1EzlCH14FQ", // Beata
}

type elevenlabsHandler struct {
	reqHandler    requesthandler.RequestHandler
	notifyHandler notifyhandler.NotifyHandler

	// keyFunc hands the API key to the handler at the time of use (every connect).
	keyFunc ttsconfig.KeyFunc
}

func NewElevenlabsHandler(reqHandler requesthandler.RequestHandler, notifyHandler notifyhandler.NotifyHandler, keyFunc ttsconfig.KeyFunc) streamer {
	return &elevenlabsHandler{
		reqHandler:    reqHandler,
		notifyHandler: notifyHandler,

		keyFunc: keyFunc,
	}
}

func (h *elevenlabsHandler) Init(ctx context.Context, st *streaming.Streaming) (any, error) {
	connWebsock, err := h.connect(ctx, st)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to initialize ElevenLabs WebSocket connection")
	}

	ctx, cancel := context.WithCancel(context.Background())
	res := &ElevenlabsConfig{
		Streaming: st,

		Ctx:    ctx,
		Cancel: cancel,

		ConnWebsock: connWebsock,
		ConnAst:     st.ConnAst,
		ConnAstDone: st.ConnAstDone,

		Message: &message.Message{
			Identity: commonidentity.Identity{
				ID:         st.MessageID,
				CustomerID: st.CustomerID,
			},
			StreamingID:   st.ID,
			TotalMessage:  "",
			PlayedMessage: "",
			Finish:        false,
		},

		muConnWebsock: sync.Mutex{},
	}

	h.notifyHandler.PublishEvent(ctx, message.EventTypeInitiated, res.Message) //nolint:contextcheck // the session context outlives the request by design and is cancelled on session teardown

	return res, nil
}

func (h *elevenlabsHandler) terminate(cf *ElevenlabsConfig) {
	cf.muConnWebsock.Lock()
	defer cf.muConnWebsock.Unlock()

	if cf.ConnWebsock != nil {
		_ = cf.ConnWebsock.Close()
		cf.ConnWebsock = nil
	}

	cf.Cancel()
}

func (h *elevenlabsHandler) Run(vendorConfig any) error {
	cf, ok := vendorConfig.(*ElevenlabsConfig)
	if !ok || cf == nil {
		return fmt.Errorf("the vendorConfig is not a *ElevenlabsConfig or is nil")
	}

	log := logrus.WithFields(logrus.Fields{
		"func":         "elevenlabsHandler.Run",
		"streaming_id": cf.Streaming.ID,
	})

	go h.runProcess(cf)
	go h.runKeepAlive(cf)

	select {
	case <-cf.Ctx.Done():
	case <-cf.ConnAstDone:
		log.Infof("Asterisk WebSocket disconnected, tearing down ElevenLabs session")
	}

	h.terminate(cf)

	return nil
}

func (h *elevenlabsHandler) runProcess(cf *ElevenlabsConfig) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "runProcess",
		"message": cf.Message,
	})

	msg := cf.Message
	h.notifyHandler.PublishEvent(cf.Ctx, message.EventTypePlayStarted, msg)

	// frameCounted is set when an error frame of this run was counted. With a uuid.Nil message the
	// message mark cannot tell that the close which follows the frame is the same failure.
	frameCounted := false

	msgCh := make(chan []byte)
	errCh := make(chan error, 1)

	defer func() {
		cf.Cancel()
		h.notifyHandler.PublishEvent(cf.Ctx, message.EventTypePlayFinished, msg)
	}()

	// read from elevenlabs websocket. The connection is copied under the lock
	// because terminate clears it.
	cf.muConnWebsock.Lock()
	connWebsock := cf.ConnWebsock
	cf.muConnWebsock.Unlock()
	if connWebsock == nil {
		log.Debugf("The websocket connection is already closed.")
		return
	}

	go h.readConnWebsock(cf.Ctx, msg.ID, connWebsock, msgCh, errCh)

	for {
		select {

		case <-cf.Ctx.Done():
			return

		case err := <-errCh:
			if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return
			}

			h.countReadFailure(cf, err, frameCounted)

			log.Errorf("Error reading websocket message: %v. Exiting handleWebSocketMessages.", err)
			return

		case message := <-msgCh:
			var response ElevenlabsResponse
			if errUnmarshal := json.Unmarshal(message, &response); errUnmarshal != nil {
				log.Errorf("Error parsing response: %v. Message: %s", errUnmarshal, string(message))
				continue
			}

			// An error frame is an explicit refusal of the provider. It does not end the loop; the close
			// that usually follows does.
			if response.Error != "" && h.countErrorFrame(cf, response.Error) {
				frameCounted = true
			}

			// Process audio data if present.
			if response.Audio != "" {
				decodedAudio, errDecode := base64.StdEncoding.DecodeString(response.Audio)
				if errDecode != nil {
					log.Errorf("Could not decode base64 audio data. audio_len: %d, err: %v", len(response.Audio), errDecode)
					return
				}

				if errWrite := websocketWrite(cf.Ctx, cf.ConnAst, decodedAudio, frameSizeSlin16); errWrite != nil {
					log.Errorf("Could not write audio data to asterisk connection: %v", errWrite)
					return
				}
			}

			// update message
			if len(response.Alignment.Chars) > 0 {
				msg.PlayedMessage += strings.Join(response.Alignment.Chars, "")
				msg.PlayedCount++

				if msg.Finish && msg.TotalCount == msg.PlayedCount {
					log.Debugf("Message finished. Played: %d, Total: %d", len(msg.PlayedMessage), len(msg.TotalMessage))
					return
				}
			}

			// Log other control messages like 'status'.
			if response.Status != "" {
				log.Debugf("Status: %s", response.Status)
			}

			// Log any errors reported by the server.
			if response.Error != "" {
				log.Debugf("Error from server: %s", response.Error)
			}
		}
	}
}

// countErrorFrame counts the error frame of the server as a failed say message, unless the session
// is already torn down. It returns true when the frame was a failure of the provider.
func (h *elevenlabsHandler) countErrorFrame(cf *ElevenlabsConfig, code string) bool {
	if ctxDone(cf.Ctx) {
		return false
	}

	reportSayFailure(cf.Streaming, streaming.VendorNameElevenlabs, classifyElevenlabsCode(code))
	return true
}

// countReadFailure counts the error that ended the read of the socket as a failed say message. It
// counts nothing for what is not a failure of the provider (see classifyElevenlabsRead), for a torn
// down session, for an ambiguous error of a session that was never given real text (an idle drop),
// and for the close that follows a counted error frame when the message has no identity (the message
// mark cannot tell that it is the same failure).
func (h *elevenlabsHandler) countReadFailure(cf *ElevenlabsConfig, err error, frameCounted bool) {
	reason, count, ambiguous := classifyElevenlabsRead(err)
	if !count || ctxDone(cf.Ctx) {
		return
	}

	if ambiguous && !cf.hasText.Load() {
		return
	}
	if frameCounted && cf.Streaming != nil && cf.Streaming.GetMessageID() == uuid.Nil {
		return
	}

	reportSayFailure(cf.Streaming, streaming.VendorNameElevenlabs, reason)
}

func (h *elevenlabsHandler) readConnWebsock(ctx context.Context, messageID uuid.UUID, connWebsock *websocket.Conn, msgCh chan<- []byte, errCh chan<- error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "readConnWebsock",
		"message_id": messageID,
	})

	defer close(msgCh)
	defer close(errCh)

	for {
		select {
		case <-ctx.Done():
			return

		default:
			_, msg, err := connWebsock.ReadMessage()
			if err != nil {
				// non-blocking send to avoid goroutine leak if main loop is gone
				select {
				case errCh <- err:
					log.Errorf("Error from websocket ReadMessage: %v", err)

				default:
					log.Warnf("Error channel full. Dropping websocket read error: %v", err)
				}

				return
			}

			// non-blocking send in case main loop has exited
			select {
			case msgCh <- msg:
			case <-ctx.Done():
				log.Debug("Dropping message as main loop context is cancelled.")
				return
			}
		}
	}

}

func (h *elevenlabsHandler) connect(ctx context.Context, st *streaming.Streaming) (*websocket.Conn, error) {
	voiceID := h.getVoiceID(ctx, st)

	// Construct the WebSocket URL for ElevenLabs.
	u := url.URL{
		Scheme: "wss",
		Host:   defaultElevenlabsHost,
		Path:   fmt.Sprintf(defaultElevenlabsTTSPath, voiceID),
	}

	// Add necessary query parameters for the stream.
	q := u.Query()
	q.Set("model_id", defaultElevenlabsModelID)
	q.Set("output_format", defaultElevenlabsOutputFormat)
	u.RawQuery = q.Encode()

	if h.keyFunc == nil {
		return nil, fmt.Errorf("the elevenlabs key supplier is not set")
	}

	apiKey, errKey := h.keyFunc(ctx)
	if errKey != nil {
		return nil, errors.Wrapf(errKey, "could not get the elevenlabs api key")
	}

	// Set up WebSocket headers, including the API key.
	header := make(map[string][]string)
	header["xi-api-key"] = []string{apiKey}

	// Establish the WebSocket connection.
	res, resp, err := websocket.DefaultDialer.DialContext(ctx, u.String(), header) //nolint:bodyclose // gorilla/websocket documents that the handshake response body does not need to be closed by the caller
	if err != nil {
		// A refused handshake keeps its HTTP status and the error code of the body for the say failure
		// metric. gorilla leaves at most 1024 bytes of the body, already buffered.
		if resp != nil {
			code := ""
			if resp.Body != nil {
				code = elevenlabsErrorCode(resp.Body)
			}
			err = &elevenlabsHandshakeError{Status: resp.StatusCode, Code: code, Err: err}
		}

		return nil, errors.Wrapf(err, "failed to connect to ElevenLabs WebSocket at %s", u.String())
	}

	return res, nil
}

func (h *elevenlabsHandler) SayAdd(vendorConfig any, text string) error {

	cf, ok := vendorConfig.(*ElevenlabsConfig)
	if !ok || cf == nil {
		return fmt.Errorf("the vendorConfig is not a *ElevenlabsConfig or is nil")
	}

	cf.muConnWebsock.Lock()
	defer cf.muConnWebsock.Unlock()

	if cf.ConnWebsock == nil {
		return fmt.Errorf("the ConnWebsock is nil")
	}

	message := ElevenlabsMessage{
		Text:  text,
		Flush: true,
	}
	if errWrite := cf.ConnWebsock.WriteJSON(message); errWrite != nil {
		return errors.Wrapf(errWrite, "failed to send text to ElevenLabs WebSocket")
	}

	if strings.TrimSpace(text) != "" {
		cf.hasText.Store(true)
	}

	cf.Message.TotalMessage += text
	cf.Message.TotalCount++

	return nil
}

func (h *elevenlabsHandler) SayFlush(vendorConfig any) error {
	cf, ok := vendorConfig.(*ElevenlabsConfig)
	if !ok || cf == nil {
		return fmt.Errorf("the vendorConfig is not a *ElevenlabsConfig or is nil")
	}

	cf.muConnWebsock.Lock()
	defer cf.muConnWebsock.Unlock()

	if cf.ConnWebsock == nil {
		return fmt.Errorf("the ConnWebsock is nil")
	}

	msg := ElevenlabsMessage{Text: "", Flush: true}
	return cf.ConnWebsock.WriteJSON(msg)
}

func (h *elevenlabsHandler) SayStop(vendorConfig any) error {
	cf, ok := vendorConfig.(*ElevenlabsConfig)
	if !ok || cf == nil {
		return fmt.Errorf("the vendorConfig is not a *ElevenlabsConfig or is nil")
	}

	cf.Cancel()
	return nil
}

func (h *elevenlabsHandler) SayFinish(vendorConfig any) error {
	log := logrus.WithFields(logrus.Fields{
		"func": "SayFinish",
	})

	cf, ok := vendorConfig.(*ElevenlabsConfig)
	if !ok || cf == nil {
		return fmt.Errorf("the vendorConfig is not a *ElevenlabsConfig or is nil")
	}

	cf.Message.Finish = true
	if cf.Message.TotalCount == cf.Message.PlayedCount {
		// we've played all messages already. no need to wait.
		log.Debugf("Message already finished. Played: %d, Total: %d", len(cf.Message.PlayedMessage), len(cf.Message.TotalMessage))
		h.terminate(cf)
	}

	return nil
}

// getVoiceID returns the ElevenLabs voice ID for the tts.
// Priority order:
// 1. If VoiceID is explicitly set on the streaming, use it directly
// 2. If the activeflow has a valid elevenlabs voice id variable, use it
// 3. Use language+gender lookup
// 4. Fall back to default voice ID
func (h *elevenlabsHandler) getVoiceID(ctx context.Context, st *streaming.Streaming) string {
	// If VoiceID is explicitly set on the streaming, use it directly
	if st.VoiceID != "" {
		return st.VoiceID
	}

	if tmpID := h.getVoiceIDByVariable(ctx, st.ActiveflowID); tmpID != "" {
		return tmpID
	}

	if tmpID := h.getVoiceIDByLangGender(ctx, st.Language, st.Gender); tmpID != "" {
		return tmpID
	}

	return defaultElevenlabsVoiceID
}

// getVoiceIDByVariable retrieves the ElevenLabs voice ID from the activeflow variables.
// If the activeflow contains a valid ElevenLabs voice ID variable, it is returned; otherwise, an empty string is returned.
func (h *elevenlabsHandler) getVoiceIDByVariable(ctx context.Context, activeflowID uuid.UUID) string {
	if activeflowID == uuid.Nil {
		return ""
	}

	variables, err := h.reqHandler.FlowV1VariableGet(ctx, activeflowID)
	if err != nil {
		return ""
	}

	res, ok := variables.Variables[variableElevenlabsVoiceID]
	if !ok {
		return ""
	}

	// note: simple check to avoid invalid voice ID
	if len(res) != defaultElevenlabsVoiceIDLength {
		return ""
	}

	return res
}

// getVoiceIDByLangGender returns the ElevenLabs voice ID for the tts based on language and gender mapping.
// If no matching voice ID is found for the given language and gender, it falls back to a neutral voice for the language.
// Returns an empty string if no suitable voice ID is found.
func (h *elevenlabsHandler) getVoiceIDByLangGender(ctx context.Context, language string, gender streaming.Gender) string {
	baseLang := strings.ToLower(strings.SplitN(language, "_", 2)[0])
	tmpGender := strings.ToLower(string(gender))
	key := fmt.Sprintf("%s_%s", baseLang, tmpGender)
	res, ok := elevenlabsVoiceIDMap[key]
	if ok {
		return res
	}

	// fallback to neutral
	neutralKey := fmt.Sprintf("%s_neutral", baseLang)
	res, ok = elevenlabsVoiceIDMap[neutralKey]
	if ok {
		return res
	}

	return ""
}

func (h *elevenlabsHandler) runKeepAlive(cf *ElevenlabsConfig) {
	ticker := time.NewTicker(time.Second * 10) // Use configurable interval
	defer ticker.Stop()

	for {
		select {
		case <-cf.Ctx.Done():
			return

		case <-ticker.C:
			if errSend := h.SayAdd(cf, " "); errSend != nil {
				return
			}
		}
	}
}
