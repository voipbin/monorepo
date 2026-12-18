package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_cachehandler.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"errors"
	"time"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/models/provider"
	"monorepo/bin-route-manager/models/route"
)

type handler struct {
	Addr     string
	Password string
	DB       int

	Cache *redis.Client
}

// ErrNotFound is returned when a diagnosis key does not exist (or has expired).
var ErrNotFound = errors.New("not found in the cache")

// CacheHandler interface
type CacheHandler interface {
	Connect() error

	ProviderSet(ctx context.Context, data *provider.Provider) error
	ProviderGet(ctx context.Context, id uuid.UUID) (*provider.Provider, error)

	RouteSet(ctx context.Context, data *route.Route) error
	RouteGet(ctx context.Context, id uuid.UUID) (*route.Route, error)
	RouteDelete(ctx context.Context, id uuid.UUID) error

	// diagnosis reports. The latest pointer is per provider.
	DiagnosisSet(ctx context.Context, d *diagnosis.Diagnosis) error
	DiagnosisGet(ctx context.Context, id uuid.UUID) (*diagnosis.Diagnosis, error)
	DiagnosisLatestSet(ctx context.Context, providerID uuid.UUID, diagnosisID uuid.UUID) error
	DiagnosisLatestGet(ctx context.Context, providerID uuid.UUID) (uuid.UUID, error)

	// LockAcquire takes the lock with SET NX PX and a random token. ok is false when the lock is held.
	LockAcquire(ctx context.Context, key string, ttl time.Duration) (token string, ok bool, err error)
	// LockRelease deletes the lock only when the token is still the holder's (compare and delete).
	LockRelease(ctx context.Context, key string, token string) error
	// CounterTake takes one unit of a fixed-window counter. When the count would pass the limit the unit is
	// given back and ok is false. count is the value after the call.
	CounterTake(ctx context.Context, key string, limit int, window time.Duration) (count int64, ok bool, err error)
	// CounterRefund gives one unit back when the counter is positive.
	CounterRefund(ctx context.Context, key string) error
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
