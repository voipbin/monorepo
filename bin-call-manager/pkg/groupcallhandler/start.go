package groupcallhandler

import (
	"context"
	"fmt"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
)

// Start the groupcall process
func (h *groupcallHandler) Start(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	flowID uuid.UUID,
	source *commonaddress.Address,
	destinations []commonaddress.Address,
	masterCallID uuid.UUID,
	masterGroupcallID uuid.UUID,
	ringMethod groupcall.RingMethod,
	answerMethod groupcall.AnswerMethod,
	anonymous string,
	variables map[string]string,
	dialTimeout int,
) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                "Start",
		"id":                  id,
		"customer_id":         customerID,
		"flow_id":             flowID,
		"source":              source,
		"destinations":        destinations,
		"master_call_id":      masterCallID,
		"master_groupcall_id": masterGroupcallID,
		"ring_method":         ringMethod,
		"answer_method":       answerMethod,
		"anonymous":           anonymous,
		"dial_timeout":        dialTimeout,
	})
	log.Debugf("Starting the groupcall service.")

	if !call.IsValidDialTimeout(dialTimeout) {
		log.Infof("Rejecting the groupcall. Invalid dial timeout. dial_timeout: %d", dialTimeout)
		return nil, cerrors.InvalidArgument(commonoutline.ServiceNameCallManager, call.ReasonInvalidDialTimeout, call.MessageInvalidDialTimeout)
	}

	if len(destinations) == 0 {
		log.Errorf("Groupcall request has no valid destination. No destination. destination_len: %d", len(destinations))
		return nil, fmt.Errorf("have no destination")
	}

	if id == uuid.Nil {
		id = h.utilHandler.UUIDCreate()
		log.Debugf("The given groupcall start request has no id. Created a new id. id: %s", id)
	}

	if ringMethod == groupcall.RingMethodNone {
		ringMethod = groupcall.RingMethodRingAll
		log.Infof("The ring method is empty. Setting a default. ring_method: %s", ringMethod)
	}

	switch ringMethod {
	case groupcall.RingMethodRingAll:
		return h.startRingall(ctx, id, customerID, source, destinations, flowID, masterCallID, masterGroupcallID, answerMethod, anonymous, variables, dialTimeout)

	case groupcall.RingMethodLinear:
		return h.startLinear(ctx, id, customerID, flowID, source, destinations, masterCallID, masterGroupcallID, answerMethod, anonymous, variables, dialTimeout)

	default:
		log.Errorf("Unsupported ring method. ring_method: %s", ringMethod)
		return nil, fmt.Errorf("unsupported ring_method ")
	}
}

