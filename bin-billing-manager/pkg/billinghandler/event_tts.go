package billinghandler

import (
	"context"
	stderrors "errors"

	commonaddress "monorepo/bin-common-handler/models/address"
	cmcustomer "monorepo/bin-customer-manager/models/customer"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"monorepo/bin-billing-manager/models/billing"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// EventTTSSpeakingStarted handles the tts-manager's speaking_started event
func (h *billingHandler) EventTTSSpeakingStarted(ctx context.Context, s *tmspeaking.Speaking) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "EventTTSSpeakingStarted",
		"speaking_id": s.ID,
		"customer_id": s.CustomerID,
	})
	log.Debugf("Received speaking_started event. speaking_id: %s", s.ID)

	// the session can be stopped before this event is processed, and the body says so. TMUpdate alone
	// does not: a normal speaking_started event has it too.
	if s.Status == tmspeaking.StatusStopped {
		if s.CustomerID == cmcustomer.IDSystem {
			return nil
		}
		if s.TMUpdate == nil {
			return errors.Errorf("invalid tm_update. speaking_id: %s, tm_update: nil", s.ID)
		}
		if errFinish := h.billingFinish(ctx, s.CustomerID, billing.ReferenceTypeSpeaking, s.ID, billing.CostTypeTTS, s.TMCreate, s.TMUpdate, &commonaddress.Address{}, &commonaddress.Address{}); errFinish != nil {
			return errors.Wrapf(errFinish, "could not finish the billing. speaking_id: %s", s.ID)
		}
		return nil
	}

	// TMUpdate is kept on the record. See EventTTSSpeakingStopped.
	if errBilling := h.billingStart(
		ctx,
		s.CustomerID,
		billing.ReferenceTypeSpeaking,
		s.ID,
		billing.CostTypeTTS,
		s.TMCreate,
		s.TMUpdate,
		&commonaddress.Address{},
		&commonaddress.Address{},
	); errBilling != nil {
		return errors.Wrap(errBilling, "could not start a billing")
	}

	return nil
}

// EventTTSSpeakingStopped handles the tts-manager's speaking_stopped event
//
// It never creates a billing: a session that did not start is not billed. Without a record it returns
// an error, so that the event is retried until speaking_started has been processed.
func (h *billingHandler) EventTTSSpeakingStopped(ctx context.Context, s *tmspeaking.Speaking) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "EventTTSSpeakingStopped",
		"speaking_id": s.ID,
	})
	log.Debugf("Received speaking_stopped event. speaking_id: %s", s.ID)

	if s.CustomerID == cmcustomer.IDSystem {
		return nil
	}

	if s.TMUpdate == nil {
		return errors.Errorf("invalid tm_update. speaking_id: %s, tm_update: nil", s.ID)
	}

	b, err := h.GetByReferenceID(ctx, s.ID)
	if stderrors.Is(err, errWrongReferenceType) {
		return nil
	}
	if err != nil {
		return errors.Wrapf(err, "could not look the billing up. speaking_id: %s", s.ID)
	}

	// A stop requested while the session was initiating can be overwritten by the create request,
	// which then starts the session. Such a stop is older than the start event of the record.
	// With TMEnd the use has ended for good (TMUpdate holds that time), so it can be older.
	if s.TMEnd == nil && b.Status != billing.StatusEnd && b.TMUpdate != nil && s.TMUpdate.Before(*b.TMUpdate) {
		log.Infof("The session was started after this stop. Ignoring. billing_id: %s", b.ID)
		return nil
	}

	if errEnd := h.BillingEnd(ctx, b, s.TMUpdate, &commonaddress.Address{}, &commonaddress.Address{}); errEnd != nil {
		return errors.Wrapf(errEnd, "could not end the billing. billing_id: %s, speaking_id: %s", b.ID, s.ID)
	}

	return nil
}
