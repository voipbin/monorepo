package groupcallhandler

import (
	"context"
	"slices"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

// SetPushRingHandler sets the handler which rings the Talk app of an agent by push. Without it nothing is pushed.
func (h *groupcallHandler) SetPushRingHandler(pushRingHandler pushringhandler.PushRingHandler) {
	h.pushRingHandler = pushRingHandler
}

// ringPrepare returns who can be rung by push for the destination, or nil. Nothing is pushed for the legs of a connect
// which has its own push session, or below a groupcall which has a ring already.
func (h *groupcallHandler) ringPrepare(ctx context.Context, customerID uuid.UUID, flowID uuid.UUID, destination *commonaddress.Address, masterGroupcallID uuid.UUID) *pushring.GroupCandidate {
	if h.pushRingHandler == nil || !h.IsGroupcallTypeAddress(destination) {
		return nil
	}
	if h.pushRingHandler.HasSession(ctx, flowID) {
		return nil
	}

	id := masterGroupcallID
	for depth := 0; depth < maxMasterDepth && id != uuid.Nil; depth++ {
		if h.pushRingHandler.GroupGet(ctx, id) != nil {
			return nil
		}
		gc, err := h.Get(ctx, id)
		if err != nil {
			logrus.WithFields(logrus.Fields{
				"func":         "ringPrepare",
				"groupcall_id": id,
			}).Errorf("Could not get the master groupcall. err: %v", err)
			return nil
		}
		id = gc.MasterGroupcallID
	}

	return h.pushRingHandler.GroupPrepare(ctx, customerID, *destination)
}

// ringStart rings the devices of the candidate for the groupcall. It returns false when the groupcall has no ring.
func (h *groupcallHandler) ringStart(ctx context.Context, gc *groupcall.Groupcall, destination *commonaddress.Address, cand *pushring.GroupCandidate, variables map[string]string) bool {
	r := &pushring.GroupRing{
		CustomerID:   gc.CustomerID,
		GroupcallID:  gc.ID,
		AgentID:      cand.AgentID,
		FlowID:       gc.FlowID,
		MasterCallID: gc.MasterCallID,
		Destination:  *destination,
		Anonymous:    gc.Anonymous,
		Variables:    variables,
	}
	if gc.Source != nil {
		r.Source = *gc.Source
	}
	if !h.pushRingHandler.GroupStart(ctx, r, cand.Devices, time.Duration(gc.DialTimeout)*time.Millisecond) {
		return false
	}

	// whatever ended or answered the call while the ring was not yet registered could not end it.
	if h.ringIsObsolete(ctx, gc) {
		h.pushRingHandler.GroupEnd(ctx, gc.ID)
		return false
	}

	return true
}

// ringIsObsolete returns true when the groupcall, one of its masters or its master call is ending or answered.
func (h *groupcallHandler) ringIsObsolete(ctx context.Context, gc *groupcall.Groupcall) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "ringIsObsolete",
		"groupcall_id": gc.ID,
	})

	cur, err := h.Get(ctx, gc.ID)
	if err != nil {
		log.Errorf("Could not get the groupcall. err: %v", err)
		return false
	}
	if cur.Status != groupcall.StatusProgressing || isAnswered(cur) || h.isMasterGroupcallDone(ctx, cur) {
		return true
	}

	if cur.MasterCallID == uuid.Nil {
		return false
	}
	c, err := h.reqHandler.CallV1CallGet(ctx, cur.MasterCallID)
	if err != nil {
		log.Errorf("Could not get the master call. err: %v", err)
		return false
	}

	return c.Status == call.StatusHangup || c.Status == call.StatusCanceling || c.Status == call.StatusTerminating
}

// ringHolds returns true when the groupcall, which had no leg left when it was read, has to stay: its devices are
// ringing, one of them is being accepted, or it has a leg again. A ring whose SIP contact refused the call ends here.
func (h *groupcallHandler) ringHolds(ctx context.Context, gc *groupcall.Groupcall) bool {
	if h.pushRingHandler == nil || len(gc.Destinations) != 1 || !h.IsGroupcallTypeAddress(&gc.Destinations[0]) {
		return false
	}

	if r := h.pushRingHandler.GroupGet(ctx, gc.ID); r != nil {
		switch r.State {
		case pushring.GroupStateClaimed:
			return true
		case pushring.GroupStateOpen:
			// a refused ring which this request closes was never claimed, so nothing was added through it.
			return !r.Refused || !h.pushRingHandler.GroupEnd(ctx, gc.ID)
		}
	}

	// no ring holds it. An accept may have added its call and closed the ring after the groupcall was read.
	cur, err := h.Get(ctx, gc.ID)
	if err != nil {
		// holding it here could leave it ringing forever, as nothing may evaluate it again.
		logrus.WithFields(logrus.Fields{
			"func":         "ringHolds",
			"groupcall_id": gc.ID,
		}).Errorf("Could not get the groupcall again. err: %v", err)
		return false
	}

	return cur.CallCount > 0 || cur.GroupcallCount > 0
}

// ringEnd ends the open ring of a groupcall which was answered or hung up.
func (h *groupcallHandler) ringEnd(ctx context.Context, id uuid.UUID) bool {
	if h.pushRingHandler == nil {
		return false
	}

	return h.pushRingHandler.GroupEnd(ctx, id)
}

