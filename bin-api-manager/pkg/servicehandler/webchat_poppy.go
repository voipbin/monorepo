package servicehandler

import (
	"context"
	"errors"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"

	amagent "monorepo/bin-agent-manager/models/agent"

	nmnumber "monorepo/bin-number-manager/models/number"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmsignin "monorepo/bin-poppy-manager/models/signin"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// poppyGet reads the poppy of the customer. The request is scoped to the customer,
// and the result is checked again here, so that the tenant isolation does not rest
// on the stored resource alone: a poppy of another customer and a deleted poppy
// are both reported as not found.
func (h *serviceHandler) poppyGet(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "poppyGet",
		"customer_id": customerID,
		"poppy_id":    id,
	})

	res, err := h.reqHandler.PoppyV1PoppyGet(ctx, customerID, id)
	if err != nil {
		log.Errorf("Could not get the poppy info. err: %v", err)
		return nil, err
	}

	if res.CustomerID != customerID || res.TMDelete != nil {
		log.Info("The poppy does not belong to the customer or is deleted.")
		return nil, serviceerrors.ErrNotFound
	}

	return res, nil
}

// poppyCheckFlows verifies that each referenced flow belongs to the customer.
// The session flow is checked first. The nil uuid means no flow and is skipped.
func (h *serviceHandler) poppyCheckFlows(ctx context.Context, customerID uuid.UUID, sessionFlowID uuid.UUID, messageFlowID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "poppyCheckFlows",
		"customer_id": customerID,
	})

	for _, flowID := range []uuid.UUID{sessionFlowID, messageFlowID} {
		if flowID == uuid.Nil {
			continue
		}

		f, err := h.flowGet(ctx, flowID)
		if err != nil {
			log.Errorf("Could not get the flow. flow_id: %s, err: %v", flowID, err)
			return err
		}

		if f.CustomerID != customerID {
			log.Infof("The flow does not belong to the customer. flow_id: %s", flowID)
			return serviceerrors.ErrPermissionDenied
		}
	}

	return nil
}

// poppyCheckSignInSource verifies that the number the sign-in codes are sent from is a normal,
// active number of the customer: the number of the request, or the stored one when the request turns
// phone sign-in on without a number. Clearing the number needs no check.
//
// It returns the change to apply. A number that is refused but only repeats the stored one, while phone
// sign-in stays off, is taken out of the change instead of refusing the request: a kept number that was
// released must not block the settings of email sign-in. It is not written again, so that it can not
// replace a number that another request stored in the meantime.
func (h *serviceHandler) poppyCheckSignInSource(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID, signIn pmpoppy.SignInChange) (pmpoppy.SignInChange, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "poppyCheckSignInSource",
		"customer_id": customerID,
		"poppy_id":    poppyID,
	})

	isTrue := func(v *bool) bool { return v != nil && *v }
	asksPhone := isTrue(signIn.Enabled) || isTrue(signIn.PhoneEnabled)
	if signIn.SourceNumber == nil && !asksPhone {
		return signIn, nil
	}
	if signIn.SourceNumber != nil && *signIn.SourceNumber == "" {
		return signIn, nil
	}

	// the stored row, not a cached one
	stored := func() (*pmpoppy.Poppy, bool, error) {
		res, err := h.reqHandler.PoppyV1PoppyGetFresh(ctx, customerID, poppyID)
		if err != nil {
			log.Errorf("Could not get the poppy info. err: %v", err)
			return nil, false, err
		}
		phone, _, errResolve := pmpoppy.ResolveSignIn(res.SignInEnabled, res.SignInEmailEnabled, signIn, false)

		// a contradicting request is refused by poppy-manager
		return res, errResolve == nil && phone, nil
	}

	if signIn.SourceNumber == nil {
		p, phone, err := stored()
		if err != nil {
			return signIn, err
		}
		if !phone || p.SignInSourceNumber == "" {
			// poppy-manager refuses to turn phone sign-in on without a number
			return signIn, nil
		}

		return signIn, h.poppyCheckNumberOwned(ctx, customerID, p.SignInSourceNumber)
	}

	errOwned := h.poppyCheckNumberOwned(ctx, customerID, *signIn.SourceNumber)
	if !errors.Is(errOwned, serviceerrors.ErrCaseSourceNotOwned) {
		return signIn, errOwned
	}

	p, phone, err := stored()
	if err != nil {
		return signIn, err
	}
	if phone || p.SignInSourceNumber != *signIn.SourceNumber {
		return signIn, errOwned
	}
	signIn.SourceNumber = nil

	return signIn, nil
}