// startRingall starts the groupcall process for ringall ringmethod
func (h *groupcallHandler) startRingall(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	source *commonaddress.Address,
	destinations []commonaddress.Address,
	flowID uuid.UUID,
	masterCallID uuid.UUID,
	masterGroupcallID uuid.UUID,
	answerMethod groupcall.AnswerMethod,
	anonymous string,
	variables map[string]string,
	dialTimeout int,
) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                "startRingall",
		"id":                  id,
		"customer_id":         customerID,
		"flow_id":             flowID,
		"source":              source,
		"destinations":        destinations,
		"master_call_id":      masterCallID,
		"master_groupcall_id": masterGroupcallID,
		"answer_method":       answerMethod,
	})
	log.Debugf("Starting the groupcall service.")

	if len(destinations) == 1 {
		// single destination
		res, err := h.startWithDestination(ctx, id, customerID, flowID, source, &destinations[0], masterCallID, masterGroupcallID, groupcall.RingMethodRingAll, answerMethod, anonymous, variables, dialTimeout)
		if err != nil {
			log.Errorf("Could not start the groupcall with destination. err: %v", err)
			return nil, errors.Wrap(err, "could not start the groupcall with destination")
		}
		return res, nil
	}

	// generate call/groupcall ids and mapping the each destination
	mapGroupcalls := map[uuid.UUID]*commonaddress.Address{}
	mapCalls := map[uuid.UUID]*commonaddress.Address{}
	for _, destination := range destinations {
		tmpID := h.utilHandler.UUIDCreate()
		if h.IsGroupcallTypeAddress(&destination) {
			mapGroupcalls[tmpID] = &destination
		} else {
			mapCalls[tmpID] = &destination
		}
	}

	// create groupcall
	// we need to create groupcall earlier than the call. because if we create a call first, it is possible to hangup/answer the call before the create a groupcall
	// if that is happen, we will loose the groupcall control.
	callIDs := getKeys(mapCalls)
	groupcallIDs := getKeys(mapGroupcalls)
	res, err := h.Create(ctx, id, customerID, commonidentity.OwnerTypeNone, uuid.Nil, flowID, source, destinations, callIDs, groupcallIDs, masterCallID, masterGroupcallID, groupcall.RingMethodRingAll, answerMethod, anonymous, dialTimeout)
	if err != nil {
		log.Errorf("Could not create groupcall. err: %v", err)
		return nil, errors.Wrap(err, "Could not create groupcall.")
	}

	// create chained groupcalls
	for chainedGroupcallID, destination := range mapGroupcalls {
		go func(groupcallID uuid.UUID, destination *commonaddress.Address) {
			// create subgroupcalls
			tmp, err := h.startWithDestination(ctx, groupcallID, customerID, flowID, source, destination, masterCallID, id, groupcall.RingMethodRingAll, answerMethod, anonymous, variables, dialTimeout)
			if err != nil {
				log.WithField("dial_destination", destination).Errorf("Could not create the chained groupcall info. err: %v", err)
				_, _ = h.HangupGroupcall(ctx, id)
				return
			}
			log.WithField("chained_groupcall", tmp).Debugf("Created chained groupcall info. chained_groupcall_id: %s", tmp.ID)
		}(chainedGroupcallID, destination)
	}

	// create chained calls
	for chainedCallID, destination := range mapCalls {
		go func(callID uuid.UUID, destination *commonaddress.Address) {
			// we don't allow to add the connect option for groupcall
			tmp, err := h.reqHandler.CallV1CallCreateWithID(ctx, callID, customerID, flowID, uuid.Nil, masterCallID, source, destination, id, false, false, anonymous, nil, variables, dialTimeout)
			if err != nil {
				log.WithField("dial_destination", destination).Errorf("Could not create a chained call. err: %v", err)
				_, _ = h.HangupCall(ctx, id)
				return
			}
			log.WithField("chained_call", tmp).Debugf("Created chained call info. chanined_call_id: %s", tmp.ID)
		}(chainedCallID, destination)
	}

	return res, nil
}

// startLinear the groupcall process linear type
func (h *groupcallHandler) startLinear(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	flowID uuid.UUID,
	source *commonaddress.Address,
	destinations []commonaddress.Address,
	masterCallID uuid.UUID,
	masterGroupcallID uuid.UUID,
	answerMethod groupcall.AnswerMethod,
	anonymous string,
	variables map[string]string,
	dialTimeout int,
) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                "startLinear",
		"id":                  id,
		"customer_id":         customerID,
		"flow_id":             flowID,
		"source":              source,
		"destinations":        destinations,
		"master_call_id":      masterCallID,
		"master_groupcall_id": masterGroupcallID,
		"answer_method":       answerMethod,
	})
	log.Debugf("Starting the linear ring method groupcall service.")

	// get dialdestination
	destination := destinations[0]

	// set groupcallIDs or callIDs
	tmpID := h.utilHandler.UUIDCreate()
	groupcallIDs := []uuid.UUID{}
	callIDs := []uuid.UUID{}

	if h.IsGroupcallTypeAddress(&destination) {
		groupcallIDs = append(groupcallIDs, tmpID)
	} else {
		callIDs = append(callIDs, tmpID)
	}

	// create groupcall
	// we need to create groupcall earlier than the call. because if we create a call first, it is possible to hangup/answer the call before the create a groupcall
	// if that is happen, we will loose the groupcall control.
	ownerType, ownerID := h.getLinearOwner(ctx, masterGroupcallID)
	res, err := h.Create(ctx, id, customerID, ownerType, ownerID, flowID, source, destinations, callIDs, groupcallIDs, masterCallID, masterGroupcallID, groupcall.RingMethodLinear, answerMethod, anonymous, dialTimeout)
	if err != nil {
		log.Errorf("Could not create groupcall. err: %v", err)
		return nil, errors.Wrap(err, "Could not create groupcall.")
	}

	go func() {
		// create chained groupcall/call
		if h.IsGroupcallTypeAddress(&destination) {
			tmp, err := h.startWithDestination(ctx, tmpID, customerID, flowID, source, &destination, masterCallID, id, groupcall.RingMethodLinear, groupcall.AnswerMethodHangupOthers, anonymous, variables, dialTimeout)

			// tmp, err := h.dialChainedGroupcall(ctx, tmpID, customerID, flowID, source, &dialDestination, masterCallID, id)
			if err != nil {
				log.Errorf("Could not create the chained groupcall info. err: %v", err)
				_, _ = h.HangupGroupcall(ctx, id)
				return
			}
			log.WithField("chained_groupcall", tmp).Debugf("Created chained groupcall info. chained_groupcall_id: %s", tmp.ID)
		} else {
			// we don't allow to add the connect option for groupcall
			tmp, err := h.reqHandler.CallV1CallCreateWithID(ctx, tmpID, customerID, flowID, uuid.Nil, masterCallID, source, &destination, res.ID, false, false, anonymous, nil, variables, dialTimeout)
			if err != nil {
				log.Errorf("Could not create the chained call info. err: %v", err)
				_, _ = h.HangupCall(ctx, id)
				return
			}
			log.WithField("chained_call", tmp).Debugf("Created chained call info. chained_call_id: %s", tmp.ID)
		}
	}()

	return res, nil
}

