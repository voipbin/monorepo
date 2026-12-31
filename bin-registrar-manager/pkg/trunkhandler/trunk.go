package trunkhandler

import (
	"context"
	stderrors "errors"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	bmaccount "monorepo/bin-billing-manager/models/account"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-registrar-manager/models/common"
	"monorepo/bin-registrar-manager/models/sipauth"
	"monorepo/bin-registrar-manager/models/trunk"
	"monorepo/bin-registrar-manager/pkg/dbhandler"
	"monorepo/bin-registrar-manager/pkg/redacthandler"
)

// Create creates a new trunk and returns a created trunk info
func (h *trunkHandler) Create(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	detail string,
	domainName string,
	authTypes []sipauth.AuthType,
	username string,
	password string,
	allowedIPs []string,
) (*trunk.Trunk, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
		"domain_name": domainName,
	})
	log.Debugf("Creating trunk. domain_name: %s", domainName)

	// check resource limit
	valid, err := h.reqHandler.BillingV1AccountIsValidResourceLimitByCustomerID(ctx, customerID, bmaccount.ResourceTypeTrunk)
	if err != nil {
		log.Errorf("Could not validate resource limit. err: %v", err)
		return nil, fmt.Errorf("could not validate resource limit: %w", err)
	}
	if !valid {
		log.Infof("Resource limit exceeded for customer. customer_id: %s", customerID)
		return nil, cerrors.ResourceExhausted(commonoutline.ServiceNameRegistrarManager, "RESOURCE_LIMIT_EXCEEDED", "trunk resource limit exceeded for this customer")
	}

	if !isValidDomainName(domainName) {
		log.Errorf("Invalid domain name. domain_name: %s", domainName)
		return nil, cerrors.InvalidArgument(commonoutline.ServiceNameRegistrarManager, "INVALID_DOMAIN_NAME", `invalid domain name. it must be 2 to 31 characters, start with a letter, and contain only letters, digits, "-" and ".".`)
	}

	// check duplicated trunk
	tmp, err := h.GetByDomainName(ctx, domainName)
	if err == nil || tmp != nil {
		log.Errorf("The given domain name is already existed. err: %v", err)
		return nil, cerrors.AlreadyExists(commonoutline.ServiceNameRegistrarManager, "DOMAIN_NAME_ALREADY_EXISTS", "the domain name is already in use.")
	}
	if !stderrors.Is(err, dbhandler.ErrNotFound) {
		log.Errorf("Could not check the duplicated trunk. err: %v", err)
		return nil, errors.Wrap(err, "could not check the duplicated trunk")
	}

	// create new trunk
	id := h.utilHandler.UUIDCreate()
	realm := common.GenerateRealmTrunkDomain(domainName)
	t := &trunk.Trunk{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		Name:   name,
		Detail: detail,

		DomainName: domainName,
		AuthTypes:  authTypes,

		Realm:    realm,
		Username: username,
		Password: password,

		AllowedIPs: allowedIPs,
	}

	if err := h.db.TrunkCreate(ctx, t); err != nil {
		log.Errorf("Could not create a trunk info. err: %v", err)
		return nil, err
	}
	log.Debugf("Created new trunk. id: %s, domain_name: %s", t.ID, t.DomainName)

	res, err := h.Get(ctx, t.ID)
	if err != nil {
		log.Errorf("Could not get created trunk info. err: %v", err)
		return nil, err
	}

	// create sipauth
	sip := res.GenerateSIPAuth()
	if err := h.db.SIPAuthCreate(ctx, sip); err != nil {
		log.Errorf("Could not create sip auth. err: %v", err)
		return nil, err
	}

	h.notifyHandler.PublishEvent(ctx, trunk.EventTypeTrunkCreated, res.WithoutPassword())
	promTrunkCreateTotal.Inc()

	return res, nil
}

// Get returns trunk
func (h *trunkHandler) Get(ctx context.Context, id uuid.UUID) (*trunk.Trunk, error) {
	res, err := h.db.TrunkGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameRegistrarManager,
				"TRUNK_NOT_FOUND",
				"The trunk was not found.",
			).Wrap(err)
		}
		return nil, err
	}

	return res, nil
}

// GetByDomainName returns trunk of the given domain name
func (h *trunkHandler) GetByDomainName(ctx context.Context, domainName string) (*trunk.Trunk, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "GetByDomainName",
		"domain_name": domainName,
	})

	res, err := h.db.TrunkGetByDomainName(ctx, domainName)
	if err != nil {
		log.Errorf("Could not get trunk info. err: %v", err)
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameRegistrarManager,
				"TRUNK_NOT_FOUND",
				"The trunk was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrap(err, "Could not get trunk info")
	}

	return res, nil
}

// List returns list of trunks
func (h *trunkHandler) List(ctx context.Context, token string, limit uint64, filters map[trunk.Field]any) ([]*trunk.Trunk, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "List",
		"filters": filters,
	})

	res, err := h.db.TrunkList(ctx, limit, token, filters)
	if err != nil {
		log.Errorf("Could not get trunks. err: %v", err)
		return nil, err
	}

	return res, nil
}

// Update updates the trunk info
func (h *trunkHandler) Update(ctx context.Context, id uuid.UUID, fields map[trunk.Field]any) (*trunk.Trunk, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "Update",
		"trunk_id": id,
		"fields":   redacthandler.Fields(fields),
	})

	// update
	if errUpdate := h.db.TrunkUpdate(ctx, id, fields); errUpdate != nil {
		log.Errorf("Could not update the trunk. err: %v", errUpdate)
		return nil, errUpdate
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	// update sipauth
	sip := res.GenerateSIPAuth()
	sipFields := map[sipauth.Field]any{
		sipauth.FieldAuthTypes:  sip.AuthTypes,
		sipauth.FieldRealm:      sip.Realm,
		sipauth.FieldUsername:   sip.Username,
		sipauth.FieldPassword:   sip.Password,
		sipauth.FieldAllowedIPs: sip.AllowedIPs,
	}
	if err := h.db.SIPAuthUpdate(ctx, sip.ID, sipFields); err != nil {
		log.Errorf("Could not update sip auth. err: %v", err)
		return nil, err
	}

	h.notifyHandler.PublishEvent(ctx, trunk.EventTypeTrunkUpdated, res.WithoutPassword())

	return res, nil
}

// Delete deletes the trunk info
func (h *trunkHandler) Delete(ctx context.Context, id uuid.UUID) (*trunk.Trunk, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "Delete",
		"trunk_id": id,
	})

	// delete trunk
	if err := h.db.TrunkDelete(ctx, id); err != nil {
		log.Errorf("Could not delete the trunk. err: %v", err)
		return nil, err
	}

	res, err := h.db.TrunkGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted trunk. err: %v", err)
		return nil, err
	}

	// delete sipauth
	if err := h.db.SIPAuthDelete(ctx, res.ID); err != nil {
		log.Errorf("Could not delete sip auth. err: %v", err)
		return nil, err
	}

	h.notifyHandler.PublishEvent(ctx, trunk.EventTypeTrunkDeleted, res.WithoutPassword())
	promTrunkDeleteTotal.Inc()

	return res, nil
}
