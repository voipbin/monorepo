package subscribehandler

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/logtest"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cscustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webhook-manager/models/account"
	"monorepo/bin-webhook-manager/pkg/accounthandler"
	"monorepo/bin-webhook-manager/pkg/cachehandler"
	"monorepo/bin-webhook-manager/pkg/dbhandler"
)

var reloadCustomerID = uuid.FromStringOrNil("0b7f3c1a-6a53-4d0a-9d0e-2a4f1d5c9b11")

// newReloadFixture wires the real account, db and cache handlers over an in-process Redis.
func newReloadFixture(t *testing.T, mc *gomock.Controller) (*subscribeHandler, *requesthandler.MockRequestHandler, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	cache := cachehandler.NewHandler(mr.Addr(), "", 0)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	accountHandler := accounthandler.NewAccountHandler(dbhandler.NewHandler(nil, cache), mockReq)

	return &subscribeHandler{accountHandler: accountHandler}, mockReq, mr
}

func seedAccount(t *testing.T, h *subscribeHandler) {
	t.Helper()

	if err := h.accountHandler.Update(context.Background(), &account.Account{
		ID:            reloadCustomerID,
		WebhookMethod: "POST",
		WebhookURI:    "https://canary-seed-uri.example.com",
		WebhookSecret: "canary-seed-secret",
	}); err != nil {
		t.Fatalf("Could not seed the account. err: %v", err)
	}
}

func Test_processEvent_customerReload(t *testing.T) {
	tests := []struct {
		name string

		eventType string
		data      string
	}{
		{
			name: "updated without secret",

			eventType: cscustomer.EventTypeCustomerUpdated,
			data:      `{"id":"0b7f3c1a-6a53-4d0a-9d0e-2a4f1d5c9b11","webhook_method":"GET","webhook_uri":"https://event.example.com"}`,
		},
		{
			name: "updated with secret",

			eventType: cscustomer.EventTypeCustomerUpdated,
			data:      `{"id":"0b7f3c1a-6a53-4d0a-9d0e-2a4f1d5c9b11","webhook_method":"GET","webhook_uri":"https://event.example.com","webhook_secret":"event-secret"}`,
		},
		{
			name: "created without secret",

			eventType: cscustomer.EventTypeCustomerCreated,
			data:      `{"id":"0b7f3c1a-6a53-4d0a-9d0e-2a4f1d5c9b11","webhook_method":"GET","webhook_uri":"https://event.example.com","headless":true}`,
		},
		{
			name: "created with secret",

			eventType: cscustomer.EventTypeCustomerCreated,
			data:      `{"id":"0b7f3c1a-6a53-4d0a-9d0e-2a4f1d5c9b11","webhook_method":"GET","webhook_uri":"https://event.example.com","webhook_secret":"event-secret","headless":false}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			h, mockReq, _ := newReloadFixture(t, mc)
			seedAccount(t, h)

			mockReq.EXPECT().CustomerV1CustomerGet(gomock.Any(), reloadCustomerID).Return(&cscustomer.Customer{
				ID:            reloadCustomerID,
				WebhookMethod: "PUT",
				WebhookURI:    "https://latest.example.com",
				WebhookSecret: "latest-secret",
			}, nil).Times(1)

			h.processEvent(&sock.Event{
				Type:      tt.eventType,
				Publisher: publisherCustomerManager,
				DataType:  "application/json",
				Data:      []byte(tt.data),
			})

			expect := &account.Account{
				ID:            reloadCustomerID,
				WebhookMethod: "PUT",
				WebhookURI:    "https://latest.example.com",
				WebhookSecret: "latest-secret",
			}

			// the second read is served by the cache
			for range 2 {
				res, err := h.accountHandler.Get(context.Background(), reloadCustomerID)
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				if !reflect.DeepEqual(res, expect) {
					t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
				}
			}
		})
	}
}

func Test_processEvent_customerLogs(t *testing.T) {
	validData := `{"id":"0b7f3c1a-6a53-4d0a-9d0e-2a4f1d5c9b11","webhook_uri":"https://canary-event-uri.example.com","webhook_secret":"canary-event-secret"}`

	tests := []struct {
		name string

		data       string
		redisError string

		expectError bool
	}{
		{
			name: "success",

			data: validData,
		},
		{
			name: "broken json",

			data: `{"webhook_secret":"canary-event-secret",`,

			expectError: true,
		},
		{
			name: "id is not a uuid",

			data: `{"id":"canary-event-id","webhook_secret":"canary-event-secret"}`,

			expectError: true,
		},
		{
			name: "no id",

			data: `{"webhook_secret":"canary-event-secret"}`,

			expectError: true,
		},
		{
			name: "null body",

			data: `null`,

			expectError: true,
		},
		{
			name: "cache failure",

			data:       validData,
			redisError: "store down",

			expectError: true,
		},
	}

	allowedFields := []string{"publisher", "type", "data_len", "func", "customer_id"}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			h, _, mr := newReloadFixture(t, mc)
			seedAccount(t, h)
			mr.SetError(tt.redisError)

			logs := logtest.New(t)

			h.processEvent(&sock.Event{
				Type:      cscustomer.EventTypeCustomerUpdated,
				Publisher: publisherCustomerManager,
				DataType:  "application/json",
				Data:      []byte(tt.data),
			})

			// an event object in a field does not show its body in the capture, so the keys are checked too
			for _, entry := range logs.Entries() {
				for key := range entry.Data {
					if !slices.Contains(allowedFields, key) {
						t.Errorf("Wrong match. unexpected log field: %s", key)
					}
				}
			}
			logs.AssertAbsent(t, "canary")

			if got := logs.HasLevel(logrus.ErrorLevel); got != tt.expectError {
				t.Errorf("Wrong match. expect error log: %v, got: %v", tt.expectError, got)
			}
		})
	}
}
