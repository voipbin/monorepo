package dbhandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-flow-manager/models/verification"
)

// The verification state is kept only in the cache; these methods hand the calls to it so that the
// activeflow handler keeps a single storage dependency.

// VerificationReserve checks the limits and stores a new pending state.
func (h *handler) VerificationReserve(ctx context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
	return h.cache.VerificationReserve(ctx, p)
}

// VerificationCancel removes the pending state of the issue of p.
func (h *handler) VerificationCancel(ctx context.Context, p *verification.ReserveParams, refund bool) (bool, error) {
	return h.cache.VerificationCancel(ctx, p, refund)
}

// VerificationVerify checks the code against the state of the conversation.
func (h *handler) VerificationVerify(ctx context.Context, conversationID uuid.UUID, code string, formatOK bool, now time.Time) (*verification.Verified, error) {
	return h.cache.VerificationVerify(ctx, conversationID, code, formatOK, now)
}

// VerificationStatusGet returns the stored state of the conversation.
func (h *handler) VerificationStatusGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.Status, error) {
	return h.cache.VerificationStatusGet(ctx, conversationID, now)
}

// VerificationProgressGet returns the stored state of the conversation with the issue count.
func (h *handler) VerificationProgressGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.Progress, error) {
	return h.cache.VerificationProgressGet(ctx, conversationID, now)
}

// VerificationAttempt checks the input of the visitor for sms_verification.
func (h *handler) VerificationAttempt(ctx context.Context, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.Verified, error) {
	return h.cache.VerificationAttempt(ctx, conversationID, code, limit, now)
}

// VerificationFail records the failure of sms_verification.
func (h *handler) VerificationFail(ctx context.Context, conversationID uuid.UUID, reason string, dropState bool) (bool, error) {
	return h.cache.VerificationFail(ctx, conversationID, reason, dropState)
}

// VerificationFailureGet returns the reason of the failure of the conversation, or an empty string.
func (h *handler) VerificationFailureGet(ctx context.Context, conversationID uuid.UUID) (string, error) {
	return h.cache.VerificationFailureGet(ctx, conversationID)
}

// VerificationEmailAttempt checks the input of the visitor for email_verification.
func (h *handler) VerificationEmailAttempt(ctx context.Context, conversationID uuid.UUID, code string, limit int, now time.Time) (*verification.EmailVerified, error) {
	return h.cache.VerificationEmailAttempt(ctx, conversationID, code, limit, now)
}

// VerificationEmailProgressGet returns the stored state of the email verification of the conversation.
func (h *handler) VerificationEmailProgressGet(ctx context.Context, conversationID uuid.UUID, now time.Time) (*verification.EmailProgress, error) {
	return h.cache.VerificationEmailProgressGet(ctx, conversationID, now)
}

// VerificationEmailFail records the failure of email_verification.
func (h *handler) VerificationEmailFail(ctx context.Context, conversationID uuid.UUID, reason string, dropState bool) (bool, error) {
	return h.cache.VerificationEmailFail(ctx, conversationID, reason, dropState)
}

// VerificationEmailFailureGet returns the reason of the failure of the email verification, or an empty string.
func (h *handler) VerificationEmailFailureGet(ctx context.Context, conversationID uuid.UUID) (string, error) {
	return h.cache.VerificationEmailFailureGet(ctx, conversationID)
}
