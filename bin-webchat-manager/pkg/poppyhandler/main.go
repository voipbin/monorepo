package poppyhandler

//go:generate mockgen -package poppyhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

// list of page size
const (
	// DefaultPageSize is used when the caller gives no page size, and it is the upper bound.
	DefaultPageSize uint64 = 100
	maxPageSize     uint64 = 100
)

// PoppyHandler interface
type PoppyHandler interface {
	// Create creates a new poppy configuration. It starts active, with an unverified domain status.
	Create(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		slug string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
	) (*poppy.Poppy, error)

	// Get returns the poppy of the customer. A poppy of another customer or a deleted one is not found.
	Get(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error)

	// GetBySlug returns the active, not deleted poppy of the slug (public lookup).
	GetBySlug(ctx context.Context, slug string) (*poppy.Poppy, error)

	// List returns the not deleted poppies. The filters must carry a customer_id.
	List(ctx context.Context, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error)

	// Update replaces the descriptive fields. A nil status or blockedClientIDs keeps the stored value.
	// The slug can not be changed.
	Update(
		ctx context.Context,
		customerID uuid.UUID,
		id uuid.UUID,
		name string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
		status *poppy.Status,
		blockedClientIDs *[]string,
	) (*poppy.Poppy, error)

	// Delete soft-deletes the poppy and returns the deleted record.
	Delete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error)
}

type poppyHandler struct {
	utilHandler utilhandler.UtilHandler
	db          dbhandler.DBHandler
}

// NewPoppyHandler returns PoppyHandler interface
func NewPoppyHandler(dbHandler dbhandler.DBHandler) PoppyHandler {
	return &poppyHandler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          dbHandler,
	}
}
