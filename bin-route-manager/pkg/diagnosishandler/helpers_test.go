package diagnosishandler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/models/provider"
	"monorepo/bin-route-manager/models/route"
	"monorepo/bin-route-manager/pkg/cachehandler"
	"monorepo/bin-route-manager/pkg/dbhandler"
	"monorepo/bin-route-manager/pkg/providercallhandler"
	"monorepo/bin-route-manager/pkg/routehandler"
)

// fakeCache is an in-memory CacheHandler with the semantics of the Redis one and switches for errors.
type fakeCache struct {
	mu sync.Mutex

	reports  map[uuid.UUID]*diagnosis.Diagnosis
	latest   map[uuid.UUID]uuid.UUID
	locks    map[string]string
	counters map[string]int

	errLock    error
	errCounter error // CounterTake
	errSet     error // DiagnosisSet
	errLatest  error // DiagnosisLatestSet
	errGet     error
	errRelease error

	setCalls   int
	lockTokens int
}

func newFakeCache() *fakeCache {
	return &fakeCache{
		reports:  map[uuid.UUID]*diagnosis.Diagnosis{},
		latest:   map[uuid.UUID]uuid.UUID{},
		locks:    map[string]string{},
		counters: map[string]int{},
	}
}

func (c *fakeCache) Connect() error { return nil }
func (c *fakeCache) ProviderSet(context.Context, *provider.Provider) error {
	return nil
}
func (c *fakeCache) ProviderGet(context.Context, uuid.UUID) (*provider.Provider, error) {
	return nil, errors.New("unused")
}
func (c *fakeCache) RouteSet(context.Context, *route.Route) error { return nil }
func (c *fakeCache) RouteGet(context.Context, uuid.UUID) (*route.Route, error) {
	return nil, errors.New("unused")
}
func (c *fakeCache) RouteDelete(context.Context, uuid.UUID) error { return nil }

func (c *fakeCache) DiagnosisSet(_ context.Context, d *diagnosis.Diagnosis) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setCalls++
	if c.errSet != nil {
		return c.errSet
	}
	cp := *d
	cp.Steps = append([]diagnosis.Step{}, d.Steps...)
	for i := range cp.Steps {
		ev := map[string]any{}
		for k, v := range d.Steps[i].Evidence {
			ev[k] = v
		}
		cp.Steps[i].Evidence = ev
	}
	c.reports[d.ID] = &cp
	return nil
}

func (c *fakeCache) DiagnosisGet(_ context.Context, id uuid.UUID) (*diagnosis.Diagnosis, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errGet != nil {
		return nil, c.errGet
	}
	d, ok := c.reports[id]
	if !ok {
		return nil, cachehandler.ErrNotFound
	}
	cp := *d
	return &cp, nil
}

func (c *fakeCache) DiagnosisLatestSet(_ context.Context, providerID, diagnosisID uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errLatest != nil {
		return c.errLatest
	}
	c.latest[providerID] = diagnosisID
	return nil
}

func (c *fakeCache) DiagnosisLatestGet(_ context.Context, providerID uuid.UUID) (uuid.UUID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errGet != nil {
		return uuid.Nil, c.errGet
	}
	id, ok := c.latest[providerID]
	if !ok {
		return uuid.Nil, cachehandler.ErrNotFound
	}
	return id, nil
}

func (c *fakeCache) LockAcquire(_ context.Context, key string, _ time.Duration) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errLock != nil {
		return "", false, c.errLock
	}
	if _, held := c.locks[key]; held {
		return "", false, nil
	}
	c.lockTokens++
	token := fmt.Sprintf("token-%d", c.lockTokens)
	c.locks[key] = token
	return token, true, nil
}

func (c *fakeCache) LockRelease(_ context.Context, key, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errRelease != nil {
		return c.errRelease
	}
	if c.locks[key] == token {
		delete(c.locks, key)
	}
	return nil
}

func (c *fakeCache) CounterTake(_ context.Context, key string, limit int, _ time.Duration) (int64, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.errCounter != nil {
		return 0, false, c.errCounter
	}
	if c.counters[key]+1 > limit {
		return int64(c.counters[key]), false, nil
	}
	c.counters[key]++
	return int64(c.counters[key]), true, nil
}

func (c *fakeCache) CounterRefund(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counters[key] > 0 {
		c.counters[key]--
	}
	return nil
}

func (c *fakeCache) counter(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counters[key]
}

