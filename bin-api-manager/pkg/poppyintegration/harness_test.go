// Package poppyintegration runs the Poppy sign-in of bin-api-manager against the real sign-in
// storage of bin-webchat-manager in one process. It holds tests only.
//
// The message broker is in memory, so requests travel through the real RPC client and the real
// listen handler. Replaced are the text message service, the domain check, the servers below the
// handlers (MySQL, Redis), the lookup of the agent documents (they are put into the cache) and the
// rate limit middleware of the routes.
package poppyintegration

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3" // the database of the webchat storage
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/pkg/cachehandler"
	"monorepo/bin-api-manager/pkg/servicehandler"
	"monorepo/bin-api-manager/server"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/secretcrypto"
	"monorepo/bin-common-handler/pkg/sockhandler"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wccachehandler "monorepo/bin-webchat-manager/pkg/cachehandler"
	wcdbhandler "monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/domaincheckhandler"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
	"monorepo/bin-webchat-manager/pkg/listenhandler"
	"monorepo/bin-webchat-manager/pkg/poppyhandler"
	"monorepo/bin-webchat-manager/pkg/signinhandler"
)

const (
	publicBaseURL = "https://api.example.net"
	domain        = "example.com"

	scopeRead   = "orders.read"
	scopeCancel = "orders.cancel"

	schemaDir = "../../../bin-webchat-manager/scripts/database_scripts_test"
)

// the address parts of the configuration of the running fixture. The tests do not run in parallel.
var (
	poppyPathID string // the id in the public paths
	issuer      string
)

var regSMSCode = regexp.MustCompile(`\b[0-9]{6}\b`)

// bus is the message broker of the test: it delivers the requests of the RPC client to the listen
// handler of the webchat service and captures the text messages. Every request and response is
// copied through JSON, as on the real broker. Methods that are not implemented here panic.
type bus struct {
	sockhandler.SockHandler

	consumers chan sock.CbMsgRPC

	mu         sync.Mutex
	webchat    sock.CbMsgRPC
	texts      map[string]textMessage // the last message per destination
	unexpected []string
}

type textMessage struct {
	source string
	text   string
}

func (b *bus) QueueCreate(string, string) error { return nil }

func (b *bus) ConsumeRPC(_ context.Context, _ string, _ string, _ bool, _ bool, _ bool, _ int, cb sock.CbMsgRPC) error {
	b.consumers <- cb
	return nil
}

