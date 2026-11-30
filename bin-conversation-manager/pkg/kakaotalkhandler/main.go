package kakaotalkhandler

//go:generate mockgen -package kakaotalkhandler -destination ./mock_kakaotalkhandler.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"net/http"
	"time"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
)

// ReasonPrefix is the prefix of every typed error reason of this package.
// The listen handler turns only typed errors with this prefix into a hook answer.
const ReasonPrefix = "KAKAOTALK_"

// typed error reasons
const (
	ReasonWebhookUnauthenticated = ReasonPrefix + "WEBHOOK_UNAUTHENTICATED"
	ReasonWebhookFailed          = ReasonPrefix + "WEBHOOK_FAILED"
	ReasonSessionNotOpen         = ReasonPrefix + "SESSION_NOT_OPEN"
	ReasonAccountMissing         = ReasonPrefix + "ACCOUNT_MISSING"
	ReasonAccountInvalid         = ReasonPrefix + "ACCOUNT_INVALID"
	ReasonAccountFieldInvalid    = ReasonPrefix + "ACCOUNT_FIELD_INVALID"
	ReasonTextInvalid            = ReasonPrefix + "TEXT_INVALID"
	ReasonSendRejected           = ReasonPrefix + "SEND_REJECTED"
	ReasonProviderUnavailable    = ReasonPrefix + "PROVIDER_UNAVAILABLE"
)

const (
	// defaultBaseURL is the production address of the dealer API.
	defaultBaseURL = "https://mars.ibapi.kr"

	defaultHTTPTimeout = 15 * time.Second
	defaultLockWait    = 2 * time.Second
	defaultLockStep    = 500 * time.Millisecond
	defaultLockTTL     = 60 * time.Second

	// maxResponseBytes is the limit of a dealer response body read.
	maxResponseBytes = 64 * 1024

	maxUserKeyLength   = 64
	maxSenderKeyLength = 64
	minSecretLength    = 16
	maxSecretLength    = 128
	minSecretDistinct  = 8

	// TextMaxLength is the maximum length (runes) of a plain text message.
	TextMaxLength = 1000
)

// HookResult contains the conversation and message produced from a KakaoTalk inbound message.
type HookResult struct {
	Conversation *conversation.Conversation
	Message      *message.Message
}

// KakaoTalkHandler defines the KakaoTalk counseling-talk operations.
type KakaoTalkHandler interface {
	// Setup validates the account values. It makes no network call.
	Setup(ctx context.Context, ac *account.Account) error
	// Send sends the plain text to the user and returns the message key of the dealer.
	Send(ctx context.Context, ac *account.Account, userKey string, text string, ref string) (msgKey string, err error)
	// Hook checks the webhook and stores the inbound text message.
	Hook(ctx context.Context, ac *account.Account, pathSecret string, event string, rawData []byte) ([]*HookResult, error)
}

// Locker is the short lock used to serialize the webhook processing of one user.
type Locker interface {
	HookLockTry(ctx context.Context, key string, token string, ttl time.Duration) (bool, error)
	HookLockRelease(ctx context.Context, key string, token string) error
}

type kakaotalkHandler struct {
	reqHandler requesthandler.RequestHandler
	locker     Locker

	baseURL    string
	httpClient *http.Client

	lockWait time.Duration
	lockStep time.Duration
	lockTTL  time.Duration
}

// NewKakaoTalkHandler returns a new KakaoTalkHandler.
func NewKakaoTalkHandler(reqHandler requesthandler.RequestHandler, locker Locker) KakaoTalkHandler {
	return &kakaotalkHandler{
		reqHandler: reqHandler,
		locker:     locker,

		baseURL:    defaultBaseURL,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},

		lockWait: defaultLockWait,
		lockStep: defaultLockStep,
		lockTTL:  defaultLockTTL,
	}
}
