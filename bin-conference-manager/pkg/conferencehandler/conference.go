package conferencehandler

import (
	"context"
	stderrors "errors"
	"time"

	"fmt"

	bmaccount "monorepo/bin-billing-manager/models/account"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	dmdirect "monorepo/bin-direct-manager/models/direct"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conference-manager/models/conference"
	"monorepo/bin-conference-manager/pkg/dbhandler"
)

const defaultConferenceTimeout = 86400

// Create is handy function for creating a conference.
// it increases corresponded counter
func (h *conferenceHandler) Create(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	conferenceType conference.Type,
	name string,
	detail string,
	data map[string]interface{},
	timeout int,
	preFlowID uuid.UUID,
	postFlowID uuid.UUID,
) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "Create",
		"customer_id":     customerID,
		"conference_type": conferenceType,
		"name":            name,
		"detail":          detail,
		"data":            data,
		"timeout":         timeout,
		"pre_flow_id":     preFlowID,
		"post_flow_id":    postFlowID,
	})

	if id == uuid.Nil {
		id = h.utilHandler.UUIDCreate()
		log.Debugf("The conference id is not set. Creating a new one. conference_id: %s", id.String())
	}
	log = log.WithField("conference_id", id.String())
	log.Debugf("Creating a new conference. conference_id: %s", id.String())

	// check resource limit
	valid, errLimit := h.reqHandler.BillingV1AccountIsValidResourceLimitByCustomerID(ctx, customerID, bmaccount.ResourceTypeConference)
	if errLimit != nil {
		log.Errorf("Could not validate resource limit. err: %v", errLimit)
		return nil, fmt.Errorf("could not validate resource limit: %w", errLimit)
	}
	if !valid {
		log.Infof("Resource limit exceeded for customer. customer_id: %s", customerID)
		return nil, fmt.Errorf("resource limit exceeded")
	}

	// send confbridge create request
	confbridgeType := cmconfbridge.TypeConnect
	if conferenceType == conference.TypeConference {
		confbridgeType = cmconfbridge.TypeConference
	}

	cb, err := h.reqHandler.CallV1ConfbridgeCreate(ctx, customerID, uuid.Nil, cmconfbridge.ReferenceTypeConference, id, confbridgeType)
	if err != nil {
		log.Errorf("Could not crate confbridge. err: %v", err)
		return nil, err
	}
	log.Debugf("Created confbridge. confbridge_id: %s", cb.ID)

	if timeout > 0 && timeout < 60 {
		timeout = defaultConferenceTimeout
	}

	// create direct hash via direct-manager
	d, errDirect := h.reqHandler.DirectV1DirectCreate(ctx, customerID, dmdirect.ResourceTypeConference, id)
	if errDirect != nil {
		log.Errorf("Could not create direct hash. err: %v", errDirect)
		return nil, fmt.Errorf("could not create direct hash: %w", errDirect)
	}
	log.WithFields(d.LogFields()).Debugf("Created direct hash. direct_id: %s", d.ID)

	// create a conference struct
	tmp := &conference.Conference{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
		ConfbridgeID: cb.ID,
		Type:         conferenceType,
		Status:       conference.StatusProgressing,
		Name:         name,
		Detail:       detail,
		Data:         data,
		Timeout:      timeout,
		TMTimeout:    h.timeoutDeadline(timeout),

		PreFlowID:  preFlowID,
		PostFlowID: postFlowID,

		ConferencecallIDs: []uuid.UUID{},
		RecordingIDs:      []uuid.UUID{},
		TranscribeIDs:     []uuid.UUID{},

		DirectID:   d.ID,
		DirectHash: d.Hash,
	}

	// create a conference record
	if err := h.db.ConferenceCreate(ctx, tmp); err != nil {
		log.Errorf("Could not create a conference. err: %v", err)

		// cleanup orphaned direct
		if _, errDelete := h.reqHandler.DirectV1DirectDelete(ctx, d.ID); errDelete != nil {
			log.Errorf("Could not cleanup orphaned direct. direct_id: %s, err: %v", d.ID, errDelete)
		}

		return nil, err
	}
	promConferenceCreateTotal.WithLabelValues(string(tmp.Type)).Inc()

	// get created conference and notify
	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get created conference. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conference.EventTypeConferenceCreated, res)
	log.WithField("conference", res).Debugf("Created a new conference. conference_id: %s", res.ID)

	// set the timeout if it was set
	if tmp.TMTimeout != nil {
		h.scheduleTimeout(ctx, id, *tmp.TMTimeout)
	}

	return res, nil
}

