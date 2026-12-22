package server

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gin-gonic/gin"
)

const (
	poppyStreamContentType = "text/event-stream"

	// defaults of the writes of a stream
	poppyStreamWriteTimeoutDefault = 10 * time.Second
	poppyStreamStallTimeoutDefault = 60 * time.Second
)

// connKey is the request context key of the connection of a request.
type connKey struct{}

// ConnContext keeps the connection of a request in its context, so that a stream can close a connection
// that accepts nothing.
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

// NewHTTPServer returns the server of the API.
func NewHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{ //nolint:gosec // G112: no read timeout, as with gin.Engine.RunTLS
		Addr:        addr,
		Handler:     handler,
		ConnContext: ConnContext,
	}
}

// poppyWantsStream returns true if the Accept header values name text/event-stream with a quality above zero.
// A wildcard does not select the stream.
func poppyWantsStream(values []string) bool {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err != nil || mediaType != poppyStreamContentType {
				continue
			}

			q, ok := params["q"]
			if !ok {
				return true
			}
			if quality, errQ := strconv.ParseFloat(q, 64); errQ == nil && quality > 0 {
				return true
			}
		}
	}

	return false
}

// poppyLastEventID returns the cursor of a stream request: the Last-Event-ID header replaces the cursor query.
func poppyLastEventID(c *gin.Context, cursor string) (string, *poppy.Error) {
	values := c.Request.Header.Values(poppy.HeaderLastEvent)
	if len(values) > 1 || (len(values) == 1 && len(values[0]) > poppy.CursorMaxBytes) {
		return "", poppy.NewErrorf(poppy.CodeInvalidCursor, "Last-Event-ID is not valid")
	}
	if len(values) == 1 && values[0] != "" {
		return values[0], nil
	}

	return cursor, nil
}

// poppyStreamWriter writes the blocks of an event stream. The headers are sent with the first block.
type poppyStreamWriter struct {
	c            *gin.Context
	writeTimeout time.Duration
	stallTimeout time.Duration
	started      bool
}

func (h *PoppyPublicServer) newPoppyStreamWriter(c *gin.Context) *poppyStreamWriter {
	res := &poppyStreamWriter{c: c, writeTimeout: h.streamWriteTimeout, stallTimeout: h.streamStallTimeout}
	if res.writeTimeout <= 0 {
		res.writeTimeout = poppyStreamWriteTimeoutDefault
	}
	if res.stallTimeout <= 0 {
		res.stallTimeout = poppyStreamStallTimeoutDefault
	}

	return res
}

// Event writes one event.
func (w *poppyStreamWriter) Event(ev *cvpoppy.Event) error {
	if strings.ContainsAny(ev.ID, "\r\n") {
		return errors.New("the event id has a line break")
	}

	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}

	return w.block("id: " + ev.ID + "\ndata: " + string(data) + "\n\n")
}

// Working writes a working value.
func (w *poppyStreamWriter) Working(working bool) error {
	return w.block("event: working\ndata: {\"working\":" + strconv.FormatBool(working) + "}\n\n")
}

// Comment writes a comment that keeps an idle connection open.
func (w *poppyStreamWriter) Comment() error {
	return w.block(": keep-alive\n\n")
}

// start sends the headers of the stream when no block did.
func (w *poppyStreamWriter) start() error {
	if w.started {
		return nil
	}

	return w.block("")
}

// block writes and flushes one block. The write deadline ends a stream that is not read. The timer closes
// the connection when a write waits for the connection itself, which the deadline of an HTTP/2 stream does
// not end. Both apply to this block only.
func (w *poppyStreamWriter) block(data string) error {
	if !w.started {
		header := w.c.Writer.Header()
		header.Set("Content-Type", poppyStreamContentType)
		header.Set("Cache-Control", "no-store")
		header.Set("X-Accel-Buffering", "no")
		w.c.Status(http.StatusOK)
		w.started = true
	}

	ctx := w.c.Request.Context()
	if conn, ok := ctx.Value(connKey{}).(net.Conn); ok {
		timer := time.AfterFunc(w.stallTimeout, func() { closeStalledConn(conn) })
		defer timer.Stop()
	}

	control := http.NewResponseController(w.c.Writer)
	if err := control.SetWriteDeadline(time.Now().Add(w.writeTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	defer func() { _ = control.SetWriteDeadline(time.Time{}) }()

	if _, err := w.c.Writer.WriteString(data); err != nil {
		return err
	}
	w.c.Writer.WriteHeaderNow()
	if err := flushWithError(w.c.Writer); err != nil {
		return err
	}

	return ctx.Err()
}

// flushWithError flushes the writer under the gin writer, whose Flush drops the error.
func flushWithError(w gin.ResponseWriter) error {
	var target http.ResponseWriter = w
	if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); ok {
		target = u.Unwrap()
	}

	return http.NewResponseController(target).Flush()
}

// closeStalledConn closes the TCP connection. A TLS connection is closed below TLS, so that no close
// message waits behind the blocked write.
func closeStalledConn(conn net.Conn) {
	if t, ok := conn.(interface{ NetConn() net.Conn }); ok {
		conn = t.NetConn()
	}
	_ = conn.Close()
}

// poppyStreamEvents answers a read with a stream. It returns false when the read is to be answered as
// JSON, with the wait to use.
func (h *PoppyPublicServer) poppyStreamEvents(c *gin.Context, req *poppyRequest) bool {
	sink := h.newPoppyStreamWriter(c)

	err := h.serviceHandler.PoppyConversationEventStream(c.Request.Context(), req.access, req.conversationID, req.cursor, sink)
	switch {
	case errors.Is(err, poppy.ErrStreamLimit):
		return false

	case errors.Is(err, poppy.ErrStreamStopping):
		req.wait = 0
		return false

	case err != nil:
		abortPoppy(c, err)

	default:
		// a stream that ended before its first block still answers as a stream
		_ = sink.start()
	}

	return true
}
