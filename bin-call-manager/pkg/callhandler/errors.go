package callhandler

import (
	stderrors "errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/outboundconfig"
)

// The typed errors of an outgoing call that is refused before it is placed. The messages are for the customer: they
// carry no internal detail.

func errInvalidDialTimeout() error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameCallManager,
		call.ReasonInvalidDialTimeout,
		call.MessageInvalidDialTimeout,
	)
}

func errDestinationNotWhitelisted() error {
	return cerrors.PermissionDenied(
		commonoutline.ServiceNameCallManager,
		call.ReasonDestinationNotWhitelisted,
		"The destination is not allowed for outbound calls of this customer. Check the destination number and the outbound configuration.",
	).Wrap(outboundconfig.ErrDestinationNotWhitelisted)
}

func errIdentityVerificationRequired() error {
	return cerrors.PermissionDenied(
		commonoutline.ServiceNameCallManager,
		call.ReasonIdentityVerificationRequired,
		"Customer identity verification is required for calls to phone numbers.",
	)
}

func errCustomerNotActive() error {
	return cerrors.PermissionDenied(
		commonoutline.ServiceNameCallManager,
		call.ReasonCustomerNotActive,
		"The customer account is not active.",
	)
}

func errInsufficientBalance() error {
	return cerrors.PaymentRequired(
		commonoutline.ServiceNameCallManager,
		call.ReasonInsufficientBalance,
		"The balance of the customer is not enough for this call.",
	)
}

func errBillingUnavailable(cause error) error {
	return cerrors.Unavailable(
		commonoutline.ServiceNameCallManager,
		call.ReasonBillingUnavailable,
		"The balance of the customer could not be checked.",
	).Wrap(cause)
}

func errOutboundConfigUnavailable(cause error) error {
	return cerrors.Unavailable(
		commonoutline.ServiceNameCallManager,
		call.ReasonOutboundConfigUnavailable,
		"The outbound configuration of the customer could not be read.",
	).Wrap(cause)
}

func errNoRouteAvailable() error {
	return cerrors.FailedPrecondition(
		commonoutline.ServiceNameCallManager,
		call.ReasonNoRouteAvailable,
		"No route is available for the destination. A provider and a route must be configured for the destination country.",
	)
}

func errSourceNotOwned() error {
	return cerrors.PermissionDenied(
		commonoutline.ServiceNameCallManager,
		call.ReasonSourceNotOwned,
		"The source is not an active number of the customer, and the customer has no default outgoing source number.",
	)
}

func errSourceRequired() error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameCallManager,
		call.ReasonSourceRequired,
		"The source is required because the customer has no default outgoing source number.",
	)
}

func errDefaultSourceInvalid() error {
	return cerrors.FailedPrecondition(
		commonoutline.ServiceNameCallManager,
		call.ReasonDefaultSourceInvalid,
		"The default outgoing source number of the outbound config is not an active number of the customer. Check the outbound config.",
	)
}

func errSourceLookupFailed(cause error) error {
	return cerrors.Internal(
		commonoutline.ServiceNameCallManager,
		call.ReasonSourceLookupFailed,
		"The source could not be verified.",
	).Wrap(cause)
}

// asTypedOutgoingError returns the typed error of the outgoing call refusal in the err, or nil if the err is not one
// of them (another domain, another reason or a plain error).
func asTypedOutgoingError(err error) *cerrors.VoipbinError {
	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		return nil
	}
	if ve.Domain != string(commonoutline.ServiceNameCallManager) || !call.IsTypedOutgoingReason(ve.Reason) {
		return nil
	}

	return ve
}
