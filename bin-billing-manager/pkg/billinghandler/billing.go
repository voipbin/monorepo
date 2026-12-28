package billinghandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	cmcustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-billing-manager/models/billing"
	"monorepo/bin-billing-manager/pkg/dbhandler"
)

// BillingStart starts the billing
func (h *billingHandler) BillingStart(
	ctx context.Context,
	customerID uuid.UUID,
	referenceType billing.ReferenceType,
	referenceID uuid.UUID,
	costType billing.CostType,
	tmBillingStart *time.Time,
	source *commonaddress.Address,
	destination *commonaddress.Address,
) error {
	return h.billingStart(ctx, customerID, referenceType, referenceID, costType, tmBillingStart, nil, source, destination)
}

// billingStart is BillingStart with the TMUpdate to store on a new record.
func (h *billingHandler) billingStart(
	ctx context.Context,
	customerID uuid.UUID,
	referenceType billing.ReferenceType,
	referenceID uuid.UUID,
	costType billing.CostType,
	tmBillingStart *time.Time,
	tmUpdate *time.Time,
	source *commonaddress.Address,
	destination *commonaddress.Address,
) error {
	log := logrus.WithFields(logrus.Fields{
		"func":             "billingStart",
		"customer_id":      customerID,
		"reference_type":   referenceType,
		"reference_id":     referenceID,
		"cost_type":        costType,
		"tm_billing_start": tmBillingStart,
	})

	// system customers have no billing
	if customerID == cmcustomer.IDSystem {
		log.Debugf("Skipping billing for system customer. customer_id: %s", customerID)
		return nil
	}

	bill, created, err := h.billingFindOrCreate(ctx, customerID, referenceType, referenceID, costType, tmBillingStart, tmUpdate)
	if err != nil {
		return err
	}
	if bill.Status == billing.StatusEnd {
		log.WithField("billing", bill).Debugf("Billing already completed. Skipping. reference_type: %s, reference_id: %s", referenceType, referenceID)
		return nil
	}

	// immediate-end types are ended now. For an existing record this is the retry of the end phase.
	switch referenceType {
	case billing.ReferenceTypeSMS, billing.ReferenceTypeMMS, billing.ReferenceTypeEmail, billing.ReferenceTypeNumber, billing.ReferenceTypeNumberRenew:
		if errBilling := h.BillingEnd(ctx, bill, tmBillingStart, source, destination); errBilling != nil {
			log.Errorf("Could not end the billing. err: %v", errBilling)
			if !created {
				return errors.Wrap(errBilling, "could not complete billing on retry")
			}
			return errors.Wrap(errBilling, "could not end the billing")
		}
	}

	return nil
}

