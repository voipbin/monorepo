package customerhandler

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-customer-manager/models/accesskey"
	"monorepo/bin-customer-manager/models/customer"
	"monorepo/bin-customer-manager/pkg/accesskeyhandler"
	"monorepo/bin-customer-manager/pkg/cachehandler"
	"monorepo/bin-customer-manager/pkg/dbhandler"
)

// secretFixture is a fake signing secret planted in every customer of these tests.
const secretFixture = "fake-signing-secret-0123456789"

// eventCapture holds what a handler handed to PublishEvent, marshaled at the time of the call.
type eventCapture struct {
	called bool
	data   any
	raw    []byte
}

// wantEvent is one event a test case expects.
type wantEvent struct {
	eventType string
	// customer is the customer the event must describe (the secret is expected to be left out).
	customer *customer.Customer
	// headless is set for the customer_created wrapper only.
	headless *bool
}

type publishEnv struct {
	h          *customerHandler
	ctx        context.Context
	mockUtil   *utilhandler.MockUtilHandler
	mockReq    *requesthandler.MockRequestHandler
	mockDB     *dbhandler.MockDBHandler
	mockCache  *cachehandler.MockCacheHandler
	mockNotify *notifyhandler.MockNotifyHandler
	mockAK     *accesskeyhandler.MockAccesskeyHandler
	captures   map[string]*eventCapture
}

func newPublishEnv(t *testing.T) *publishEnv {
	mc := gomock.NewController(t)

	e := &publishEnv{
		ctx:        context.Background(),
		mockUtil:   utilhandler.NewMockUtilHandler(mc),
		mockReq:    requesthandler.NewMockRequestHandler(mc),
		mockDB:     dbhandler.NewMockDBHandler(mc),
		mockCache:  cachehandler.NewMockCacheHandler(mc),
		mockNotify: notifyhandler.NewMockNotifyHandler(mc),
		mockAK:     accesskeyhandler.NewMockAccesskeyHandler(mc),
		captures:   map[string]*eventCapture{},
	}
	e.h = &customerHandler{
		utilHandler:      e.mockUtil,
		reqHandler:       e.mockReq,
		db:               e.mockDB,
		cache:            e.mockCache,
		notifyHandler:    e.mockNotify,
		accesskeyHandler: e.mockAK,
	}

	return e
}

// expectPublish expects one PublishEvent of the type and marshals its payload at the time of the call.
func (e *publishEnv) expectPublish(t *testing.T, eventType string) {
	t.Helper()

	c := &eventCapture{}
	e.captures[eventType] = c
	e.mockNotify.EXPECT().PublishEvent(gomock.Any(), eventType, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, data any) {
			raw, err := json.Marshal(data)
			if err != nil {
				t.Errorf("Could not marshal the event data. err: %v", err)
			}
			c.called = true
			c.data = data
			c.raw = raw
		},
	)
}

// newFixtureCustomer returns a customer with every field filled, including the signing secret.
func newFixtureCustomer(id string, status customer.Status) *customer.Customer {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	updated := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

	return &customer.Customer{
		ID:                         uuid.FromStringOrNil(id),
		Name:                       "fixture name",
		Detail:                     "fixture detail",
		Email:                      "fixture@example.com",
		PhoneNumber:                "+15550100",
		Address:                    "fixture address",
		WebhookMethod:              customer.WebhookMethodPost,
		WebhookURI:                 "https://example.com/hook",
		WebhookSecret:              secretFixture,
		BillingAccountID:           uuid.FromStringOrNil("b1111111-0000-4000-8000-000000000001"),
		EmailVerified:              true,
		Status:                     status,
		IdentityVerificationStatus: customer.IdentityVerificationStatusNone,
		Metadata:                   customer.Metadata{RTPDebug: true},
		TMCreate:                   &created,
		TMUpdate:                   &updated,
	}
}

func boolPtr(b bool) *bool {
	return &b
}

// toMap converts a value to the generic JSON object an event subscriber would see.
func toMap(t *testing.T, v any) map[string]any {
	t.Helper()

	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Could not marshal. err: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Could not unmarshal. err: %v", err)
	}

	return m
}

