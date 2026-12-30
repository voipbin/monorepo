package confbridgehandler

import (
	"context"

	cfconference "monorepo/bin-conference-manager/models/conference"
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
// The confbridge of an old conference has neither a customer, an activeflow nor a reference type. Its
// customer is the one of the conference which uses it. Note that cucustomer.IDAIManager parses to
// uuid.Nil, so the reference type is what tells an AI confbridge from it.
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
	} else if customerID != c.CustomerID && customerID == uuid.Nil && cb.ReferenceType != confbridge.ReferenceTypeAI {
		conferenceCustomerID, err := h.getConferenceCustomerID(ctx, cb.ID)
		if err != nil {
			return errors.Wrapf(err, "could not get the conference of the confbridge. confbridge_id: %s", cb.ID)
		}
		customerID = conferenceCustomerID
	}

	if customerID != c.CustomerID {
		return errors.Wrapf(dbhandler.ErrNotFound, "could not find the confbridge. confbridge_id: %s", cb.ID)
	}

	return nil
}

// getConferenceCustomerID returns the customer of the conference which uses the confbridge.
// It returns uuid.Nil when there is no such conference.
func (h *confbridgeHandler) getConferenceCustomerID(ctx context.Context, confbridgeID uuid.UUID) (uuid.UUID, error) {
	filters := map[cfconference.Field]any{cfconference.FieldConfbridgeID: confbridgeID}
	conferences, err := h.reqHandler.ConferenceV1ConferenceList(ctx, "", 1, filters)
	if err != nil {
		return uuid.Nil, err
	}

	for _, cf := range conferences {
		if cf.ConfbridgeID == confbridgeID {
			return cf.CustomerID, nil
		}
	}

	return uuid.Nil, nil
}
