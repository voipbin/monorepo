package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"sync"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redsync/redsync/v4"
	"github.com/go-redsync/redsync/v4/redis/goredis/v9"
	"github.com/gofrs/uuid"
	"github.com/redis/go-redis/v9"

	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
)

type handler struct {
	Addr     string
	Password string
	DB       int

	Cache  *redis.Client
	Locker *redsync.Redsync

	// mapMutexLock guards mapMutex. It is never held while calling redis.
	mapMutexLock sync.Mutex
	mapMutex     map[string]*redsync.Mutex
}

// CacheHandler interface
type CacheHandler interface {
	Connect() error

	ActiveflowGet(ctx context.Context, id uuid.UUID) (*activeflow.Activeflow, error)
	ActiveflowSet(ctx context.Context, cf *activeflow.Activeflow) error
	ActiveflowGetWithLock(ctx context.Context, id uuid.UUID) (*activeflow.Activeflow, error)
	ActiveflowReleaseLock(ctx context.Context, id uuid.UUID) error

	FlowDel(ctx context.Context, id uuid.UUID) error
	FlowGet(ctx context.Context, id uuid.UUID) (*flow.Flow, error)
	FlowSet(ctx context.Context, flow *flow.Flow) error

	VariableSet(ctx context.Context, t *variable.Variable) error
	VariableGet(ctx context.Context, id uuid.UUID) (*variable.Variable, error)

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

// NewHandler creates DBHandler
func NewHandler(addr string, password string, db int) CacheHandler {

	cache := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})

	// redis lock
	pool := goredis.NewPool(cache)
	locker := redsync.New(pool)

	h := &handler{
		Addr:     addr,
		Password: password,
		DB:       db,
		Cache:    cache,
		Locker:   locker,

		mapMutex: make(map[string]*redsync.Mutex),
	}

	return h
}

// Connect connects to the cache server
func (h *handler) Connect() error {
	return cachehelper.Ping(context.Background(), h.Cache)
}
