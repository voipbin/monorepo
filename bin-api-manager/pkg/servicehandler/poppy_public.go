package servicehandler

import (
	"context"
	stderrors "errors"
	"strings"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// isPoppyNotFound returns true if the error of the public state call says that there is no such poppy.
func isPoppyNotFound(err error) bool {
	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
		return true
	}

	return stderrors.Is(err, requesthandler.ErrNotFound) || stderrors.Is(err, serviceerrors.ErrNotFound)
}

// poppyPublicState is the gate of the public Poppy routes. It returns the public state of the poppy
// only when the configuration may be answered; every other case, whatever the reason, is
// serviceerrors.ErrNotFound so that the routes answer one and the same 404.
func (h *serviceHandler) poppyPublicState(ctx context.Context, poppyID string) (*wcpoppy.PublicState, error) {
	id, ok := wcpoppy.ParsePublicID(poppyID)
	if !ok {
		return nil, serviceerrors.ErrNotFound
	}

	log := logrus.WithFields(logrus.Fields{
		"func":     "poppyPublicState",
		"poppy_id": id,
	})

	state, err := h.reqHandler.WebchatV1PoppyPublicState(ctx, id)
	if err != nil {
		if isPoppyNotFound(err) {
			return nil, serviceerrors.ErrNotFound
		}

		log.Errorf("Could not get the public state of the poppy. err: %v", err)
		return nil, err
	}

	if state == nil || !state.Serving || state.Poppy == nil {
		if state != nil {
			log.Debugf("The poppy is not served. reason: %s", state.Reason)
		}
		return nil, serviceerrors.ErrNotFound
	}

	if state.Poppy.ID != id || len(state.Poppy.Domains) == 0 ||
		!strings.HasPrefix(state.Issuer, "https://") || !strings.HasSuffix(state.Issuer, "/poppies/"+poppyID) {
		log.Errorf("The public state of the poppy is inconsistent. issuer: %s", state.Issuer)
		return nil, serviceerrors.ErrNotFound
	}

	return state, nil
}

// PoppyPublicDocuments returns the documents of one domain of the active poppy of the id. It does
// not look at the domain check, because a domain passes it only once it serves these documents.
func (h *serviceHandler) PoppyPublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*wcpoppy.Documents, error) {
	// like the conversation routes, the call does not end with the request; the RPC timeout applies
	res, err := h.reqHandler.WebchatV1PoppyPublicDocuments(context.WithoutCancel(ctx), id, domain)
	if err != nil {
		if isPoppyNotFound(err) {
			return nil, serviceerrors.ErrNotFound
		}

		logrus.WithFields(logrus.Fields{
			"func":     "PoppyPublicDocuments",
			"poppy_id": id,
		}).Errorf("Could not get the public documents of the poppy. err: %v", err)
		return nil, err
	}

	return res, nil
}

// PoppyPublicMetadataGet returns the RFC 8414 metadata of the issuer of the poppy.
func (h *serviceHandler) PoppyPublicMetadataGet(ctx context.Context, poppyID string) (*poppy.AuthorizationServerMetadata, error) {
	state, err := h.poppyPublicState(ctx, poppyID)
	if err != nil {
		return nil, err
	}

	resources := make([]string, 0, len(state.Poppy.Domains))
	for _, domain := range state.Poppy.Domains {
		resources = append(resources, "https://"+domain)
	}

	res := &poppy.AuthorizationServerMetadata{
		Issuer:                 state.Issuer,
		TokenEndpoint:          state.Issuer + poppy.TokenEndpointSuffix,
		RevocationEndpoint:     state.Issuer + poppy.RevocationEndpointSuffix,
		GrantTypesSupported:    []string{poppy.GrantTypeRefreshToken},
		ResponseTypesSupported: []string{},
		ProtectedResources:     resources,
	}
	if !state.Poppy.OffersSignIn() {
		return res, nil
	}

	// an issuer without a signing key can not answer a sign-in. A failed call is an error, so that
	// a temporary problem is never answered as a company without sign-in.
	keys, err := h.reqHandler.WebchatV1PoppyKeyList(ctx, state.Poppy.ID)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return res, nil
	}

	res.AuthorizationEndpoint = state.Issuer + poppy.AuthorizationEndpointSuffix
	res.DeviceAuthorizationEndpoint = state.Issuer + poppy.DeviceAuthorizationEndpointSuffix
	res.GrantTypesSupported = []string{poppy.GrantTypeRefreshToken, poppy.GrantTypeAuthorizationCode, poppy.GrantTypeDeviceCode}
	res.ResponseTypesSupported = []string{"code"}
	res.CodeChallengeMethodsSupported = []string{"S256"}
	res.ScopesSupported = state.Poppy.ScopeNames()
	res.AuthorizationResponseIssParameterSupported = true
	res.TokenEndpointAuthMethodsSupported = []string{"private_key_jwt"}
	res.TokenEndpointAuthSigningAlgs = []string{"ES256", "PS384"}
	res.RevocationEndpointAuthMethodsSupported = []string{"private_key_jwt"}
	res.RevocationEndpointAuthSigningAlgs = []string{"ES256", "PS384"}

	return res, nil
}
