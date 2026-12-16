package arieventhandler

import (
	"context"
	"fmt"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	ari "monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/stasismetric"
)

// EventHandlerStasisStart handles StasisStart ARI event
func (h *eventHandler) EventHandlerStasisStart(ctx context.Context, evt interface{}) error {
	e := evt.(*ari.StasisStart)

	log := logrus.WithFields(logrus.Fields{
		"func":  "EventHandlerStasisStart",
		"event": e,
	})

	stage := stasismetric.Start(stasismetric.StageChannelGet)
	tmp, err := h.channelHandler.Get(ctx, e.Channel.ID)
	stage.Done()
	if err != nil {
		log.Error("The given channel is not in our database.")
		stage = stasismetric.Start(stasismetric.StageErrorHangup)
		_ = h.channelHandler.HangingUpWithAsteriskID(ctx, e.AsteriskID, e.Channel.ID, ari.ChannelCauseInterworking)
		stage.Done()
		return errors.Wrap(err, "no channel found")
	}
	log.WithField("channel", tmp).Debugf("Found channel info. channel_id: %s", tmp.ID)

	stage = stasismetric.Start(stasismetric.StageChannelUpdate)
	cn, err := h.channelHandler.ARIStasisStart(ctx, e)
	stage.Done()
	if err != nil {
		log.Errorf("The channel handler could not handle the event. err: %v", err)
		// nothing continues this channel after this point, and the database may be the reason of the failure.
		// so the hangup request goes to the asterisk without reading the channel.
		stage = stasismetric.Start(stasismetric.StageErrorHangup)
		h.hangupFailSafe(ctx, e, ari.ChannelCauseInterworking)
		stage.Done()
		return errors.Wrap(err, "the channel handler could not handle the event")
	}
	log.WithField("channel", cn).Debugf("Updated channel info. channel_id: %s", cn.ID)

	// execute the context type handler
	contextType := h.getChannelContextType(cn)
	switch contextType {
	case channel.ContextTypeCall:
		stage = stasismetric.Start(stasismetric.StageContextStart)
		err = h.callHandler.ARIStasisStart(ctx, cn)
		stage.Done()

	case channel.ContextTypeConference:
		stage = stasismetric.Start(stasismetric.StageContextStart)
		err = h.confbridgeHandler.ARIStasisStart(ctx, cn)
		stage.Done()

	default:
		log.Errorf("Could not find context type handler. context_type: %s", cn.StasisData[channel.StasisDataTypeContextType])
		err = fmt.Errorf("could not find context type handler. context_type: %s", cn.StasisData[channel.StasisDataTypeContextType])
	}
	if err != nil {
		log.Errorf("Could not handle the event correctly. err: %v", err)
		stage = stasismetric.Start(stasismetric.StageErrorHangup)
		if _, errHangup := h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination); errHangup != nil {
			// HangingUp reads the channel first. it fails when the read fails (e.g. the database is down).
			log.Errorf("Could not hang up the channel. Sending the request without the channel info. err: %v", errHangup)
			h.hangupFailSafe(ctx, e, ari.ChannelCauseNoRouteDestination)
		}
		stage.Done()
		return err
	}
	return nil
}

// hangupFailSafe asks the asterisk to hang up the channel of the given event without reading the channel info.
func (h *eventHandler) hangupFailSafe(ctx context.Context, e *ari.StasisStart, cause ari.ChannelCause) {
	if errHangup := h.channelHandler.HangingUpWithAsteriskID(ctx, e.AsteriskID, e.Channel.ID, cause); errHangup != nil {
		logrus.WithFields(logrus.Fields{
			"func":       "hangupFailSafe",
			"channel_id": e.Channel.ID,
		}).Errorf("Could not send the fail-safe hangup request. err: %v", errHangup)
	}
}

// EventHandlerStasisEnd handles StasisEnd ARI event
func (h *eventHandler) EventHandlerStasisEnd(ctx context.Context, evt interface{}) error {
	e := evt.(*ari.StasisEnd)

	log := logrus.WithFields(logrus.Fields{
		"func":  "EventHandlerStasisEnd",
		"event": e,
	})

	_, err := h.channelHandler.UpdateStasisName(ctx, e.Channel.ID, "")
	if err != nil {
		// could not update the channel's stasis name to empty.
		// but we don't do anything here because it's not critical.
		// and nothing we can do here because it's already end of stasis.
		log.Errorf("Could not update the stasis name. err: %v", err)
		return err
	}

	return nil
}
