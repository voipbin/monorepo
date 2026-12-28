package bridgehandler

import (
	"context"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

// IsExist checks the given bridge is actually exist
func (h *bridgeHandler) IsExist(ctx context.Context, id string) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":      "IsExist",
		"bridge_id": id,
	})

	tmp, err := h.Get(ctx, id)
	if err != nil {
		log.Debugf("Could not get bridge info. err: %v", err)
		return false
	}

	_, err = h.reqHandler.AstBridgeGet(ctx, tmp.AsteriskID, tmp.ID)
	if err != nil {
		log.Debugf("Could not get bridge info from the asterisk. Consider bridge has deleted. Update bridge delete. bridge_id: %s", tmp.ID)
		_, _ = h.Delete(ctx, tmp.ID)
		return false
	}

	return true
}

// IsAlive checks whether the bridge of the row still exists. Unlike IsExist it never changes a row, and only a definite
// answer makes the bridge gone: the row is missing or ended, or the asterisk says it does not have the bridge. Any
// other error of the asterisk keeps the bridge. It returns the row read from the database when the bridge is alive.
// An expired or cancelled context is an error, never "alive".
func (h *bridgeHandler) IsAlive(ctx context.Context, id string) (*bridge.Bridge, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "IsAlive",
		"bridge_id": id,
	})

	res, err := h.db.BridgeGetFromDB(ctx, id)
	if errors.Is(err, dbhandler.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.Wrapf(err, "could not get the bridge. bridge_id: %s", id)
	}
	if res.TMDelete != nil {
		return nil, false, nil
	}

	_, err = h.reqHandler.AstBridgeGet(ctx, res.AsteriskID, res.ID)
	if err == nil {
		return res, true, nil
	}
	if errCtx := ctx.Err(); errCtx != nil {
		return nil, false, errors.Wrapf(errCtx, "could not check the bridge. bridge_id: %s", id)
	}
	if errors.Is(err, requesthandler.ErrNotFound) {
		return nil, false, nil
	}
	log.Warnf("Could not check the bridge in the asterisk. Keeping it. err: %v", err)

	return res, true, nil
}

// Discard removes a bridge that nothing is going to use. The row is ended before the bridge is deleted in the
// asterisk, so the BridgeDestroyed event of this bridge is not passed to the owner of the bridge. The delete goes to
// the asterisk of the database row.
func (h *bridgeHandler) Discard(ctx context.Context, id string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "Discard",
		"bridge_id": id,
	})

	br, _, err := h.End(ctx, id)
	if err != nil {
		log.Errorf("Could not end the bridge row. Destroying the bridge. err: %v", err)
		return h.Destroy(ctx, id)
	}

	if errDelete := h.reqHandler.AstBridgeDelete(ctx, br.AsteriskID, br.ID); errDelete != nil && !errors.Is(errDelete, requesthandler.ErrNotFound) {
		return errors.Wrapf(errDelete, "could not delete the bridge. bridge_id: %s", id)
	}

	return nil
}
