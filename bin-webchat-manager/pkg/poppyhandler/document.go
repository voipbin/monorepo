package poppyhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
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
	normalized, ok := listedDomain(p, domain)
	if !ok {
		return nil, invalidArgument(reasonDomainNotFound, "The domain is not a domain of this poppy.")
	}

	return h.domainDocuments(p, issuer, normalized)
}

// PublicDocuments returns the documents of one domain for a request without a customer. It does not
// look at the domain check: a domain passes it only once it serves these documents. Every refusal
// is dbhandler.ErrNotFound, so that the answers of the public route do not differ.
func (h *poppyHandler) PublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*poppy.Documents, error) {
	p, err := h.db.PoppyGetActiveByID(ctx, id)
	if err != nil {
		return nil, err
	}

	issuer, ok := h.issuer(p)
	if !ok {
		return nil, dbhandler.ErrNotFound
	}

	normalized, ok := listedDomain(p, domain)
	if !ok {
		return nil, dbhandler.ErrNotFound
	}

	return h.domainDocuments(p, issuer, normalized)
}

// listedDomain returns the normalized form of the domain when it is a domain of the poppy.
func listedDomain(p *poppy.Poppy, domain string) (string, bool) {
	normalized, err := poppy.NormalizeDomains([]string{domain})
	if err != nil || !containsDomain(p.Domains, normalized[0]) {
		return "", false
	}

	return normalized[0], true
}

// domainDocuments returns both documents of a listed domain.
func (h *poppyHandler) domainDocuments(p *poppy.Poppy, issuer string, domain string) (*poppy.Documents, error) {
	poppyJSON, resource, err := h.documents(p, issuer, domain)
	if err != nil {
		return nil, err
	}

	return &poppy.Documents{
		Domain:                 domain,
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