// poppyCheckNumberOwned returns ErrCaseSourceNotOwned unless the number is a normal, active number of
// the customer.
func (h *serviceHandler) poppyCheckNumberOwned(ctx context.Context, customerID uuid.UUID, number string) error {
	numbers, err := h.reqHandler.NumberV1NumberList(ctx, "", 1, map[nmnumber.Field]any{
		nmnumber.FieldCustomerID: customerID,
		nmnumber.FieldNumber:     number,
		nmnumber.FieldType:       nmnumber.TypeNormal,
		nmnumber.FieldStatus:     nmnumber.StatusActive,
		nmnumber.FieldDeleted:    false,
	})
	if err != nil {
		logrus.WithFields(logrus.Fields{"func": "poppyCheckNumberOwned", "customer_id": customerID}).Errorf("Could not list numbers. err: %v", err)
		return err
	}
	if len(numbers) == 0 {
		logrus.WithFields(logrus.Fields{"func": "poppyCheckNumberOwned", "customer_id": customerID}).Info("The sign-in source number is not an active number of the customer.")
		return serviceerrors.ErrCaseSourceNotOwned
	}

	return nil
}

// poppyAllowed returns the permission error when the caller is not a customer admin or manager.
func (h *serviceHandler) poppyAllowed(ctx context.Context, a *auth.AuthIdentity) error {
	if a.IsDirect() {
		return serviceerrors.ErrDirectAccessNotSupported
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		return serviceerrors.ErrPermissionDenied
	}

	return nil
}

