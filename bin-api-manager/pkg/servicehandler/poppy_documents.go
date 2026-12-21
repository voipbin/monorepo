package servicehandler

import (
	"context"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// PoppyDocumentsGet returns the two documents the customer publishes on one domain of the poppy.
// The stored resource judges ownership by the customer id and answers another customer's poppy,
// a deleted poppy and an unknown id with the same not found error.
func (h *serviceHandler) PoppyDocumentsGet(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID, domain string) (*wcpoppy.Documents, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "PoppyDocumentsGet",
		"customer_id": a.CustomerID,
		"poppy_id":    id,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	res, err := h.reqHandler.WebchatV1PoppyDocumentsGenerate(ctx, a.CustomerID, id, domain)
	if err != nil {
		log.Errorf("Could not get the poppy documents. err: %v", err)
		return nil, err
	}

	return res, nil
}
