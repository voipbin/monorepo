package bridgehandler

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

// Create handles the bridge the asterisk reports as created (the BridgeCreated event). It never waits.
//
// The row of a bridge that Start created exists already, so the usual case is an update of the reported fields. A
// bridge without a row is inserted. A row that is already ended means the bridge is not wanted any more (the cleanup of
// a failed Start, or its BridgeDestroyed was handled first), so the bridge is deleted in the asterisk and nothing is
// written. The decision comes from the row that the database returns after the conditional update, not from the cache.
func (h *bridgeHandler) Create(
	ctx context.Context,

	asteriskID string,
	id string,
	name string,

	// info
	bridgeType bridge.Type,
	tech bridge.Tech,
	class string,
	creator string,

	videoMode string,
	videoSourceID string,

	// reference
	referenceType bridge.ReferenceType,
	referenceID uuid.UUID,
) (*bridge.Bridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "Create",
		"bridge_id": id,
	})

	res, err := h.db.BridgeUpdateReported(ctx, id, asteriskID, bridgeType, tech, class, creator, videoMode, videoSourceID)
	if err != nil && !errors.Is(err, dbhandler.ErrNotFound) {
		log.Errorf("Could not update the bridge. err: %v", err)
		return nil, err
	}
	if err == nil {
		return h.deleteIfEnded(ctx, asteriskID, res), nil
	}

	// no row. insert it.
	br := &bridge.Bridge{
		AsteriskID:    asteriskID,
		ID:            id,
		Name:          name,
		Type:          bridgeType,
		Tech:          tech,
		Class:         class,
		Creator:       creator,
		VideoMode:     videoMode,
		VideoSourceID: videoSourceID,
		ChannelIDs:    []string{},
		ReferenceType: referenceType,
		ReferenceID:   referenceID,
	}
	if errCreate := h.db.BridgeCreate(ctx, br); errCreate != nil {
		// the other instance may have inserted it first.
		res, errUpdate := h.db.BridgeUpdateReported(ctx, id, asteriskID, bridgeType, tech, class, creator, videoMode, videoSourceID)
		if errUpdate != nil {
			log.Errorf("Could not create a bridge. err: %v", errCreate)
			return nil, errCreate
		}
		return h.deleteIfEnded(ctx, asteriskID, res), nil
	}
	promBridgeCreateTotal.WithLabelValues(string(referenceType)).Inc()

	res, err = h.db.BridgeGetFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get created bridge. err: %v", err)
		return nil, err
	}

	return res, nil
}

// deleteIfEnded deletes the bridge in the asterisk when its row is ended. The row is returned as it is.
// It uses a context that does not depend on the event, and its own bound. The delete goes to the asterisk that reported
// the bridge (asteriskID of the event), not to the id in the row: an ended row is never updated, so it may still hold the
// routing alias that Start was given.
func (h *bridgeHandler) deleteIfEnded(ctx context.Context, asteriskID string, br *bridge.Bridge) *bridge.Bridge {
	if br.TMDelete == nil {
		return br
	}

	log := logrus.WithFields(logrus.Fields{
		"func":      "deleteIfEnded",
		"bridge_id": br.ID,
	})

	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), startCleanupDeleteTimeout)
	defer cancel()

	if err := h.reqHandler.AstBridgeDelete(cctx, asteriskID, br.ID); err != nil && !errors.Is(err, requesthandler.ErrNotFound) {
		log.Errorf("Could not delete the bridge of an ended row. err: %v", err)
		return br
	}
	log.Infof("The row of the created bridge is ended already. Deleted the bridge. bridge_id: %s", br.ID)

	return br
}

// Get returns a bridge.
func (h *bridgeHandler) Get(ctx context.Context, id string) (*bridge.Bridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "Get",
		"bridge_id": id,
	})

	res, err := h.getWithTimeout(ctx, id, defaultExistTimeout)
	if err != nil {
		log.Errorf("Could not get bridge. err: %v", err)
		return nil, err
	}

	return res, nil
}

// get returns a bridge where it gets from the database directly.
func (h *bridgeHandler) get(ctx context.Context, id string) (*bridge.Bridge, error) {
	res, err := h.db.BridgeGet(ctx, id)
	if err != nil {
		// we don't write log here
		// log.Errorf("Could not create a bridge. err: %v", err)
		return nil, errors.Wrapf(err, "could not get bridge from the database. bridge_id: %s", id)
	}

	return res, nil
}

// Delete ends the bridge row. See End.
func (h *bridgeHandler) Delete(ctx context.Context, id string) (*bridge.Bridge, error) {
	res, _, err := h.End(ctx, id)
	return res, err
}

// End ends the bridge row if it is open. It is idempotent: the second call changes nothing (the end time is not
// overwritten), and the destroy counter increases only for the call that ended the row. It returns the row read from the
// database and whether this call ended it.
func (h *bridgeHandler) End(ctx context.Context, id string) (*bridge.Bridge, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "End",
		"bridge_id": id,
	})

	ended, errEnd := h.db.BridgeEndIfOpen(ctx, id)
	if errEnd != nil {
		log.Errorf("Could not end the bridge. bridge_id: %s, err: %v", id, errEnd)
		return nil, false, errEnd
	}

	res, err := h.db.BridgeGetFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get the ended bridge. err: %v", err)
		return nil, ended, err
	}

	if ended {
		promBridgeDestroyedTotal.WithLabelValues(string(res.ReferenceType)).Inc()
	}

	return res, ended, nil
}

// AddChannelID adds the given channel id to the bridge.
func (h *bridgeHandler) AddChannelID(ctx context.Context, id, channelID string) (*bridge.Bridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "AddChannelID",
		"bridge_id":  id,
		"channel_id": channelID,
	})

	// add bridge's channel id
	if errAdd := h.db.BridgeAddChannelID(ctx, id, channelID); errAdd != nil {
		log.Errorf("Could not add the channel from the bridge. err: %v", errAdd)
		return nil, errAdd
	}

	res, err := h.get(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted bridge. err: %v", err)
		return nil, err
	}

	return res, nil
}

// RemoveChannelID removes the given channel id from the bridge.
func (h *bridgeHandler) RemoveChannelID(ctx context.Context, id, channelID string) (*bridge.Bridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "RemoveChannelID",
		"bridge_id":  id,
		"channel_id": channelID,
	})

	// add bridge's channel id
	if errAdd := h.db.BridgeRemoveChannelID(ctx, id, channelID); errAdd != nil {
		log.Errorf("Could not add the channel from the bridge. err: %v", errAdd)
		return nil, errAdd
	}

	res, err := h.get(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted bridge. err: %v", err)
		return nil, err
	}

	return res, nil
}

// getWithTimeout gets the bridge with for given timeout.
func (h *bridgeHandler) getWithTimeout(ctx context.Context, id string, timeout time.Duration) (*bridge.Bridge, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// buffered and never closed: the retry goroutine's single send never blocks, so it exits after a timeout, and a receive always carries a real result
	chanRes := make(chan *bridge.Bridge, 1)

	go func() {
		for {

			select {
			case <-cctx.Done():
				return

			default:
				tmp, err := h.get(cctx, id)
				if err != nil {
					time.Sleep(defaultDelayTimeout)
					continue
				}
				chanRes <- tmp
				return
			}
		}
	}()

	select {
	case res := <-chanRes:
		return res, nil
	case <-cctx.Done():
		return nil, fmt.Errorf("could not get a bridge. GetWithTimeout. err: %w", cctx.Err())
	}
}
