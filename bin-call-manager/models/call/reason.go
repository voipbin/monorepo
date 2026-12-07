package call

// Reasons of the typed errors that call-manager returns when an outgoing call is refused before it is placed.
// The domain of these errors is call-manager. The names IDENTITY_VERIFICATION_REQUIRED and INSUFFICIENT_BALANCE
// are the same as the reasons that bin-api-manager uses for the same conditions.
const (
	// ReasonDestinationNotWhitelisted: the destination country is not allowed by the outbound config of the customer
	// (PermissionDenied).
	ReasonDestinationNotWhitelisted = "DESTINATION_NOT_WHITELISTED"

	// ReasonIdentityVerificationRequired: the identity of the customer is not verified (PermissionDenied).
	ReasonIdentityVerificationRequired = "IDENTITY_VERIFICATION_REQUIRED"

	// ReasonCustomerNotActive: the account of the customer is not active (PermissionDenied).
	ReasonCustomerNotActive = "CUSTOMER_NOT_ACTIVE"

	// ReasonInsufficientBalance: the balance of the customer is not enough (PaymentRequired).
	ReasonInsufficientBalance = "INSUFFICIENT_BALANCE"

	// ReasonBillingUnavailable: the balance of the customer could not be checked (Unavailable).
	ReasonBillingUnavailable = "BILLING_UNAVAILABLE"

	// ReasonOutboundConfigUnavailable: the outbound config of the customer could not be read (Unavailable).
	ReasonOutboundConfigUnavailable = "OUTBOUND_CONFIG_UNAVAILABLE"

	// ReasonNoRouteAvailable: no dialroute exists for the destination (FailedPrecondition).
	ReasonNoRouteAvailable = "NO_ROUTE_AVAILABLE"

	// ReasonSourceNotOwned: the given source is not an active normal number of the customer and no default source
	// number can replace it (PermissionDenied).
	ReasonSourceNotOwned = "SOURCE_NOT_OWNED"

	// ReasonSourceRequired: no source was given and the customer has no default source number (InvalidArgument).
	ReasonSourceRequired = "SOURCE_REQUIRED"

	// ReasonDefaultSourceInvalid: the default source number of the outbound config is not an active normal number of
	// the customer (FailedPrecondition).
	ReasonDefaultSourceInvalid = "DEFAULT_SOURCE_INVALID"

	// ReasonSourceLookupFailed: the number lookup of the source check failed (Internal).
	ReasonSourceLookupFailed = "SOURCE_LOOKUP_FAILED"
)

// typedOutgoingReasons is the set of the reasons above. CreateCallsOutgoing keeps only an error of this set from a
// tel or sip destination, so that a typed error from a deeper layer does not leak to the caller by accident.
var typedOutgoingReasons = map[string]struct{}{
	ReasonDestinationNotWhitelisted:    {},
	ReasonIdentityVerificationRequired: {},
	ReasonCustomerNotActive:            {},
	ReasonInsufficientBalance:          {},
	ReasonBillingUnavailable:           {},
	ReasonOutboundConfigUnavailable:    {},
	ReasonNoRouteAvailable:             {},
	ReasonSourceNotOwned:               {},
	ReasonSourceRequired:               {},
	ReasonDefaultSourceInvalid:         {},
	ReasonSourceLookupFailed:           {},
}

// IsTypedOutgoingReason returns true if the reason is one of the outgoing call refusal reasons.
func IsTypedOutgoingReason(reason string) bool {
	_, ok := typedOutgoingReasons[reason]
	return ok
}