// List returns list of conferences.
func (h *conferenceHandler) List(ctx context.Context, size uint64, token string, filters map[conference.Field]any) ([]*conference.Conference, error) {
	res, err := h.db.ConferenceList(ctx, size, token, filters)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// Get returns conference.
//
// When the underlying DB layer returns dbhandler.ErrNotFound, Get returns a
// typed *cerrors.VoipbinError (Status=NotFound) so the api-manager edge can
// recover the upstream domain/reason via errors.As.
func (h *conferenceHandler) Get(ctx context.Context, id uuid.UUID) (*conference.Conference, error) {
	res, err := h.db.ConferenceGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameConferenceManager,
				"CONFERENCE_NOT_FOUND",
				"The conference was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrap(err, "Could not get conference.")
	}

	return res, nil
}

// Delete deletes the conference.
func (h *conferenceHandler) Delete(ctx context.Context, id uuid.UUID) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Delete",
		"conference_id": id,
	})

	// get conference first to have the DirectID for cleanup
	cf, errGet := h.Get(ctx, id)
	if errGet != nil {
		log.Errorf("Could not get conference. err: %v", errGet)
		return nil, errGet
	}

	// delete direct hash via direct-manager (best-effort, don't block conference deletion)
	if cf.DirectID != uuid.Nil {
		if _, errDirect := h.reqHandler.DirectV1DirectDelete(ctx, cf.DirectID); errDirect != nil {
			log.Errorf("Could not delete direct hash. direct_id: %s, err: %v", cf.DirectID, errDirect)
		}
	}

	_, errTerm := h.Terminating(ctx, id)
	if errTerm != nil {
		log.Errorf("Could not terminate the conference. err: %v", errTerm)
		return nil, errTerm
	}

	if errDel := h.db.ConferenceDelete(ctx, id); errDel != nil {
		log.Errorf("Could not delete conference. err: %v", errDel)
		return nil, errDel
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted conference. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conference.EventTypeConferenceDeleted, res)

	return res, nil
}

// GetByConfbridgeID returns conference of the given confbridge id.
func (h *conferenceHandler) GetByConfbridgeID(ctx context.Context, confbridgeID uuid.UUID) (*conference.Conference, error) {
	res, err := h.db.ConferenceGetByConfbridgeID(ctx, confbridgeID)
	if err != nil {
		return nil, errors.Wrap(err, "Could not get conference.")
	}

	return res, nil
}

// Update is handy function for updating a conference.
func (h *conferenceHandler) Update(
	ctx context.Context,
	id uuid.UUID,
	name *string,
	detail *string,
	data *map[string]any,
	timeout *int,
	preFlowID *uuid.UUID,
	postFlowID *uuid.UUID,
) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Update",
		"conference_id": id,
		"name":          name,
		"detail":        detail,
		"data":          data,
		"timeout":       timeout,
		"pre_flow_id":   preFlowID,
		"post_flow_id":  postFlowID,
	})
	log.Debugf("Updating the conference. conference_id: %s", id)

	fields := map[conference.Field]any{}
	if name != nil {
		fields[conference.FieldName] = *name
	}
	if detail != nil {
		fields[conference.FieldDetail] = *detail
	}
	if data != nil {
		fields[conference.FieldData] = *data
	}
	// deadline is set only when the timeout changes: the same value keeps the
	// current deadline and its request
	var deadline *time.Time
	if timeout != nil {
		t := *timeout
		if t > 0 && t < 60 {
			t = defaultConferenceTimeout
		}

		current, errGet := h.db.ConferenceGetFromDB(ctx, id)
		if errGet != nil {
			return nil, errors.Wrapf(errGet, "Could not get the conference. conference_id: %s", id)
		}

		fields[conference.FieldTimeout] = t
		if t != current.Timeout {
			deadline = h.timeoutDeadline(t)
			fields[conference.FieldTMTimeout] = deadline
		}
	}
	if preFlowID != nil {
		fields[conference.FieldPreFlowID] = *preFlowID
	}
	if postFlowID != nil {
		fields[conference.FieldPostFlowID] = *postFlowID
	}

	if len(fields) == 0 {
		return h.Get(ctx, id)
	}

	// update conference
	if errSet := h.db.ConferenceUpdate(ctx, id, fields); errSet != nil {
		return nil, errors.Wrapf(errSet, "Could not update the conference. conference_id: %s", id)
	}

	// get updated conference and notify
	res, err := h.db.ConferenceGet(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get updated conference. conference_id: %s", id)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conference.EventTypeConferenceUpdated, res)

	if deadline != nil {
		h.scheduleTimeout(ctx, id, *deadline)
	}

	return res, nil
}

