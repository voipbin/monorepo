package streamhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"

	"monorepo/bin-api-manager/models/stream"
	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/streamrelay"
)

// Start creates the Asterisk external media channel on the Asterisk websocket transport,
// dials it, and relays audio/control with ws until the stream ends (either side closes,
// or ctx is done). It blocks for the lifetime of the stream: the caller
// (pkg/websockhandler.mediaStreamRun) keeps the WebSocket upgrade's HTTP handler alive for
// exactly as long as Start is running.
func (h *streamHandler) Start(
	ctx context.Context,
	ws *websocket.Conn,
	referenceType cmexternalmedia.ReferenceType,
	referenceID uuid.UUID,
	streamReferenceID uuid.UUID,
	mediaMode streamrelay.MediaMode,
	directionListen streamrelay.Direction,
	directionSpeak streamrelay.Direction,
) (*stream.Stream, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":             "Start",
		"reference_type":   referenceType,
		"reference_id":     referenceID,
		"media_mode":       mediaMode,
		"direction_listen": directionListen,
		"direction_speak":  directionSpeak,
	})

	id := h.utilHandler.UUIDCreate()
	log = log.WithField("id", id)

	em, err := h.startExternalMedia(ctx, id, referenceType, referenceID, directionListen, directionSpeak)
	if err != nil {
		log.Errorf("Could not start the external media. err: %v", err)
		return nil, fmt.Errorf("could not start the external media. err: %w", err)
	}

	astConn, err := h.dialAsterisk(ctx, em.MediaURI)
	if err != nil {
		log.Errorf("Could not dial asterisk. external_media_id: %s, err: %v", em.ID, err)
		_, _ = h.reqHandler.CallV1ExternalMediaStop(context.WithoutCancel(ctx), em.ID)
		return nil, fmt.Errorf("could not dial asterisk. err: %w", err)
	}

	res := &stream.Stream{ID: id, ExternalMediaID: em.ID}
	log.WithField("external_media", em).Debugf("Pull stream is up. external_media_id: %s", em.ID)

	relay := streamrelay.New(astConn, ws, streamrelay.Config{
		StreamID:        id.String(),
		ReferenceType:   pullReferenceType(referenceType),
		ReferenceID:     streamReferenceID.String(),
		MediaMode:       mediaMode,
		DirectionListen: directionListen,
		DirectionSpeak:  directionSpeak,
	})

	// blocking: the caller keeps the HTTP handler (and thus ws) alive only as long as
	// this call runs.
	relay.Run(ctx)

	// best effort cleanup: ctx may already be done, so use a context detached from it.
	if _, errStop := h.reqHandler.CallV1ExternalMediaStop(context.WithoutCancel(ctx), em.ID); errStop != nil {
		log.Debugf("Could not stop the external media (it may have already ended). external_media_id: %s, err: %v", em.ID, errStop)
	}

	return res, nil
}

// pullReferenceType maps the call-manager ReferenceType used for CallV1ExternalMediaStart
// to the streamrelay wire-protocol ReferenceType reported in the "start" message.
func pullReferenceType(referenceType cmexternalmedia.ReferenceType) streamrelay.ReferenceType {
	if referenceType == cmexternalmedia.ReferenceTypeConfbridge {
		return streamrelay.ReferenceTypeConference
	}
	return streamrelay.ReferenceTypeCall
}

// startExternalMedia starts the external media of the pull target and returns it with its media URI.
//
// A conference pull is started through the confbridge, which registers the external media on
// the confbridge. The confbridge termination stops the registered external medias, which is what
// ends the stream of the customer when the conference ends. The generic start does not register.
func (h *streamHandler) startExternalMedia(
	ctx context.Context,
	id uuid.UUID,
	referenceType cmexternalmedia.ReferenceType,
	referenceID uuid.UUID,
	directionListen streamrelay.Direction,
	directionSpeak streamrelay.Direction,
) (*cmexternalmedia.ExternalMedia, error) {
	if referenceType != cmexternalmedia.ReferenceTypeConfbridge {
		return h.reqHandler.CallV1ExternalMediaStart(
			ctx,
			id,
			referenceType,
			referenceID,
			mediaStreamExternalHost,
			string(cmexternalmedia.EncapsulationNone),
			string(cmexternalmedia.TransportWebsocket),
			"", // transportData
			mediaStreamConnectionType,
			mediaStreamExternalMediaFormat,
			directionListen.ExternalMediaDirection(),
			directionSpeak.ExternalMediaDirection(),
		)
	}

	// a confbridge is always both direction, so the request carries no direction.
	if _, err := h.reqHandler.CallV1ConfbridgeExternalMediaStart(
		ctx,
		referenceID,
		id,
		mediaStreamExternalHost,
		string(cmexternalmedia.EncapsulationNone),
		string(cmexternalmedia.TransportWebsocket),
		"", // transportData
		mediaStreamConnectionType,
		mediaStreamExternalMediaFormat,
	); err != nil {
		// the request may have succeeded in call-manager even though it failed here.
		h.stopExternalMedia(ctx, id)
		return nil, err
	}

	em, err := h.reqHandler.CallV1ExternalMediaGet(ctx, id)
	if err != nil {
		h.stopExternalMedia(ctx, id)
		return nil, fmt.Errorf("could not get the external media. err: %w", err)
	}

	return em, nil
}

// stopExternalMedia stops the external media, best effort, on a context detached from ctx
// (ctx may already be done).
func (h *streamHandler) stopExternalMedia(ctx context.Context, id uuid.UUID) {
	if _, err := h.reqHandler.CallV1ExternalMediaStop(context.WithoutCancel(ctx), id); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":              "stopExternalMedia",
			"external_media_id": id,
		}).Debugf("Could not stop the external media (it may have already ended). err: %v", err)
	}
}
