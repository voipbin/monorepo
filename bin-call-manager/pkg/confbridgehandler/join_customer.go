package confbridgehandler

import (
	"context"

	cucustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// verifyCallCustomer checks that the call and the confbridge are of the same customer.
//
// The confbridge of an AI call is not owned by the customer (cucustomer.IDAIManager). Its customer
// is the one of the activeflow it was created for. The activeflow of the joining call is not compared,
// because a transferred AI call joins the same confbridge with a new activeflow.
//
// A confbridge of another customer is reported like a missing one. The join is also refused when the
// customer of the confbridge can not be decided.
func (h *confbridgeHandler) verifyCallCustomer(ctx context.Context, cb *confbridge.Confbridge, c *call.Call) error {
	customerID := cb.CustomerID

	if customerID != c.CustomerID && customerID == cucustomer.IDAIManager && cb.ActiveflowID != uuid.Nil {
		af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, cb.ActiveflowID)
		if err != nil {
			return errors.Wrapf(err, "could not get the activeflow of the confbridge. activeflow_id: %s", cb.ActiveflowID)
		}
		customerID = af.CustomerID
	}

	if customerID != c.CustomerID {
		return errors.Wrapf(dbhandler.ErrNotFound, "could not find the confbridge. confbridge_id: %s", cb.ID)
	}

	return nil
}
