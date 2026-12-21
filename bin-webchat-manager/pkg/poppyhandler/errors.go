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
)

func invalidArgument(reason string, message string) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameWebchatManager, reason, message)
}
