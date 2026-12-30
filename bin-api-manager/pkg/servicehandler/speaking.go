package servicehandler

import (
	"context"
	"fmt"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"
	tmstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// speakingGet gets a speaking record.
func (h *serviceHandler) speakingGet(ctx context.Context, speakingID uuid.UUID) (*tmspeaking.Speaking, error) {
	res, err := h.reqHandler.TTSV1SpeakingGet(ctx, speakingID)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// speakingReferenceCustomerID returns the customer who owns the reference of a speaking session.
//
// The confbridge of an AI call is not owned by the customer (cucustomer.IDAIManager). Its customer
// is the one of the activeflow it was created for, which is returned also after it has ended.
//
// The confbridge of an old conference has neither a customer, an activeflow nor a reference type. Its
// customer is the one of the conference which uses it. Note that cucustomer.IDAIManager parses to
// uuid.Nil, so the reference type is what tells an AI confbridge from it.
func (h *serviceHandler) speakingReferenceCustomerID(ctx context.Context, referenceType tmstreaming.ReferenceType, referenceID uuid.UUID) (uuid.UUID, error) {
	switch referenceType {
	case tmstreaming.ReferenceTypeCall:
		c, err := h.reqHandler.CallV1CallGet(ctx, referenceID)
		if err != nil {
			return uuid.Nil, errors.Wrapf(err, "could not get the call")
		}
		return c.CustomerID, nil

	case tmstreaming.ReferenceTypeConfbridge:
		cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, referenceID)
		if err != nil {
			return uuid.Nil, errors.Wrapf(err, "could not get the confbridge")
		}
		if cb.CustomerID != cucustomer.IDAIManager {
			return cb.CustomerID, nil
		}
		if cb.ActiveflowID == uuid.Nil {
			if cb.ReferenceType == cmconfbridge.ReferenceTypeAI {
				return uuid.Nil, serviceerrors.ErrPermissionDenied
			}
			return h.conferenceCustomerIDByConfbridge(ctx, cb.ID)
		}

		af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, cb.ActiveflowID)
		if err != nil {
			return uuid.Nil, errors.Wrapf(err, "could not get the activeflow of the confbridge")
		}
		return af.CustomerID, nil

	default:
		return uuid.Nil, fmt.Errorf("%w: unsupported reference type", serviceerrors.ErrInvalidArgument)
	}
}

// conferenceCustomerIDByConfbridge returns the customer of the conference which uses the confbridge.
// It denies the permission when there is no such conference.
func (h *serviceHandler) conferenceCustomerIDByConfbridge(ctx context.Context, confbridgeID uuid.UUID) (uuid.UUID, error) {
	filters := map[cfconference.Field]any{cfconference.FieldConfbridgeID: confbridgeID}
	conferences, err := h.reqHandler.ConferenceV1ConferenceList(ctx, "", 1, filters)
	if err != nil {
		return uuid.Nil, errors.Wrapf(err, "could not get the conference of the confbridge")
	}

	for _, cf := range conferences {
		if cf.ConfbridgeID == confbridgeID {
			return cf.CustomerID, nil
		}
	}

	return uuid.Nil, serviceerrors.ErrPermissionDenied
}

// SpeakingCreate creates a new speaking session.
func (h *serviceHandler) SpeakingCreate(ctx context.Context, a *auth.AuthIdentity, referenceType tmstreaming.ReferenceType, referenceID uuid.UUID, language string, provider string, voiceID string, direction tmstreaming.Direction) (*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingCreate",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	// the session speaks into the referenced call or confbridge, so the requester needs the
	// permission on its owner as well. A project super admin has it on every customer.
	if !a.HasPermission(amagent.PermissionProjectSuperAdmin) {
		ownerID, errOwner := h.speakingReferenceCustomerID(ctx, referenceType, referenceID)
		if errOwner != nil {
			log.Errorf("Could not get the owner of the reference. err: %v", errOwner)
			return nil, errOwner
		}

		if !h.hasPermission(ctx, a, ownerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
			log.Info("The agent has no permission on the reference.")
			return nil, serviceerrors.ErrPermissionDenied
		}
	}

	tmp, err := h.reqHandler.TTSV1SpeakingCreate(ctx, a.CustomerID, referenceType, referenceID, language, provider, voiceID, direction)
	if err != nil {
		log.Errorf("Could not create speaking. err: %v", err)
		return nil, err
	}
	log.WithField("speaking", tmp).Debugf("Created speaking. speaking_id: %s", tmp.ID)

	return tmp.ConvertWebhookMessage(), nil
}

