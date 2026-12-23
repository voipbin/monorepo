package dbhandler

//go:generate mockgen -package dbhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	context "context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	uuid "github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/message"
	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/models/session"
	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/models/widget"
	"monorepo/bin-webchat-manager/pkg/cachehandler"
)

// DBHandler interface
type DBHandler interface {
	// Widget operations
	WidgetCreate(ctx context.Context, w *widget.Widget) error
	WidgetGet(ctx context.Context, id uuid.UUID) (*widget.Widget, error)
	WidgetList(ctx context.Context, size uint64, token string, filters map[widget.Field]any) ([]*widget.Widget, error)
	WidgetUpdate(ctx context.Context, id uuid.UUID, fields map[widget.Field]any) error
	WidgetDelete(ctx context.Context, id uuid.UUID) error

	// Poppy operations
	PoppyCreate(ctx context.Context, p *poppy.Poppy) error
	PoppyGet(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error)
	PoppyGetFresh(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error)
	PoppyGetActiveBySlug(ctx context.Context, slug string) (*poppy.Poppy, error)
	PoppyGetActiveByID(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error)
	PoppyListDomainCheckDue(ctx context.Context, before *time.Time, limit uint64) ([]*poppy.Poppy, error)
	PoppyUpdateDomainCheck(ctx context.Context, id uuid.UUID, baseTMUpdate *time.Time, status poppy.DomainStatus, checkedAt *time.Time) (bool, error)
	PoppyList(ctx context.Context, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error)
	PoppyUpdate(ctx context.Context, id uuid.UUID, fields map[poppy.Field]any) error
	PoppyUpdateIfUnchanged(ctx context.Context, id uuid.UUID, baseTMUpdate *time.Time, fields map[poppy.Field]any) (bool, error)
	PoppyDelete(ctx context.Context, id uuid.UUID) error

	// Poppy signing key operations
	PoppyKeyCreate(ctx context.Context, k *signin.Key) error
	PoppyKeyList(ctx context.Context, poppyID uuid.UUID) ([]*signin.Key, error)
	PoppyKeyListAll(ctx context.Context) ([]*signin.Key, error)
	PoppyKeyDelete(ctx context.Context, ids []uuid.UUID) error
	PoppyKeyUpdateEncryption(ctx context.Context, id uuid.UUID, oldVersion int, ciphertext []byte, version int) (bool, error)
	PoppyKeyCleanup(ctx context.Context, supersededBefore time.Time, deletedBefore time.Time) error

	// Poppy grant store operations
	SigninGrantGet(ctx context.Context, id uuid.UUID) (*signin.Grant, error)
	SigninGrantRevoke(ctx context.Context, id uuid.UUID) error
	SigninGrantRevokeByPoppy(ctx context.Context, poppyID uuid.UUID) (int64, error)
	SigninAuthorizationCodeCreate(ctx context.Context, g *signin.Grant, c *signin.AuthorizationCode) error
	SigninAuthorizationCodeGet(ctx context.Context, codeHash []byte) (*signin.AuthorizationCode, error)
	SigninDeviceCodeCreate(ctx context.Context, c *signin.DeviceCode) error
	SigninDeviceCodeGet(ctx context.Context, deviceCodeHash []byte) (*signin.DeviceCode, error)
	SigninDeviceCodeGetByUserCode(ctx context.Context, poppyID uuid.UUID, userCodeHash []byte) (*signin.DeviceCode, error)
	SigninDeviceCodeApprove(ctx context.Context, deviceCodeHash []byte, g *signin.Grant) (bool, error)
	SigninDeviceCodeDeny(ctx context.Context, deviceCodeHash []byte) (bool, error)
	SigninDeviceCodePollMark(ctx context.Context, deviceCodeHash []byte, notAfter time.Time) (bool, error)
	SigninRefreshTokenGet(ctx context.Context, tokenHash []byte) (*signin.RefreshToken, error)
	SigninExchange(ctx context.Context, e *SigninExchange) (SigninExchangeResult, error)
	SigninCleanup(ctx context.Context, before time.Time) error

	// Session operations
	SessionCreate(ctx context.Context, s *session.Session) error
	SessionGet(ctx context.Context, id uuid.UUID) (*session.Session, error)
	SessionList(ctx context.Context, size uint64, token string, filters map[session.Field]any) ([]*session.Session, error)
	SessionUpdate(ctx context.Context, id uuid.UUID, fields map[session.Field]any) error
	SessionDelete(ctx context.Context, id uuid.UUID) error

	// Message operations
	MessageCreate(ctx context.Context, m *message.Message) error
	MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error)
	MessageList(ctx context.Context, size uint64, token string, filters map[message.Field]any) ([]*message.Message, error)
	MessageDelete(ctx context.Context, id uuid.UUID) error
}

// handler database handler
type handler struct {
	utilHandler utilhandler.UtilHandler
	db          *sql.DB
	cache       cachehandler.CacheHandler
}

// handler errors
var (
	ErrNotFound = errors.New("record not found")
)

// IsErrDuplicate reports whether err represents a duplicate-key/unique-constraint
// violation. MySQL reports this as error 1062 ("Duplicate entry"); the test
// suite's SQLite driver reports "UNIQUE constraint failed".
//
// Mirrors bin-ai-manager/pkg/dbhandler.IsErrDuplicate. It matches on the driver
// string, which works because the create paths wrap with %v and keep it. Do not
// replace the wrap with a bare sentinel at the db layer -- that is how the
// equivalent helper's consumers in bin-ai-manager would silently stop matching.
//
// Deliberately not implemented as a SessionGet pre-check: that would leak
// whether an id exists in another tenant.
func IsErrDuplicate(err error) bool {
	if err == nil {
		return false
	}

	errStr := err.Error()
	return strings.Contains(errStr, "Duplicate entry") || strings.Contains(errStr, "UNIQUE constraint failed")
}

// NewHandler creates DBHandler
func NewHandler(db *sql.DB, cache cachehandler.CacheHandler) DBHandler {
	h := &handler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          db,
		cache:       cache,
	}
	return h
}
