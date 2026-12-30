package linehandler

//go:generate mockgen -package linehandler -destination ./mock_linehandler.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"time"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/line/line-bot-sdk-go/v7/linebot"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
)

// HookResult contains the conversation and message created from a LINE webhook event.
type HookResult struct {
	Conversation *conversation.Conversation
	Message      *message.Message
}

// Locker is the short lock used to serialize the webhook processing of one dialog.
type Locker interface {
	HookLockTry(ctx context.Context, key string, token string, ttl time.Duration) (bool, error)
	HookLockRelease(ctx context.Context, key string, token string) error
}

const (
	// defaultBudget is the time one webhook may spend on lock waits and profile lookups. The hook
	// request is limited to 3 seconds.
	defaultBudget = 2 * time.Second
	// defaultProfileTimeout is the limit of one profile lookup.
	defaultProfileTimeout = time.Second
	// defaultLockTryTimeout is the limit of one call to the lock store.
	defaultLockTryTimeout = 200 * time.Millisecond
	defaultLockStep       = 100 * time.Millisecond
	// defaultLockTTL is longer than the storage requests made under the lock.
	defaultLockTTL = 2 * time.Minute

	// listSize is the page size of the lookups under the lock.
	listSize = 100
)

// LineHandler defines
type LineHandler interface {
	Setup(ctx context.Context, ac *account.Account) error
	Teardown(ctx context.Context, ac *account.Account) error
	Send(ctx context.Context, cv *conversation.Conversation, ac *account.Account, text string, medias []media.Media) error
	Hook(ctx context.Context, ac *account.Account, data []byte, signature string) ([]*HookResult, error)

	GetPeer(ctx context.Context, ac *account.Account, userID string) (*commonaddress.Address, error)
}

// lineHandler defines
type lineHandler struct {
	reqHandler requesthandler.RequestHandler
	locker     Locker

	// hookBaseURL is the base of the webhook address registered at LINE. hookBaseURLErr is set
	// when the configured value can not be used; no webhook is registered then.
	hookBaseURL    string
	hookBaseURLErr error

	budget         time.Duration
	profileTimeout time.Duration
	lockTryTimeout time.Duration
	lockStep       time.Duration
	lockTTL        time.Duration

	// clientOptions are added to every LINE SDK client. Tests point the SDK at a local server.
	clientOptions []linebot.ClientOption
}

// NewLineHandler returns a LineHandler. hookPublicBaseURL is the configured public address of the
// webhook receiver; see parseHookBaseURL.
func NewLineHandler(requestHandler requesthandler.RequestHandler, locker Locker, hookPublicBaseURL string, clientOptions ...linebot.ClientOption) LineHandler {
	log := logrus.WithField("func", "NewLineHandler")

	// an unusable value does not stop the service, and it is not replaced by the default
	hookBaseURL, err := parseHookBaseURL(hookPublicBaseURL)
	if err != nil {
		err = errors.Wrap(err, "invalid HOOK_PUBLIC_BASE_URL")
		log.Errorf("Invalid HOOK_PUBLIC_BASE_URL. LINE webhook registration fails until it is fixed. err: %v", err)
	} else {
		log.Infof("Using the LINE webhook base URL. base_url: %s", hookBaseURL)
	}

	return &lineHandler{
		reqHandler: requestHandler,
		locker:     locker,

		hookBaseURL:    hookBaseURL,
		hookBaseURLErr: err,

		budget:         defaultBudget,
		profileTimeout: defaultProfileTimeout,
		lockTryTimeout: defaultLockTryTimeout,
		lockStep:       defaultLockStep,
		lockTTL:        defaultLockTTL,

		clientOptions: clientOptions,
	}
}
