package cachehandler

import (
	"context"
	"fmt"
	"time"

	uuid "github.com/gofrs/uuid"
)

// providerHelperCountKey is the per-customer daily counter of provider helper interpretations
// (VOIP-1746). It is separate from the Assistant Builder and Flow Builder keys so that one feature's
// usage never spends another's allowance. The key carries the customer id only.
func providerHelperCountKey(customerID uuid.UUID) string {
	return fmt.Sprintf("ai:provider_helper:interpret:count:%s", customerID)
}

// ProviderHelperCountIncr counts one provider helper interpretation for the customer and returns the new
// count. It uses the same fixed-window script as BuilderChatCountIncr.
func (h *handler) ProviderHelperCountIncr(ctx context.Context, customerID uuid.UUID, ttl time.Duration) (int64, error) {
	return h.Cache.Eval(ctx, builderChatCountScript,
		[]string{providerHelperCountKey(customerID)},
		listenTTLSeconds(ttl),
	).Int64()
}
