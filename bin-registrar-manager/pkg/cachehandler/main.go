package cachehandler

//go:generate mockgen -package cachehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"

	"monorepo/bin-registrar-manager/models/astaor"
	"monorepo/bin-registrar-manager/models/astauth"
	"monorepo/bin-registrar-manager/models/astcontact"
	"monorepo/bin-registrar-manager/models/astendpoint"
	"monorepo/bin-registrar-manager/models/customerdomain"
	"monorepo/bin-registrar-manager/models/extension"
	"monorepo/bin-registrar-manager/models/trunk"
)

type handler struct {
	Addr     string
	Password string
	DB       int

	Cache *redis.Client
}

// CacheHandler interface
type CacheHandler interface {
	Connect() error

	AstAORDel(ctx context.Context, id string) error
	AstAORGet(ctx context.Context, id string) (*astaor.AstAOR, error)
	AstAORSet(ctx context.Context, e *astaor.AstAOR) error

	AstAuthDel(ctx context.Context, id string) error
	AstAuthGet(ctx context.Context, id string) (*astauth.AstAuth, error)
	AstAuthSet(ctx context.Context, e *astauth.AstAuth) error

	AstContactsDel(ctx context.Context, endpoint string) error
	AstContactsGet(ctx context.Context, endpoint string) ([]*astcontact.AstContact, error)
	AstContactsSet(ctx context.Context, endpoint string, contacts []*astcontact.AstContact) error

	AstEndpointDel(ctx context.Context, id string) error
	AstEndpointGet(ctx context.Context, id string) (*astendpoint.AstEndpoint, error)
	AstEndpointSet(ctx context.Context, e *astendpoint.AstEndpoint) error

	CustomerDomainGetByRealm(ctx context.Context, realm string) (*customerdomain.CustomerDomain, error)
	CustomerDomainSet(ctx context.Context, cd *customerdomain.CustomerDomain) error
	CustomerDomainDelByRealm(ctx context.Context, realm string) error

	ExtensionGet(ctx context.Context, id uuid.UUID) (*extension.Extension, error)
	ExtensionGetByEndpointID(ctx context.Context, endpointID string) (*extension.Extension, error)
	ExtensionGetByCustomerIDANDExtension(ctx context.Context, customerID uuid.UUID, ext string) (*extension.Extension, error)
	ExtensionSet(ctx context.Context, e *extension.Extension) error

	TrunkGet(ctx context.Context, id uuid.UUID) (*trunk.Trunk, error)
	TrunkSet(ctx context.Context, e *trunk.Trunk) error
	TrunkGetByDomainName(ctx context.Context, domainName string) (*trunk.Trunk, error)
	TrunkDel(ctx context.Context, id uuid.UUID, name string) error
}

// NewHandler creates DBHandler
func NewHandler(addr string, password string, db int) CacheHandler {

	cache := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})

	h := &handler{
		Addr:     addr,
		Password: password,
		DB:       db,
		Cache:    cache,
	}

	return h
}

// Connect connects to the cache server
func (h *handler) Connect() error {
	return cachehelper.Ping(context.Background(), h.Cache)
}