// assertEvent checks the JSON of a published event against the customer it must describe.
func assertEvent(t *testing.T, c *eventCapture, w wantEvent, kept *customer.Customer) {
	t.Helper()

	if !c.called {
		t.Fatalf("The event was not published. type: %s", w.eventType)
	}

	// the secret value is nowhere in the event
	if strings.Contains(string(c.raw), secretFixture) {
		t.Errorf("The event carries the webhook secret value. type: %s", w.eventType)
	}

	var got map[string]any
	if err := json.Unmarshal(c.raw, &got); err != nil {
		t.Fatalf("Could not unmarshal the event. err: %v", err)
	}

	// the key is not there, at the top level where the embedded customer is flattened
	if _, ok := got["webhook_secret"]; ok {
		t.Errorf("The event has the webhook_secret key. type: %s", w.eventType)
	}

	// every other field is the same as the customer's
	expected := toMap(t, withoutSecret(w.customer))
	if w.headless != nil {
		expected["headless"] = *w.headless
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("Wrong event fields. type: %s\nexpect: %v\ngot: %v", w.eventType, expected, got)
	}
	if got["id"] == nil {
		t.Errorf("The event has no id. type: %s", w.eventType)
	}

	// the payload is a copy, and it is still routed by the customer id
	sub, ok := c.data.(interface{ EventSubscriptionID() string })
	if !ok {
		t.Fatalf("The event data has no subscription id. type: %s", w.eventType)
	}
	if sub.EventSubscriptionID() != w.customer.ID.String() {
		t.Errorf("Wrong subscription id. expect: %s, got: %s", w.customer.ID, sub.EventSubscriptionID())
	}

	switch d := c.data.(type) {
	case *customer.CustomerCreatedEvent:
		if w.headless == nil {
			t.Errorf("Unexpected created wrapper. type: %s", w.eventType)
		}
		if d.Customer == kept {
			t.Errorf("The event shares the customer with the caller. type: %s", w.eventType)
		}
	case *customer.Customer:
		if w.headless != nil {
			t.Errorf("Expected the created wrapper. type: %s", w.eventType)
		}
		if d == kept {
			t.Errorf("The event shares the customer with the caller. type: %s", w.eventType)
		}
	default:
		t.Errorf("Unexpected event data type: %T", c.data)
	}
}

func withoutSecret(c *customer.Customer) *customer.Customer {
	cp := *c
	cp.WebhookSecret = ""

	return &cp
}

// assertKept checks that the customer the caller holds still has its secret, in the value and in
// the JSON an RPC response is made of.
func assertKept(t *testing.T, kept *customer.Customer) {
	t.Helper()

	if kept == nil {
		t.Fatalf("No customer to check.")
	}
	if kept.WebhookSecret != secretFixture {
		t.Errorf("The caller's customer lost its secret.")
	}
	m := toMap(t, kept)
	if m["webhook_secret"] != secretFixture {
		t.Errorf("The JSON of the caller's customer lost the webhook_secret key.")
	}
}

