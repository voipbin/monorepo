package subscribehandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// processEventCSCustomerCreatedUpdated handles the customer-manager's customer_created and customer_updated event.
// Only the customer id is read from the event. The cached account is deleted, so that the next webhook
// reads the current settings from the customer-manager.
func (h *subscribeHandler) processEventCSCustomerCreatedUpdated(m *sock.Event) error {
	ctx := context.Background()
	log := logrus.WithFields(eventLogFields(m)).WithField("func", "processEventCSCustomerCreatedUpdated")
	log.Debugf("Received customer event. event: %s", m.Type)

	e := struct {
		ID uuid.UUID `json:"id"`
	}{}
	if err := json.Unmarshal([]byte(m.Data), &e); err != nil {
		// the decoder error is dropped: it can quote a value of the event body
		log.Errorf("Could not parse the customer id of the event.")
		return fmt.Errorf("could not parse the customer id of the event")
	}
	if e.ID == uuid.Nil {
		log.Errorf("The event has no customer id.")
		return fmt.Errorf("the event has no customer id")
	}
	log = log.WithField("customer_id", e.ID)

	if err := h.accountHandler.Delete(ctx, e.ID); err != nil {
		log.Errorf("Could not delete the cached account. err: %v", err)
		return fmt.Errorf("could not delete the cached account: %w", err)
	}
	log.Debugf("Deleted the cached account.")

	return nil
}
