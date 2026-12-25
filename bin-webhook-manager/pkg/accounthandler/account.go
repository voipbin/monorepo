package accounthandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webhook-manager/models/account"
)

// Get returns given customer id's account.
func (h *accountHandler) Get(ctx context.Context, customerID uuid.UUID) (*account.Account, error) {
	log := logrus.WithFields(
		logrus.Fields{
			"func":        "Get",
			"customer_id": customerID,
		})

	res, err := h.db.AccountGet(ctx, customerID)
	if err == nil {
		return res, nil
	}

	tmp, err := h.reqHandler.CustomerV1CustomerGet(ctx, customerID)
	if err != nil {
		log.Errorf("Could not get customer info. err: %v", err)
		return nil, err
	}

	// create and update the account
	res = account.CreateAccountFromCustomer(tmp)
	if errUpdate := h.Update(ctx, res); errUpdate != nil {
		// we couldn't update the account, but keep going because we've got customer info
		log.Errorf("Could not update the account. err: %v", errUpdate)
	}

	return res, nil
}

// Update updates the account
func (h *accountHandler) Update(ctx context.Context, m *account.Account) error {
	return h.db.AccountSet(ctx, m)
}

// Delete deletes the stored account, so that the next Get reads it from the customer-manager.
func (h *accountHandler) Delete(ctx context.Context, customerID uuid.UUID) error {
	return h.db.AccountDelete(ctx, customerID)
}
