package streamrelay

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// AsteriskWebsocketSubprotocol is the chan_websocket media subprotocol.
	AsteriskWebsocketSubprotocol = "media"

	// asteriskHandshakeTimeout bounds the MEDIA_START wait after the websocket upgrade.
	asteriskHandshakeTimeout = 10 * time.Second

	// CustomerHandshakeTimeout bounds TCP connect + TLS + HTTP upgrade to the customer.
	CustomerHandshakeTimeout = 5 * time.Second

	// FrameBytes is the size of one 20 ms frame of 8 kHz, 16-bit, mono linear PCM
	// (slin). Asterisk's chan_websocket in buffered mode queues only whole frames of
	// this size and drops the remainder of a message that is not a multiple of it.
	// 8000 samples/s * 2 bytes/sample * 0.02 s = 320 bytes.
	FrameBytes = 320

	// FrameDuration is the playback duration of one FrameBytes frame.
	FrameDuration = 20 * time.Millisecond
)

// DialAsterisk dials the Asterisk chan_websocket media endpoint identified by mediaURI
// (ExternalMedia.MediaURI, created with transport=websocket, encapsulation=none,
// external_host=INCOMING) and waits for the initial MEDIA_START text frame.
// It does not parse the MEDIA_START payload: the format is fixed by this protocol to
// slin 8 kHz, so FrameBytes/FrameDuration are compile-time constants, not negotiated.
func DialAsterisk(ctx context.Context, mediaURI string) (*websocket.Conn, error) {
	dialer := websocket.Dialer{
		Subprotocols:     []string{AsteriskWebsocketSubprotocol},
		HandshakeTimeout: asteriskHandshakeTimeout,
	}

	conn, _, err := dialer.DialContext(ctx, mediaURI, nil) //nolint:bodyclose // gorilla/websocket: the handshake response body does not need to be closed by the caller
	if err != nil {
		return nil, fmt.Errorf("could not dial the asterisk media websocket. media_uri: %s, err: %w", mediaURI, err)
	}

	if errDeadline := conn.SetReadDeadline(time.Now().Add(asteriskHandshakeTimeout)); errDeadline != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("could not set the read deadline. err: %w", errDeadline)
	}

	msgType, _, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("could not read the MEDIA_START message. err: %w", err)
	}
	if msgType != websocket.TextMessage {
		_ = conn.Close()
		return nil, fmt.Errorf("expected a text MEDIA_START message, got type %d", msgType)
	}

	if errDeadline := conn.SetReadDeadline(time.Time{}); errDeadline != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("could not clear the read deadline. err: %w", errDeadline)
	}

	return conn, nil
}

// DialCustomer validates the customer URL and dials it as a secure websocket client.
// It never follows redirects and verifies the TLS certificate and host name.
// The caller is responsible for closing the returned connection.
func DialCustomer(ctx context.Context, rawURL string) (*websocket.Conn, error) {
	if err := ValidateCustomerURLSyntax(rawURL); err != nil {
		return nil, fmt.Errorf("invalid push target url. err: %w", err)
	}

	netDialer := &net.Dialer{
		Timeout: CustomerHandshakeTimeout,
		Control: DialControl,
	}

	dialer := websocket.Dialer{
		NetDialContext:   netDialer.DialContext,
		HandshakeTimeout: CustomerHandshakeTimeout,
		Proxy:            nil, // an environment proxy would make the Control hook check the proxy address instead of the target
	}

	conn, _, err := dialer.DialContext(ctx, rawURL, nil) //nolint:bodyclose // gorilla/websocket: the handshake response body does not need to be closed by the caller
	if err != nil {
		return nil, fmt.Errorf("could not dial the push target. err: %w", err)
	}

	return conn, nil
}
