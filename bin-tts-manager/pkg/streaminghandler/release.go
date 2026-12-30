package streaminghandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

// Release frees the media of a session that has ended and removes its streaming from the map, so
// that releasing it again does nothing.
//
// A streaming whose websocket is not connected yet is left alone: the request that is starting it
// finds the session stopped once the start has finished and releases it itself.
func (h *streamingHandler) Release(ctx context.Context, id uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "Release",
		"streaming_id": id,
	})

	conn := h.getConnAst(id)
	if conn == nil {
		return nil
	}

	// A failed stop must not keep the websocket open. For a confbridge it is expected: call-manager
	// stops the external media before the confbridge is terminated.
	if _, errStop := h.requestHandler.CallV1ExternalMediaStop(ctx, id); errStop != nil {
		log.Infof("Could not stop the external media (it may have already ended). err: %v", errStop)
	}

	// removed before the close, so that our own close does not start the vendor goroutines' writes of
	// the vendor fields while the removal reads them
	h.Delete(ctx, id)

	return conn.Close()
}

// getConnAst returns the websocket of the streaming, or nil.
func (h *streamingHandler) getConnAst(id uuid.UUID) *websocket.Conn {
	h.muStreaming.Lock()
	defer h.muStreaming.Unlock()

	res, ok := h.mapStreaming[id]
	if !ok {
		return nil
	}

	return res.ConnAst
}
