package bridgehandler

import (
	"context"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

// Start creates a bridge in the asterisk.
//
// The bridge row is inserted before the request, so every event the asterisk sends for the bridge (BridgeCreated,
// ChannelEnteredBridge, ...) finds the row, and Start does not wait for the BridgeCreated event of the same event queue.
// When Start fails after the insert, the bridge is cleaned up in the asterisk and the row is ended before the error is
// returned (the asterisk may have created the bridge even when the request failed or timed out).
//
// The returned bridge is the row that was inserted before the request: its type is the requested list and tech, class and
// creator are empty until the BridgeCreated event overwrites them. Callers should use the id.
func (h *bridgeHandler) Start(ctx context.Context, asteriskID string, bridgeID string, bridgeName string, bridgeType []bridge.Type) (*bridge.Bridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Start",
		"asterisk_id": asteriskID,
		"bridge_id":   bridgeID,
	})

	if errInsert := h.insert(ctx, asteriskID, bridgeID, bridgeName, bridgeType); errInsert != nil {
		// nothing was sent to the asterisk and no row is known to be ours.
		log.Errorf("Could not insert the bridge. err: %v", errInsert)
		return nil, errors.Wrap(errInsert, "could not insert the bridge")
	}

	res, err := h.db.BridgeGetFromDB(ctx, bridgeID)
	if err != nil {
		log.Errorf("Could not get the inserted bridge. err: %v", err)
		h.startCleanup(ctx, asteriskID, bridgeID)
		return nil, errors.Wrap(err, "could not get started bridge info")
	}

	if errCreate := h.reqHandler.AstBridgeCreate(ctx, asteriskID, bridgeID, bridgeName, bridgeType); errCreate != nil {
		log.Errorf("Could not create a bridge. err: %v", errCreate)
		h.startCleanup(ctx, asteriskID, bridgeID)
		return nil, errors.Wrap(errCreate, "could not create a bridge")
	}

	return res, nil
}

// insert inserts the open row of a bridge that is going to be created.
func (h *bridgeHandler) insert(ctx context.Context, asteriskID string, bridgeID string, bridgeName string, bridgeType []bridge.Type) error {
	types := make([]string, 0, len(bridgeType))
	for _, t := range bridgeType {
		types = append(types, string(t))
	}

	mapParse := bridge.ParseBridgeName(bridgeName)
	referenceType := bridge.ReferenceTypeUnknown
	if mapParse["reference_type"] != "" {
		referenceType = bridge.ReferenceType(mapParse["reference_type"])
	}

	br := &bridge.Bridge{
		AsteriskID: asteriskID,
		ID:         bridgeID,
		Name:       bridgeName,

		// the asterisk reports the real values in the BridgeCreated event, which overwrites this.
		Type: bridge.Type(strings.Join(types, ",")),

		// must not be nil. a nil slice is stored as SQL NULL and a later JSON append on NULL loses the channel id.
		ChannelIDs: []string{},

		ReferenceType: referenceType,
		ReferenceID:   uuid.FromStringOrNil(mapParse["reference_id"]),
	}

	if err := h.db.BridgeCreate(ctx, br); err != nil {
		return err
	}
	promBridgeCreateTotal.WithLabelValues(string(referenceType)).Inc()

	return nil
}

// startCleanup removes what a failed Start left behind. It ends the row first, so that a BridgeCreated that arrives
// later reads an ended row and deletes the bridge, then deletes the bridge in the asterisk. A bridge that does not exist
// is the harmless outcome. The caller's context may be cancelled or expired, so a context that is independent of it is
// used, and each step has its own bound so that a slow database cannot take the time of the delete.
func (h *bridgeHandler) startCleanup(ctx context.Context, asteriskID string, bridgeID string) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "startCleanup",
		"asterisk_id": asteriskID,
		"bridge_id":   bridgeID,
	})
	base := context.WithoutCancel(ctx)

	// the 2 seconds include the one retry and the row read.
	endCtx, endCancel := context.WithTimeout(base, startCleanupEndTimeout)
	for i := 0; i < 2; i++ {
		_, err := h.db.BridgeEndIfOpen(endCtx, bridgeID)
		if err == nil {
			break
		}
		log.Errorf("Could not end the bridge row. attempt: %d, err: %v", i+1, err)
	}

	// a BridgeCreated that was handled before the failure has replaced the asterisk id of the row (the confbridge path
	// starts with a routing alias). the delete goes to the instance that reported the bridge. when the row cannot be
	// read, the argument is used.
	if row, errGet := h.db.BridgeGetFromDB(endCtx, bridgeID); errGet != nil {
		log.Errorf("Could not read the bridge row of the failed start. err: %v", errGet)
	} else if row.AsteriskID != "" {
		asteriskID = row.AsteriskID
	}
	endCancel()

	delCtx, delCancel := context.WithTimeout(base, startCleanupDeleteTimeout)
	defer delCancel()

	switch err := h.reqHandler.AstBridgeDelete(delCtx, asteriskID, bridgeID); {
	case err == nil:
		log.Infof("Deleted the bridge of the failed start.")
	case errors.Is(err, requesthandler.ErrNotFound):
		log.Infof("The bridge of the failed start does not exist in the asterisk.")
	default:
		log.Errorf("Could not delete the bridge of the failed start. err: %v", err)
	}
}