// billingFindOrCreate returns the billing of the given reference, creating it if there is none.
// The returned flag is true when this call created the record.
func (h *billingHandler) billingFindOrCreate(
	ctx context.Context,
	customerID uuid.UUID,
	referenceType billing.ReferenceType,
	referenceID uuid.UUID,
	costType billing.CostType,
	tmBillingStart *time.Time,
	tmUpdate *time.Time,
) (*billing.Billing, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "billingFindOrCreate",
		"customer_id":    customerID,
		"reference_type": referenceType,
		"reference_id":   referenceID,
	})

	// idempotency check
	existing, err := h.db.BillingGetByReferenceTypeAndID(ctx, referenceType, referenceID)
	if err != nil && !stderrors.Is(err, dbhandler.ErrNotFound) {
		// real DB error (connection timeout, etc.) — do NOT fall through to create
		return nil, false, errors.Wrap(err, "could not check for existing billing")
	}
	if err == nil && existing != nil {
		return existing, false, nil
	}

	// get account
	a, err := h.accountHandler.GetByCustomerID(ctx, customerID)
	if err != nil {
		log.Errorf("Could not get account info. err: %v", err)
		return nil, false, errors.Wrap(err, "could not get account info")
	}

	switch referenceType {
	case billing.ReferenceTypeCall, billing.ReferenceTypeCallExtension, billing.ReferenceTypeSpeaking, billing.ReferenceTypeRecording,
		billing.ReferenceTypeSMS, billing.ReferenceTypeMMS, billing.ReferenceTypeEmail,
		billing.ReferenceTypeNumber, billing.ReferenceTypeNumberRenew:
	default:
		// Reached only for an unrecognized internal enum (BillingStart is invoked
		// by the event subscriber, not by an external caller). Classify as
		// INTERNAL — the API caller did not supply this value.
		log.Errorf("Unsupported reference type. reference_type: %s", referenceType)
		return nil, false, cerrors.Internal(
			commonoutline.ServiceNameBillingManager,
			"UNSUPPORTED_REFERENCE_TYPE",
			fmt.Sprintf("The billing reference type %q is not supported.", string(referenceType)),
		)
	}

	res, err := h.create(ctx, a.CustomerID, a.ID, referenceType, referenceID, costType, tmBillingStart, tmUpdate)
	if stderrors.Is(err, dbhandler.ErrDuplicateKey) {
		// another event of the same reference created the record first. Continue with it.
		winner, errGet := h.db.BillingGetByReferenceTypeAndID(ctx, referenceType, referenceID)
		if errGet != nil {
			return nil, false, errors.Wrap(errGet, "could not get the existing billing")
		}
		return winner, false, nil
	}
	if err != nil {
		log.Errorf("Could not create a billing. err: %v", err)
		return nil, false, errors.Wrap(err, "could not create a billing")
	}
	log.WithField("billing", res).Debugf("Created a new billing. billing_id: %s", res.ID)

	return res, true, nil
}

// billingFinish ends the billing of a call, recording or speaking that has ended. The events of one
// resource can be processed in any order, so the record is created here if it does not exist yet.
func (h *billingHandler) billingFinish(
	ctx context.Context,
	customerID uuid.UUID,
	referenceType billing.ReferenceType,
	referenceID uuid.UUID,
	costType billing.CostType,
	tmBillingStart *time.Time,
	tmBillingEnd *time.Time,
	source *commonaddress.Address,
	destination *commonaddress.Address,
) error {
	bill, err := h.GetByReferenceID(ctx, referenceID)
	switch {
	case stderrors.Is(err, errWrongReferenceType):
		return nil

	case stderrors.Is(err, dbhandler.ErrNotFound):
		if tmBillingStart == nil {
			// never answered or never started. nothing to bill.
			return nil
		}
		bill, _, err = h.billingFindOrCreate(ctx, customerID, referenceType, referenceID, costType, tmBillingStart, nil)
		if err != nil {
			return errors.Wrapf(err, "could not create the billing. reference_id: %s", referenceID)
		}

	case err != nil:
		return errors.Wrapf(err, "could not look the billing up. reference_id: %s", referenceID)
	}

	if errEnd := h.BillingEnd(ctx, bill, tmBillingEnd, source, destination); errEnd != nil {
		return errors.Wrapf(errEnd, "could not end the billing. billing_id: %s, reference_id: %s", bill.ID, referenceID)
	}

	return nil
}

