package bridgehandler

import (
	"context"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/pkg/requesthandler"
)

// Destroy destroys the bridge.
// the channels in the bridge will be kicked out from the bridge automatically by the asterisk.
func (h *bridgeHandler) Destroy(ctx context.Context, id string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "Destroy",
		"bridge_id": id,
	})

	if id == "" {
		// an empty id has no row and never will. do not wait for one.
		return errors.New("the bridge id is empty")
	}

	tmp, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get bridge info. err: %v", err)
		return errors.Wrap(err, "could not get bridge info")
	}

	if err := h.reqHandler.AstBridgeDelete(ctx, tmp.AsteriskID, tmp.ID); err != nil {
		// we don't care the error here. just write the log.
		log.Errorf("Could not remove the bridge. err: %v", err)

		if errors.Is(err, requesthandler.ErrNotFound) {
			// the asterisk has no such bridge, so its BridgeDestroyed event will never come. end the row here.
			if _, errEnd := h.db.BridgeEndIfOpen(ctx, tmp.ID); errEnd != nil {
				log.Errorf("Could not end the row of the missing bridge. err: %v", errEnd)
			}
		}
		return errors.Wrap(err, "could not remove the bridge")
	}

	return nil
}
