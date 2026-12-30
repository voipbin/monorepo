package confbridgehandler

import (
	"context"
	"fmt"
	"time"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/common"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

const (
	// destroyTimeout bounds the destroy of a bridge that did not report its asterisk id.
	destroyTimeout = 3 * time.Second

	// joinBridgeMaxCreate is the number of bridges one join creates at most while other joins keep taking the place.
	joinBridgeMaxCreate = 3
	// joinBridgeTimeout is the time from the start of a join after which it starts no new attempt. It leaves the join
	// channel time to arrive within the join lease of a push ring session.
	joinBridgeTimeout = 10 * time.Second

	// discardTimeout bounds the removal of an unused bridge.
	discardTimeout = 5 * time.Second
	// verifyTimeout bounds a read of the confbridge that must not depend on the context of the caller.
	verifyTimeout = 2 * time.Second
)

// Join handles call's join request.
// 1. Creates a bridge(confbridge joining type) and put the call's channel into the bridge
// 2. Creates a new channel for joining to the confbridge.
func (h *confbridgeHandler) Join(ctx context.Context, id uuid.UUID, callID uuid.UUID) (err error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Join",
		"confbridge_id": id,
		"call_id":       callID,
	})
	log.Info("Starting to join the call to the confbridge.")

	deadline := time.Now().Add(joinBridgeTimeout)

	// get confbridge. the bridge id decides which bridge the join dials, so a cached value is not used.
	cb, err := h.db.ConfbridgeGetFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get confbridge. err: %v", err)
		return err
	}

	// get call info
	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return errors.Wrap(err, "could not get call info")
	}

	if errVerify := h.verifyCallCustomer(ctx, cb, c); errVerify != nil {
		log.Infof("The call can not join the confbridge. err: %v", errVerify)
		return errVerify
	}

	// a confbridge of a push ring session lets only one path of the session join. The gate reads the session only for
	// a confbridge that the start of a session marked, so ordinary confbridges never touch it.
	if h.flagExist(ctx, cb.Flags, confbridge.FlagPushRing) {
		if errGate := h.pushRingHandler.JoinGate(ctx, cb, callID); errGate != nil {
			log.Infof("The join is refused by the push ring session. err: %v", errGate)
			return errGate
		}

		// the lease is released when the join does not go on.
		defer func() {
			if err != nil {
				h.pushRingHandler.Release(ctx, callID)
			}
		}()
	}

	// check the confbridge's bridge does exist
	if cb.BridgeID == "" || !h.bridgeHandler.IsExist(ctx, cb.BridgeID) {
		// the conference's bridge has gone somehow.
		// we need to create a new bridge for this conference.
		log.Infof("Could not find valid conference bridge. Creating a new bridge for the conference. bridge: %s", cb.BridgeID)

		cb, err = h.createConfbridgeBridge(ctx, cb.ID, cb.BridgeID, deadline)
		if err != nil {
			log.Errorf("Could not create a conference bridge. err: %v", err)
			return err
		}
	}

	// create a dial string
	dialDestination, err := h.createEndpointTarget(ctx, cb)
	if err != nil {
		log.Errorf("Could not create a dial destination. err: %v", err)
		return err
	}
	log.Debugf("Created dial destination. destination: %s", dialDestination)

	// create a channel args
	// confbridge_id: The conference ID which this channel belongs to.
	// bridge_id: The bridge ID where this channel entered after StasisStart.
	// call_id: The call ID which this channel has related with.
	args := fmt.Sprintf("%s=%s,%s=%s,%s=%s,%s=%s,%s=%s",
		channel.StasisDataTypeContextType, channel.ContextTypeCall,
		channel.StasisDataTypeContext, channel.ContextJoinCall,
		channel.StasisDataTypeConfbridgeID, cb.ID.String(),
		channel.StasisDataTypeBridgeID, c.BridgeID,
		channel.StasisDataTypeCallID, c.ID.String(),
	)

	// create variables
	variables := map[string]string{
		"PJSIP_HEADER(add," + common.SIPHeaderCallID + ")":       c.ID.String(),
		"PJSIP_HEADER(add," + common.SIPHeaderConfbridgeID + ")": cb.ID.String(),
	}

	// create a another channel with joining context
	channelID := h.utilHandler.UUIDCreate()
	tmp, err := h.channelHandler.StartChannelWithBaseChannel(ctx, c.ChannelID, channelID.String(), args, dialDestination, "", "vp8", "", variables)
	if err != nil {
		log.Errorf("Could not create a channel for joining. err: %v", err)
		return err
	}
	log.WithField("channel", tmp).Debugf("Created a join channel for conference joining. channel_id: %s", tmp.ID)

	return nil
}

