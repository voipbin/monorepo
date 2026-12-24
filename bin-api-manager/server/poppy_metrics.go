package server

import (
	"errors"
	"net/http"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	"monorepo/bin-api-manager/pkg/serviceerrors"

	"github.com/gin-gonic/gin"
)

// poppyOAuthResult is the metric label of an answer of the token or device authorization endpoint.
// It is false for the 404 of a poppy that is not served, which is not counted.
func poppyOAuthResult(err error) (string, bool) {
	var oe *poppy.OAuthError
	switch {
	case err == nil:
		return poppymetrics.ResultIssued, true
	case errors.As(err, &oe) && oe.Status == http.StatusTooManyRequests:
		return poppymetrics.ResultRateLimited, true
	case errors.As(err, &oe):
		return oe.Code, true
	case errors.Is(err, serviceerrors.ErrNotFound):
		return "", false
	default:
		return poppymetrics.ResultError, true
	}
}

// poppyGrantTypeLabel maps the grant type a client sent to the metric label.
func poppyGrantTypeLabel(grantType string) string {
	switch grantType {
	case poppy.GrantTypeAuthorizationCode:
		return poppymetrics.GrantTypeAuthorizationCode
	case poppy.GrantTypeDeviceCode:
		return poppymetrics.GrantTypeDeviceCode
	case poppy.GrantTypeRefreshToken:
		return poppymetrics.GrantTypeRefreshToken
	default:
		return poppymetrics.GrantTypeOther
	}
}

func countPoppyToken(grantType string, err error) {
	if result, ok := poppyOAuthResult(err); ok {
		poppymetrics.Token(poppyGrantTypeLabel(grantType), result)
	}
}

func countPoppyDeviceAuthorization(err error) {
	if result, ok := poppyOAuthResult(err); ok {
		poppymetrics.DeviceAuthorization(result)
	}
}

// poppyAccess checks the agent of a conversation request and counts the result.
func (h *PoppyPublicServer) poppyAccess(c *gin.Context, poppyID string, in *poppy.SessionInput) (*poppy.Access, error) {
	res, err := h.serviceHandler.PoppyConversationAccess(c.Request.Context(), poppyID, in)

	var pe *poppy.Error
	switch {
	case err == nil:
		poppymetrics.RequestAuth(poppymetrics.ResultOK)
	case errors.As(err, &pe):
		poppymetrics.RequestAuth(pe.Code)
	case errors.Is(err, poppy.ErrBusy):
		poppymetrics.RequestAuth(poppymetrics.ResultBusy)
	case errors.Is(err, serviceerrors.ErrNotFound):
	default:
		poppymetrics.RequestAuth(poppymetrics.ResultError)
	}

	return res, err
}
