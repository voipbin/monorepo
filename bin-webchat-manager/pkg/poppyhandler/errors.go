package poppyhandler

import (
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// reasons of the typed errors
const (
	reasonCustomerRequired        = "POPPY_CUSTOMER_REQUIRED"
	reasonNameInvalid             = "POPPY_NAME_INVALID"
	reasonSlugInvalid             = "POPPY_SLUG_INVALID"
	reasonSlugReserved            = "POPPY_SLUG_RESERVED"
	reasonSlugAlreadyExists       = "POPPY_SLUG_ALREADY_EXISTS"
	reasonOrganizationNameInvalid = "POPPY_ORGANIZATION_NAME_INVALID"
	reasonAgentDescriptionInvalid = "POPPY_AGENT_DESCRIPTION_INVALID"
	reasonDomainsInvalid          = "POPPY_DOMAINS_INVALID"
	reasonStatusInvalid           = "POPPY_STATUS_INVALID"
	reasonBlockedClientIDsInvalid = "POPPY_BLOCKED_CLIENT_IDS_INVALID"
	reasonPageTokenInvalid        = "POPPY_PAGE_TOKEN_INVALID"

	reasonSignInSourceInvalid         = "POPPY_SIGN_IN_SOURCE_INVALID"
	reasonSignInSourceRequired        = "POPPY_SIGN_IN_SOURCE_REQUIRED"
	reasonSignInScopesInvalid         = "POPPY_SIGN_IN_SCOPES_INVALID"
	reasonSignInDailySendLimitInvalid = "POPPY_SIGN_IN_DAILY_SEND_LIMIT_INVALID"
	reasonSignInNotConfigured         = "POPPY_SIGN_IN_NOT_CONFIGURED"
	reasonUpdateConflict              = "POPPY_UPDATE_CONFLICT"
	reasonSigningKeyNotFound          = "POPPY_SIGNING_KEY_NOT_FOUND"
	reasonSigningKeyLimit             = "POPPY_SIGNING_KEY_LIMIT"

	reasonDomainNotFound         = "POPPY_DOMAIN_NOT_FOUND"
	reasonIssuerUnavailable      = "POPPY_ISSUER_UNAVAILABLE"
	reasonDomainCheckTooFrequent = "POPPY_DOMAIN_CHECK_TOO_FREQUENT"
	reasonDomainCheckBusy        = "POPPY_DOMAIN_CHECK_BUSY"
	reasonDomainCheckSuperseded  = "POPPY_DOMAIN_CHECK_SUPERSEDED"
)

func invalidArgument(reason string, message string) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameWebchatManager, reason, message)
}

func failedPrecondition(reason string, message string) error {
	return cerrors.FailedPrecondition(commonoutline.ServiceNameWebchatManager, reason, message)
}

func resourceExhausted(reason string, message string) error {
	return cerrors.ResourceExhausted(commonoutline.ServiceNameWebchatManager, reason, message)
}