// createConfbridgeBridge gives the confbridge a bridge and returns the confbridge that holds it.
//
// Joins that overlap, also on other replicas, may each create a bridge. A bridge is recorded only when the confbridge
// still has the bridge id that was judged missing or gone (expectBridgeID) and is not ending. A join that lost discards
// its bridge and joins the recorded one. No attempt starts after the deadline.
func (h *confbridgeHandler) createConfbridgeBridge(ctx context.Context, id uuid.UUID, expectBridgeID string, deadline time.Time) (*confbridge.Confbridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "createConfbridgeBridge",
		"confbridge_id": id,
	})

	dctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	// the first creation keeps the limits of the requests it makes. everything that is added for a join that overlaps
	// ends at the deadline.
	actx := ctx
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			actx = dctx
			if errCtx := dctx.Err(); errCtx != nil {
				return nil, errors.Wrapf(errCtx, "could not get a bridge in time. confbridge_id: %s", id)
			}
		}

		cb, err := h.getFromDB(actx, id)
		if err != nil {
			log.Errorf("Could not get confbridge info. err: %v", err)
			return nil, errors.Wrap(err, "could not get confbridge info")
		}
		if isEnding(cb) {
			return nil, fmt.Errorf("the confbridge is ending. confbridge_id: %s, status: %s", id, cb.Status)
		}

		if cb.BridgeID != expectBridgeID {
			// another join recorded a bridge since the judgement. judge the new value.
			if cb.BridgeID != "" {
				_, alive, errAlive := h.bridgeHandler.IsAlive(dctx, cb.BridgeID)
				if errAlive != nil {
					return nil, errors.Wrapf(errAlive, "could not check the recorded bridge. bridge_id: %s", cb.BridgeID)
				}
				if alive {
					log.Debugf("Joining the recorded bridge. bridge_id: %s", cb.BridgeID)
					return cb, nil
				}
			}
			expectBridgeID = cb.BridgeID
		}

		if attempt >= joinBridgeMaxCreate {
			return nil, fmt.Errorf("could not record a bridge. confbridge_id: %s, attempts: %d", id, attempt)
		}

		br, err := h.startConfbridgeBridge(actx, cb)
		if err != nil {
			return nil, err
		}

		recorded, err := h.db.ConfbridgeSetBridgeIDIfOpen(actx, id, expectBridgeID, br.ID)
		if err != nil {
			log.Errorf("Could not update the bridge id. err: %v", err)
			return h.verifyBridgeID(ctx, id, br.ID, errors.Wrap(err, "could not update the bridge id"))
		}
		if recorded {
			return h.getRecorded(ctx, cb, br.ID)
		}

		log.Infof("Another join or the ending of the confbridge came first. Discarding the bridge. bridge_id: %s", br.ID)
		go h.discardBridge(ctx, br.ID)
	}
}

// startConfbridgeBridge creates a bridge for the confbridge and waits until it reports its asterisk. The bridge is not
// recorded in the confbridge yet.
func (h *confbridgeHandler) startConfbridgeBridge(ctx context.Context, cb *confbridge.Confbridge) (*bridge.Bridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startConfbridgeBridge",
		"confbridge_id": cb.ID,
	})

	var bridgeTypes []bridge.Type
	switch cb.Type {
	case confbridge.TypeConnect:
		bridgeTypes = []bridge.Type{bridge.TypeMixing, bridge.TypeProxyMedia}

	case confbridge.TypeConference:
		bridgeTypes = []bridge.Type{bridge.TypeMixing}

	default:
		return nil, fmt.Errorf("unsupported confbridge type. confbridge_type: %s", cb.Type)
	}

	bridgeID := h.utilHandler.UUIDCreate().String()
	bridgeName := generateBridgeName(bridge.ReferenceTypeConfbridge, cb.ID)
	log.Debugf("Creating a bridge for confbridge. birdge_id: %s, birdge_name: %s", bridgeID, bridgeName)

	// create a bridge
	br, err := h.bridgeHandler.Start(ctx, requesthandler.AsteriskIDConference, bridgeID, bridgeName, bridgeTypes)
	if err != nil {
		log.Errorf("Could not create bridge for a confbridge. err: %v", err)
		return nil, errors.Wrap(err, "could not create a bridge for the confbridge")
	}
	log.WithField("bridge", br).Debugf("Created a bridge for confbridge. bridge_id: %s", br.ID)

	// the row holds the routing alias until the asterisk reports the bridge. the confbridge publishes the bridge only
	// after its real asterisk id is known: the dial address of the join and every later request use it.
	if br.AsteriskID == requesthandler.AsteriskIDConference {
		if _, errWait := h.bridgeHandler.WaitAsteriskID(ctx, br.ID, requesthandler.AsteriskIDConference); errWait != nil {
			log.Errorf("The bridge did not report its asterisk id. err: %v", errWait)

			// the confbridge does not know the bridge, so nothing else destroys it. the caller context may be the
			// reason of the failure, so the destroy uses a context that is independent of it.
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), destroyTimeout)
			defer cancel()
			_ = h.bridgeHandler.Destroy(dctx, br.ID)

			return nil, errors.Wrap(errWait, "could not get the asterisk id of the bridge")
		}
	}

	return br, nil
}

