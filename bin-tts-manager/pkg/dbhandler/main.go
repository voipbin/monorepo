//go:generate mockgen -package dbhandler -destination mock_main.go -source main.go

package dbhandler

import (
	"context"
	"database/sql"
	"errors"

	"monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"
	"monorepo/bin-tts-manager/pkg/cachehandler"

	"github.com/gofrs/uuid"
)

// ErrNotFound is returned when a requested record does not exist.
// Translated from sql.ErrNoRows / redis.Nil by single-row Get methods so
// callers can match with errors.Is regardless of the underlying driver detail.
var ErrNotFound = errors.New("record not found")

type DBHandler interface {
	StreamingCreate(ctx context.Context, s *streaming.Streaming) error
	StreamingGet(ctx context.Context, id uuid.UUID) (*streaming.Streaming, error)
	StreamingUpdate(ctx context.Context, s *streaming.Streaming) error

	SpeakingCreate(ctx context.Context, s *speaking.Speaking) error
	SpeakingGet(ctx context.Context, id uuid.UUID) (*speaking.Speaking, error)
	SpeakingGets(ctx context.Context, token string, size uint64, filters map[speaking.Field]any) ([]*speaking.Speaking, error)
	SpeakingUpdate(ctx context.Context, id uuid.UUID, fields map[speaking.Field]any) error
	SpeakingDelete(ctx context.Context, id uuid.UUID) error
	SpeakingUpdateStatus(ctx context.Context, id uuid.UUID, from []speaking.Status, to speaking.Status) (bool, error)
	SpeakingGetsByReference(ctx context.Context, referenceTypes []streaming.ReferenceType, referenceID uuid.UUID) ([]*speaking.Speaking, error)
}

type dbHandler struct {
	db    *sql.DB
	util  utilhandler.UtilHandler
	cache cachehandler.CacheHandler
}

func NewDBHandler(db *sql.DB, cache cachehandler.CacheHandler) DBHandler {
	return &dbHandler{
		db:    db,
		util:  utilhandler.NewUtilHandler(),
		cache: cache,
	}
}
