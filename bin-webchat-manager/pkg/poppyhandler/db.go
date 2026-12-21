package poppyhandler

import (
	"context"
	"fmt"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

// getOwned returns the poppy (possibly from the cache) if it belongs to the customer and is not deleted.
// Any other case is reported as not found, so the existence of an id is not revealed.
func (h *poppyHandler) getOwned(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error) {
	if customerID == uuid.Nil {
		return nil, invalidArgument(reasonCustomerRequired, "The customer id is required.")
	}

	res, err := h.db.PoppyGet(ctx, id)
	if err != nil {
		return nil, err
	}

	if res.CustomerID != customerID || res.TMDelete != nil {
		return nil, dbhandler.ErrNotFound
	}

	return res, nil
}

// Get returns the poppy of the customer.
func (h *poppyHandler) Get(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error) {
	res, err := h.getOwned(ctx, customerID, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// GetBySlug returns the active, not deleted poppy of the slug.
func (h *poppyHandler) GetBySlug(ctx context.Context, slug string) (*poppy.Poppy, error) {
	// a malformed slug never reaches the database (its default collation is case and
	// trailing-space insensitive)
	if !poppy.IsSlugFormatValid(slug) {
		return nil, dbhandler.ErrNotFound
	}

	res, err := h.db.PoppyGetActiveBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// List returns the not deleted poppies of the customer in the filters.
func (h *poppyHandler) List(ctx context.Context, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error) {
	customerID, ok := filters[poppy.FieldCustomerID].(uuid.UUID)
	if !ok || customerID == uuid.Nil {
		return nil, invalidArgument(reasonCustomerRequired, "The customer id filter is required.")
	}

	if size == 0 {
		size = DefaultPageSize
	}
	if size > maxPageSize {
		size = maxPageSize
	}

	// a non-empty token is parsed and re-formatted, so the query always gets the one layout
	if token != "" {
		t, err := utilhandler.TimeParseWithError(token)
		if err != nil {
			return nil, invalidArgument(reasonPageTokenInvalid, "The page token is invalid.")
		}
		token = t.UTC().Format(utilhandler.ISO8601Layout)
	}

	// deleted rows are never listed, whatever the caller asked for
	f := make(map[poppy.Field]any, len(filters)+1)
	for k, v := range filters {
		f[k] = v
	}
	f[poppy.FieldDeleted] = false

	res, err := h.db.PoppyList(ctx, size, token, f)
	if err != nil {
		return nil, fmt.Errorf("could not list poppies. err: %w", err)
	}

	return res, nil
}

// Update replaces the descriptive fields of the poppy.
func (h *poppyHandler) Update(
	ctx context.Context,
	customerID uuid.UUID,
	id uuid.UUID,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	status *poppy.Status,
	blockedClientIDs *[]string,
) (*poppy.Poppy, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Update",
		"customer_id": customerID,
		"poppy_id":    id,
	})
	log.Debug("Updating the poppy.")

	// the old row is read from the database: a stale cache entry must not hide an input change
	old, err := h.getOwnedFresh(ctx, customerID, id)
	if err != nil {
		return nil, err
	}

	n, err := poppy.NormalizeText(name, poppy.MaxNameRunes, true)
	if err != nil {
		return nil, invalidArgument(reasonNameInvalid, "The name is required and must be at most 255 characters.")
	}
	org, err := poppy.NormalizeText(organizationName, poppy.MaxOrganizationNameRunes, false)
	if err != nil {
		return nil, invalidArgument(reasonOrganizationNameInvalid, "The organization name must be at most 255 characters.")
	}
	desc, err := poppy.NormalizeText(agentDescription, poppy.MaxAgentDescriptionRunes, false)
	if err != nil {
		return nil, invalidArgument(reasonAgentDescriptionInvalid, "The agent description must be at most 1024 characters.")
	}
	doms, err := poppy.NormalizeDomains(domains)
	if err != nil {
		return nil, invalidArgument(reasonDomainsInvalid, "Each domain must be a host name without scheme, port or path, and at most 10 domains are allowed.")
	}

	// A document input is written only when it differs from the stored value, so resending an unchanged value
	// never overwrites a newer one written by another request.
	fields := map[poppy.Field]any{
		poppy.FieldSessionFlowID: sessionFlowID,
		poppy.FieldMessageFlowID: messageFlowID,
	}
	if n != old.Name {
		fields[poppy.FieldName] = n
	}
	if org != old.OrganizationName {
		fields[poppy.FieldOrganizationName] = org
	}
	if desc != old.AgentDescription {
		fields[poppy.FieldAgentDescription] = desc
	}
	domainsChanged := !poppy.DomainsEqual(old.Domains, doms)
	if domainsChanged {
		fields[poppy.FieldDomains] = doms
	}

	// An earlier domain check does not apply to documents that differ: a changed domain list, or a changed
	// effective organization name or description (the values the published documents carry).
	if domainsChanged ||
		poppy.EffectiveOrganizationName(org, n) != poppy.EffectiveOrganizationName(old.OrganizationName, old.Name) ||
		poppy.EffectiveAgentDescription(desc) != poppy.EffectiveAgentDescription(old.AgentDescription) {
		fields[poppy.FieldDomainStatus] = poppy.DomainStatusUnverified
		fields[poppy.FieldTMDomainCheck] = nil
	}

	// status and blocked_client_ids: omitted keeps the stored value
	if status != nil {
		if !status.IsValid() {
			return nil, invalidArgument(reasonStatusInvalid, "The status must be active or inactive.")
		}
		fields[poppy.FieldStatus] = *status
	}
	if blockedClientIDs != nil {
		ids, errIDs := poppy.NormalizeBlockedClientIDs(*blockedClientIDs)
		if errIDs != nil {
			return nil, invalidArgument(reasonBlockedClientIDsInvalid, "Each blocked client id must be 1 to 512 characters without duplicates, and at most 100 are allowed.")
		}
		fields[poppy.FieldBlockedClientIDs] = ids
	}

	if err := h.db.PoppyUpdate(ctx, id, fields); err != nil {
		log.Errorf("Could not update the poppy. err: %v", err)
		return nil, err
	}

	res, err := h.db.PoppyGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated poppy info. err: %v", err)
		return nil, err
	}

	// a delete that won the race leaves a deleted row; the update did not apply to it
	if res.TMDelete != nil {
		return nil, dbhandler.ErrNotFound
	}

	return res, nil
}

// Delete soft-deletes the poppy and returns the deleted record.
func (h *poppyHandler) Delete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Delete",
		"customer_id": customerID,
		"poppy_id":    id,
	})
	log.Debug("Deleting the poppy.")

	if _, err := h.getOwned(ctx, customerID, id); err != nil {
		return nil, err
	}

	if err := h.db.PoppyDelete(ctx, id); err != nil {
		log.Errorf("Could not delete the poppy. err: %v", err)
		return nil, err
	}

	res, err := h.db.PoppyGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted poppy info. err: %v", err)
		return nil, err
	}

	return res, nil
}
