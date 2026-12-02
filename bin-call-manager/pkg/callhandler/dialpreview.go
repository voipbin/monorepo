package callhandler

import (
	"context"
	stderrors "errors"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-call-manager/models/dialspec"
)

// DialPreview returns what an outgoing call to the destination through the provider would put on the wire.
// It reads the provider and runs BuildDialSpec, the same function the real dial uses.
// No call, channel or flow is created.
func (h *callHandler) DialPreview(ctx context.Context, providerID uuid.UUID, destination string) (*dialspec.DialSpec, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "DialPreview",
		"provider_id": providerID,
	})

	pr, err := h.reqHandler.RouteV1ProviderGet(ctx, providerID)
	if err != nil {
		if stderrors.Is(err, requesthandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameCallManager,
				"PROVIDER_NOT_FOUND",
				"The provider was not found.",
			).Wrap(err)
		}
		log.Errorf("Could not get the provider. err: %v", err)
		return nil, err
	}

	return BuildDialSpec(pr, destination, log), nil
}
