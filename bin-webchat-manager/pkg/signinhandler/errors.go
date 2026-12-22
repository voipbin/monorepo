package signinhandler

import (
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// reasons of the typed errors
const (
	reasonNotFound             = "POPPY_NOT_FOUND"
	reasonSignInDisabled       = "POPPY_SIGN_IN_DISABLED"
	reasonNotConfigured        = "POPPY_SIGN_IN_NOT_CONFIGURED"
	reasonUnauthorizedClient   = "POPPY_UNAUTHORIZED_CLIENT"
	reasonInvalidRequest       = "POPPY_INVALID_REQUEST"
	reasonInvalidScope         = "POPPY_INVALID_SCOPE"
	reasonInvalidGrant         = "POPPY_INVALID_GRANT"
	reasonAuthorizationPending = "POPPY_AUTHORIZATION_PENDING"
	reasonSlowDown             = "POPPY_SLOW_DOWN"
	reasonAccessDenied         = "POPPY_ACCESS_DENIED"
	reasonExpiredToken         = "POPPY_EXPIRED_TOKEN"
	reasonUserCodeNotFound     = "POPPY_USER_CODE_NOT_FOUND"
	reasonGrantNotFound        = "POPPY_GRANT_NOT_FOUND"
)

const domain = commonoutline.ServiceNameWebchatManager

func errNotFound() error {
	return cerrors.NotFound(domain, reasonNotFound, "The poppy was not found.")
}

func errInvalidRequest(message string) error {
	return cerrors.InvalidArgument(domain, reasonInvalidRequest, message)
}

func errInvalidScope() error {
	return cerrors.InvalidArgument(domain, reasonInvalidScope, "The scope is not allowed.")
}

func errPrecondition(reason string, message string) error {
	return cerrors.FailedPrecondition(domain, reason, message)
}

func errInvalidGrant() error {
	return errPrecondition(reasonInvalidGrant, "The code or token is not valid.")
}

func errNotConfigured() error {
	return errPrecondition(reasonNotConfigured, "Sign-in is not available on this platform.")
}

func errUserCodeNotFound() error {
	return cerrors.NotFound(domain, reasonUserCodeNotFound, "The code was not found.")
}

func errGrantNotFound() error {
	return cerrors.NotFound(domain, reasonGrantNotFound, "The grant was not found.")
}
