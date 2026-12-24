package poppyhandler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

// getOwnedFresh is getOwned on a row read from the database: the cache is not trusted.
func (h *poppyHandler) getOwnedFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error) {
	if customerID == uuid.Nil {
		return nil, invalidArgument(reasonCustomerRequired, "The customer id is required.")
	}

	res, err := h.db.PoppyGetFresh(ctx, id)
	if err != nil {
		return nil, err
	}

	if res.CustomerID != customerID || res.TMDelete != nil {
		return nil, dbhandler.ErrNotFound
	}

	return res, nil
}

// checkDomains checks every domain of the poppy (in parallel, at most 10) and returns the results in the
// stored order of the domains with the status that results from them. A poppy without domains is unverified.
func (h *poppyHandler) checkDomains(ctx context.Context, p *poppy.Poppy, issuer string) ([]poppy.DomainCheck, poppy.DomainStatus, error) {
	domains := make([]poppy.DomainCheck, len(p.Domains))

	// the expected documents are built first: a failure here must not cost a network round
	expectedPoppyJSON := make([][]byte, len(p.Domains))
	expectedResource := make([][]byte, len(p.Domains))
	for i, d := range p.Domains {
		pj, res, err := h.documents(p, issuer, d)
		if err != nil {
			return nil, "", err
		}
		expectedPoppyJSON[i] = pj
		expectedResource[i] = res
	}

	var wg sync.WaitGroup
	for i, d := range p.Domains {
		wg.Add(1)
		go func(i int, d string) {
			defer wg.Done()
			domains[i] = *h.domainCheck.Check(ctx, d, expectedPoppyJSON[i], expectedResource[i])
		}(i, d)
	}
	wg.Wait()

	if len(domains) == 0 {
		return domains, poppy.DomainStatusUnverified, nil
	}

	for _, d := range domains {
		if !d.Verified {
			return domains, poppy.DomainStatusFailed, nil
		}
	}

	return domains, poppy.DomainStatusVerified, nil
}

// checkAndStore checks the domains of the poppy that was just read from the database and stores the result,
// only if the poppy was not changed meanwhile. It returns false when the result was discarded.
func (h *poppyHandler) checkAndStore(ctx context.Context, p *poppy.Poppy, issuer string) ([]poppy.DomainCheck, bool, error) {
	// the time of the result is the time the check started: the validity of a result is counted from it
	checkedAt := h.utilHandler.TimeNow()

	domains, status, err := h.checkDomains(ctx, p, issuer)
	if err != nil {
		promDomainCheckTotal.WithLabelValues(domainCheckResultError).Inc()
		return nil, false, err
	}
	promDomainCheckTotal.WithLabelValues(string(status)).Inc()

	stored, err := h.db.PoppyUpdateDomainCheck(ctx, p.ID, p.TMUpdate, status, checkedAt)
	if err != nil {
		return nil, false, fmt.Errorf("could not store the domain check result. err: %w", err)
	}

	return domains, stored, nil
}

// DomainCheck checks the domains of the poppy now and stores the result.
func (h *poppyHandler) DomainCheck(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.DomainCheckResult, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "DomainCheck",
		"customer_id": customerID,
		"poppy_id":    id,
	})

	// the base of the conditional write is read from the database, so a stale cache entry can not make
	// every check of the poppy discarded
	p, err := h.getOwnedFresh(ctx, customerID, id)
	if err != nil {
		return nil, err
	}

	issuer, ok := h.issuer(p)
	if !ok {
		return nil, failedPrecondition(reasonIssuerUnavailable, "The public address of the API can not carry Poppy issuers.")
	}

	// an auxiliary limit: a change of the document inputs clears the time of the last check
	if p.TMDomainCheck != nil {
		if age := h.utilHandler.TimeNow().Sub(*p.TMDomainCheck); age >= 0 && age < domainCheckMinInterval {
			return nil, resourceExhausted(reasonDomainCheckTooFrequent, "The domains were checked a moment ago. Try again later.")
		}
	}

	// the customer domains answer slowly or not at all: only a few checks run at the same time
	select {
	case h.checkSlots <- struct{}{}:
		defer func() {
			<-h.checkSlots
		}()
	default:
		return nil, resourceExhausted(reasonDomainCheckBusy, "Too many domain checks are running. Try again later.")
	}

	ctxCheck, cancel := context.WithTimeout(ctx, domainCheckOnDemandTimeout)
	defer cancel()

	domains, stored, err := h.checkAndStore(ctxCheck, p, issuer)
	if err != nil {
		log.Errorf("Could not check the domains. err: %v", err)
		return nil, err
	}
	if !stored {
		return nil, failedPrecondition(reasonDomainCheckSuperseded, "The poppy was changed while its domains were checked. Check again.")
	}

	res, err := h.db.PoppyGetFresh(ctx, id)
	if err != nil {
		log.Errorf("Could not get the checked poppy. err: %v", err)
		return nil, err
	}

	return &poppy.DomainCheckResult{
		Poppy:   res,
		Domains: domains,
	}, nil
}

// DomainCheckRun checks the domains of the poppies that were not checked for an hour.
func (h *poppyHandler) DomainCheckRun(ctx context.Context) {
	h.domainCheckRun(ctx, h.db.PoppyListDomainCheckDue)
}

// DomainCheckRunAfterImport checks right after the data import. The time before it can have left a fresh
// failed result, which the periodic job would not look at for an hour. A fresh verified result is left
// alone: a passing error right after a deploy would take a working poppy off line.
func (h *poppyHandler) DomainCheckRunAfterImport(ctx context.Context) {
	h.domainCheckRun(ctx, h.db.PoppyListDomainCheckAfterImport)
}

// domainCheckRun checks the poppies that list returns for the check interval.
func (h *poppyHandler) domainCheckRun(ctx context.Context, list func(context.Context, *time.Time, uint64) ([]*poppy.Poppy, error)) {
	log := logrus.WithFields(logrus.Fields{
		"func": "domainCheckRun",
	})

	if h.issuerBase == "" {
		return
	}

	before := h.utilHandler.TimeNow().Add(-domainCheckInterval)
	poppies, err := list(ctx, &before, domainCheckBatchSize)
	if err != nil {
		log.Errorf("Could not list the poppies to check. err: %v", err)
		return
	}

	for _, p := range poppies {
		if ctx.Err() != nil {
			return
		}

		h.domainCheckRunOne(ctx, p)
	}
}

// domainCheckRunOne checks one poppy of the periodic job. A failure is logged and does not stop the job.
func (h *poppyHandler) domainCheckRunOne(ctx context.Context, p *poppy.Poppy) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "domainCheckRunOne",
		"poppy_id": p.ID,
	})

	issuer, ok := h.issuer(p)
	if !ok {
		return
	}

	ctxCheck, cancel := context.WithTimeout(ctx, domainCheckPoppyTimeout)
	defer cancel()

	_, stored, err := h.checkAndStore(ctxCheck, p, issuer)
	if err != nil {
		log.Errorf("Could not check the domains. err: %v", err)
		return
	}
	if !stored {
		log.Debug("The poppy was changed while it was checked. The result is discarded.")
	}
}
