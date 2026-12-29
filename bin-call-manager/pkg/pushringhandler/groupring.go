package pushringhandler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	pmnotification "monorepo/bin-push-manager/models/notification"

	"monorepo/bin-call-manager/models/pushring"
)

// A group ring is the push ring of one groupcall which has an agent or extension destination (the queue, a call to an
// agent, a transfer, add participant and the API calls). Unlike a session it never hangs up a master call or a
// confbridge: the end of a ring only lets its own groupcall be evaluated again.

// groupPrepareTimeout bounds the lookups which decide whether a groupcall rings by push. The callers of the groupcall
// creation wait 3 s.
const groupPrepareTimeout = time.Second

// GroupEndedFunc is told the ring which ended without an answer of the app, so its groupcall is evaluated again. forced
// is true when an interrupted claim was closed.
type GroupEndedFunc func(ctx context.Context, r *pushring.GroupRing, forced bool)

// SetGroupEnded sets the function that evaluates the groupcall of an ended ring.
func (h *pushRingHandler) SetGroupEnded(f GroupEndedFunc) {
	h.onGroupEnded = f
}

func (h *pushRingHandler) groupEnded(ctx context.Context, r *pushring.GroupRing, forced bool) {
	if h.onGroupEnded != nil {
		h.onGroupEnded(ctx, r, forced)
	}
}

// HasSession returns true when the flow has a push ring session, which already pushes for its legs. A failed lookup
// counts as true, so a call never pushes twice.
func (h *pushRingHandler) HasSession(ctx context.Context, flowID uuid.UUID) bool {
	_, err := h.cache.PushRingSessionIDGet(ctx, pushring.IndexFlow, flowID)

	return err != pushring.ErrSessionNotFound
}

// GroupPrepare returns the agent of the destination and its devices when the destination can be rung by push, and nil
// otherwise. It changes nothing.
func (h *pushRingHandler) GroupPrepare(ctx context.Context, customerID uuid.UUID, destination commonaddress.Address) *pushring.GroupCandidate {
	log := logrus.WithFields(logrus.Fields{
		"func":             "GroupPrepare",
		"customer_id":      customerID,
		"destination_type": destination.Type,
	})

	ctx, cancel := context.WithTimeout(ctx, groupPrepareTimeout)
	defer cancel()

	var agentID uuid.UUID
	var err error
	switch destination.Type {
	case commonaddress.TypeAgent:
		agentID, err = h.getAgentByID(ctx, customerID, uuid.FromStringOrNil(destination.Target))

	case commonaddress.TypeExtension:
		var extensionID uuid.UUID
		extensionID, err = h.getExtensionID(ctx, &startRequest{customerID: customerID, destination: destination})
		if err == nil {
			agentID, err = h.getAgentID(ctx, customerID, extensionID)
		}

	default:
		return nil
	}
	if err != nil {
		log.Debugf("The destination has no agent to push. err: %v", err)
		return nil
	}

	devices, err := h.reqHandler.PushV1DeviceList(ctx, customerID, agentID)
	if err != nil {
		log.Infof("Could not list the devices of the agent. agent_id: %s, err: %v", agentID, err)
		return nil
	}
	if len(devices) == 0 {
		return nil
	}

	busy, err := h.cache.GroupRingAgentBusy(ctx, agentID)
	if err != nil || busy {
		log.Infof("The agent rings for another call or the state is unknown. agent_id: %s, err: %v", agentID, err)
		return nil
	}

	res := &pushring.GroupCandidate{AgentID: agentID}
	for _, d := range devices {
		res.Devices = append(res.Devices, d.ID)
	}

	return res
}

// getAgentByID returns the id of the agent when it belongs to the customer and is not deleted.
func (h *pushRingHandler) getAgentByID(ctx context.Context, customerID, agentID uuid.UUID) (uuid.UUID, error) {
	if agentID == uuid.Nil {
		return uuid.Nil, errors.New("no agent id")
	}
	ag, err := h.reqHandler.AgentV1AgentGet(ctx, agentID)
	if err != nil {
		return uuid.Nil, errors.Wrap(err, "could not get the agent")
	}
	if ag == nil || ag.CustomerID != customerID {
		return uuid.Nil, errors.New("the agent belongs to another customer")
	}
	if ag.TMDelete != nil && ag.TMDelete.Year() < 9000 {
		return uuid.Nil, errors.New("the agent is deleted")
	}

	return ag.ID, nil
}