// UpdateRecordingID updates the conference's recording id.
// if the recording id is not uuid.Nil, it also adds to the recording_ids
func (h *conferenceHandler) UpdateRecordingID(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "UpdateRecordingID",
		"conference_id": id,
		"recording_id":  recordingID,
	})

	fields := map[conference.Field]any{
		conference.FieldRecordingID: recordingID,
	}
	if errSet := h.db.ConferenceUpdate(ctx, id, fields); errSet != nil {
		log.Errorf("Could not set the recording id. err: %v", errSet)
		return nil, errSet
	}

	if recordingID != uuid.Nil {
		// add the recording id
		log.Debugf("Adding the recording id. conference_id: %s, recording_id: %s", id, recordingID)
		if errAdd := h.db.ConferenceAddRecordingIDs(ctx, id, recordingID); errAdd != nil {
			log.Errorf("Could not add the recording id. err: %v", errAdd)
			return nil, errAdd
		}
	}

	// get updated conference
	res, err := h.db.ConferenceGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated conference. err: %v", err)
		return nil, err
	}

	return res, nil
}

// UpdateTranscribeID updates the conference's transcribe id.
// if the transcribe id is not uuid.Nil, it also adds to the transcribe_ids
func (h *conferenceHandler) UpdateTranscribeID(ctx context.Context, id uuid.UUID, transcribeID uuid.UUID) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "UpdateTranscribeID",
		"conference_id": id,
		"transcribe_id": transcribeID,
	})

	fields := map[conference.Field]any{
		conference.FieldTranscribeID: transcribeID,
	}
	if errSet := h.db.ConferenceUpdate(ctx, id, fields); errSet != nil {
		log.Errorf("Could not set the transcribe id. err: %v", errSet)
		return nil, errSet
	}

	if transcribeID != uuid.Nil {
		// add the transcribe id
		log.Debugf("Adding the transcribe id. conference_id: %s, transcribe_id: %s", id, transcribeID)
		if errAdd := h.db.ConferenceAddTranscribeIDs(ctx, id, transcribeID); errAdd != nil {
			log.Errorf("Could not add the transcribe id. err: %v", errAdd)
			return nil, errAdd
		}
	}

	// get updated conference
	res, err := h.db.ConferenceGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated conference. err: %v", err)
		return nil, err
	}

	return res, nil
}

// AddConferencecallID adds the conference's conferencecall id.
func (h *conferenceHandler) AddConferencecallID(ctx context.Context, id uuid.UUID, conferencecallID uuid.UUID) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":              "AddConferencecallID",
		"conference_id":     id,
		"conferencecall_id": conferencecallID,
	})

	// add the call to the conference.
	if errAdd := h.db.ConferenceAddConferencecallID(ctx, id, conferencecallID); errAdd != nil {
		log.Errorf("Could not add the conferencecall to the conference. err: %v", errAdd)
		return nil, errAdd
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated conference info. err: %v", err)
		return nil, errors.Wrap(err, "could not get updated conference info")
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conference.EventTypeConferenceUpdated, res)

	return res, nil
}

// UpdateStatus updates the status and return the updated conference info
func (h *conferenceHandler) UpdateStatus(ctx context.Context, id uuid.UUID, status conference.Status) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "UpdateStatus",
		"conference_id": id,
		"status":        status,
	})

	// update the conference status
	fields := map[conference.Field]any{
		conference.FieldStatus: status,
	}
	if errUpdate := h.db.ConferenceUpdate(ctx, id, fields); errUpdate != nil {
		log.Errorf("Could not update the conference status. err: %v", errUpdate)
		return nil, errors.Wrap(errUpdate, "Could not update the conference status.")
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated conference info. err: %v", err)
		return nil, errors.Wrap(err, "could not get updated conference info")
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conference.EventTypeConferenceUpdated, res)

	return res, nil
}
