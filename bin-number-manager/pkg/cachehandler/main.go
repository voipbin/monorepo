package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	"monorepo/bin-number-manager/models/number"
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

	NumberDel(ctx context.Context, id uuid.UUID) error
	NumberDelByNumber(ctx context.Context, num string) error
	NumberGet(ctx context.Context, id uuid.UUID) (*number.Number, error)
	NumberGetByNumber(ctx context.Context, num string) (*number.Number, error)
	NumberSet(ctx context.Context, numb *number.Number) error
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