func Test_publishCustomerEvent_json(t *testing.T) {
	const idStr = "4cd23368-7cb7-11ec-9466-8318ef5a7125"
	id := uuid.FromStringOrNil(idStr)

	tests := []struct {
		name string

		// setup sets the mock expectations and returns a function that runs the handler and
		// returns the customer the caller holds afterwards.
		setup func(t *testing.T, e *publishEnv) (run func() *customer.Customer, want []wantEvent)
	}{
		{
			name: "db.go Create",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				fx := newFixtureCustomer(idStr, customer.StatusActive)
				e.mockUtil.EXPECT().EmailIsValid("new@example.com").Return(true)
				e.mockDB.EXPECT().CustomerList(e.ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return([]*customer.Customer{}, nil)
				e.mockReq.EXPECT().AgentV1AgentList(e.ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return([]amagent.Agent{}, nil)
				e.mockUtil.EXPECT().UUIDCreate().Return(id)
				e.mockUtil.EXPECT().StringGenerateRandom(webhookSecretSize).Return(secretFixture, nil)
				e.mockDB.EXPECT().CustomerCreate(e.ctx, gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerCreated)

				return func() *customer.Customer {
					res, err := e.h.Create(e.ctx, "n", "d", "new@example.com", "", "", customer.WebhookMethodPost, "https://example.com/hook")
					if err != nil {
						t.Fatalf("Create failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerCreated, fx, boolPtr(false)}}
			},
		},
		{
			name: "db.go dbDelete",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				fx := newFixtureCustomer(idStr, customer.StatusDeleted)
				e.mockDB.EXPECT().CustomerDelete(e.ctx, id).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerDeleted)

				return func() *customer.Customer {
					res, err := e.h.dbDelete(e.ctx, id)
					if err != nil {
						t.Fatalf("dbDelete failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerDeleted, fx, nil}}
			},
		},
		{
			name: "db.go UpdateBasicInfo",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				fx := newFixtureCustomer(idStr, customer.StatusActive)
				e.mockDB.EXPECT().CustomerUpdate(e.ctx, id, gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerUpdated)

				return func() *customer.Customer {
					name := "updated name"
					res, err := e.h.UpdateBasicInfo(e.ctx, id, &name, nil, nil, nil, nil, nil, nil)
					if err != nil {
						t.Fatalf("UpdateBasicInfo failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerUpdated, fx, nil}}
			},
		},
		{
			name: "db.go UpdateBillingAccountID",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				fx := newFixtureCustomer(idStr, customer.StatusActive)
				e.mockDB.EXPECT().CustomerUpdate(e.ctx, id, gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerUpdated)

				return func() *customer.Customer {
					res, err := e.h.UpdateBillingAccountID(e.ctx, id, uuid.FromStringOrNil("b2222222-0000-4000-8000-000000000002"))
					if err != nil {
						t.Fatalf("UpdateBillingAccountID failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerUpdated, fx, nil}}
			},
		},
		{
			name: "db.go UpdateMetadata",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				fx := newFixtureCustomer(idStr, customer.StatusActive)
				e.mockDB.EXPECT().CustomerUpdate(e.ctx, id, gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerUpdated)

				return func() *customer.Customer {
					res, err := e.h.UpdateMetadata(e.ctx, id, customer.Metadata{RTPDebug: true})
					if err != nil {
						t.Fatalf("UpdateMetadata failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerUpdated, fx, nil}}
			},
		},
		{
			name: "expiry.go CleanupFrozenExpired",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				listed := newFixtureCustomer(idStr, customer.StatusFrozen)
				fx := newFixtureCustomer(idStr, customer.StatusDeleted)
				e.mockDB.EXPECT().CustomerListFrozenExpired(e.ctx, gomock.Any()).Return([]*customer.Customer{listed}, nil)
				e.mockDB.EXPECT().CustomerAnonymizePII(e.ctx, id, gomock.Any(), gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerDeleted)

				return func() *customer.Customer {
					n, err := e.h.CleanupFrozenExpired(e.ctx)
					if err != nil || n != 1 {
						t.Fatalf("CleanupFrozenExpired failed. n: %d, err: %v", n, err)
					}
					return fx
				}, []wantEvent{{customer.EventTypeCustomerDeleted, fx, nil}}
			},
		},
		{
			name: "freeze.go Freeze",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				before := newFixtureCustomer(idStr, customer.StatusActive)
				fx := newFixtureCustomer(idStr, customer.StatusFrozen)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(before, nil)
				e.mockDB.EXPECT().CustomerFreeze(e.ctx, id).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerFrozen)

				return func() *customer.Customer {
					res, err := e.h.Freeze(e.ctx, id)
					if err != nil {
						t.Fatalf("Freeze failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerFrozen, fx, nil}}
			},
		},
		{
			name: "freeze.go FreezeAndDelete",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				before := newFixtureCustomer(idStr, customer.StatusActive)
				frozen := newFixtureCustomer(idStr, customer.StatusFrozen)
				fx := newFixtureCustomer(idStr, customer.StatusDeleted)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(before, nil)
				e.mockDB.EXPECT().CustomerFreezeAllowUnverified(e.ctx, id).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(frozen, nil)
				e.mockDB.EXPECT().CustomerAnonymizePII(e.ctx, id, gomock.Any(), gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerFrozen)
				e.expectPublish(t, customer.EventTypeCustomerDeleted)

				want := []wantEvent{
					{customer.EventTypeCustomerFrozen, frozen, nil},
					{customer.EventTypeCustomerDeleted, fx, nil},
				}
				run := func() *customer.Customer {
					res, err := e.h.FreezeAndDelete(e.ctx, id)
					if err != nil {
						t.Fatalf("FreezeAndDelete failed. err: %v", err)
					}
					return res
				}

				return run, want
			},
		},
		{
			name: "freeze.go Recover",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				before := newFixtureCustomer(idStr, customer.StatusFrozen)
				fx := newFixtureCustomer(idStr, customer.StatusActive)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(before, nil)
				e.mockDB.EXPECT().CustomerRecover(e.ctx, id).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerRecovered)

				return func() *customer.Customer {
					res, err := e.h.Recover(e.ctx, id)
					if err != nil {
						t.Fatalf("Recover failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerRecovered, fx, nil}}
			},
		},
		{
			name: "identity_verification.go UpdateIdentityVerificationStatus",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				before := newFixtureCustomer(idStr, customer.StatusActive)
				fx := newFixtureCustomer(idStr, customer.StatusActive)
				fx.IdentityVerificationStatus = customer.IdentityVerificationStatusVerified
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(before, nil)
				e.mockDB.EXPECT().CustomerUpdate(e.ctx, id, gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.expectPublish(t, customer.EventTypeCustomerIdentityVerificationUpdated)

				return func() *customer.Customer {
					res, err := e.h.UpdateIdentityVerificationStatus(e.ctx, id, customer.IdentityVerificationStatusVerified)
					if err != nil {
						t.Fatalf("UpdateIdentityVerificationStatus failed. err: %v", err)
					}
					return res
				}, []wantEvent{{customer.EventTypeCustomerIdentityVerificationUpdated, fx, nil}}
			},
		},
		{
			name: "purge.go PurgeExpiredUnverified",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
				listed := newFixtureCustomer(idStr, customer.StatusExpired)
				listed.EmailVerified = false

				anon, anonEmail := anonymizedNameEmail(id)
				want := *listed
				want.Name = anon
				want.Email = anonEmail
				want.PhoneNumber = ""
				want.Address = ""
				want.WebhookURI = ""
				want.Status = customer.StatusDeleted
				ts := now.Add(time.Second)
				want.TMDelete = &ts
				want.TMUpdate = &ts

				e.mockUtil.EXPECT().TimeNow().Return(&now)
				e.mockDB.EXPECT().CustomerListExpiredUnverified(e.ctx, gomock.Any(), uint64(purgeBatchSize)).Return([]*customer.Customer{listed}, nil)
				e.mockDB.EXPECT().CustomerAnonymizeExpiredUnverified(e.ctx, id, anon, anonEmail).Return(nil)
				e.mockUtil.EXPECT().TimeNow().Return(&ts)
				e.expectPublish(t, customer.EventTypeCustomerDeleted)

				return func() *customer.Customer {
					n, err := e.h.PurgeExpiredUnverified(e.ctx)
					if err != nil || n != 1 {
						t.Fatalf("PurgeExpiredUnverified failed. n: %d, err: %v", n, err)
					}
					return listed
				}, []wantEvent{{customer.EventTypeCustomerDeleted, &want, nil}}
			},
		},
		{
			name: "signup.go Signup",
			setup: func(t *testing.T, e *publishEnv) (func() *customer.Customer, []wantEvent) {
				fx := newFixtureCustomer(idStr, customer.StatusInitial)
				fx.EmailVerified = false
				e.mockUtil.EXPECT().EmailIsValid("new@example.com").Return(true)
				e.mockDB.EXPECT().CustomerList(e.ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return([]*customer.Customer{}, nil)
				e.mockReq.EXPECT().AgentV1AgentList(e.ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return([]amagent.Agent{}, nil)
				e.mockUtil.EXPECT().UUIDCreate().Return(id)
				e.mockUtil.EXPECT().StringGenerateRandom(webhookSecretSize).Return(secretFixture, nil)
				e.mockDB.EXPECT().CustomerCreate(e.ctx, gomock.Any()).Return(nil)
				e.mockDB.EXPECT().CustomerGet(e.ctx, id).Return(fx, nil)
				e.mockAK.EXPECT().Create(e.ctx, id, "default", "Auto-provisioned API key", defaultAccesskeyExpire).Return(&accesskey.Accesskey{ID: uuid.FromStringOrNil("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")}, nil)
				e.expectPublish(t, customer.EventTypeCustomerCreated)
				e.mockCache.EXPECT().EmailVerifyTokenSet(e.ctx, gomock.Any(), id, gomock.Any()).Return(nil)
				e.mockReq.EXPECT().EmailV1EmailSend(e.ctx, customer.IDSystem, uuid.Nil, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)

				return func() *customer.Customer {
					res, err := e.h.Signup(e.ctx, "n", "d", "new@example.com", "", "", customer.WebhookMethodPost, "https://example.com/hook", "192.0.2.1")
					if err != nil {
						t.Fatalf("Signup failed. err: %v", err)
					}
					return res.Customer
				}, []wantEvent{{customer.EventTypeCustomerCreated, fx, boolPtr(true)}}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newPublishEnv(t)

			run, want := tt.setup(t, e)
			kept := run()

			for _, w := range want {
				assertEvent(t, e.captures[w.eventType], w, kept)
			}
			assertKept(t, kept)
		})
	}
}
