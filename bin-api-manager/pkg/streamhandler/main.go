package streamhandler

//go:generate mockgen -package streamhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-api-manager/models/stream"
	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/streamrelay"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
)

// mediaStreamExternalHost is the literal external_host that selects the Asterisk
// websocket channel (chan_websocket), the same convention the platform services
// (bin-tts-manager, bin-transcribe-manager) use.
const mediaStreamExternalHost = "INCOMING"

// mediaStreamConnectionType matches the platform services' convention: Asterisk is the
// websocket server, this service dials it as a client.
const mediaStreamConnectionType = "server"

// mediaStreamExternalMediaFormat is the fixed wire format of every media_stream, pull or
// push (VOIP-1750 section 3.6): linear PCM, 8 kHz, mono.
const mediaStreamExternalMediaFormat = "slin"

// StreamHandler pulls a call's or conference's audio over the Asterisk chan_websocket
// external media channel and relays it to a browser/customer WebSocket client
// (GET /calls/{id}/media_stream, GET /conferences/{id}/media_stream).
type StreamHandler interface {
	Start(
		ctx context.Context,
		ws *websocket.Conn,
		referenceType cmexternalmedia.ReferenceType,
		referenceID uuid.UUID,
		streamReferenceID uuid.UUID,
		mediaMode streamrelay.MediaMode,
		directionListen streamrelay.Direction,
		directionSpeak streamrelay.Direction,
	) (*stream.Stream, error)
}

type streamHandler struct {
	utilHandler utilhandler.UtilHandler
	reqHandler  requesthandler.RequestHandler

	// dialAsterisk is factored out as a field so tests can substitute a fast, hermetic
	// fake instead of a real network dial. Production code always gets
	// streamrelay.DialAsterisk from NewStreamHandler.
	dialAsterisk func(ctx context.Context, mediaURI string) (*websocket.Conn, error)
}

func NewStreamHandler(reqHandler requesthandler.RequestHandler) StreamHandler {
	return &streamHandler{
		utilHandler: utilhandler.NewUtilHandler(),
		reqHandler:  reqHandler,

		dialAsterisk: streamrelay.DialAsterisk,
	}
}