// WebchatPoppyGet sends a request to poppy-manager to get the poppy.
func (h *serviceHandler) WebchatPoppyGet(ctx context.Context, a *auth.AuthIdentity, poppyID uuid.UUID) (*pmpoppy.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "WebchatPoppyGet",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"poppy_id":    poppyID,
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	tmp, err := h.poppyGet(ctx, a.CustomerID, poppyID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// WebchatPoppyList sends a request to poppy-manager to get a list of poppies.
func (h *serviceHandler) WebchatPoppyList(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*pmpoppy.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "WebchatPoppyList",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	filters := map[pmpoppy.Field]any{
		pmpoppy.FieldCustomerID: a.CustomerID,
		pmpoppy.FieldDeleted:    false,
	}

	tmps, err := h.reqHandler.PoppyV1PoppyList(ctx, token, size, filters)
	if err != nil {
		log.Errorf("Could not get poppies from the poppy-manager. err: %v", err)
		return nil, err
	}

	res := []*pmpoppy.WebhookMessage{}
	for _, tmp := range tmps {
		res = append(res, tmp.ConvertWebhookMessage())
	}

	return res, nil
}

// WebchatPoppyCreate sends a request to poppy-manager to create a poppy.
func (h *serviceHandler) WebchatPoppyCreate(
	ctx context.Context,
	a *auth.AuthIdentity,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	signIn pmpoppy.SignInChange,
) (*pmpoppy.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "WebchatPoppyCreate",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	// A flow of another customer would let this customer start that flow through the poppy.
	if err := h.poppyCheckFlows(ctx, a.CustomerID, sessionFlowID, messageFlowID); err != nil {
		return nil, err
	}

	// The sign-in codes are sent from the source number, so it has to be a number of the customer.
	if number := signIn.SourceNumber; number != nil && *number != "" {
		if err := h.poppyCheckNumberOwned(ctx, a.CustomerID, *number); err != nil {
			return nil, err
		}
	}

	tmp, err := h.reqHandler.PoppyV1PoppyCreate(ctx, a.CustomerID, name, organizationName, agentDescription, domains, sessionFlowID, messageFlowID, signIn)
	if err != nil {
		log.Errorf("Could not create the poppy. err: %v", err)
		return nil, err
	}
	log.WithField("poppy", tmp).Debug("Created a new poppy.")

	return tmp.ConvertWebhookMessage(), nil
}

// WebchatPoppyUpdate sends a request to poppy-manager to update the poppy.
func (h *serviceHandler) WebchatPoppyUpdate(
	ctx context.Context,
	a *auth.AuthIdentity,
	poppyID uuid.UUID,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	status *pmpoppy.Status,
	blockedClientIDs *[]string,
	signIn pmpoppy.SignInChange,
) (*pmpoppy.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "WebchatPoppyUpdate",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"poppy_id":    poppyID,
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	// The pre-read comes before any change: another customer's poppy and a deleted
	// poppy end here as not found, and no changing request is sent.
	if _, err := h.poppyGet(ctx, a.CustomerID, poppyID); err != nil {
		return nil, err
	}

	if err := h.poppyCheckFlows(ctx, a.CustomerID, sessionFlowID, messageFlowID); err != nil {
		return nil, err
	}

	// The sign-in codes are sent from the source number, so it has to be a number of the customer.
	signIn, err := h.poppyCheckSignInSource(ctx, a.CustomerID, poppyID, signIn)
	if err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.PoppyV1PoppyUpdate(ctx, a.CustomerID, poppyID, name, organizationName, agentDescription, domains, sessionFlowID, messageFlowID, status, blockedClientIDs, signIn)
	if err != nil {
		log.Errorf("Could not update the poppy. err: %v", err)
		return nil, err
	}
	log.Debugf("Updated poppy. poppy_id: %s", tmp.ID)

	return tmp.ConvertWebhookMessage(), nil
}

// WebchatPoppyDelete sends a request to poppy-manager to delete the poppy.
func (h *serviceHandler) WebchatPoppyDelete(ctx context.Context, a *auth.AuthIdentity, poppyID uuid.UUID) (*pmpoppy.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "WebchatPoppyDelete",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"poppy_id":    poppyID,
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	if _, err := h.poppyGet(ctx, a.CustomerID, poppyID); err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.PoppyV1PoppyDelete(ctx, a.CustomerID, poppyID)
	if err != nil {
		log.Errorf("Could not delete the poppy. err: %v", err)
		return nil, err
	}
	log.WithField("poppy", tmp).Debugf("Deleted poppy. poppy_id: %s", tmp.ID)

	return tmp.ConvertWebhookMessage(), nil
}

// WebchatPoppySigningKeyRotate sends a request to poppy-manager to store a new signing key of the
// issuer.
func (h *serviceHandler) WebchatPoppySigningKeyRotate(ctx context.Context, a *auth.AuthIdentity, poppyID uuid.UUID, revokePrevious bool) (*pmsignin.KeyRotation, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "WebchatPoppySigningKeyRotate",
		"customer_id":     a.CustomerID,
		"username":        a.DisplayName(),
		"poppy_id":        poppyID,
		"revoke_previous": revokePrevious,
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	if _, err := h.poppyGet(ctx, a.CustomerID, poppyID); err != nil {
		return nil, err
	}

	res, err := h.reqHandler.PoppyV1PoppySigningKeyRotate(ctx, a.CustomerID, poppyID, revokePrevious)
	if err != nil {
		log.Errorf("Could not rotate the signing key. err: %v", err)
		return nil, err
	}
	log.Infof("Rotated the signing key. kid: %s", res.KID)

	return res, nil
}

// WebchatPoppyGrantsRevoke sends a request to poppy-manager to end every sign-in of the poppy.
func (h *serviceHandler) WebchatPoppyGrantsRevoke(ctx context.Context, a *auth.AuthIdentity, poppyID uuid.UUID) (*pmsignin.GrantsRevocation, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "WebchatPoppyGrantsRevoke",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"poppy_id":    poppyID,
	})

	if err := h.poppyAllowed(ctx, a); err != nil {
		log.Infof("The caller is not allowed. err: %v", err)
		return nil, err
	}

	if _, err := h.poppyGet(ctx, a.CustomerID, poppyID); err != nil {
		return nil, err
	}

	res, err := h.reqHandler.PoppyV1PoppyGrantsRevoke(ctx, a.CustomerID, poppyID)
	if err != nil {
		log.Errorf("Could not revoke the grants. err: %v", err)
		return nil, err
	}
	log.Infof("Revoked the grants. count: %d", res.Revoked)

	return res, nil
}
