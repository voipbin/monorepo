package servicehandler

import (
	"context"
	"fmt"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	omoutdial "monorepo/bin-outdial-manager/models/outdial"

	amagent "monorepo/bin-agent-manager/models/agent"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// outdialGet validates the outdial's ownership and returns the outdial info.
func (h *serviceHandler) outdialGet(ctx context.Context, id uuid.UUID) (*omoutdial.Outdial, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "outdialGet",
		"agent_id": id,
	})

	// send request
	res, err := h.reqHandler.OutdialV1OutdialGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get the outdial info. err: %v", err)
		return nil, err
	}
	log.WithField("outdial", res).Debug("Received result.")

	return res, nil
}

// outdialSetTargetCounts sets the target counts of the given outdials. The caller has already
// checked the permission for every one of them. A count that can not be read is left absent, so it
// is never shown as zero, and it does not fail the request.
func (h *serviceHandler) outdialSetTargetCounts(ctx context.Context, outdials []*omoutdial.WebhookMessage) {
	if len(outdials) == 0 {
		return
	}

	ids := make([]uuid.UUID, 0, len(outdials))
	for _, od := range outdials {
		ids = append(ids, od.ID)
	}

	// without cancel: a client that goes away must not count as a failure of outdial-manager in the
	// circuit breaker. The request has its own timeout.
	counts, err := h.reqHandler.OutdialV1OutdialTargetCounts(context.WithoutCancel(ctx), ids)
	if err != nil {
		logrus.WithField("func", "outdialSetTargetCounts").Warnf("Could not get the target counts. err: %v", err)
		return
	}

	for _, od := range outdials {
		od.TargetCounts = counts[od.ID]
	}
}

// OutdialCreate is a service handler for outdial creation.
func (h *serviceHandler) OutdialCreate(ctx context.Context, a *auth.AuthIdentity, campaignID uuid.UUID, name, detail, data string) (*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialCreate",
		"customer_id": a.CustomerID,
		"campaign_id": campaignID,
		"name":        name,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Creating a new outdial.")

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.OutdialV1OutdialCreate(ctx, a.CustomerID, campaignID, name, detail, data)
	if err != nil {
		log.Errorf("Could not create a new flow. err: %v", err)
		return nil, err
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// OutdialGetsByCustomerID gets the list of outdials of the given customer id.
// It returns list of outdials if it succeed.
func (h *serviceHandler) OutdialGetsByCustomerID(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialGetsByCustomerID",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"size":        size,
		"token":       token,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Getting a outdials.")

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	// get outdials
	filters := map[omoutdial.Field]any{
		omoutdial.FieldCustomerID: a.CustomerID,
		omoutdial.FieldDeleted:    false,
	}
	outdials, err := h.reqHandler.OutdialV1OutdialList(ctx, token, size, filters)
	if err != nil {
		log.Errorf("Could not get outdials info from the outdial-manager. err: %v", err)
		return nil, fmt.Errorf("%w: could not find outdials info", err)
	}

	// create result
	res := []*omoutdial.WebhookMessage{}
	for _, f := range outdials {
		tmp := f.ConvertWebhookMessage()
		res = append(res, tmp)
	}
	h.outdialSetTargetCounts(ctx, res)

	return res, nil
}

// OutdialDelete deletes the outdial.
func (h *serviceHandler) OutdialDelete(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID) (*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialDelete",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"outdial_id":  id,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Deleting a outdial.")

	// get outdial
	od, err := h.outdialGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get outdial info from the outdial-manager. err: %v", err)
		return nil, fmt.Errorf("%w: could not get outdial info", err)
	}

	if !h.hasPermission(ctx, a, od.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.OutdialV1OutdialDelete(ctx, id)
	if err != nil {
		log.Errorf("Could not delete the outdial. err: %v", err)
		return nil, err
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// OutdialGet gets the outdial of the given id.
// It returns outdial if it succeed.
func (h *serviceHandler) OutdialGet(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID) (*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialGet",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"outdial_id":  id,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Getting an outdial.")

	// get outdial
	tmp, err := h.outdialGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get outdial info from the outdial-manager. err: %v", err)
		return nil, fmt.Errorf("%w: could not get outdial info", err)
	}

	if !h.hasPermission(ctx, a, tmp.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	res := tmp.ConvertWebhookMessage()
	h.outdialSetTargetCounts(ctx, []*omoutdial.WebhookMessage{res})
	return res, nil
}

// OutdialUpdateBasicInfo updates the outdial's basic info.
// It returns updated outdial if it succeed.
func (h *serviceHandler) OutdialUpdateBasicInfo(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID, name, detail string) (*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialUpdateBasicInfo",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"outdial_id":  id,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Updating an outdial.")

	// get outdial
	od, err := h.outdialGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get outdial info from the outdial-manager. err: %v", err)
		return nil, fmt.Errorf("%w: could not get outdial info", err)
	}

	if !h.hasPermission(ctx, a, od.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.OutdialV1OutdialUpdateBasicInfo(ctx, id, name, detail)
	if err != nil {
		logrus.Errorf("Could not update the outdial. err: %v", err)
		return nil, err
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// OutdialUpdateCampaignID updates the outdial's campaignID info.
// It returns updated outdial if it succeed.
func (h *serviceHandler) OutdialUpdateCampaignID(ctx context.Context, a *auth.AuthIdentity, id, campaignID uuid.UUID) (*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialUpdateCampaignID",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"outdial_id":  id,
		"campaign_id": campaignID,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Executing OutdialUpdateCampaignID.")

	// get outdial
	od, err := h.outdialGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get outdial info from the outdial-manager. err: %v", err)
		return nil, fmt.Errorf("%w: could not get outdial info", err)
	}

	if !h.hasPermission(ctx, a, od.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.OutdialV1OutdialUpdateCampaignID(ctx, id, campaignID)
	if err != nil {
		logrus.Errorf("Could not update the outdial. err: %v", err)
		return nil, err
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// OutdialUpdateData updates the outdial's data info.
// It returns updated outdial if it succeed.
func (h *serviceHandler) OutdialUpdateData(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID, data string) (*omoutdial.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "OutdialUpdateData",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"outdial_id":  id,
		"data":        data,
	})
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log.Debug("Executing OutdialUpdateData.")

	// get outdial
	od, err := h.outdialGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get outdial info from the outdial-manager. err: %v", err)
		return nil, fmt.Errorf("%w: could not get outdial info", err)
	}

	if !h.hasPermission(ctx, a, od.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.OutdialV1OutdialUpdateData(ctx, id, data)
	if err != nil {
		logrus.Errorf("Could not update the outdial. err: %v", err)
		return nil, err
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}