// PushRingEnded evaluates the groupcall of a ring which ended without an answer of the app. forced is true when an
// interrupted accept was closed: the leg it added and never created is removed.
func (h *groupcallHandler) PushRingEnded(ctx context.Context, r *pushring.GroupRing, forced bool) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "PushRingEnded",
		"groupcall_id": r.GroupcallID,
		"ring_id":      r.ID,
	})

	gc, err := h.Get(ctx, r.GroupcallID)
	if err != nil {
		log.Errorf("Could not get the groupcall. err: %v", err)
		return
	}
	if gc.Status == groupcall.StatusHangup {
		return
	}

	if forced && slices.Contains(gc.CallIDs, r.ClaimCallID) {
		if _, errCall := h.reqHandler.CallV1CallGet(ctx, r.ClaimCallID); isNotFoundErr(errCall) {
			if _, errHangup := h.HangupCall(ctx, gc.ID); errHangup != nil {
				log.Errorf("Could not remove the leg of the interrupted accept. err: %v", errHangup)
			}
			return
		}
	}

	if _, errHangup := h.hangupCommon(ctx, gc); errHangup != nil {
		log.Errorf("Could not evaluate the groupcall. err: %v", errHangup)
	}
}

// PushRingAddCall adds the call of an app which accepts the push to the groupcall of the ring. It returns the groupcall
// as it was before the call was added.
func (h *groupcallHandler) PushRingAddCall(ctx context.Context, groupcallID uuid.UUID, callID uuid.UUID) (*groupcall.Groupcall, error) {
	var err error
	// the second attempt covers a change between the read and the write.
	for i := 0; i < 2; i++ {
		gc, errGet := h.Get(ctx, groupcallID)
		if errGet != nil {
			return nil, errors.Wrap(errGet, "could not get the groupcall")
		}

		callIDs := append(slices.Clone(gc.CallIDs), callID)
		err = h.db.GroupcallAddCallID(ctx, gc.ID, callIDs, gc.DialIndex, gc.AnswerMethod == groupcall.AnswerMethodHangupOthers)
		if err == nil {
			// the groupcall as it was read is returned: once the leg is added nothing may fail, or the leg would stay
			// in the count without a call.
			return gc, nil
		}
		if !errors.Is(err, dbhandler.ErrGroupcallNotUpdated) {
			break
		}
	}

	return nil, errors.Wrap(err, "could not add the call to the groupcall")
}

// dialNextDestinationPush dials a later linear destination which can be rung by push: an intermediate groupcall with
// that destination owns the ring, and dials the addresses of the destination below it as its child, the same way as
// without push.
func (h *groupcallHandler) dialNextDestinationPush(ctx context.Context, gc *groupcall.Groupcall, destination *commonaddress.Address, cand *pushring.GroupCandidate) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "dialNextDestinationPush",
		"groupcall_id": gc.ID,
		"destination":  destination,
	})

	// nothing to dial (an extension without a contact) leaves the push only.
	dialDestinations, ringMethod, errDial := h.getDialAddressesAndRingMethod(ctx, gc.CustomerID, destination)
	if errDial != nil {
		log.Infof("Could not get the dial addresses. Ringing by push only. err: %v", errDial)
		dialDestinations = nil
	}
	if destination.Type == commonaddress.TypeExtension && len(dialDestinations) > 0 {
		// the child gets the extension itself, so it owns its calls by the extension.
		dialDestinations = []commonaddress.Address{*destination}
	}

	id := h.utilHandler.UUIDCreate()
	childIDs := []uuid.UUID{}
	childID := uuid.Nil
	if len(dialDestinations) > 0 {
		childID = h.utilHandler.UUIDCreate()
		childIDs = append(childIDs, childID)
	}

	groupcallIDs := append(slices.Clone(gc.GroupcallIDs), id)
	res, err := h.UpdateGroupcallIDsAndGroupcallCountAndDialIndex(ctx, gc.ID, groupcallIDs, gc.GroupcallCount+1, gc.DialIndex+1)
	if err != nil {
		log.Errorf("Could not update the groupcall info. err: %v", err)
		return nil, errors.Wrap(err, "could not update the groupcall info")
	}

	inter, err := h.Create(ctx, id, res.CustomerID, commonidentity.OwnerTypeAgent, cand.AgentID, res.FlowID, res.Source, []commonaddress.Address{*destination}, []uuid.UUID{}, childIDs, res.MasterCallID, res.ID, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, res.Anonymous, res.DialTimeout)
	if err != nil {
		log.Errorf("Could not create the groupcall. err: %v", err)
		_, _ = h.HangupGroupcall(ctx, res.ID)
		return res, nil
	}

	ringing := h.ringStart(ctx, inter, destination, cand, nil)
	if childID == uuid.Nil {
		if !ringing {
			if _, errHangup := h.Hangup(ctx, inter.ID); errHangup != nil {
				log.Errorf("Could not hang up the groupcall. err: %v", errHangup)
			}
		}
		return res, nil
	}

	go func() {
		if _, errCreate := h.reqHandler.CallV1GroupcallCreate(ctx, childID, inter.CustomerID, inter.FlowID, *inter.Source, dialDestinations, inter.MasterCallID, inter.ID, ringMethod, groupcall.AnswerMethodHangupOthers, inter.Anonymous, nil, inter.DialTimeout); errCreate != nil {
			log.Errorf("Could not create a chained groupcall info. err: %v", errCreate)
			_, _ = h.HangupGroupcall(ctx, inter.ID)
		}
	}()

	return res, nil
}
