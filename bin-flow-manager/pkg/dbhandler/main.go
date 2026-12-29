package dbhandler

//go:generate mockgen -package dbhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/cachehandler"
)

// DBHandler interface for call_manager database handle
type DBHandler interface {

	// activeflow
	ActiveflowCreate(ctx context.Context, af *activeflow.Activeflow) error
	ActiveflowGet(ctx context.Context, id uuid.UUID) (*activeflow.Activeflow, error)
	ActiveflowUpdate(ctx context.Context, id uuid.UUID, fields map[activeflow.Field]any) error
	ActiveflowDelete(ctx context.Context, id uuid.UUID) error
	ActiveflowList(ctx context.Context, token string, size uint64, filters map[activeflow.Field]any) ([]*activeflow.Activeflow, error)
	ActiveflowGetWithLock(ctx context.Context, id uuid.UUID) (*activeflow.Activeflow, error)
	ActiveflowReleaseLock(ctx context.Context, id uuid.UUID) error

	// flow
	FlowCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)
	FlowCreate(ctx context.Context, f *flow.Flow) error
	FlowDelete(ctx context.Context, id uuid.UUID) error
	FlowGet(ctx context.Context, id uuid.UUID) (*flow.Flow, error)
	FlowList(ctx context.Context, token string, size uint64, filters map[flow.Field]any) ([]*flow.Flow, error)
	FlowSetToCache(ctx context.Context, f *flow.Flow) error
	FlowUpdate(ctx context.Context, id uuid.UUID, fields map[flow.Field]any) error

	VariableCreate(ctx context.Context, t *variable.Variable) error
	VariableGet(ctx context.Context, id uuid.UUID) (*variable.Variable, error)
	VariableUpdate(ctx context.Context, t *variable.Variable) error

	// verification (cache only)
	VerificationReserve(ctx context.Context, p *verification.ReserveParams) (*verification.Reserved, error)
	VerificationCancel(ctx context.Context, p *verification.ReserveParams, refund bool) (bool, error)
	VerificationVerify(ctx context.Context, conversationID uuid.UUID, code string, formatOK bool, now time.Time) (*verification.Verified, error)
	VerificationStatusGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.Status, error)
	VerificationProgressGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.Progress, error)
	VerificationAttempt(ctx context.Context, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.Verified, error)
	VerificationFail(ctx context.Context, conversationID uuid.UUID, reason string, dropState bool) (bool, error)
	VerificationFailureGet(ctx context.Context, conversationID uuid.UUID) (string, error)
	VerificationEmailAttempt(ctx context.Context, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.EmailVerified, error)
	VerificationEmailProgressGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.EmailProgress, error)
	VerificationEmailFail(ctx context.Context, conversationID uuid.UUID, reason string, dropState bool) (bool, error)
	VerificationEmailFailureGet(ctx context.Context, conversationID uuid.UUID) (string, error)
	VerificationAISessionGet(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID) (*verification.AISession, error)
	VerificationAISessionSet(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, s *verification.AISession) error
	VerificationAIDigitAdd(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64, digit string, now time.Time) (verification.DigitResult, error)
	VerificationAIDigitClaim(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64) (string, error)
	VerificationAIDigitRelease(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64) error
}

// handler database handler
type handler struct {
	util  utilhandler.UtilHandler
	db    *sql.DB
	cache cachehandler.CacheHandler
}

// handler errors
var (
	ErrNotFound = errors.New("record not found")
)

// NewHandler creates DBHandler
func NewHandler(db *sql.DB, cache cachehandler.CacheHandler) DBHandler {
	h := &handler{
		util:  utilhandler.NewUtilHandler(),
		db:    db,
		cache: cache,
	}
	return h
}
