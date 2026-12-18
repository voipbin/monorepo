package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redis/redis/v8"
	uuid "github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/models/summary"
	"monorepo/bin-ai-manager/models/team"
)

type handler struct {
	Addr     string
	Password string
	DB       int

	Cache *redis.Client
}

// CacheHandler interface
type CacheHandler interface {
	Connect() error

	AIGet(ctx context.Context, id uuid.UUID) (*ai.AI, error)
	AISet(ctx context.Context, data *ai.AI) error

	AIcallGet(ctx context.Context, id uuid.UUID) (*aicall.AIcall, error)
	AIcallGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*aicall.AIcall, error)
	AIcallGetByPipecatcallID(ctx context.Context, transcribeID uuid.UUID) (*aicall.AIcall, error)
	AIcallSet(ctx context.Context, data *aicall.AIcall) error

	MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error)
	MessageSet(ctx context.Context, data *message.Message) error

	SummaryGet(ctx context.Context, id uuid.UUID) (*summary.Summary, error)
	SummarySet(ctx context.Context, data *summary.Summary) error

	TeamGet(ctx context.Context, id uuid.UUID) (*team.Team, error)
	TeamSet(ctx context.Context, data *team.Team) error

	// Insight AI realtime call listening (see listen.go).
	ListenAIcallIDsGet(ctx context.Context, transcribeID uuid.UUID) ([]uuid.UUID, error)
	ListenAIcallIDAdd(ctx context.Context, transcribeID uuid.UUID, aicallID uuid.UUID, ttl time.Duration) error
	ListenAIcallIDRemove(ctx context.Context, transcribeID uuid.UUID, aicallID uuid.UUID) error

	ListenConversationAIcallIDsGet(ctx context.Context, conversationID uuid.UUID) ([]uuid.UUID, error)
	ListenConversationAIcallIDAdd(ctx context.Context, conversationID uuid.UUID, aicallID uuid.UUID, ttl time.Duration) error
	ListenConversationAIcallIDRemove(ctx context.Context, conversationID uuid.UUID, aicallID uuid.UUID) error
	ListenConversationAIcallIDIsMember(ctx context.Context, conversationID uuid.UUID, aicallID uuid.UUID) (bool, error)
	ListenConversationResolverTouch(ctx context.Context, conversationID uuid.UUID, ttl time.Duration) error

	ListenPendingPush(ctx context.Context, aicallID uuid.UUID, line string, ttl time.Duration) error
	ListenPendingPopAll(ctx context.Context, aicallID uuid.UUID) ([]string, error)
	ListenPendingLen(ctx context.Context, aicallID uuid.UUID) (int64, error)

	ListenWindowPush(ctx context.Context, aicallID uuid.UUID, line string, windowSize int, ttl time.Duration) error
	ListenWindowGet(ctx context.Context, aicallID uuid.UUID) ([]string, error)

	ListenTurnTryLock(ctx context.Context, aicallID uuid.UUID, ttl time.Duration) (bool, error)
	ListenTurnCountIncr(ctx context.Context, aicallID uuid.UUID, ttl time.Duration) (int64, error)

	ListenTurnPipecatcallIDAdd(ctx context.Context, aicallID uuid.UUID, pipecatcallID uuid.UUID, ttl time.Duration) error
	ListenTurnPipecatcallIDIsMember(ctx context.Context, aicallID uuid.UUID, pipecatcallID uuid.UUID) (bool, error)

	// The per-AIcall create-or-reuse lock (design §5.2.2). A matched, symmetric
	// pair -- the key format lives in these two functions and nowhere else.
	ListenStartLockAcquire(ctx context.Context, aicallID uuid.UUID, token string, ttl time.Duration) (bool, error)
	ListenStartLockRelease(ctx context.Context, aicallID uuid.UUID, token string) error

	// Termination claim of an AIcall (see terminate.go): exactly-once effects of ProcessTerminate.
	TerminateClaimAcquire(ctx context.Context, aicallID uuid.UUID, token string, lease time.Duration) (bool, error)
	TerminateClaimExtend(ctx context.Context, aicallID uuid.UUID, token string, ttl time.Duration) error
	TerminateClaimRelease(ctx context.Context, aicallID uuid.UUID, token string) error

	ListenStateClear(ctx context.Context, aicallID uuid.UUID) error

	// Assistant Builder daily turn counter (see builder.go).
	BuilderChatCountIncr(ctx context.Context, customerID uuid.UUID, ttl time.Duration) (int64, error)
	BuilderFlowChatCountIncr(ctx context.Context, customerID uuid.UUID, ttl time.Duration) (int64, error)

	// Provider helper daily interpretation counter (see provider_helper.go).
	ProviderHelperCountIncr(ctx context.Context, customerID uuid.UUID, ttl time.Duration) (int64, error)
}

// NewHandler creates DBHandler
func NewHandler(addr string, password string, db int) CacheHandler {

	cache := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})

	h := &handler{
		Addr:     addr,
		Password: password,
		DB:       db,
		Cache:    cache,
	}

	return h
}

// Connect connects to the cache server
func (h *handler) Connect() error {
	return cachehelper.Ping(context.Background(), h.Cache)
}
