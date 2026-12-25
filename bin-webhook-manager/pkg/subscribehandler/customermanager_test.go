package subscribehandler

import (
	"fmt"
	"testing"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	cscustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webhook-manager/pkg/accounthandler"
	"monorepo/bin-webhook-manager/pkg/cachehandler"
)

func Test_processEventCSCustomerCreatedUpdated(t *testing.T) {
	tests := []struct {
		name string

		eventType string
		data      string
		deleteErr error

		expectID  uuid.UUID
		expectErr bool
	}{
		{
			name: "created",

			eventType: cscustomer.EventTypeCustomerCreated,
			data:      `{"id":"c03b033e-8351-11ec-82e6-774ce7627f1b","webhook_method":"POST","webhook_uri":"test.com"}`,

			expectID: uuid.FromStringOrNil("c03b033e-8351-11ec-82e6-774ce7627f1b"),
		},
		{
			name: "updated",

			eventType: cscustomer.EventTypeCustomerUpdated,
			data:      `{"id":"4aca412c-833e-11ec-b806-c7284f1cbb4a","webhook_method":"POST","webhook_uri":"test.com"}`,

			expectID: uuid.FromStringOrNil("4aca412c-833e-11ec-b806-c7284f1cbb4a"),
		},
		{
			name: "delete error",

			eventType: cscustomer.EventTypeCustomerUpdated,
			data:      `{"id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}`,
			deleteErr: fmt.Errorf("delete error"),

			expectID:  uuid.FromStringOrNil("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"),
			expectErr: true,
		},
		{
			name: "id is not a uuid",

			eventType: cscustomer.EventTypeCustomerUpdated,
			data:      `{"id":"not-a-uuid"}`,

			expectErr: true,
		},
		{
			name: "no id",

			eventType: cscustomer.EventTypeCustomerUpdated,
			data:      `{}`,

			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockAccount := accounthandler.NewMockAccountHandler(mc)
			h := &subscribeHandler{
				accountHandler: mockAccount,
			}

			// nothing is deleted when the event has no usable id
			if tt.expectID != uuid.Nil {
				mockAccount.EXPECT().Delete(gomock.Any(), tt.expectID).Return(tt.deleteErr)
			}

			err := h.processEventCSCustomerCreatedUpdated(&sock.Event{
				Type:      tt.eventType,
				Publisher: publisherCustomerManager,
				DataType:  "application/json",
				Data:      []byte(tt.data),
			})
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func TestProcessEventCSCustomerInvalidJSON(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockAccount := accounthandler.NewMockAccountHandler(mc)

	h := &subscribeHandler{
		sockHandler:    mockSock,
		accountHandler: mockAccount,
	}

	tests := []struct {
		name  string
		event *sock.Event
	}{
		{
			"invalid_json",
			&sock.Event{
				Type:      cscustomer.EventTypeCustomerCreated,
				Publisher: publisherCustomerManager,
				DataType:  "application/json",
				Data:      []byte(`invalid json`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h.processEvent(tt.event)
		})
	}
}

func TestProcessEventUnknown(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockAccount := accounthandler.NewMockAccountHandler(mc)

	h := &subscribeHandler{
		sockHandler:    mockSock,
		accountHandler: mockAccount,
	}

	tests := []struct {
		name  string
		event *sock.Event
	}{
		{
			"unknown_publisher",
			&sock.Event{
				Type:      "some_event",
				Publisher: "unknown-publisher",
				DataType:  "application/json",
				Data:      []byte(`{}`),
			},
		},
		{
			"unknown_event_type",
			&sock.Event{
				Type:      "unknown_event",
				Publisher: publisherCustomerManager,
				DataType:  "application/json",
				Data:      []byte(`{}`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h.processEvent(tt.event)
		})
	}
}

func TestProcessEventRun(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockAccount := accounthandler.NewMockAccountHandler(mc)

	h := &subscribeHandler{
		sockHandler:    mockSock,
		accountHandler: mockAccount,
	}

	event := &sock.Event{
		Type:      "test_event",
		Publisher: "test_publisher",
		DataType:  "application/json",
		Data:      []byte(`{}`),
	}

	err := h.processEventRun(event)
	if err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func TestNewSubscribeHandler(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockAccount := accounthandler.NewMockAccountHandler(mc)
	mockCache := cachehandler.NewMockCacheHandler(mc)

	h := NewSubscribeHandler(mockSock, "test-queue", mockAccount, mockCache)
	if h == nil {
		t.Errorf("Wrong match. expect: handler, got: nil")
	}
}
