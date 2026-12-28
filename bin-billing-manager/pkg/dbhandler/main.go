package dbhandler

//go:generate mockgen -package dbhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-billing-manager/models/account"
	"monorepo/bin-billing-manager/models/billing"
	"monorepo/bin-billing-manager/models/failedevent"
	"monorepo/bin-billing-manager/pkg/cachehandler"
)

// DBHandler interface for billing_manager database handle
type DBHandler interface {
	AccountCreate(ctx context.Context, c *account.Account) error
	AccountGet(ctx context.Context, id uuid.UUID) (*account.Account, error)
	AccountList(ctx context.Context, size uint64, token string, filters map[account.Field]any) ([]*account.Account, error)
	AccountListByCustomerID(ctx context.Context, customerID uuid.UUID, size uint64, token string) ([]*account.Account, error)
	AccountUpdate(ctx context.Context, id uuid.UUID, fields map[account.Field]any) error
	AccountAddBalance(ctx context.Context, accountID uuid.UUID, amount int64) error
	AccountSubtractBalance(ctx context.Context, accountID uuid.UUID, amount int64) error
	AccountSubtractBalanceWithCheck(ctx context.Context, accountID uuid.UUID, amount int64) error
	AccountTopUpTokens(ctx context.Context, accountID uuid.UUID, customerID uuid.UUID, tokenAmount int64, planType string) (bool, error)
	AccountAddTokens(ctx context.Context, accountID uuid.UUID, amount int64) error
	AccountSubtractTokens(ctx context.Context, accountID uuid.UUID, amount int64) error
	AccountSubtractTokensWithCheck(ctx context.Context, accountID uuid.UUID, amount int64) error
	AccountDelete(ctx context.Context, id uuid.UUID) error
	AccountSetStatus(ctx context.Context, id uuid.UUID, status account.Status) error

	// Paddle query methods
	AccountGetByPaddleSubscriptionID(ctx context.Context, paddleSubscriptionID string) (*account.Account, error)
	BillingGetByIdempotencyKey(ctx context.Context, idempotencyKey uuid.UUID) (*billing.Billing, error)

	// Paddle atomic transaction methods — each atomically performs the balance/token change
	// AND creates a billing record in a single SQL transaction (no double-ledger).
	AccountPaddleAddCredit(ctx context.Context, accountID uuid.UUID, amountMicros int64, customerID uuid.UUID, idempotencyKey uuid.UUID) error
	AccountPaddleSubtractCredit(ctx context.Context, accountID uuid.UUID, amountMicros int64, customerID uuid.UUID, idempotencyKey uuid.UUID) error
	AccountPaddleTopUpTokens(ctx context.Context, accountID uuid.UUID, customerID uuid.UUID, tokenAmount int64, planType string, txnType billing.TransactionType, idempotencyKey uuid.UUID) error

	BillingCreate(ctx context.Context, c *billing.Billing) error
	BillingGet(ctx context.Context, id uuid.UUID) (*billing.Billing, error)
	BillingGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*billing.Billing, error)
	BillingGetByReferenceTypeAndID(ctx context.Context, referenceType billing.ReferenceType, referenceID uuid.UUID) (*billing.Billing, error)
	BillingList(ctx context.Context, size uint64, token string, filters map[billing.Field]any) ([]*billing.Billing, error)
	BillingUpdate(ctx context.Context, id uuid.UUID, fields map[billing.Field]any) error
	BillingSetStatusEnd(ctx context.Context, id uuid.UUID, billableUnits int, usageDuration int, amountToken int64, amountCredit int64, balanceTokenSnapshot int64, balanceCreditSnapshot int64, tmBillingEnd *time.Time) error
	BillingConsumeAndRecord(ctx context.Context, bill *billing.Billing, accountID uuid.UUID, billableUnits int, usageDuration int, costInfo billing.CostInfo, tmBillingEnd *time.Time) (*billing.Billing, error)
	BillingSetStatus(ctx context.Context, id uuid.UUID, status billing.Status) error
	BillingDelete(ctx context.Context, id uuid.UUID) error

	FailedEventCreate(ctx context.Context, c *failedevent.FailedEvent) error
	FailedEventListPendingRetry(ctx context.Context, now time.Time) ([]*failedevent.FailedEvent, error)
	FailedEventUpdate(ctx context.Context, id uuid.UUID, fields map[failedevent.Field]any) error
	FailedEventDelete(ctx context.Context, id uuid.UUID) error
}

// handler database handler
type handler struct {
	utilHandler utilhandler.UtilHandler
	db          *sql.DB
	cache       cachehandler.CacheHandler
}

// handler errors
var (
	ErrNotFound            = errors.New("record not found")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrDuplicateKey        = errors.New("duplicate key")
	ErrAlreadyEnded        = errors.New("billing already ended")
)

// NewHandler creates DBHandler
func NewHandler(db *sql.DB, cache cachehandler.CacheHandler) DBHandler {
	h := &handler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          db,
		cache:       cache,
	}
	return h
}
