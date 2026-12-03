package providerhelperhandler

import (
	"context"

	"github.com/sirupsen/logrus"

	"monorepo/bin-ai-manager/models/providerhelper"
)

// Status reports whether the helper is usable: the key it needs is configured. A key that can not be read is
// reported as not available. It takes no semaphore and no counter.
func (h *providerHelperHandler) Status(ctx context.Context) *providerhelper.StatusResponse {
	available, err := h.keyConfigured(ctx)
	if err != nil {
		logrus.WithField("func", "Status").WithError(err).Warn("Could not read the provider helper key; reporting the helper as unavailable.")
		available = false
	}
	return &providerhelper.StatusResponse{Available: available}
}