// getRecorded returns the confbridge after this join recorded the bridge. The bridge stays recorded whatever happens
// to the read, so a failed read returns the written value. A confbridge that started ending meanwhile is an error; its
// ending side destroys the recorded bridge.
func (h *confbridgeHandler) getRecorded(ctx context.Context, cb *confbridge.Confbridge, bridgeID string) (*confbridge.Confbridge, error) {
	vctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), verifyTimeout)
	defer cancel()

	res, err := h.getFromDB(vctx, cb.ID)
	if err != nil {
		logrus.WithField("func", "getRecorded").Errorf("Could not read the updated confbridge. confbridge_id: %s, err: %v", cb.ID, err)
		cb.BridgeID = bridgeID
		return cb, nil
	}
	if isEnding(res) {
		return nil, fmt.Errorf("the confbridge is ending. confbridge_id: %s, status: %s", res.ID, res.Status)
	}

	return res, nil
}

// verifyBridgeID decides what happened to a write that returned an error. The bridge is discarded only when the
// database says it is not recorded.
func (h *confbridgeHandler) verifyBridgeID(ctx context.Context, id uuid.UUID, bridgeID string, cause error) (*confbridge.Confbridge, error) {
	vctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), verifyTimeout)
	defer cancel()

	cb, err := h.db.ConfbridgeGetFromDB(vctx, id)
	switch {
	case errors.Is(err, dbhandler.ErrNotFound):
		// no row, so the bridge is certainly not recorded.

	case err != nil:
		logrus.WithField("func", "verifyBridgeID").Errorf("Could not verify the bridge id. Keeping the bridge. confbridge_id: %s, bridge_id: %s, err: %v", id, bridgeID, err)
		return nil, cause

	case cb.BridgeID == bridgeID:
		if isEnding(cb) {
			return nil, cause
		}
		return cb, nil
	}

	h.discardBridge(ctx, bridgeID)

	return nil, cause
}

// discardBridge removes a bridge the confbridge does not use. It does not depend on the context of the caller. A failure
// is only logged.
func (h *confbridgeHandler) discardBridge(ctx context.Context, bridgeID string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardTimeout)
	defer cancel()

	if err := h.bridgeHandler.Discard(dctx, bridgeID); err != nil {
		logrus.WithField("func", "discardBridge").Errorf("Could not discard the unused bridge. bridge_id: %s, err: %v", bridgeID, err)
	}
}

// isEnding returns true when the confbridge takes no new bridge.
func isEnding(cb *confbridge.Confbridge) bool {
	return cb.Status == confbridge.StatusTerminating || cb.Status == confbridge.StatusTerminated || cb.TMDelete != nil
}

// createEndpointTarget creates target endpoint(destination) address for conference join.
// This will create a SIP destination address towards conference Asterisk to joining the conference.
func (h *confbridgeHandler) createEndpointTarget(ctx context.Context, cb *confbridge.Confbridge) (string, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "createEndpointTarget",
		"confbridge_id": cb.ID,
	})

	// get bridge. the asterisk id is read from the database: a cached row may still hold the routing alias.
	bridge, err := h.db.BridgeGetFromDB(ctx, cb.BridgeID)
	if err != nil {
		log.Errorf("Could not get bridgie info. bridge: %s, err: %v", cb.BridgeID, err)
		return "", err
	}

	// get bridge asterisk's address
	address, err := h.cache.AsteriskAddressInternalGet(ctx, bridge.AsteriskID)
	if err != nil {
		log.Errorf("Could not get conference Asterisk internal address. asterisk: %s", bridge.AsteriskID)
		return "", err
	}

	res := fmt.Sprintf("PJSIP/conf-join/sip:%s@%s:5060", bridge.ID, address)

	return res, nil
}
