package actionhandler

//go:generate mockgen -package actionhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"net/http"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/pkg/netguard"
	"monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-flow-manager/models/action"
)

const (
	fetchTimeout     = 10 * time.Second // limit of a whole fetch request, including the reading of the body
	fetchMaxBodySize = 1 << 20          // limit of the body of a fetch response
)

// actionHandler defines
type actionHandler struct {
	utilHandler utilhandler.UtilHandler
	httpClient  *http.Client // client of the fetch action. It connects to public addresses only.
}

// ActionHandler fefines
type ActionHandler interface {
	ValidateActions(actions []action.Action) error
	ActionFetchGet(ctx context.Context, act *action.Action, activeflowID uuid.UUID, referenceID uuid.UUID) ([]action.Action, error)
	GenerateFlowActions(ctx context.Context, actions []action.Action) ([]action.Action, error)
}

// NewActionHandler returns ActionHandler
func NewActionHandler() ActionHandler {
	return &actionHandler{
		utilHandler: utilhandler.NewUtilHandler(),
		httpClient:  netguard.NewHTTPClient(fetchTimeout),
	}
}
