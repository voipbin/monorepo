package poppyhandler

//go:generate mockgen -package poppyhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/domaincheckhandler"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
)

// list of page size
const (
	// DefaultPageSize is used when the caller gives no page size, and it is the upper bound.
	DefaultPageSize uint64 = 100
	maxPageSize     uint64 = 100
)

// PoppyHandler interface
type PoppyHandler interface {
	// Create creates a new poppy configuration. It starts active, with an unverified domain status. Of
	// signIn only the switches and the source number are taken.
	Create(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
		signIn poppy.SignInChange,
	) (*poppy.Poppy, error)

	// Get returns the poppy of the customer. A poppy of another customer or a deleted one is not found.
	Get(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error)

	// GetFresh is Get on the row read from the database, not the cache.
	GetFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error)

	// List returns the not deleted poppies. The filters must carry a customer_id.
	List(ctx context.Context, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error)

	// Update replaces the descriptive fields. A nil status or blockedClientIDs keeps the stored value,
	// and so does a nil field of signIn.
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
		signIn poppy.SignInChange,
	) (*poppy.Poppy, error)

	// SigningKeyRotate stores a new signing key of the issuer. With revokePrevious the earlier keys
	// are deleted at once. It works for an inactive poppy too.
	SigningKeyRotate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, revokePrevious bool) (*signin.KeyRotation, error)

	// GrantsRevoke ends every sign-in of the poppy. It works for an inactive poppy too.
	GrantsRevoke(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*signin.GrantsRevocation, error)

	// Delete soft-deletes the poppy and returns the deleted record.
	Delete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error)

	// DocumentsGenerate returns the two documents the customer publishes on one of the domains of the poppy.
	DocumentsGenerate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, domain string) (*poppy.Documents, error)

	// PublicDocuments returns the documents of one domain of the active poppy of the id, without a
	// customer. Every refusal is dbhandler.ErrNotFound.
	PublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*poppy.Documents, error)

	// DomainCheck checks the domains of the poppy now and stores the result.
	DomainCheck(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.DomainCheckResult, error)

	// PublicState tells whether the active poppy of the id may be served by a public route.
	PublicState(ctx context.Context, id uuid.UUID) (*poppy.PublicState, error)

	// DomainCheckRun checks the domains of the poppies that are due. The periodic job calls it.
	DomainCheckRun(ctx context.Context)

	// DomainCheckRunAfterImport checks right after the data import: the due poppies and every one that is
	// not verified.
	DomainCheckRunAfterImport(ctx context.Context)
}

// limits of the domain check
const (
	// domainCheckInterval is how long a check result is not repeated by the periodic job.
	domainCheckInterval = time.Hour

	// domainCheckValidity is how long a verified result allows serving: three intervals.
	domainCheckValidity = 3 * domainCheckInterval

	// domainCheckBatchSize is the number of poppies one pass of the periodic job checks at most.
	domainCheckBatchSize uint64 = 100

	// domainCheckPoppyTimeout is the time limit of the periodic check of one poppy.
	domainCheckPoppyTimeout = 30 * time.Second

	// domainCheckOnDemandTimeout is the time limit of an on-demand check. It is shorter than the RPC timeout of the caller.
	domainCheckOnDemandTimeout = 25 * time.Second

	// domainCheckMinInterval is the shortest time between two on-demand checks of one poppy.
	domainCheckMinInterval = 30 * time.Second

	// domainCheckOnDemandSlots is the number of on-demand checks that run at the same time in one instance.
	domainCheckOnDemandSlots = 3
)

type poppyHandler struct {
	utilHandler utilhandler.UtilHandler
	db          dbhandler.DBHandler
	domainCheck domaincheckhandler.DomainCheckHandler
	keys        keyhandler.KeyHandler
	issuerBase  string        // normalized base URL of the issuers, empty when the configured URL is not usable
	checkSlots  chan struct{} // limits the on-demand checks that run at the same time
}

// NewPoppyHandler returns PoppyHandler interface. publicBaseURL is the public address of Poppy:
// the issuers of the poppies are below it. A poppy can not be verified or served when it is not usable.
func NewPoppyHandler(dbHandler dbhandler.DBHandler, domainCheckHandler domaincheckhandler.DomainCheckHandler, keyHandler keyhandler.KeyHandler, publicBaseURL string) PoppyHandler {
	return &poppyHandler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          dbHandler,
		domainCheck: domainCheckHandler,
		keys:        keyHandler,
		issuerBase:  poppy.ParseIssuerBase(publicBaseURL),
		checkSlots:  make(chan struct{}, domainCheckOnDemandSlots),
	}
}
