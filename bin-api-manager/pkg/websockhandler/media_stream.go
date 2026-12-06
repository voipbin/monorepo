package websockhandler

import (
	"context"
	"fmt"
	"net/http"

	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"

	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-call-manager/pkg/streamrelay"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// mediaStreamRun validates the pull options before the WebSocket upgrade (so an invalid
// option is a 4xx, not a mid-handshake failure), then starts the stream handler and blocks
// until the stream ends.
func (h *websockHandler) mediaStreamRun(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	referenceType cmexternalmedia.ReferenceType,
	referenceID uuid.UUID,
	streamReferenceID uuid.UUID,
	mediaMode string,
	directionListen string,
	directionSpeak string,
) error {
	log := logrus.WithFields(logrus.Fields{
		"func":             "mediaStreamRun",
		"reference_type":   referenceType,
		"reference_id":     referenceID,
		"media_mode":       mediaMode,
		"direction_listen": directionListen,
		"direction_speak":  directionSpeak,
	})

	resolvedMediaMode, resolvedListen, resolvedSpeak, err := validateMediaStreamPullOption(referenceType, mediaMode, directionListen, directionSpeak)
	if err != nil {
		// not written here: the caller maps the invalid-argument error to the standard
		// 400 envelope exactly once (no response has been started before the upgrade).
		log.Infof("Invalid media stream option. err: %v", err)
		return err
	}

	// create a websock
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Errorf("Could not create websocket. err: %v", err)
		return err
	}
	defer func() {
		_ = ws.Close()
	}()
	log.Debugf("Created a new websocket correctly.")

	st, err := h.streamHandler.Start(ctx, ws, referenceType, referenceID, streamReferenceID, resolvedMediaMode, resolvedListen, resolvedSpeak)
	if err != nil {
		log.Errorf("Could not start the stream handler. err: %v", err)
		return err
	}
	log.WithField("stream", st).Debugf("The stream handler started. stream_id: %s", st.ID)

	<-ctx.Done()

	return nil
}

// validateMediaStreamPullOption validates and defaults the pull query options.
// A conference stream is always direction both/both (not caller-selectable) regardless of
// what the caller passed, matching the documented API: direction_listen/direction_speak
// query options exist only for the call endpoint.
func validateMediaStreamPullOption(referenceType cmexternalmedia.ReferenceType, mediaMode, directionListen, directionSpeak string) (streamrelay.MediaMode, streamrelay.Direction, streamrelay.Direction, error) {
	mode := streamrelay.MediaMode(mediaMode)
	if mode == "" {
		mode = streamrelay.MediaModeJSON
	}
	if !mode.IsValid() {
		return "", "", "", fmt.Errorf("%w: invalid media_mode: %q", serviceerrors.ErrInvalidArgument, mediaMode)
	}

	if referenceType == cmexternalmedia.ReferenceTypeConfbridge {
		return mode, streamrelay.DirectionBoth, streamrelay.DirectionBoth, nil
	}

	listen := streamrelay.Direction(directionListen)
	if listen == "" {
		listen = streamrelay.DirectionIn
	}
	speak := streamrelay.Direction(directionSpeak)
	if speak == "" {
		speak = streamrelay.DirectionOut
	}
	if !listen.IsValid() || !speak.IsValid() {
		return "", "", "", fmt.Errorf("%w: invalid direction. direction_listen: %q, direction_speak: %q", serviceerrors.ErrInvalidArgument, directionListen, directionSpeak)
	}
	if listen == streamrelay.DirectionNone && speak == streamrelay.DirectionNone {
		return "", "", "", fmt.Errorf("%w: direction_listen and direction_speak cannot both be none", serviceerrors.ErrInvalidArgument)
	}

	return mode, listen, speak, nil
}
