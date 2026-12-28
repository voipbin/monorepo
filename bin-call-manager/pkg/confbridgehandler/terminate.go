package confbridgehandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
)

// Terminating starts terminating the conference
func (h *confbridgeHandler) Terminating(ctx context.Context, id uuid.UUID) (*confbridge.Confbridge, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Terminating",
		"confbridge_id": id,
	})
	log.Debug("Terminating the confbridge.")

	// get confbridge
	tmp, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get confbridge info. err: %v", err)
		return nil, errors.Wrap(err, "could not get confbridge info")
	}

	if tmp.Status == confbridge.StatusTerminated || tmp.Status == confbridge.StatusTerminating || tmp.TMDelete != nil {
		log.Infof("The confbridge is already terminated. status: %s", tmp.Status)
		return tmp, nil
	}

	// update the status to the terminating
	res, err := h.UpdateStatus(ctx, id, confbridge.StatusTerminating)
	if err != nil {
		log.Errorf("Could not update the status to terminating. err: %v", err)
		return nil, errors.Wrap(err, "could not update the status to terminating")
	}
	log.WithField("confbridge", res).Debugf("Updated confbridge status to terminating. confbridge_id: %s", res.ID)

	// a bridge recorded before the status write is in the database, and no bridge can be recorded after it. the cached
	// confbridge may miss it.
	if cur, errCur := h.db.ConfbridgeGetFromDB(ctx, id); errCur != nil {
		// go on: the status is written and another call returns early, so stopping here would keep the bridge.
		log.Errorf("Could not read the confbridge. Using the cached one. confbridge_id: %s, bridge_id: %s, err: %v", id, res.BridgeID, errCur)
	} else {
		res = cur
	}

	// stop the external medias (e.g. the media stream pull) before the bridge goes away. each stop
	// hangs up the external media channel, which closes its websocket and lets the stream owner
	// finish the stream. a failure here must not block the termination.
	h.stopExternalMedias(ctx, res)

	if res.BridgeID == "" {
		// no bridge allocated yet. just terminate the confbridge
		if errTerminate := h.Terminate(ctx, res.ID); errTerminate != nil {
			log.Errorf("Could not terminate the confbridge. err: %v", errTerminate)
			return nil, errors.Wrap(errTerminate, "could not terminate the confbridge")
		}
		return res, nil
	}

	// destroy the confbridge bridge
	if errDestroy := h.bridgeHandler.Destroy(ctx, res.BridgeID); errDestroy != nil {
		log.Errorf("Could not destroy confbridge bridge. err: %v", errDestroy)
		return nil, errors.Wrap(errDestroy, "could not destroy the confbridge bridge")
	}

	return res, nil
}

// Terminate terminates the conference
func (h *confbridgeHandler) Terminate(ctx context.Context, id uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Terminate",
		"confbridge_id": id,
	})
	log.Debug("Terminating the confbridge.")

	// get confbridge. a cached status may be older than the terminating one.
	tmp, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get confbridge info. err: %v", err)
		return errors.Wrap(err, "could not get confbridge info")
	}

	if tmp.Status != confbridge.StatusTerminating {
		// the confbridge is not terminating
		return nil
	}

	// update the status to the terminating
	cb, err := h.UpdateStatus(ctx, id, confbridge.StatusTerminated)
	if err != nil {
		log.Errorf("Could not update the status to terminating. err: %v", err)
		return errors.Wrap(err, "could not update the status to terminating")
	}
	log.WithField("confbridge", cb).Debugf("Updated confbridge status to terminating. confbridge_id: %s", cb.ID)

	return nil
}

// stopExternalMedias stops every external media registered on the confbridge.
// Failures are logged only: the external media may already be stopped by its owner.
func (h *confbridgeHandler) stopExternalMedias(ctx context.Context, cb *confbridge.Confbridge) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "stopExternalMedias",
		"confbridge_id": cb.ID,
	})

	if len(cb.ExternalMediaIDs) == 0 {
		return
	}

	// the stop of an external media hangs up the channel id saved in its record, which is not
	// the channel id Asterisk gave to the websocket channel. so the channel would stay up and the
	// stream owner would never see the end of the stream. hang up the real channels here.
	h.hangupExternalMediaChannels(ctx, cb)

	for _, emID := range cb.ExternalMediaIDs {
		if _, err := h.externalMediaHandler.Stop(ctx, emID); err != nil {
			log.Infof("Could not stop the external media (it may have already ended). external_media_id: %s, err: %v", emID, err)
		}
	}
}

// hangupExternalMediaChannels hangs up the external channels in the confbridge's bridge that belong to
// the external medias registered on the confbridge. Failures are logged only.
func (h *confbridgeHandler) hangupExternalMediaChannels(ctx context.Context, cb *confbridge.Confbridge) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "hangupExternalMediaChannels",
		"confbridge_id": cb.ID,
		"bridge_id":     cb.BridgeID,
	})

	if cb.BridgeID == "" {
		return
	}

	br, err := h.bridgeHandler.Get(ctx, cb.BridgeID)
	if err != nil {
		log.Warnf("Could not get the confbridge bridge. err: %v", err)
		return
	}

	registered := make(map[string]bool, len(cb.ExternalMediaIDs))
	for _, emID := range cb.ExternalMediaIDs {
		registered[emID.String()] = true
	}

	for _, channelID := range br.ChannelIDs {
		member, errGet := h.channelHandler.Get(ctx, channelID)
		if errGet != nil {
			log.Debugf("Could not get the member channel. channel_id: %s, err: %v", channelID, errGet)
			continue
		}
		if member.Type != channel.TypeExternal || !registered[member.StasisData[channel.StasisDataTypeExternalMediaID]] {
			continue
		}

		log.Infof("Hanging up the external media channel of the confbridge. channel_id: %s", member.ID)
		if _, errHangup := h.channelHandler.HangingUp(ctx, member.ID, ari.ChannelCauseNormalClearing); errHangup != nil {
			log.Warnf("Could not hangup the external media channel. channel_id: %s, err: %v", member.ID, errHangup)
		}
	}
}