// SpeakingGet retrieves a speaking session.
func (h *serviceHandler) SpeakingGet(ctx context.Context, a *auth.AuthIdentity, speakingID uuid.UUID) (*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingGet",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"speaking_id": speakingID,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	tmp, err := h.speakingGet(ctx, speakingID)
	if err != nil {
		log.Errorf("Could not get speaking info. err: %v", err)
		return nil, err
	}

	if !h.hasPermission(ctx, a, tmp.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	return tmp.ConvertWebhookMessage(), nil
}

// SpeakingList retrieves a list of speaking sessions.
func (h *serviceHandler) SpeakingList(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingList",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	filters := map[tmspeaking.Field]any{
		tmspeaking.FieldCustomerID: a.CustomerID,
		tmspeaking.FieldDeleted:    false,
	}

	tmps, err := h.reqHandler.TTSV1SpeakingGets(ctx, token, size, filters)
	if err != nil {
		log.Errorf("Could not get speaking list. err: %v", err)
		return nil, err
	}

	res := make([]*tmspeaking.WebhookMessage, len(tmps))
	for i, s := range tmps {
		res[i] = s.ConvertWebhookMessage()
	}
	return res, nil
}

// SpeakingSay sends text to be spoken. Pod-targeted.
func (h *serviceHandler) SpeakingSay(ctx context.Context, a *auth.AuthIdentity, speakingID uuid.UUID, text string) (*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingSay",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"speaking_id": speakingID,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	s, err := h.speakingGet(ctx, speakingID)
	if err != nil {
		log.Errorf("Could not get speaking info. err: %v", err)
		return nil, err
	}
	log.WithField("speaking", s).Debugf("Retrieved speaking info. speaking_id: %s", s.ID)

	if !h.hasPermission(ctx, a, s.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.TTSV1SpeakingSay(ctx, s.PodID, speakingID, text)
	if err != nil {
		log.Errorf("Could not say text. err: %v", err)
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// SpeakingFlush flushes pending text from the speaking queue. Pod-targeted.
func (h *serviceHandler) SpeakingFlush(ctx context.Context, a *auth.AuthIdentity, speakingID uuid.UUID) (*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingFlush",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"speaking_id": speakingID,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	s, err := h.speakingGet(ctx, speakingID)
	if err != nil {
		log.Errorf("Could not get speaking info. err: %v", err)
		return nil, err
	}
	log.WithField("speaking", s).Debugf("Retrieved speaking info. speaking_id: %s", s.ID)

	if !h.hasPermission(ctx, a, s.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.TTSV1SpeakingFlush(ctx, s.PodID, speakingID)
	if err != nil {
		log.Errorf("Could not flush speaking. err: %v", err)
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// SpeakingStop stops the speaking session. Pod-targeted; when the instance that created the session
// does not answer, any instance ends it.
func (h *serviceHandler) SpeakingStop(ctx context.Context, a *auth.AuthIdentity, speakingID uuid.UUID) (*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingStop",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"speaking_id": speakingID,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	s, err := h.speakingGet(ctx, speakingID)
	if err != nil {
		log.Errorf("Could not get speaking info. err: %v", err)
		return nil, err
	}
	log.WithField("speaking", s).Debugf("Retrieved speaking info. speaking_id: %s", s.ID)

	if !h.hasPermission(ctx, a, s.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	tmp, err := h.reqHandler.TTSV1SpeakingStop(ctx, s.PodID, speakingID)
	if err != nil {
		log.Infof("Could not stop speaking on its instance. err: %v", err)
		var errEnd error
		tmp, errEnd = h.reqHandler.TTSV1SpeakingEnd(ctx, speakingID)
		if errEnd != nil {
			log.Errorf("Could not stop speaking. err: %v, end err: %v", err, errEnd)
			return nil, err
		}
	}

	return tmp.ConvertWebhookMessage(), nil
}

// SpeakingDelete soft-deletes a speaking session.
// Stops the streaming session first (pod-targeted) before deleting the DB record (shared queue).
func (h *serviceHandler) SpeakingDelete(ctx context.Context, a *auth.AuthIdentity, speakingID uuid.UUID) (*tmspeaking.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SpeakingDelete",
		"customer_id": a.CustomerID,
		"username":    a.DisplayName(),
		"speaking_id": speakingID,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	s, err := h.speakingGet(ctx, speakingID)
	if err != nil {
		log.Errorf("Could not get speaking info. err: %v", err)
		return nil, err
	}

	if !h.hasPermission(ctx, a, s.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		log.Info("The agent has no permission.")
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Stop the streaming session first (pod-targeted) to ensure proper cleanup
	if s.Status == tmspeaking.StatusActive || s.Status == tmspeaking.StatusInitiating {
		if _, errStop := h.reqHandler.TTSV1SpeakingStop(ctx, s.PodID, speakingID); errStop != nil {
			log.Errorf("Could not stop speaking before delete. err: %v", errStop)
		}
	}

	tmp, err := h.reqHandler.TTSV1SpeakingDelete(ctx, speakingID)
	if err != nil {
		log.Infof("Could not delete speaking. err: %v", err)
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}
