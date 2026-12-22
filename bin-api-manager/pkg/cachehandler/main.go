package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_cachehandler_cachehandler.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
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

	ProvisioningTokenSet(ctx context.Context, token string, extensionID uuid.UUID, ttl time.Duration) error
	ProvisioningTokenGet(ctx context.Context, token string) (uuid.UUID, error)

	// PoppyAgentGet returns the cached identity record of a Poppy agent, or nil without an error on a miss.
	PoppyAgentGet(ctx context.Context, clientID string) (*poppy.AgentRecord, error)
	// PoppyAgentSet stores the identity record of a Poppy agent for the ttl.
	PoppyAgentSet(ctx context.Context, clientID string, rec *poppy.AgentRecord, ttl time.Duration) error
	// PoppyAssertionUse records the jti of a client assertion for the ttl. It returns false when the
	// jti of the client was recorded before.
	PoppyAssertionUse(ctx context.Context, clientID string, jti string, ttl time.Duration) (bool, error)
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