func (b *bus) RequestPublish(_ context.Context, queue string, req *sock.Request) (*sock.Response, error) {
	var in sock.Request
	if err := jsonCopy(req, &in); err != nil {
		return nil, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	switch {
	case queue == string(commonoutline.QueueNameWebchatRequest) && b.webchat != nil:
		res, err := b.webchat(&in)
		if err != nil {
			return nil, err
		}
		var out sock.Response
		if errCopy := jsonCopy(res, &out); errCopy != nil {
			return nil, errCopy
		}
		return &out, nil

	case queue == string(commonoutline.QueueNameMessageRequest) && in.Method == sock.RequestMethodPost && in.URI == "/v1/messages/redacted":
		var msg struct {
			Source struct {
				Target string `json:"target"`
			} `json:"source"`
			Destinations []struct {
				Target string `json:"target"`
			} `json:"destinations"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(in.Data, &msg); err != nil {
			return nil, fmt.Errorf("could not read the text message request. err: %w", err)
		}
		if len(msg.Destinations) != 1 {
			return nil, fmt.Errorf("a text message with %d destinations", len(msg.Destinations))
		}
		b.texts[msg.Destinations[0].Target] = textMessage{source: msg.Source.Target, text: msg.Text}
		return &sock.Response{StatusCode: 200, DataType: "application/json", Data: json.RawMessage(`{}`)}, nil
	}

	b.unexpected = append(b.unexpected, fmt.Sprintf("%s %s %s", queue, in.Method, in.URI))

	return &sock.Response{StatusCode: 500}, nil
}

func jsonCopy(src any, dst any) error {
	raw, err := json.Marshal(src)
	if err != nil {
		return err
	}

	return json.Unmarshal(raw, dst)
}

// The RPC client registers its metrics once per process, so there is one client and one bus. Each
// fixture puts its own webchat service behind the bus. The tests do not run in parallel.
var (
	theBus     = &bus{consumers: make(chan sock.CbMsgRPC, 1)}
	rpcClient  requesthandler.RequestHandler
	rpcClients sync.Once
)

type fixture struct {
	bus     *bus
	service servicehandler.ServiceHandler
	router  *gin.Engine
	cache   cachehandler.CacheHandler

	customerID   uuid.UUID
	poppyID      uuid.UUID
	sourceNumber string

	agent      *agent
	otherAgent *agent

	phones int
}

// newFixture starts both services with one configuration that has sign-in on.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	mc := gomock.NewController(t)

	// no request goes to the storage service; the variable lets its client start without credentials
	t.Setenv("STORAGE_EMULATOR_HOST", "127.0.0.1:1")

	// webchat service
	db := newDatabase(t)
	webchatRedis := miniredis.RunT(t)
	webchatCache := wccachehandler.NewHandler(webchatRedis.Addr(), "", 0)
	if err := webchatCache.Connect(); err != nil {
		t.Fatalf("could not connect the webchat cache. err: %v", err)
	}
	wcdb := wcdbhandler.NewHandler(db, webchatCache)

	encryption, err := secretcrypto.New("1:" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	if err != nil {
		t.Fatalf("could not create the encryption key. err: %v", err)
	}
	keys := keyhandler.NewKeyHandler(wcdb, encryption)

	domainCheck := domaincheckhandler.NewMockDomainCheckHandler(mc)
	domainCheck.EXPECT().Check(gomock.Any(), domain, gomock.Any(), gomock.Any()).
		Return(&wcpoppy.DomainCheck{Domain: domain, Verified: true}).AnyTimes()

	poppies := poppyhandler.NewPoppyHandler(wcdb, domainCheck, keys, publicBaseURL)
	signins := signinhandler.NewSigninHandler(wcdb, keys, publicBaseURL)

	theBus.mu.Lock()
	theBus.webchat, theBus.texts, theBus.unexpected = nil, map[string]textMessage{}, nil
	theBus.mu.Unlock()

	listener := listenhandler.NewListenHandler(theBus, nil, nil, nil, poppies, signins)
	if err := listener.Run(string(commonoutline.QueueNameWebchatRequest), ""); err != nil {
		t.Fatalf("could not run the listen handler. err: %v", err)
	}
	select {
	case cb := <-theBus.consumers:
		theBus.mu.Lock()
		theBus.webchat = cb
		theBus.mu.Unlock()
	case <-time.After(10 * time.Second):
		t.Fatalf("the listen handler did not start to consume")
	}
	t.Cleanup(func() {
		theBus.mu.Lock()
		defer theBus.mu.Unlock()
		if len(theBus.unexpected) > 0 {
			t.Errorf("unexpected requests to other services: %v", theBus.unexpected)
		}
	})

	// api service
	apiRedis := miniredis.RunT(t)
	cache := cachehandler.NewHandler(apiRedis.Addr(), "", 0)
	if err := cache.Connect(); err != nil {
		t.Fatalf("could not connect the api cache. err: %v", err)
	}
	rpcClients.Do(func() {
		rpcClient = requesthandler.NewRequestHandler(theBus, commonoutline.ServiceNameAPIManager)
	})
	service, err := servicehandler.NewServiceHandler(ctx, rpcClient, nil, cache, nil, "test-project", "test-bucket", "test-jwt-key", publicBaseURL)
	if err != nil {
		t.Fatalf("could not create the service handler. err: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	pass := func(c *gin.Context) {}
	public := server.NewPoppyPublicServer(service)
	public.RegisterRoutes(router, pass)
	public.RegisterSignInRoutes(router, pass)

	f := &fixture{
		bus:        theBus,
		service:    service,
		router:     router,
		cache:      cache,
		customerID: uuid.Must(uuid.NewV4()),
	}
	f.sourceNumber = f.phone()
	f.poppyID = createPoppy(t, poppies, f.customerID, f.sourceNumber)
	poppyPathID = f.poppyID.String()
	issuer = publicBaseURL + "/poppies/" + poppyPathID
	f.agent = newAgent(t, cache, "https://localhost/agent.json")
	f.otherAgent = newAgent(t, cache, "https://localhost/other-agent.json")

	return f
}

// newDatabase returns an empty sqlite database with the test schema of the webchat service.
func newDatabase(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	files, err := filepath.Glob(filepath.Join(schemaDir, "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("could not find the schema files. err: %v", err)
	}
	for _, file := range files {
		contents, errRead := os.ReadFile(filepath.Clean(file))
		if errRead != nil {
			t.Fatalf("could not read the schema. err: %v", errRead)
		}
		if _, errExec := db.ExecContext(context.Background(), string(contents)); errExec != nil {
			t.Fatalf("could not apply the schema %s. err: %v", file, errExec)
		}
	}

	return db
}

// createPoppy creates a configuration with a verified domain, sign-in on and two scopes.
func createPoppy(t *testing.T, poppies poppyhandler.PoppyHandler, customerID uuid.UUID, sourceNumber string) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	p, err := poppies.Create(ctx, customerID, "Acme", "", "", []string{domain}, uuid.Nil, uuid.Nil)
	if err != nil {
		t.Fatalf("could not create the poppy. err: %v", err)
	}

	personal, enabled := true, true
	scopes := []wcpoppy.Scope{
		{Name: scopeRead, Description: "Read orders", Risk: wcpoppy.ScopeRiskLow, ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesNone, PersonalData: &personal}},
		{Name: scopeCancel, Description: "Cancel orders", Risk: wcpoppy.ScopeRiskLow, ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesReversible, PersonalData: &personal}},
	}
	change := wcpoppy.SignInChange{Enabled: &enabled, SourceNumber: &sourceNumber, Scopes: &scopes}
	if _, err := poppies.Update(ctx, customerID, p.ID, "Acme", "", "", []string{domain}, uuid.Nil, uuid.Nil, nil, nil, change); err != nil {
		t.Fatalf("could not turn sign-in on. err: %v", err)
	}

	if _, err := poppies.DomainCheck(ctx, customerID, p.ID); err != nil {
		t.Fatalf("could not check the domain. err: %v", err)
	}

	return p.ID
}

// phone returns a new fictitious phone number. The resend limit counts per number.
func (f *fixture) phone() string {
	f.phones++

	return fmt.Sprintf("+1555010%04d", f.phones)
}

// smsCode returns the code of the text message sent to the number from the configured number.
func (f *fixture) smsCode(t *testing.T, phone string) string {
	t.Helper()

	f.bus.mu.Lock()
	defer f.bus.mu.Unlock()

	msg := f.bus.texts[phone]
	code := regSMSCode.FindString(msg.text)
	if code == "" {
		t.Fatalf("no code was sent to the number")
	}
	if msg.source != f.sourceNumber {
		t.Errorf("the code was sent from the wrong number. got: %s, expect: %s", msg.source, f.sourceNumber)
	}

	return code
}
