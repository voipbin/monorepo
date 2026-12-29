package dbhandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

// VerificationAISessionGet returns the session of a verification that an AI started, or nil.
func (h *handler) VerificationAISessionGet(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID) (*verification.AISession, error) {
	return h.cache.VerificationAISessionGet(ctx, referenceType, referenceID)
}

// VerificationAISessionSet writes the session.
func (h *handler) VerificationAISessionSet(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, s *verification.AISession) error {
	return h.cache.VerificationAISessionSet(ctx, referenceType, referenceID, s)
}

// VerificationAIDigitAdd adds a pressed key.
func (h *handler) VerificationAIDigitAdd(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64, digit string, now time.Time) (verification.DigitResult, error) {
	return h.cache.VerificationAIDigitAdd(ctx, referenceType, referenceID, pressedMS, digit, now)
}

// VerificationAIDigitClaim takes the complete input.
func (h *handler) VerificationAIDigitClaim(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64) (string, error) {
	return h.cache.VerificationAIDigitClaim(ctx, referenceType, referenceID, pressedMS)
}

// VerificationAIDigitRelease ends the handling of a taken input.
func (h *handler) VerificationAIDigitRelease(ctx context.Context, referenceType verification.ReferenceType, referenceID uuid.UUID, pressedMS int64) error {
	return h.cache.VerificationAIDigitRelease(ctx, referenceType, referenceID, pressedMS)
}
