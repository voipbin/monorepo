package customerhandler

import (
	"context"

	"monorepo/bin-customer-manager/models/customer"
)

// publishCustomerEvent publishes a customer event without the webhook signing secret.
// The event bus is archived and logged by its subscribers, so the secret is delivered by RPC only.
// Only a copy is stripped: the customer the caller returns keeps its secret.
func (h *customerHandler) publishCustomerEvent(ctx context.Context, eventType string, c *customer.Customer) {
	if c == nil {
		return
	}

	cp := *c
	cp.WebhookSecret = ""

	h.notifyHandler.PublishEvent(ctx, eventType, &cp)
}

// publishCustomerCreatedEvent is publishCustomerEvent for the customer_created event,
// which wraps the customer with the headless flag.
func (h *customerHandler) publishCustomerCreatedEvent(ctx context.Context, c *customer.Customer, headless bool) {
	if c == nil {
		return
	}

	cp := *c
	cp.WebhookSecret = ""

	h.notifyHandler.PublishEvent(ctx, customer.EventTypeCustomerCreated, &customer.CustomerCreatedEvent{
		Customer: &cp,
		Headless: headless,
	})
}
