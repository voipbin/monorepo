package poppyhandler

import (
	"context"
	"errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

// Create creates a new poppy configuration.
func (h *poppyHandler) Create(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	slug string,
	organizationName string,
	agentDescription string,
	domains []string,
	sessionFlowID uuid.UUID,
	messageFlowID uuid.UUID,
) (*poppy.Poppy, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
		"slug":        slug,
	})
	log.Debug("Creating a new poppy.")

	if customerID == uuid.Nil {
		return nil, invalidArgument(reasonCustomerRequired, "The customer id is required.")
	}

	if err := poppy.ValidateSlug(slug); err != nil {
		if errors.Is(err, poppy.ErrSlugReserved) {
			return nil, invalidArgument(reasonSlugReserved, "The slug is reserved.")
		}
		return nil, invalidArgument(reasonSlugInvalid, "The slug must be 3 to 63 characters of lowercase letters, digits and hyphen, and must not start or end with a hyphen.")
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

	id := h.utilHandler.UUIDCreate()
	p := &poppy.Poppy{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		Name:             n,
		Slug:             slug,
		Status:           poppy.StatusActive,
		OrganizationName: org,
		AgentDescription: desc,

		Domains: doms,

		SessionFlowID: sessionFlowID,
		MessageFlowID: messageFlowID,

		DomainStatus: poppy.DomainStatusUnverified,

		BlockedClientIDs: []string{},

		SignInScopes:         []poppy.Scope{},
		SignInDailySendLimit: poppy.DefaultSignInDailyLimit,
	}

	if errCreate := h.db.PoppyCreate(ctx, p); errCreate != nil {
		// The id is freshly generated, so a duplicate can only be the slug. The sentinel
		// deliberately does not wrap the driver error, so the duplicate text does not leak
		// and IsErrDuplicate does not match it again downstream.
		if dbhandler.IsErrDuplicate(errCreate) {
			log.Infof("The slug is already in use. slug: %s", slug)
			return nil, cerrors.AlreadyExists(
				commonoutline.ServiceNameWebchatManager,
				reasonSlugAlreadyExists,
				"The slug is already in use.",
			)
		}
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
