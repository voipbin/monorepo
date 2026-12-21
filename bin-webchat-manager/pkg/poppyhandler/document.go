package poppyhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/poppy"
)

// issuer returns the issuer of the poppy, or false when the installation can not carry issuers.
func (h *poppyHandler) issuer(p *poppy.Poppy) (string, bool) {
	if h.issuerBase == "" {
		return "", false
	}

	return poppy.Issuer(h.issuerBase, p.Slug), true
}

// documents returns the two documents of the domain of the poppy.
func (h *poppyHandler) documents(p *poppy.Poppy, issuer string, domain string) (poppyJSON []byte, resource []byte, err error) {
	poppyJSON, err = poppy.BuildPoppyJSON(p, domain, issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("could not build the poppy.json. err: %w", err)
	}

	resource, err = poppy.BuildProtectedResource(domain, issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("could not build the oauth-protected-resource. err: %w", err)
	}

	return poppyJSON, resource, nil
}

// DocumentsGenerate returns the documents the customer publishes on the domain.
func (h *poppyHandler) DocumentsGenerate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, domain string) (*poppy.Documents, error) {
	// the row is read from the database: a stale cache entry would give the customer a document that does not match
	p, err := h.getOwnedFresh(ctx, customerID, id)
	if err != nil {
		return nil, err
	}

	issuer, ok := h.issuer(p)
	if !ok {
		return nil, failedPrecondition(reasonIssuerUnavailable, "The public address of the API can not carry Poppy issuers.")
	}

	// the domain has to be one of the poppy
	normalized, err := poppy.NormalizeDomains([]string{domain})
	if err != nil || !containsDomain(p.Domains, normalized[0]) {
		return nil, invalidArgument(reasonDomainNotFound, "The domain is not a domain of this poppy.")
	}

	poppyJSON, resource, err := h.documents(p, issuer, normalized[0])
	if err != nil {
		return nil, err
	}

	return &poppy.Documents{
		Domain:                 normalized[0],
		PoppyJSON:              string(poppyJSON),
		OAuthProtectedResource: string(resource),
	}, nil
}

func containsDomain(domains []string, domain string) bool {
	for _, d := range domains {
		if d == domain {
			return true
		}
	}

	return false
}
