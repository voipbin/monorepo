package poppysession

//go:generate mockgen -package poppysession -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"net/http"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/cachehandler"

	"golang.org/x/sync/singleflight"
)

// Defaults of the lookup of an agent.
const (
	defaultFetchTimeout = 5 * time.Second
	defaultSlotWait     = 2 * time.Second
	defaultNewSlots     = 6
	defaultRefreshSlots = 2
	defaultHostSlots    = 2

	recordLifetime  = 10 * time.Minute
	failedLifetime  = 30 * time.Second
	refreshInterval = 30 * time.Second

	documentMaxBytes = 100 << 10
	keysMax          = 32
)

// Verifier verifies the credentials of a personal agent: the Poppy-Session header and the client assertion.
type Verifier interface {
	// Verify verifies the Session JWT. A failure with its cause on the agent side is a *poppy.Error with the code
	// invalid_session. poppy.ErrBusy means that this service had no free slot for the lookup of the agent.
	Verify(ctx context.Context, in *VerifyInput) (*Claims, error)
	// VerifyAssertion verifies the client assertion of the token and revocation endpoints and returns
	// its client id. A failed check is a *poppy.OAuthError; any other error says nothing about the client.
	VerifyAssertion(ctx context.Context, in *AssertionInput) (string, error)
	// ClientDocument returns the name and redirect URIs of the client metadata of an agent.
	// A failure by the agent's side is ErrClientDocument, no free lookup slot is poppy.ErrBusy.
	ClientDocument(ctx context.Context, clientID string) (*poppy.ClientDocument, error)
}

// VerifyInput is the input of Verify.
type VerifyInput struct {
	Token       string // the Poppy-Session header value
	Audience    string // the expected aud
	Method      string // the expected htm
	HTU         string // the expected htu
	AccessToken string // the credential of the Authorization header, empty when there is none

	// Precheck is called with the unverified iss and sub before the agent is looked up.
	// It returns nil or a *poppy.Error with the code invalid_session. Any other error is an internal error.
	Precheck func(clientID, userID string) error
}

// Claims are the verified claims of a Session JWT.
type Claims struct {
	ClientID  string
	UserID    string
	SessionID string
	AgentID   string

	// DelegationExpiry is the exp of the verified delegation.
	DelegationExpiry time.Time
}

// Options tune the verifier. Every zero value is the default.
type Options struct {
	Now          func() time.Time
	Client       *http.Client
	FetchTimeout time.Duration
	SlotWait     time.Duration
	NewSlots     int
	RefreshSlots int
	HostSlots    int
}

type verifier struct {
	cache  cachehandler.CacheHandler
	client *http.Client
	now    func() time.Time

	fetchTimeout time.Duration
	slotWait     time.Duration

	limit *limiter
	// clientLimit bounds the lookups of the sign-in pages, apart from the ones of limit.
	clientLimit *limiter
	group       singleflight.Group
}

// NewVerifier creates the verifier.
func NewVerifier(cache cachehandler.CacheHandler, opts Options) Verifier {
	v := &verifier{
		cache:        cache,
		client:       opts.Client,
		now:          opts.Now,
		fetchTimeout: opts.FetchTimeout,
		slotWait:     opts.SlotWait,
	}

	if v.now == nil {
		v.now = time.Now
	}
	if v.fetchTimeout <= 0 {
		v.fetchTimeout = defaultFetchTimeout
	}
	if v.slotWait <= 0 {
		v.slotWait = defaultSlotWait
	}
	if v.client == nil {
		v.client = newProductionClient(v.fetchTimeout)
	}

	newSlots, refreshSlots, hostSlots := opts.NewSlots, opts.RefreshSlots, opts.HostSlots
	if newSlots <= 0 {
		newSlots = defaultNewSlots
	}
	if refreshSlots <= 0 {
		refreshSlots = defaultRefreshSlots
	}
	if hostSlots <= 0 {
		hostSlots = defaultHostSlots
	}
	v.limit = newLimiter(newSlots, refreshSlots, hostSlots)
	v.clientLimit = newLimiter(newSlots, refreshSlots, hostSlots)

	return v
}
