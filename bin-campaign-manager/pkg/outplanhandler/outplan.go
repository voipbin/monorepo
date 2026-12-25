package outplanhandler

import (
	"context"
	stderrors "errors"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	cmcall "monorepo/bin-call-manager/models/call"
	"monorepo/bin-campaign-manager/models/outplan"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
)

// Create creates a new outplan
func (h *outplanHandler) Create(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	detail string,

	source *commonaddress.Address,
	dialTimeout int,
	tryInterval int,

	maxTryCount0 int,
	maxTryCount1 int,
	maxTryCount2 int,
	maxTryCount3 int,
	maxTryCount4 int,
) (*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
	})

	if errTimeout := validateDialTimeout(dialTimeout); errTimeout != nil {
		log.Infof("Rejecting the outplan. Invalid dial timeout. dial_timeout: %d", dialTimeout)
		return nil, errTimeout
	}

	id := h.util.UUIDCreate()
	t := &outplan.Outplan{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		Name:   name,
		Detail: detail,

		Source: source,

		DialTimeout: dialTimeout,
		TryInterval: tryInterval,

		MaxTryCount0: maxTryCount0,
		MaxTryCount1: maxTryCount1,
		MaxTryCount2: maxTryCount2,
		MaxTryCount3: maxTryCount3,
		MaxTryCount4: maxTryCount4,
	}
	log.WithField("outplan", t).Debug("Creating a new outplan.")

	if err := h.db.OutplanCreate(ctx, t); err != nil {
		log.Errorf("Could not create the outplan. err: %v", err)
		return nil, err
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get created outplan. err: %v", err)
		return nil, err
	}

	return res, nil
}

// Get returns outplan
func (h *outplanHandler) Get(ctx context.Context, id uuid.UUID) (*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "Get",
		"outplan_id": id,
	})

	res, err := h.db.OutplanGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get outplan. err: %v", err)
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameCampaignManager,
				"OUTPLAN_NOT_FOUND",
				"The outplan was not found.",
			).Wrap(err)
		}
		return nil, err
	}

	return res, nil
}

// Delete delets the outplan
func (h *outplanHandler) Delete(ctx context.Context, id uuid.UUID) (*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "Delete",
		"outplan_id": id,
	})

	if errDelete := h.db.OutplanDelete(ctx, id); errDelete != nil {
		log.Errorf("Could not delete outplan. err: %v", errDelete)
		return nil, errDelete
	}

	res, err := h.db.OutplanGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted outplan. err: %v", err)
		return nil, err
	}

	return res, nil
}

// List returns list of outplans with filters
func (h *outplanHandler) List(ctx context.Context, token string, limit uint64, filters map[outplan.Field]any) ([]*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "List",
		"token":   token,
		"limit":   limit,
		"filters": filters,
	})
	log.Debug("Getting outplans with filters.")

	res, err := h.db.OutplanList(ctx, token, limit, filters)
	if err != nil {
		log.Errorf("Could not get outplans. err: %v", err)
		return nil, err
	}

	return res, nil
}

// ListByCustomerID returns list of outplans
func (h *outplanHandler) ListByCustomerID(ctx context.Context, customerID uuid.UUID, token string, limit uint64) ([]*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "GetsByCustomerID",
		"customer_id": customerID,
		"token":       token,
		"limit":       limit,
	})
	log.Debug("Getting outplans.")

	res, err := h.db.OutplanListByCustomerID(ctx, customerID, token, limit)
	if err != nil {
		log.Errorf("Could not get outplans. err: %v", err)
		return nil, err
	}

	return res, nil
}

// UpdateBasicInfo updates outplan's basic info
func (h *outplanHandler) UpdateBasicInfo(ctx context.Context, id uuid.UUID, name, detail string) (*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "UpdateBasicInfo",
		"id":     id,
		"name":   name,
		"detail": detail,
	})
	log.Debug("Updating outplan basic info.")

	if err := h.db.OutplanUpdateBasicInfo(ctx, id, name, detail); err != nil {
		log.Errorf("Could not update outplans. err: %v", err)
		return nil, err
	}

	// get updated outplan
	res, err := h.db.OutplanGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated outplan info. err: %v", err)
		return nil, err
	}

	return res, nil
}

// UpdateActionInfo updates outplan's dial info
func (h *outplanHandler) UpdateDialInfo(
	ctx context.Context,
	id uuid.UUID,
	source *commonaddress.Address,
	dialTimeout *int,
	tryInterval *int,
	maxTryCount0 *int,
	maxTryCount1 *int,
	maxTryCount2 *int,
	maxTryCount3 *int,
	maxTryCount4 *int,
) (*outplan.Outplan, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "UpdateDialInfo",
		"id":              id,
		"source":          source,
		"dial_timeout":    dialTimeout,
		"try_interval":    tryInterval,
		"mac_try_count_0": maxTryCount0,
		"mac_try_count_1": maxTryCount1,
		"mac_try_count_2": maxTryCount2,
		"mac_try_count_3": maxTryCount3,
		"mac_try_count_4": maxTryCount4,
	})
	log.Debug("Updating outplan dial info.")

	fields := map[outplan.Field]any{}
	if source != nil {
		fields[outplan.FieldSource] = source
	}
	if dialTimeout != nil {
		// only a given value is validated: an omitted field keeps the stored value, whatever it is.
		if errTimeout := validateDialTimeout(*dialTimeout); errTimeout != nil {
			log.Infof("Rejecting the outplan dial info. Invalid dial timeout. dial_timeout: %d", *dialTimeout)
			return nil, errTimeout
		}
		fields[outplan.FieldDialTimeout] = *dialTimeout
	}
	if tryInterval != nil {
		fields[outplan.FieldTryInterval] = *tryInterval
	}
	if maxTryCount0 != nil {
		fields[outplan.FieldMaxTryCount0] = *maxTryCount0
	}
	if maxTryCount1 != nil {
		fields[outplan.FieldMaxTryCount1] = *maxTryCount1
	}
	if maxTryCount2 != nil {
		fields[outplan.FieldMaxTryCount2] = *maxTryCount2
	}
	if maxTryCount3 != nil {
		fields[outplan.FieldMaxTryCount3] = *maxTryCount3
	}
	if maxTryCount4 != nil {
		fields[outplan.FieldMaxTryCount4] = *maxTryCount4
	}

	if len(fields) == 0 {
		return h.Get(ctx, id)
	}

	if err := h.db.OutplanUpdate(ctx, id, fields); err != nil {
		log.Errorf("Could not update outplan dial info. err: %v", err)
		return nil, err
	}

	// get updated outplan
	res, err := h.db.OutplanGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated outplan info. err: %v", err)
		return nil, err
	}

	return res, nil
}

// validateDialTimeout returns a typed error if the given dial timeout(milliseconds) is not acceptable.
func validateDialTimeout(dialTimeout int) error {
	if cmcall.IsValidDialTimeout(dialTimeout) {
		return nil
	}

	return cerrors.InvalidArgument(commonoutline.ServiceNameCampaignManager, cmcall.ReasonInvalidDialTimeout, cmcall.MessageInvalidDialTimeout)
}