// getLinearOwner returns the owner of a linear groupcall: the agent when its master groupcall is the groupcall of one
// agent, whose addresses it dials in order. The calls of those addresses get the owner from it.
func (h *groupcallHandler) getLinearOwner(ctx context.Context, masterGroupcallID uuid.UUID) (commonidentity.OwnerType, uuid.UUID) {
	if masterGroupcallID == uuid.Nil {
		return commonidentity.OwnerTypeNone, uuid.Nil
	}

	master, err := h.Get(ctx, masterGroupcallID)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":                "getLinearOwner",
			"master_groupcall_id": masterGroupcallID,
		}).Errorf("Could not get the master groupcall. err: %v", err)
		return commonidentity.OwnerTypeNone, uuid.Nil
	}

	if master.OwnerType != commonidentity.OwnerTypeAgent || len(master.Destinations) != 1 || master.Destinations[0].Type != commonaddress.TypeAgent {
		return commonidentity.OwnerTypeNone, uuid.Nil
	}

	return master.OwnerType, master.OwnerID
}

// IsGroupcallTypeAddress returns true if the given destination is groupcall type address.
func (h *groupcallHandler) IsGroupcallTypeAddress(destination *commonaddress.Address) bool {
	switch destination.Type {
	case commonaddress.TypeAgent, commonaddress.TypeExtension:
		return true

	default:
		return false
	}
}

