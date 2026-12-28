package billinghandler

import (
	"context"

	cmrecording "monorepo/bin-call-manager/models/recording"
	commonaddress "monorepo/bin-common-handler/models/address"
	cmcustomer "monorepo/bin-customer-manager/models/customer"

	"monorepo/bin-billing-manager/models/billing"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// EventCMRecordingStarted handles the call-manager's recording_started event
func (h *billingHandler) EventCMRecordingStarted(ctx context.Context, r *cmrecording.Recording) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "EventCMRecordingStarted",
		"recording_id": r.ID,
		"customer_id":  r.CustomerID,
	})
	log.Debugf("Received recording_started event. recording_id: %s", r.ID)

	// the recording can finish before this event is processed, and the body says so
	if r.TMEnd != nil {
		return h.finishRecording(ctx, r)
	}

	if errBilling := h.BillingStart(
		ctx,
		r.CustomerID,
		billing.ReferenceTypeRecording,
		r.ID,
		billing.CostTypeRecording,
		r.TMStart,
		&commonaddress.Address{},
		&commonaddress.Address{},
	); errBilling != nil {
		return errors.Wrap(errBilling, "could not start a billing")
	}

	return nil
}

// EventCMRecordingFinished handles the call-manager's recording_finished event
func (h *billingHandler) EventCMRecordingFinished(ctx context.Context, r *cmrecording.Recording) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "EventCMRecordingFinished",
		"recording_id": r.ID,
	})
	log.Debugf("Received recording_finished event. recording_id: %s", r.ID)

	return h.finishRecording(ctx, r)
}

// finishRecording ends the billing of a finished recording.
func (h *billingHandler) finishRecording(ctx context.Context, r *cmrecording.Recording) error {
	if r.CustomerID == cmcustomer.IDSystem {
		return nil
	}

	if r.TMEnd == nil {
		return errors.Errorf("invalid tm_end. recording_id: %s, tm_end: nil", r.ID)
	}

	if errFinish := h.billingFinish(ctx, r.CustomerID, billing.ReferenceTypeRecording, r.ID, billing.CostTypeRecording, r.TMStart, r.TMEnd, &commonaddress.Address{}, &commonaddress.Address{}); errFinish != nil {
		return errors.Wrapf(errFinish, "could not finish the billing. recording_id: %s", r.ID)
	}

	return nil
}
