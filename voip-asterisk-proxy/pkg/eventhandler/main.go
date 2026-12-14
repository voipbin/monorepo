package eventhandler

import (
	"time"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gorilla/websocket"
	"github.com/ivahaev/amigo"
	"github.com/sirupsen/logrus"
)

// EventHandler interface type
type EventHandler interface {
	Run() error
}

type eventHandler struct {
	notifyhandler notifyhandler.NotifyHandler

	// ari settings
	ariAddr         string // ari target address
	ariAccount      string // ari account
	ariSubscribeAll string // ari subsrcibe all option
	ariApplication  string // ari application
	ariSock         *websocket.Conn

	// lastPublishDone is the time the previous event publish completed. It is
	// zero before the first event of a connection. Only the receive loop
	// goroutine touches it.
	lastPublishDone time.Time
	// nowFunc is the clock of the loop metrics. nil means time.Now.
	nowFunc func() time.Time

	// ami settings
	amiSock        *amigo.Amigo // ami sock
	amiEventFilter []string
}

func init() {
	// do nothing
}

// NewEventHandler returns eventhandler
func NewEventHandler(
	notifyHandler notifyhandler.NotifyHandler,
	sockHandler sockhandler.SockHandler,
	rabbitQueuePublishEvents string,
	ariAddr string,
	ariAccount string,
	ariSubscribeAll string,
	ariApplication string,
	amiSock *amigo.Amigo,
	amiEventFilter []string,
) EventHandler {
	handler := &eventHandler{
		notifyhandler: notifyHandler,

		ariAddr:         ariAddr,
		ariAccount:      ariAccount,
		ariSubscribeAll: ariSubscribeAll,
		ariApplication:  ariApplication,

		amiSock:        amiSock,
		amiEventFilter: amiEventFilter,
	}

	return handler
}

func (h *eventHandler) Run() error {
	log := logrus.New().WithField("func", "Run")
	go func() {
		if err := h.eventARIRun(); err != nil {
			log.Errorf("Could not run eventARIRun correctly. err: %v", err)
		}
	}()

	return nil
}

// now returns the current time of the loop metrics.
func (h *eventHandler) now() time.Time {
	if h.nowFunc != nil {
		return h.nowFunc()
	}

	return time.Now()
}
