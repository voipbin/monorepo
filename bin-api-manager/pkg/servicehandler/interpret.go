package servicehandler

import (
	"context"
	"fmt"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// interpretGet returns the interpretation. The caller validates the ownership.
func (h *serviceHandler) interpretGet(ctx context.Context, interpretID uuid.UUID) (*interpret.Interpret, error) {
	res, err := h.reqHandler.InterpretV1InterpretGet(ctx, interpretID)
	if err != nil {
		return nil, err
	}

	if res.TMDelete != nil {
		return nil, fmt.Errorf("%w: deleted interpret", serviceerrors.ErrStateInvalid)
	}

	return res, nil
}

// interpretGetOwned returns the interpretation after the permission check.
func (h *serviceHandler) interpretGetOwned(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.Interpret, error) {
	tmp, err := h.interpretGet(ctx, interpretID)
	if err != nil {
		return nil, err
	}

	if !h.hasPermission(ctx, a, tmp.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	return tmp, nil
}

// InterpretCreate starts the interpretation of the call. Only that call is interpreted.
// The ownership of the call is validated here, the interpret-manager trusts the customer id.
func (h *serviceHandler) InterpretCreate(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID, opts interpret.Options) (*interpret.WebhookMessage, error) {
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	log := logrus.WithFields(logrus.Fields{
		"func":        "InterpretCreate",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"call_id":     callID,
	})

	c, err := h.callGet(ctx, callID)
	if err != nil {
		log.Infof("Could not get the call info. err: %v", err)
		return nil, err
	}

	if !h.hasPermission(ctx, a, c.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.InterpretV1InterpretCreate(ctx, c.CustomerID, uuid.Nil, callID, opts)
	if err != nil {
		log.Errorf("Could not start the interpretation. err: %v", err)
		return nil, err
	}

	if errDirection := h.interpretVerifyDirection(ctx, opts.Direction, tmp); errDirection != nil {
		return nil, errDirection
	}

	return tmp.ConvertWebhookMessage(), nil
}

// interpretVerifyDirection fails closed against an interpret-manager that ignores the direction
// (an image of the previous version creates an out session whatever was requested). When the direction
// of the created row differs from the requested one (an empty value counts as out), the row is stopped
// and a service unavailable error is returned, so that a session with a wrong direction never keeps running.
func (h *serviceHandler) interpretVerifyDirection(ctx context.Context, requested interpret.Direction, res *interpret.Interpret) error {
	if res == nil {
		return fmt.Errorf("%w: empty interpretation response", serviceerrors.ErrServiceUnavailable)
	}

	if res.Direction.Normalize() == requested.Normalize() {
		return nil
	}

	log := logrus.WithFields(logrus.Fields{
		"func":         "interpretVerifyDirection",
		"interpret_id": res.ID,
		"requested":    requested.Normalize(),
		"created":      res.Direction.Normalize(),
	})
	log.Errorf("The created interpretation has a different direction. Stopping it.")

	if _, err := h.reqHandler.InterpretV1InterpretStop(ctx, res.ID); err != nil {
		log.Errorf("Could not stop the interpretation with the wrong direction. err: %v", err)
	}

	return fmt.Errorf("%w: the interpretation service does not support the requested direction", serviceerrors.ErrServiceUnavailable)
}

// InterpretGet returns the interpretation.
func (h *serviceHandler) InterpretGet(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.WebhookMessage, error) {
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	tmp, err := h.interpretGetOwned(ctx, a, interpretID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// InterpretList returns the interpretations of the customer.
func (h *serviceHandler) InterpretList(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*interpret.WebhookMessage, error) {
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	filters := map[interpret.Field]any{
		interpret.FieldCustomerID: a.CustomerID,
		interpret.FieldDeleted:    false,
	}

	tmps, err := h.reqHandler.InterpretV1InterpretList(ctx, token, size, filters)
	if err != nil {
		return nil, err
	}

	res := []*interpret.WebhookMessage{}
	for i := range tmps {
		res = append(res, tmps[i].ConvertWebhookMessage())
	}

	return res, nil
}

// InterpretStop stops the interpretation.
func (h *serviceHandler) InterpretStop(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.WebhookMessage, error) {
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if _, err := h.interpretGetOwned(ctx, a, interpretID); err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.InterpretV1InterpretStop(ctx, interpretID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// InterpretDelete deletes the interpretation and its utterances.
func (h *serviceHandler) InterpretDelete(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.WebhookMessage, error) {
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if _, err := h.interpretGetOwned(ctx, a, interpretID); err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.InterpretV1InterpretDelete(ctx, interpretID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// InterpretUtteranceList returns the utterances of the interpretation.
func (h *serviceHandler) InterpretUtteranceList(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID, size uint64, token string) ([]*utterance.WebhookMessage, error) {
	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	if _, err := h.interpretGetOwned(ctx, a, interpretID); err != nil {
		return nil, err
	}

	tmps, err := h.reqHandler.InterpretV1UtteranceList(ctx, interpretID, token, size)
	if err != nil {
		return nil, err
	}

	res := []*utterance.WebhookMessage{}
	for i := range tmps {
		res = append(res, tmps[i].ConvertWebhookMessage())
	}

	return res, nil
}