// GroupStart creates the ring and sends the pushes. r gives the call and groupcall data; its id, tickets and expiry are
// set here. It returns false when no ring was created.
func (h *pushRingHandler) GroupStart(ctx context.Context, r *pushring.GroupRing, devices []uuid.UUID, window time.Duration) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "GroupStart",
		"groupcall_id": r.GroupcallID,
		"agent_id":     r.AgentID,
	})

	if window <= 0 || window > pushring.Window {
		window = pushring.Window
	}

	r.ID = h.utilHandler.UUIDCreate()
	r.ExpiresAt = h.now().Add(window)
	r.State = pushring.GroupStateOpen
	r.Tickets = map[string]uuid.UUID{}

	tickets := make(map[uuid.UUID]string, len(devices))
	for _, deviceID := range devices {
		ticket, err := generateTicket()
		if err != nil {
			log.Errorf("Could not generate a ticket. err: %v", err)
			return false
		}
		tickets[deviceID] = ticket
		r.Tickets[hashTicket(ticket)] = deviceID
	}

	created, err := h.cache.GroupRingCreate(ctx, r)
	if err != nil {
		log.Errorf("Could not create the group ring. err: %v", err)
		return false
	}
	if !created {
		log.Infof("The agent rings for another call already.")
		return false
	}
	log = log.WithField("ring_id", r.ID)

	scheduled := 0
	for _, delay := range []time.Duration{window, window + pushring.GroupRedundantExpireDelay} {
		if errExpire := h.reqHandler.CallV1PushRingExpire(ctx, r.ID, int(delay/time.Millisecond)); errExpire != nil {
			log.Errorf("Could not schedule the expire request. delay: %s, err: %v", delay, errExpire)
			continue
		}
		scheduled++
	}
	if scheduled == 0 {
		// nothing would end an unanswered ring, so there is none. Nothing has been pushed yet.
		if _, errClose := h.cache.GroupRingClose(context.WithoutCancel(ctx), r.ID, false); errClose != nil {
			log.Errorf("Could not close the group ring. err: %v", errClose)
		}
		return false
	}

	h.goAsync(ctx, func(ctx context.Context) { h.sendGroupIncoming(ctx, r, tickets) })

	log.Debugf("Started the group ring. device_count: %d", len(devices))

	return true
}

// sendGroupIncoming sends the incoming push to every device. call_id and cancel_key are the ring id: the app drops a
// second push of a call_id it has seen, and finds its call by the cancel_key (call.MetadataKeyPushRingSessionID).
func (h *pushRingHandler) sendGroupIncoming(ctx context.Context, r *pushring.GroupRing, tickets map[uuid.UUID]string) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "sendGroupIncoming",
		"ring_id": r.ID,
	})

	display := r.Source.TargetName
	if display == "" {
		display = r.Source.Target
	}
	if r.Anonymous == "yes" {
		display = "Anonymous"
	}

	var mu sync.Mutex
	failed := 0

	var wg sync.WaitGroup
	for deviceID, ticket := range tickets {
		wg.Add(1)
		go func(deviceID uuid.UUID, ticket string) {
			defer wg.Done()

			ctx, cancel := context.WithTimeout(ctx, notificationTimeout)
			defer cancel()

			data := map[string]string{
				"call_id":        r.ID.String(),
				"caller_display": display,
				"join_address":   fmt.Sprintf(pushring.JoinAddressFormat, ticket),
				"expires_at":     r.ExpiresAt.UTC().Format(time.RFC3339),
				"cancel_key":     r.ID.String(),
			}

			res, err := h.reqHandler.PushV1NotificationSend(ctx, r.CustomerID, r.AgentID, deviceID, pmnotification.KindCallIncoming, data)
			if err != nil {
				log.Infof("Could not send the notification. The result is unknown. device_id: %s, err: %v", deviceID, err)
				return
			}
			if res.SentCount == 0 {
				mu.Lock()
				failed++
				mu.Unlock()
			}
		}(deviceID, ticket)
	}
	wg.Wait()

	if failed == len(tickets) {
		log.Infof("Every notification failed. Ending the ring.")
		if ended := h.groupClose(ctx, r.ID, false, uuid.Nil); ended != nil {
			h.groupEnded(ctx, ended, false)
		}
		return
	}

	// the ring may have ended while the pushes were on their way, and the cancel may have overtaken them.
	cur, err := h.cache.GroupRingGet(ctx, r.ID)
	if err != nil || cur.State != pushring.GroupStateClosed {
		return
	}
	h.sendGroupCancel(ctx, cur, cur.ClaimDeviceID)
}

// sendGroupCancel tells every device of the ring except the given one to stop ringing.
func (h *pushRingHandler) sendGroupCancel(ctx context.Context, r *pushring.GroupRing, except uuid.UUID) {
	ctx, cancel := context.WithTimeout(ctx, notificationTimeout)
	defer cancel()

	data := map[string]string{"cancel_key": r.ID.String()}
	for _, deviceID := range r.Tickets {
		if except != uuid.Nil && deviceID == except {
			continue
		}
		if _, err := h.reqHandler.PushV1NotificationSend(ctx, r.CustomerID, r.AgentID, deviceID, pmnotification.KindCallCancelled, data); err != nil {
			logrus.WithFields(logrus.Fields{
				"func":    "sendGroupCancel",
				"ring_id": r.ID,
			}).Infof("Could not send the cancel notification. device_id: %s, err: %v", deviceID, err)
		}
	}
}

// groupClose closes the ring and cancels the pushes. It returns nil when this request did not close it.
func (h *pushRingHandler) groupClose(ctx context.Context, ringID uuid.UUID, claimed bool, except uuid.UUID) *pushring.GroupRing {
	res, err := h.cache.GroupRingClose(ctx, ringID, claimed)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":    "groupClose",
			"ring_id": ringID,
		}).Errorf("Could not close the group ring. err: %v", err)
	}
	if res == nil {
		return nil
	}

	h.goAsync(ctx, func(ctx context.Context) { h.sendGroupCancel(ctx, res, except) })

	return res
}

