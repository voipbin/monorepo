package poppyhandler

import (
	"context"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-poppy-manager/models/poppy"
)

// Create creates a new poppy configuration.
func (h *poppyHandler) Create(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	signIn poppy.SignInChange,
) (*poppy.Poppy, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
	})
	log.Debug("Creating a new poppy.")

	if customerID == uuid.Nil {
		return nil, invalidArgument(reasonCustomerRequired, "The customer id is required.")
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

	// only the switches and the source number are taken at creation
	phone, email, err := poppy.ResolveSignIn(false, false, signIn, true)
	if err != nil {
		return nil, invalidArgument(reasonSignInMethodConflict, "The sign-in settings contradict each other.")
	}
	number := ""
	if signIn.SourceNumber != nil {
		number = *signIn.SourceNumber
	}
	if number != "" && !poppy.IsPhoneNumber(number) {
		return nil, invalidArgument(reasonSignInSourceInvalid, "The sign-in source number must be an E.164 phone number.")
	}
	if phone && number == "" {
		return nil, invalidArgument(reasonSignInSourceRequired, "Sign-in needs a source number.")
	}

	id := h.utilHandler.UUIDCreate()
	// the key is prepared first, so a refused request leaves no configuration behind
	if phone || email {
		if errKey := h.ensureSigningKey(ctx, id); errKey != nil {
			return nil, errKey
		}
	}
	p := &poppy.Poppy{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		Name:             n,
		Slug:             id.String(), // the column is not nullable and unique
		Status:           poppy.StatusActive,
		OrganizationName: org,
		AgentDescription: desc,

		Domains: doms,

		SessionFlowID: sessionFlowID,
		MessageFlowID: messageFlowID,

		DomainStatus: poppy.DomainStatusUnverified,

		BlockedClientIDs: []string{},

		SignInEnabled:        phone,
		SignInEmailEnabled:   email,
		SignInSourceNumber:   number,
		SignInScopes:         []poppy.Scope{},
		SignInDailySendLimit: poppy.DefaultSignInDailyLimit,
	}

	if errCreate := h.db.PoppyCreate(ctx, p); errCreate != nil {
		log.Errorf("Could not create a new poppy. err: %v", errCreate)
		return nil, errCreate
	}

	res, err := h.db.PoppyGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get created poppy info. err: %v", err)
		return nil, err
	}
	log.WithField("poppy_id", res.ID).Debug("Created a new poppy.")

	return res, nil
}
