//go:generate mockgen -package dbhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

package dbhandler

import (
	"context"
	"database/sql"
	"errors"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	commonutil "monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-talk-manager/models/chat"
	"monorepo/bin-talk-manager/models/mention"
	"monorepo/bin-talk-manager/models/message"
	"monorepo/bin-talk-manager/models/participant"
	"monorepo/bin-talk-manager/models/pin"
)

// ErrNotFound is returned when a requested record does not exist.
// Translated from sql.ErrNoRows by single-row Get methods so callers can
// match with errors.Is regardless of the underlying driver detail.
var ErrNotFound = errors.New("record not found")

// DBHandler defines database operations interface
type DBHandler interface {
	// *Chat operations
	ChatCreate(ctx context.Context, t *chat.Chat) error
	ChatGet(ctx context.Context, id uuid.UUID) (*chat.Chat, error)
	ChatList(ctx context.Context, filters map[chat.Field]any, token string, size uint64) ([]*chat.Chat, error)
	ChatUpdate(ctx context.Context, id uuid.UUID, fields map[chat.Field]any) error
	ChatDelete(ctx context.Context, id uuid.UUID) error
	ChatMemberCountIncrement(ctx context.Context, chatID uuid.UUID) error
	ChatMemberCountDecrement(ctx context.Context, chatID uuid.UUID) error
	// FindDirectChatByParticipants finds an existing direct chat between exactly two participants
	FindDirectChatByParticipants(ctx context.Context, customerID uuid.UUID, ownerType1 string, ownerID1 uuid.UUID, ownerType2 string, ownerID2 uuid.UUID) (*chat.Chat, error)

	// Participant operations
	ParticipantCreate(ctx context.Context, p *participant.Participant) error
	ParticipantGet(ctx context.Context, id uuid.UUID) (*participant.Participant, error)
	ParticipantList(ctx context.Context, filters map[participant.Field]any) ([]*participant.Participant, error)
	ParticipantListByChatIDs(ctx context.Context, chatIDs []uuid.UUID) ([]*participant.Participant, error)
	ParticipantDelete(ctx context.Context, id uuid.UUID) error

	// Message operations
	MessageCreate(ctx context.Context, m *message.Message) error
	MessageCreateWithMentions(ctx context.Context, m *message.Message, mentions []*mention.Mention) error
	MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error)
	MessageList(ctx context.Context, filters map[message.Field]any, token string, size uint64) ([]*message.Message, error)
	MessageUpdate(ctx context.Context, id uuid.UUID, fields map[message.Field]any) error
	MessageDelete(ctx context.Context, id uuid.UUID) error

	// Pin operations
	PinCreate(ctx context.Context, p *pin.Pin) (*pin.Pin, error)
	PinGet(ctx context.Context, id uuid.UUID) (*pin.Pin, error)
	PinList(ctx context.Context, customerID uuid.UUID, ownerType string, ownerID uuid.UUID, targetType pin.TargetType, chatID uuid.UUID, token string, size uint64) ([]*pin.Pin, error)
	PinDelete(ctx context.Context, id, customerID uuid.UUID, ownerType string, ownerID uuid.UUID) error

	// Mention operations
	MentionList(ctx context.Context, customerID, agentID uuid.UUID, token string, size uint64) ([]*message.Message, error)

	// Reaction operations (read, change and write back; the last concurrent write wins)
	MessageAddReactionAtomic(ctx context.Context, messageID uuid.UUID, reactionJSON string) error
	MessageRemoveReactionAtomic(ctx context.Context, messageID uuid.UUID, emoji, ownerType string, ownerID uuid.UUID) error
}

// dbHandler implements DBHandler
type dbHandler struct {
	db          *sql.DB
	redis       *redis.Client
	utilHandler commonutil.UtilHandler
}

// New creates a new DBHandler
func New(db *sql.DB, redisClient *redis.Client, utilHandler commonutil.UtilHandler) DBHandler {
	return &dbHandler{
		db:          db,
		redis:       redisClient,
		utilHandler: utilHandler,
	}
}
