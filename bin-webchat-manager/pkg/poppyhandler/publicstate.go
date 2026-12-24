package poppyhandler

import (
	"context"

	"github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/poppy"
)

// PublicState tells whether the active poppy of the id may be served.
// An id that is unknown, inactive or deleted is not found.
func (h *poppyHandler) PublicState(ctx context.Context, id uuid.UUID) (*poppy.PublicState, error) {
	p, err := h.db.PoppyGetActiveByID(ctx, id)
	if err != nil {
		return nil, err
	}

	notServing := func(reason poppy.PublicStateReason) (*poppy.PublicState, error) {
		return &poppy.PublicState{Serving: false, Reason: reason}, nil
	}

	issuer, ok := h.issuer(p)
	if !ok {
		return notServing(poppy.PublicStateReasonIssuerUnavailable)
	}

	if len(p.Domains) == 0 {
		return notServing(poppy.PublicStateReasonNoDomains)
	}

	switch p.DomainStatus {
	case poppy.DomainStatusVerified:
	case poppy.DomainStatusFailed:
		return notServing(poppy.PublicStateReasonVerificationFailed)
	default:
		return notServing(poppy.PublicStateReasonNotVerified)
	}

	// a result that is missing, from the future, or older than the validity does not allow serving
	if p.TMDomainCheck == nil {
		return notServing(poppy.PublicStateReasonVerificationStale)
	}
	age := h.utilHandler.TimeNow().Sub(*p.TMDomainCheck)
	if age < 0 || age > domainCheckValidity {
		return notServing(poppy.PublicStateReasonVerificationStale)
	}

	return &poppy.PublicState{
		Serving:              true,
		Poppy:                p,
		Issuer:               issuer,
		ConversationEndpoint: poppy.ConversationEndpoint(issuer),
	}, nil
}