// GroupGet returns the ring of the groupcall, or nil when it has none or the state cannot be read: a groupcall must
// never be held open by a ring which cannot be seen.
func (h *pushRingHandler) GroupGet(ctx context.Context, groupcallID uuid.UUID) *pushring.GroupRing {
	res, err := h.cache.GroupRingGetByGroupcallID(ctx, groupcallID)
	if err != nil {
		if err != pushring.ErrSessionNotFound {
			logrus.WithFields(logrus.Fields{
				"func":         "GroupGet",
				"groupcall_id": groupcallID,
			}).Errorf("Could not get the group ring. err: %v", err)
		}
		return nil
	}

	return res
}

// GroupEnd closes the open ring of the groupcall. It returns true when this request closed it. A claimed ring is left
// to the accept which holds it.
func (h *pushRingHandler) GroupEnd(ctx context.Context, groupcallID uuid.UUID) bool {
	r := h.GroupGet(ctx, groupcallID)
	if r == nil || r.State != pushring.GroupStateOpen {
		return false
	}

	return h.groupClose(ctx, r.ID, false, uuid.Nil) != nil
}

// GroupFinish ends the claim of an accept. accepted true keeps the device of the claim, the others are told to stop.
// It returns false when the ring was closed by somebody else already.
func (h *pushRingHandler) GroupFinish(ctx context.Context, r *pushring.GroupRing, accepted bool) bool {
	except := uuid.Nil
	if accepted {
		except = r.ClaimDeviceID
	}

	return h.groupClose(ctx, r.ID, true, except) != nil
}

// groupExpire runs the expire request of a ring. An id which is no ring is ignored.
func (h *pushRingHandler) groupExpire(ctx context.Context, ringID uuid.UUID) error {
	r, err := h.cache.GroupRingGet(ctx, ringID)
	if err == pushring.ErrSessionNotFound {
		return nil
	}
	if err != nil {
		return errors.Wrap(err, "could not get the group ring")
	}

	// the evaluation of the groupcall after the ring was closed may have failed. The redundant expire request repeats
	// it: a groupcall with no leg left ends or advances, any other is left as it is.
	if r.State == pushring.GroupStateClosed {
		h.groupEnded(ctx, r, false)
		return nil
	}

	// a claim is left alone at the window end. Long after it, the accept was interrupted.
	forced := r.State == pushring.GroupStateClaimed && !h.now().Before(r.ExpiresAt.Add(pushring.GroupClaimStaleAfter))
	if ended := h.groupClose(ctx, ringID, forced, uuid.Nil); ended != nil {
		h.groupEnded(ctx, ended, forced)
	}

	return nil
}

// groupMasterHangup closes the open rings of a master call which ended.
func (h *pushRingHandler) groupMasterHangup(ctx context.Context, callID uuid.UUID) {
	ids, err := h.cache.GroupRingIDsByMasterCallID(ctx, callID)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":    "groupMasterHangup",
			"call_id": callID,
		}).Errorf("Could not list the group rings. err: %v", err)
		return
	}

	for _, id := range ids {
		if ended := h.groupClose(ctx, id, false, uuid.Nil); ended != nil {
			h.groupEnded(ctx, ended, false)
		}
	}
}

// ContactRefused records that a SIP contact below the groupcall answered busy or rejected the call. The ring ends when
// its groupcall has no leg left.
func (h *pushRingHandler) ContactRefused(ctx context.Context, groupcallID uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "ContactRefused",
		"groupcall_id": groupcallID,
	})

	id := groupcallID
	for depth := 0; depth < 10 && id != uuid.Nil; depth++ {
		if r := h.GroupGet(ctx, id); r != nil {
			if err := h.cache.GroupRingMarkRefused(ctx, r.ID); err != nil {
				log.Errorf("Could not mark the ring. err: %v", err)
			}
			return
		}

		gc, err := h.db.GroupcallGet(ctx, id)
		if err != nil {
			log.Errorf("Could not get the groupcall. err: %v", err)
			return
		}
		id = gc.MasterGroupcallID
	}
}

// groupTicketClaim takes the ticket of a group ring. It returns nil without an error when the value is no ticket.
func (h *pushRingHandler) groupTicketClaim(ctx context.Context, ticket string) (*pushring.TicketClaim, error) {
	callID := h.utilHandler.UUIDCreate()
	r, err := h.cache.GroupRingClaim(ctx, hashTicket(ticket), callID, h.now())
	switch err {
	case nil:
		return &pushring.TicketClaim{Group: r, CallID: callID, DeviceID: r.ClaimDeviceID}, nil

	case pushring.ErrTicketNotFound:
		return nil, nil

	case pushring.ErrTicketRefused:
		return nil, err
	}

	logrus.WithField("func", "groupTicketClaim").Errorf("Could not look up the ticket. Continuing with the direct lookup. err: %v", err)
	return nil, nil
}
