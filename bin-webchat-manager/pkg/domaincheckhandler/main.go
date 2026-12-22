package domaincheckhandler

//go:generate mockgen -package domaincheckhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"monorepo/bin-webchat-manager/models/poppy"
)

// limits of one fetch
const (
	requestTimeout   = 5 * time.Second // covers connecting, TLS, the headers and the body
	maxDocumentBytes = 256 << 10

	pathPoppyJSON         = "/.well-known/poppy.json"
	pathProtectedResource = "/.well-known/oauth-protected-resource"

	userAgent = "voipbin-poppy-domain-check"
)

// DomainCheckHandler fetches the two documents of a customer domain and compares them with the expected ones.
type DomainCheckHandler interface {
	// Check fetches https://<domain>/.well-known/poppy.json and /.well-known/oauth-protected-resource
	// and compares each body with the expected document. The domain has to be a normalized host name.
	Check(ctx context.Context, domain string, expectedPoppyJSON []byte, expectedProtectedResource []byte) *poppy.DomainCheck
}

type handler struct {
	client *http.Client
}

// NewDomainCheckHandler returns DomainCheckHandler interface. Every connection is limited by the address guard.
func NewDomainCheckHandler() DomainCheckHandler {
	return newHandler(newProductionClient(requestTimeout))
}

// newHandler is the seam of the tests: they pass a client built by newGuardedClient with their own dial and TLS roots.
func newHandler(client *http.Client) *handler {
	return &handler{
		client: client,
	}
}

func (h *handler) Check(ctx context.Context, domain string, expectedPoppyJSON []byte, expectedProtectedResource []byte) *poppy.DomainCheck {
	res := &poppy.DomainCheck{
		Domain: domain,
	}

	// the domain is validated again: nothing but a normalized host name is ever put into a URL
	normalized, err := poppy.NormalizeDomains([]string{domain})
	if err != nil || len(normalized) != 1 || normalized[0] != domain {
		res.PoppyJSONCheck = poppy.DocumentCheck{Reason: poppy.CheckReasonBlocked}
		res.OAuthProtectedResourceCheck = poppy.DocumentCheck{Reason: poppy.CheckReasonBlocked}
		return res
	}

	res.PoppyJSONCheck = h.checkDocument(ctx, domain, pathPoppyJSON, expectedPoppyJSON)
	res.OAuthProtectedResourceCheck = h.checkDocument(ctx, domain, pathProtectedResource, expectedProtectedResource)
	res.Verified = res.PoppyJSONCheck.Verified && res.OAuthProtectedResourceCheck.Verified

	return res
}

// checkDocument fetches one document and reports the check result.
func (h *handler) checkDocument(ctx context.Context, domain string, path string, expected []byte) poppy.DocumentCheck {
	fail := func(reason poppy.CheckReason) poppy.DocumentCheck {
		return poppy.DocumentCheck{Reason: reason}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+path, nil)
	if err != nil {
		return fail(poppy.CheckReasonBlocked)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := h.client.Do(req)
	if err != nil {
		if errors.Is(err, errBlockedAddress) {
			return fail(poppy.CheckReasonBlocked)
		}
		return fail(poppy.CheckReasonUnreachable)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return fail(poppy.CheckReasonRedirect)
	case resp.StatusCode == http.StatusNotFound:
		return fail(poppy.CheckReasonNotFound)
	case resp.StatusCode != http.StatusOK:
		return fail(poppy.CheckReasonStatus)
	}

	// one byte more than the limit tells an over-size body from a body of exactly the limit
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil {
		return fail(poppy.CheckReasonUnreachable)
	}
	if len(body) > maxDocumentBytes {
		return fail(poppy.CheckReasonTooLarge)
	}

	if !documentsEqual(body, expected) {
		return fail(poppy.CheckReasonMismatch)
	}

	return poppy.DocumentCheck{Verified: true, Reason: poppy.CheckReasonOK}
}
