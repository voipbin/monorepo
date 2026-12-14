package eventhandler

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

func (h *eventHandler) eventARIRun() error {
	ctx := context.Background()

	for {
		// connect to Asterisk ARI
		err := h.eventARIConnect()
		if err != nil {
			logrus.Errorf("Could not connect to Asterisk ARI. err: %v", err)
			time.Sleep(time.Second * 1)

			continue
		}
		defer func() {
			_ = h.ariSock.Close()
		}()

		// receive ARI events
		for {
			if err := h.eventARIReceive(ctx); err != nil {
				logrus.Errorf("Could not recv the ARI event. err: %v", err)
				break
			}
		}

		// sleep 1 sec for reconnect
		time.Sleep(1 * time.Second)
	}
}

// eventARIConnect connects to Asterisk's ARI websocket.
// the handler's ariSock must be closed after use.
func (h *eventHandler) eventARIConnect() error {
	// create url query
	rawquery := fmt.Sprintf("api_key=%s&subscribeAll=%s&app=%s", h.ariAccount, h.ariSubscribeAll, h.ariApplication)

	u := url.URL{
		Scheme:   "ws",
		Host:     h.ariAddr,
		Path:     "/ari/events",
		RawQuery: rawquery,
	}
	logrus.Debugf("Connecting to Asterisk ARI. dial string: %s", u.String())

	// connect
	var err error
	h.ariSock, _, err = websocket.DefaultDialer.Dial(u.String(), nil) //nolint:bodyclose // gorilla/websocket: on a successful handshake the connection is hijacked and the response body must not be closed; on failure the body is already read
	if err != nil {
		return err
	}
	logrus.Debugf("Connected to Asterisk ARI. dial string: %s", u.String())

	// the reconnect gap is not the time to wait for a message.
	h.lastPublishDone = time.Time{}

	return nil
}

// handleARIEevnt reads the event from the websocket and send it to the rabbitsock.
func (h *eventHandler) eventARIReceive(ctx context.Context) error {
	// receive ARI events
	msgType, msgStr, err := h.ariSock.ReadMessage()
	readDone := h.now()
	if err != nil {
		return errors.Wrapf(err, "Could not read message. msgType: %d", msgType)
	}

	// the wait for the message: from the previous publish to this read.
	if !h.lastPublishDone.IsZero() {
		promLoopReadWaitSeconds.Add(readDone.Sub(h.lastPublishDone).Seconds())
	}

	h.notifyhandler.PublishEventRaw(ctx, "ari_event", "application/json", msgStr)

	// the busy time: from this read to the end of the publish.
	h.lastPublishDone = h.now()
	promLoopBusySeconds.Add(h.lastPublishDone.Sub(readDone).Seconds())

	return nil
}