func (h *groupcallHandler) startWithDestination(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	flowID uuid.UUID,
	source *commonaddress.Address,
	destination *commonaddress.Address,
	masterCallID uuid.UUID,
	masterGroupcallID uuid.UUID,
	ringMethod groupcall.RingMethod,
	answerMethod groupcall.AnswerMethod,
	anonymous string,
	variables map[string]string,
	dialTimeout int,
) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                "startWithDestination",
		"id":                  id,
		"customer_id":         customerID,
		"flow_id":             flowID,
		"source":              source,
		"destinations":        destination,
		"master_call_id":      masterCallID,
		"master_groupcall_id": masterGroupcallID,
		"ring_method":         ringMethod,
		"answer_method":       answerMethod,
	})

	if id == uuid.Nil {
		// the id is nil. Create a new id
		id = h.utilHandler.UUIDCreate()
		log = log.WithField("id", id)
		log.Debugf("The no id has given. Generate a new id. id: %s", id)
	}

	// whether the destination can be rung by push is looked up together with the dial addresses.
	candCh := make(chan *pushring.GroupCandidate, 1)
	if h.pushRingHandler != nil {
		go func() { candCh <- h.ringPrepare(ctx, customerID, flowID, destination, masterGroupcallID) }()
	} else {
		candCh <- nil
	}

	// get dial addresses and ring method
	dialAddresses, dialRingMethod, errDial := h.getDialAddressesAndRingMethod(ctx, customerID, destination)
	cand := <-candCh
	if errDial != nil {
		// an extension without a registered contact can still be rung by push.
		if cand == nil || !isExtensionNotRegistered(errDial) {
			log.Errorf("Could not get dial addresses. err: %v", errDial)
			return nil, errors.Wrap(errDial, "could not get dial addresses")
		}
		dialAddresses = nil
	}

	// a linear agent with several addresses gets one child which dials them in order. Every other destination gets one
	// child per dial address, which all ring at once.
	linearID := uuid.Nil
	mapGroupcalls := map[uuid.UUID]*commonaddress.Address{}
	mapCalls := map[uuid.UUID]*commonaddress.Address{}
	if destination.Type == commonaddress.TypeAgent && dialRingMethod == groupcall.RingMethodLinear && len(dialAddresses) > 1 {
		linearID = h.utilHandler.UUIDCreate()
	} else {
		for _, dialDestination := range dialAddresses {
			tmpID := h.utilHandler.UUIDCreate()
			if h.IsGroupcallTypeAddress(&dialDestination) {
				mapGroupcalls[tmpID] = &dialDestination
			} else {
				mapCalls[tmpID] = &dialDestination
			}
		}
	}

	// get address owner
	ownerType, ownerID, err := h.getAddressOwner(ctx, customerID, destination)
	if err != nil {
		// could not get owner info, but just write the log only
		log.Errorf("Could not get address owner. err: %v", err)
	}

	// create groupcall
	callIDs := getKeys(mapCalls)
	groupcallIDs := getKeys(mapGroupcalls)
	if linearID != uuid.Nil {
		groupcallIDs = []uuid.UUID{linearID}
	}
	res, err := h.Create(ctx, id, customerID, ownerType, ownerID, flowID, source, []commonaddress.Address{*destination}, callIDs, groupcallIDs, masterCallID, masterGroupcallID, ringMethod, answerMethod, anonymous, dialTimeout)
	if err != nil {
		log.Errorf("Could not create groupcall. err: %v", err)
		return nil, errors.Wrap(err, "Could not create groupcall.")
	}

	// the ring is registered before any child exists, so the children do not ring the same devices again.
	ringing := cand != nil && h.ringStart(ctx, res, destination, cand, variables)

	if len(mapCalls) == 0 && len(groupcallIDs) == 0 && !ringing {
		// nothing to dial, so no event will ever end this groupcall. end it now.
		log.Infof("The destination has nothing to dial. Hangup the groupcall. groupcall_id: %s", res.ID)
		tmp, errHangup := h.Hangup(ctx, res.ID)
		if errDial != nil && masterGroupcallID == uuid.Nil {
			// the caller gets the error it got without push. A chained groupcall has told its master by hanging up.
			return nil, errors.Wrap(errDial, "could not get dial addresses")
		}
		return tmp, errHangup
	}

	// chainedGroupcalls maps the id of each chained groupcall to what it dials.
	chainedGroupcalls := map[uuid.UUID][]commonaddress.Address{}
	for chainedGroupcallID, dest := range mapGroupcalls {
		chainedGroupcalls[chainedGroupcallID] = []commonaddress.Address{*dest}
	}
	if linearID != uuid.Nil {
		chainedGroupcalls[linearID] = dialAddresses
	}

	// create chained groupcall
	for chainedGroupcallID, dests := range chainedGroupcalls {
		go func(targetGroupcallID uuid.UUID, targetDestinations []commonaddress.Address) {
			log := log.WithFields(logrus.Fields{
				"chained_groupcall_id":           targetGroupcallID,
				"chained_groupcall_destinations": targetDestinations,
			})
			log.Debugf("Creating chained groupcall. chained_groupcall_id: %v", targetGroupcallID)

			tmp, err := h.reqHandler.CallV1GroupcallCreate(ctx, targetGroupcallID, customerID, flowID, *source, targetDestinations, masterCallID, id, dialRingMethod, groupcall.AnswerMethodHangupOthers, anonymous, variables, dialTimeout)
			if err != nil {
				log.Errorf("Could not create chained groupcall info. err: %v", err)
				_, _ = h.HangupGroupcall(ctx, id)
				return
			}
			log.WithField("chained_groupcall", tmp).Debugf("Created chained groupcall info. chained_groupcall_id: %s", tmp.ID)
		}(chainedGroupcallID, dests)
	}

	// create chained calls
	for chainedCallID, destination := range mapCalls {

		go func(targetCallID uuid.UUID, targetDestination *commonaddress.Address) {
			log := log.WithFields(logrus.Fields{
				"chained_call_id":          targetCallID,
				"chained_call_destination": targetDestination,
			})
			log.Debugf("Creating chained call. chained_groupcall_id: %v", targetCallID)

			// we don't allow to add the connect option for groupcall
			tmp, err := h.reqHandler.CallV1CallCreateWithID(ctx, targetCallID, customerID, flowID, uuid.Nil, masterCallID, source, targetDestination, id, false, false, anonymous, nil, variables, dialTimeout)
			if err != nil {
				log.WithField("dial_destination", targetDestination).Errorf("Could not create a chained call. err: %v", err)
				_, _ = h.HangupCall(ctx, id)
				return
			}
			log.WithField("chained_call", tmp).Debugf("Created chained call info. chanined_call_id: %s", tmp.ID)
		}(chainedCallID, destination)
	}

	return res, nil
}
