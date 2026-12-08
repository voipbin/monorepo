package callhandler

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
)

// channelVariableVolumeRX is the channel function that sets the gain of the audio the channel receives.
// It runs after the spy audiohooks (the recording of the call and the speech recognition keep the
// original audio), so it changes only what the other party of the call hears.
const channelVariableVolumeRX = "VOLUME(RX)"

// VolumeSet sets the receive gain of the call. 0 restores the original level, a positive value
// multiplies and a negative value divides by its absolute value. The value is an integer ratio.
// A call that is already hung up is a success: there is nothing left to control.
func (h *callHandler) VolumeSet(ctx context.Context, id uuid.UUID, rxGain float64) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "VolumeSet",
		"call_id": id,
		"rx_gain": rxGain,
	})

	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return errors.Wrap(err, "could not get call info")
	}

	if c.Status == call.StatusHangup {
		return nil
	}
	if c.ChannelID == "" {
		// fail closed: the original voice must not stay unmanaged
		return fmt.Errorf("the call has no channel")
	}

	value := strconv.FormatFloat(math.Round(rxGain), 'f', 0, 64)
	if errSet := h.channelHandler.VariableSet(ctx, c.ChannelID, channelVariableVolumeRX, value); errSet != nil {
		// the call may have hung up while the request was running
		if cur, errGet := h.Get(ctx, id); errGet == nil && cur.Status == call.StatusHangup {
			return nil
		}

		log.Errorf("Could not set the volume. err: %v", errSet)
		return errors.Wrap(errSet, "could not set the volume")
	}

	return nil
}

// VolumeSetJoin sets the receive gain of the join channel of the call. The join channel is the channel
// that carries the other party of the confbridge into the call bridge, so its receive gain changes only what the
// call hears of the other party. The spy audiohooks of the channel (the speech recognition of an interpretation)
// run first, then the whisper audiohooks (injected audio), then the manipulate audiohooks (VOLUME). The original audio
// is therefore read by the spy before it is attenuated. (This is the order of the Asterisk master sources, the
// version of the deployed Asterisk is not verified.)
// 0 restores the original level. The value is an integer ratio, as in VolumeSet.
// A call that is already hung up is a success. A call without a join channel is a success only for the restore:
// there is nothing left to restore, while a non-zero gain must not be silently ignored.
func (h *callHandler) VolumeSetJoin(ctx context.Context, id uuid.UUID, rxGain float64) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "VolumeSetJoin",
		"call_id": id,
		"rx_gain": rxGain,
	})

	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return errors.Wrap(err, "could not get call info")
	}

	if c.Status == call.StatusHangup {
		return nil
	}
	if c.ChannelID == "" || c.BridgeID == "" {
		// fail closed: the original voice must not stay unmanaged
		return fmt.Errorf("the call has no channel or bridge")
	}

	joinCh, err := h.externalMediaHandler.FindJoinChannel(ctx, c)
	if err != nil {
		// the call may have hung up while the lookup was running
		if cur, errGet := h.Get(ctx, id); errGet == nil && cur.Status == call.StatusHangup {
			return nil
		}

		if rxGain == 0 && errors.Is(err, externalmediahandler.ErrJoinChannelNotFound) {
			return nil
		}

		log.Errorf("Could not find the join channel. err: %v", err)
		return errors.Wrap(err, "could not find the join channel")
	}

	value := strconv.FormatFloat(math.Round(rxGain), 'f', 0, 64)
	if errSet := h.channelHandler.VariableSet(ctx, joinCh.ID, channelVariableVolumeRX, value); errSet != nil {
		// the call may have hung up while the request was running
		if cur, errGet := h.Get(ctx, id); errGet == nil && cur.Status == call.StatusHangup {
			return nil
		}

		log.Errorf("Could not set the volume of the join channel. err: %v", errSet)
		return errors.Wrap(errSet, "could not set the volume of the join channel")
	}

	return nil
}
