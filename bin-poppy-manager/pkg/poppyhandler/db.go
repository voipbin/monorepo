package poppyhandler

import (
	"context"
	"errors"
	"fmt"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
)

// updateAttempts is how often a conditional settings write is tried.
const updateAttempts = 3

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

// GetFresh returns the poppy of the customer as stored in the database.
func (h *poppyHandler) GetFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*poppy.Poppy, error) {
	return h.getOwnedFresh(ctx, customerID, id)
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
	signIn poppy.SignInChange,
) (*poppy.Poppy, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Update",
		"customer_id": customerID,
		"poppy_id":    id,
	})
	log.Debug("Updating the poppy.")

	// A write of sign-in settings is conditional on the row not having changed, so two concurrent
	// writes can not leave sign-in on without a source number. It is retried on a change.
	for attempt := 0; ; attempt++ {
		old, fields, err := h.updateFields(ctx, customerID, id, name, organizationName, agentDescription, domains, sessionFlowID, messageFlowID, status, blockedClientIDs)
		if err != nil {
			return nil, err
		}

		if signIn.IsEmpty() {
			if err := h.db.PoppyUpdate(ctx, id, fields); err != nil {
				log.Errorf("Could not update the poppy. err: %v", err)
				return nil, err
			}
			break
		}

		if err := h.signInFields(ctx, old, signIn, fields); err != nil {
			return nil, err
		}

		written, err := h.db.PoppyUpdateIfUnchanged(ctx, id, old.TMUpdate, fields)
		if err != nil {
			log.Errorf("Could not update the poppy. err: %v", err)
			return nil, err
		}
		if written {
			break
		}
		if attempt == updateAttempts-1 {
			return nil, cerrors.Unavailable(commonoutline.ServiceNamePoppyManager, reasonUpdateConflict, "The poppy was changed at the same time. Try again.")
		}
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

// updateFields reads the poppy from the database and returns it with the validated descriptive
// fields to write.
func (h *poppyHandler) updateFields(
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
) (*poppy.Poppy, map[poppy.Field]any, error) {
	// the old row is read from the database: a stale cache entry must not hide an input change
	old, err := h.getOwnedFresh(ctx, customerID, id)
	if err != nil {
		return nil, nil, err
	}

	n, err := poppy.NormalizeText(name, poppy.MaxNameRunes, true)
	if err != nil {
		return nil, nil, invalidArgument(reasonNameInvalid, "The name is required and must be at most 255 characters.")
	}
	org, err := poppy.NormalizeText(organizationName, poppy.MaxOrganizationNameRunes, false)
	if err != nil {
		return nil, nil, invalidArgument(reasonOrganizationNameInvalid, "The organization name must be at most 255 characters.")
	}
	desc, err := poppy.NormalizeText(agentDescription, poppy.MaxAgentDescriptionRunes, false)
	if err != nil {
		return nil, nil, invalidArgument(reasonAgentDescriptionInvalid, "The agent description must be at most 1024 characters.")
	}
	doms, err := poppy.NormalizeDomains(domains)
	if err != nil {
		return nil, nil, invalidArgument(reasonDomainsInvalid, "Each domain must be a host name without scheme, port or path, and at most 10 domains are allowed.")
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
			return nil, nil, invalidArgument(reasonStatusInvalid, "The status must be active or inactive.")
		}
		fields[poppy.FieldStatus] = *status
	}
	if blockedClientIDs != nil {
		ids, errIDs := poppy.NormalizeBlockedClientIDs(*blockedClientIDs)
		if errIDs != nil {
			return nil, nil, invalidArgument(reasonBlockedClientIDsInvalid, "Each blocked client id must be 1 to 512 characters without duplicates, and at most 100 are allowed.")
		}
		fields[poppy.FieldBlockedClientIDs] = ids
	}

	return old, fields, nil
}

// signInFields merges the change into the stored settings, validates the result and adds the
// changed columns to the fields.
func (h *poppyHandler) signInFields(ctx context.Context, old *poppy.Poppy, c poppy.SignInChange, fields map[poppy.Field]any) error {
	phone, email, errResolve := poppy.ResolveSignIn(old.SignInEnabled, old.SignInEmailEnabled, c, false)
	if errResolve != nil {
		return invalidArgument(reasonSignInMethodConflict, "The sign-in settings contradict each other.")
	}
	number := old.SignInSourceNumber

	if c.SourceNumber != nil {
		number = *c.SourceNumber
		if number != "" && !poppy.IsPhoneNumber(number) {
			return invalidArgument(reasonSignInSourceInvalid, "The sign-in source number must be an E.164 phone number.")
		}
		fields[poppy.FieldSignInSourceNumber] = number
	}
	if c.Scopes != nil {
		scopes, err := poppy.NormalizeScopes(*c.Scopes)
		if errors.Is(err, poppy.ErrScopeHighRisk) {
			return invalidArgument(reasonSignInScopesInvalid, "A high risk scope is not allowed.")
		} else if err != nil {
			return invalidArgument(reasonSignInScopesInvalid, "Each scope needs a unique name, a description, a low risk level and both scope hints, and at most 50 scopes are allowed.")
		}
		fields[poppy.FieldSignInScopes] = scopes
	}
	if c.DailySendLimit != nil {
		if *c.DailySendLimit < poppy.MinSignInDailySendLimit || *c.DailySendLimit > poppy.MaxSignInDailySendLimit {
			return invalidArgument(reasonSignInDailySendLimitInvalid, "The daily send limit must be between 1 and 1000.")
		}
		fields[poppy.FieldSignInDailySendLimit] = *c.DailySendLimit
	}
	if c.Enabled != nil || c.PhoneEnabled != nil {
		fields[poppy.FieldSignInEnabled] = phone
	}
	if c.EmailEnabled != nil || email != old.SignInEmailEnabled {
		fields[poppy.FieldSignInEmailEnabled] = email
	}

	if phone && number == "" {
		return invalidArgument(reasonSignInSourceRequired, "Sign-in needs a source number.")
	}

	if (phone || email) && !old.SignInOn() {
		return h.ensureSigningKey(ctx, old.ID)
	}

	return nil
}

// ensureSigningKey prepares the signing key that a configuration with sign-in needs.
func (h *poppyHandler) ensureSigningKey(ctx context.Context, id uuid.UUID) error {
	if err := h.keys.Ensure(ctx, id); errors.Is(err, keyhandler.ErrNotUsable) {
		return failedPrecondition(reasonSignInNotConfigured, "Sign-in is not available on this platform.")
	} else if err != nil {
		return fmt.Errorf("could not prepare the signing key. err: %w", err)
	}

	return nil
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
