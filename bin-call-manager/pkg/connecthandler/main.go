// Package connecthandler releases the caller of a connect action when none of its callee legs can answer anymore.
package connecthandler

//go:generate mockgen -package connecthandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"sync"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

// HangupFunc hangs up a call with the given channel cause.
type HangupFunc func(ctx context.Context, id uuid.UUID, cause ari.ChannelCause) error

// ConnectHandler decides when the wait of a connect is over.
type ConnectHandler interface {
	// SetHangup sets the function that hangs up a call.
	SetHangup(f HangupFunc)
	// Start records the wait of a connect and judges it in the background. It must be called after every leg of the
	// connect was created. A joinTimeout above 0 is how many seconds the master call waits in the confbridge.
	Start(ctx context.Context, masterCallID, flowID uuid.UUID, callIDs, groupcallIDs []uuid.UUID, joinTimeout int)
	// JoinTimeout returns how many seconds the call waits in the confbridge, 0 for the default.
	JoinTimeout(ctx context.Context, confbridgeID, callID uuid.UUID) int
	// Answered reports whether a leg of the connect of the flow was answered. It is false for a flow without a record
	// and when a lookup fails.
	Answered(ctx context.Context, flowID uuid.UUID) bool
	// LegEnded judges the wait of the flow in the background. It does nothing for a flow without a record.
	LegEnded(ctx context.Context, flowID uuid.UUID)
	// Judge releases the caller of the flow when nothing can answer it anymore. A failed lookup releases nothing: the
	// dial timeout of the caller still ends the wait.
	Judge(ctx context.Context, flowID uuid.UUID) error
	// Wait waits for the background judgements.
	Wait()
}

type connectHandler struct {
	reqHandler        requesthandler.RequestHandler
	db                dbhandler.DBHandler
	cache             cachehandler.CacheHandler
	channelHandler    channelhandler.ChannelHandler
	confbridgeHandler confbridgehandler.ConfbridgeHandler
	pushRingHandler   pushringhandler.PushRingHandler

	hangup HangupFunc
	wg     sync.WaitGroup
}

// NewConnectHandler creates a ConnectHandler. The pushRingHandler may be nil.
func NewConnectHandler(
	req requesthandler.RequestHandler,
	db dbhandler.DBHandler,
	cache cachehandler.CacheHandler,
	channelHandler channelhandler.ChannelHandler,
	confbridgeHandler confbridgehandler.ConfbridgeHandler,
	pushRingHandler pushringhandler.PushRingHandler,
) ConnectHandler {
	return &connectHandler{
		reqHandler:        req,
		db:                db,
		cache:             cache,
		channelHandler:    channelHandler,
		confbridgeHandler: confbridgeHandler,
		pushRingHandler:   pushRingHandler,
	}
}

func (h *connectHandler) SetHangup(f HangupFunc) {
	h.hangup = f
}

func (h *connectHandler) Wait() {
	h.wg.Wait()
}
