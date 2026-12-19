package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redsync/redsync/v4"
	"github.com/go-redsync/redsync/v4/redis/goredis/v9"
	"github.com/gofrs/uuid"
	"github.com/redis/go-redis/v9"

	"monorepo/bin-storage-manager/models/account"
	"monorepo/bin-storage-manager/models/file"
	"monorepo/bin-storage-manager/models/recordingpeak"
)

type handler struct {
	Addr     string
	Password string
	DB       int

	Cache  *redis.Client
	Locker *redsync.Redsync

	mapMutex map[string]*redsync.Mutex
}

// CacheHandler interface
type CacheHandler interface {
	Connect() error

	AccountSet(ctx context.Context, f *account.Account) error
	AccountGet(ctx context.Context, id uuid.UUID) (*account.Account, error)

	FileSet(ctx context.Context, f *file.File) error
	FileGet(ctx context.Context, id uuid.UUID) (*file.File, error)
	FileDel(ctx context.Context, id uuid.UUID) error

	RecordingPeaksSet(ctx context.Context, recordingID uuid.UUID, peaks map[string]recordingpeak.RecordingFilePeak) error
	RecordingPeaksGet(ctx context.Context, recordingID uuid.UUID) (map[string]recordingpeak.RecordingFilePeak, error)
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