func (c *fakeCache) locked(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.locks[key]
	return ok
}

func (c *fakeCache) report(id uuid.UUID) *diagnosis.Diagnosis {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reports[id]
}

// fixtures. The numbers are fictional.
var (
	testCustomerID = uuid.FromStringOrNil("11111111-0000-4000-8000-000000000001")
	testProviderID = uuid.FromStringOrNil("22222222-0000-4000-8000-000000000001")
	testNumberID   = uuid.FromStringOrNil("33333333-0000-4000-8000-000000000001")
)

const (
	testDestination = "+821055550100"
	testSource      = "+821055550199"
)

type testEnv struct {
	h      *diagnosisHandler
	db     *dbhandler.MockDBHandler
	req    *requesthandler.MockRequestHandler
	pc     *providercallhandler.MockProviderCallHandler
	route  *routehandler.MockRouteHandler
	cache  *fakeCache
	cancel context.CancelFunc
	prov   *provider.Provider
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	mc := gomock.NewController(t)
	baseCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	freshCheck := time.Now()

	e := &testEnv{
		db:     dbhandler.NewMockDBHandler(mc),
		req:    requesthandler.NewMockRequestHandler(mc),
		pc:     providercallhandler.NewMockProviderCallHandler(mc),
		route:  routehandler.NewMockRouteHandler(mc),
		cache:  newFakeCache(),
		cancel: cancel,
		prov: &provider.Provider{
			ID:              testProviderID,
			Hostname:        "sip.example.com",
			Codecs:          "pcmu,pcma",
			HealthStatus:    provider.HealthStatusHealthy,
			ResultCode:      "200",
			HealthCheckedAt: &freshCheck,
		},
	}

	e.h = &diagnosisHandler{
		baseCtx:             baseCtx,
		db:                  e.db,
		cache:               e.cache,
		reqHandler:          e.req,
		providerCallHandler: e.pc,
		routeHandler:        e.route,
		signalingAddress:    "203.0.113.5:5060",
		resolver:            &stubResolver{ips: []string{"192.0.2.10"}},
		healthInterval:      30 * time.Second,
		now:                 time.Now,
		t: timing{
			deadline: 10 * time.Second,
			cleanup:  time.Second,
			stale:    8 * time.Minute,
			lockTTL:  time.Minute,

			budgetStatic:      time.Millisecond,
			budgetSignal:      time.Millisecond,
			budgetInbound:     time.Millisecond,
			budgetInviteProbe: time.Millisecond,
			budgetRealCall:    time.Millisecond,
			budgetObserve:     time.Millisecond,
			budgetHistory:     time.Millisecond,

			observeWindow: 60 * time.Millisecond,
			observePoll:   5 * time.Millisecond,

			callPoll:          2 * time.Millisecond,
			statsAfterAnswer:  0,
			hangupAfterAnswer: 40 * time.Millisecond,
			hangupAfterCreate: 80 * time.Millisecond,
			hangupWait:        20 * time.Millisecond,
		},
	}

	return e
}

// stubResolver answers like the Go resolver: the ip4 lookup returns only IPv4 addresses of ips and a "not found" DNS error when
// there is none, the ip6 lookup returns ips6.
type stubResolver struct {
	ips     []string
	ips6    []string
	err     error // the ip4 lookup fails with this error
	err6    error // the ip6 lookup fails with this error
	emptyOK bool  // the ip4 lookup answers with an empty list and no error

	networks []string // the networks that were asked, in order
}

func (s *stubResolver) LookupIP(_ context.Context, network, host string) ([]net.IP, error) {
	s.networks = append(s.networks, network)

	notFound := &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}

	if network == "ip6" {
		if s.err6 != nil {
			return nil, s.err6
		}
		res := []net.IP{}
		for _, ip := range s.ips6 {
			res = append(res, net.ParseIP(ip)) // an IPv4 text stays an IPv4 address: the code under test must drop it
		}
		if len(res) == 0 {
			return nil, notFound
		}
		return res, nil
	}

	if s.err != nil {
		return nil, s.err
	}
	if s.emptyOK {
		return []net.IP{}, nil
	}
	res := []net.IP{}
	for _, ip := range s.ips {
		if parsed := net.ParseIP(ip); parsed.To4() != nil {
			res = append(res, parsed)
		}
	}
	if len(res) == 0 {
		return nil, notFound
	}
	return res, nil
}