// BillingEnd finalises a billing record by calculating costs, consuming tokens/credits,
// and updating the billing record atomically using BillingConsumeAndRecord.
// Ending a record that is already ended does nothing.
func (h *billingHandler) BillingEnd(
	ctx context.Context,
	bill *billing.Billing,
	tmBillingEnd *time.Time,
	source *commonaddress.Address,
	destination *commonaddress.Address,
) error {
	log := logrus.WithFields(logrus.Fields{
		"func":           "BillingEnd",
		"id":             bill.ID,
		"cost_type":      bill.CostType,
		"tm_billing_end": tmBillingEnd,
	})

	// Extension calls are free — no billing needed
	if bill.CostType == billing.CostTypeCallExtension || bill.CostType == billing.CostTypeCallDirectExt {
		// Just mark as end with zero costs
		if err := h.db.BillingSetStatusEnd(ctx, bill.ID, 0, 0, 0, 0, 0, 0, tmBillingEnd); err != nil {
			if stderrors.Is(err, dbhandler.ErrAlreadyEnded) {
				log.Debugf("The billing is already ended. billing_id: %s", bill.ID)
				return nil
			}
			log.Errorf("Could not set status to end for free call. err: %v", err)
			return fmt.Errorf("could not end free billing. err: %w", err)
		}

		res, err := h.db.BillingGet(ctx, bill.ID)
		if err != nil {
			// the record is ended. Publish what was written, a retry would not publish it.
			log.Errorf("Could not get updated billing. err: %v", err)
			tmp := *bill
			tmp.Status = billing.StatusEnd
			tmp.UsageDuration, tmp.BillableUnits = 0, 0
			tmp.AmountToken, tmp.AmountCredit = 0, 0
			tmp.BalanceTokenSnapshot, tmp.BalanceCreditSnapshot = 0, 0
			tmp.TMBillingEnd = tmBillingEnd
			tmp.TMUpdate = h.utilHandler.TimeNow()
			res = &tmp
		}

		promBillingEndTotal.WithLabelValues(string(res.ReferenceType)).Inc()
		if res.TMBillingStart != nil && res.TMBillingEnd != nil {
			promBillingDurationSeconds.WithLabelValues(string(res.ReferenceType)).Observe(res.TMBillingEnd.Sub(*res.TMBillingStart).Seconds())
		}
		h.notifyHandler.PublishEvent(ctx, billing.EventTypeBillingUpdated, res)
		return nil
	}

	// Calculate usage duration and billable units
	var usageDuration int
	var billableUnits int
	switch bill.ReferenceType {
	case billing.ReferenceTypeCall, billing.ReferenceTypeCallExtension, billing.ReferenceTypeSpeaking, billing.ReferenceTypeRecording:
		if bill.TMBillingStart != nil && tmBillingEnd != nil {
			usageDuration = max(int(tmBillingEnd.Sub(*bill.TMBillingStart).Seconds()), 0)
			billableUnits = billing.CalculateBillableUnits(usageDuration)
		}
	case billing.ReferenceTypeSMS, billing.ReferenceTypeMMS, billing.ReferenceTypeEmail, billing.ReferenceTypeNumber, billing.ReferenceTypeNumberRenew:
		usageDuration = 0
		billableUnits = 1
	default:
		// Reached only for an unrecognized internal enum (BillingEnd is invoked
		// by the event subscriber on a billing record we constructed). Classify
		// as INTERNAL — this is not user input.
		log.Errorf("Unsupported billing reference type. reference_type: %s", bill.ReferenceType)
		return cerrors.Internal(
			commonoutline.ServiceNameBillingManager,
			"UNSUPPORTED_REFERENCE_TYPE",
			fmt.Sprintf("The billing reference type %q is not supported.", string(bill.ReferenceType)),
		)
	}

	// Use atomic consume-and-record transaction
	costInfo := billing.GetCostInfo(bill.CostType)
	res, err := h.db.BillingConsumeAndRecord(ctx, bill, bill.AccountID, billableUnits, usageDuration, costInfo, tmBillingEnd)
	if stderrors.Is(err, dbhandler.ErrAlreadyEnded) {
		log.Debugf("The billing is already ended. billing_id: %s", bill.ID)
		return nil
	}
	if err != nil {
		log.Errorf("Could not consume and record billing. err: %v", err)
		return fmt.Errorf("could not consume and record billing. err: %w", err)
	}
	log.WithField("billing", res).Debugf("Billing consumed and recorded. billing_id: %s", res.ID)

	promBillingEndTotal.WithLabelValues(string(res.ReferenceType)).Inc()
	if res.TMBillingStart != nil && res.TMBillingEnd != nil {
		promBillingDurationSeconds.WithLabelValues(string(res.ReferenceType)).Observe(res.TMBillingEnd.Sub(*res.TMBillingStart).Seconds())
	}
	h.notifyHandler.PublishEvent(ctx, billing.EventTypeBillingUpdated, res)

	return nil
}
