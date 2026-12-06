package callhandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/streamrelay"
	fmaction "monorepo/bin-flow-manager/models/action"
)

// mediaStreamSetupBudget bounds the whole background setup of a push stream (customer
// dial, external media start, Asterisk dial and MEDIA_START), per the design's section 3.7.
const mediaStreamSetupBudget = 15 * time.Second

// mediaStreamCustomerDialBudget bounds only the customer dial step.
const mediaStreamCustomerDialBudget = streamrelay.CustomerHandshakeTimeout

// mediaStreamCleanupBudget bounds the best-effort external media stop that follows a
// failed setup or the end of a stream. It runs on its own context so an exhausted setup
// budget or a cancelled caller cannot make the cleanup fail.
const mediaStreamCleanupBudget = 5 * time.Second

// mediaStreamExternalMediaFormat is the fixed wire format of every media_stream_start
// stream (section 3.6): linear PCM, 8 kHz, mono.
const mediaStreamExternalMediaFormat = "slin"

// mediaStreamConnectionType matches the platform services' convention for the websocket
// external media transport (bin-tts-manager, bin-transcribe-manager): Asterisk is the
// websocket server, this service dials it as a client.
const mediaStreamConnectionType = "server"

// actionExecuteMediaStreamStart executes the action type media_stream_start (VOIP-1750 push).
// It validates the option and the per-call external media limit synchronously, moves the
// Flow to the next action at once, and runs the actual customer dial / Asterisk setup / relay
// in a background goroutine detached from the request context.
func (h *callHandler) actionExecuteMediaStreamStart(ctx context.Context, c *call.Call) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "actionExecuteMediaStreamStart",
		"call_id":     c.ID,
		"action_id":   c.Action.ID,
		"action_type": c.Action.Type,
	})

	var option fmaction.OptionMediaStreamStart
	if c.Action.Option != nil {
		if errParse := fmaction.ParseOption(c.Action.Option, &option); errParse != nil {
			return errors.Wrapf(errParse, "could not parse the option. action: %v, err: %v", c.Action, errParse)
		}
	}

	cfg, err := parseMediaStreamStartOption(option)
	if err != nil {
		log.Errorf("Invalid media_stream_start option. err: %v", err)
		promMediaStreamPushTotal.WithLabelValues("invalid_option").Inc()
		return err
	}

	// fast failure: the per-call limit is also re-checked by ExternalMediaStart itself,
	// but checking it here avoids an unnecessary customer dial when the call is already full.
	current, err := h.Get(ctx, c.ID)
	if err != nil {
		return errors.Wrapf(err, "could not get the call. call_id: %s", c.ID)
	}
	if len(current.ExternalMediaIDs) >= defaultMaxExternalMediaPerCall {
		log.Errorf("The call has reached the maximum number of external medias. count: %d", len(current.ExternalMediaIDs))
		promMediaStreamPushTotal.WithLabelValues("limit_reached").Inc()
		return errors.New("the call has reached the maximum number of external medias")
	}

	// detach from the request context: the setup outlives this RPC call, with its own budget.
	bg := context.WithoutCancel(ctx)
	go h.runMediaStreamPush(bg, c.ID, cfg)

	// non-blocking: move the flow on immediately.
	return h.reqHandler.CallV1CallActionNext(ctx, c.ID, false)
}

// mediaStreamPushConfig is the validated, defaulted option of one media_stream_start action.
type mediaStreamPushConfig struct {
	url             string
	mediaMode       streamrelay.MediaMode
	directionListen streamrelay.Direction
	directionSpeak  streamrelay.Direction
	custom          string
}

// parseMediaStreamStartOption validates the raw Flow option and applies the documented
// defaults (media_mode: json, direction_listen: in, direction_speak: out).
func parseMediaStreamStartOption(option fmaction.OptionMediaStreamStart) (mediaStreamPushConfig, error) {
	if errURL := streamrelay.ValidateCustomerURLSyntax(option.URL); errURL != nil {
		return mediaStreamPushConfig{}, errors.Wrapf(errURL, "invalid push target url")
	}
	if errCustom := streamrelay.ValidateCustom(option.Custom); errCustom != nil {
		return mediaStreamPushConfig{}, errCustom
	}

	mediaMode := streamrelay.MediaMode(option.MediaMode)
	if mediaMode == "" {
		mediaMode = streamrelay.MediaModeJSON
	}
	if !mediaMode.IsValid() {
		return mediaStreamPushConfig{}, errors.Errorf("invalid media_mode: %q", option.MediaMode)
	}

	listen := streamrelay.Direction(option.DirectionListen)
	if listen == "" {
		listen = streamrelay.DirectionIn
	}
	speak := streamrelay.Direction(option.DirectionSpeak)
	if speak == "" {
		speak = streamrelay.DirectionOut
	}
	if !listen.IsValid() || !speak.IsValid() {
		return mediaStreamPushConfig{}, errors.Errorf("invalid direction. direction_listen: %q, direction_speak: %q", option.DirectionListen, option.DirectionSpeak)
	}
	if listen == streamrelay.DirectionNone && speak == streamrelay.DirectionNone {
		return mediaStreamPushConfig{}, errors.New("direction_listen and direction_speak cannot both be none")
	}

	return mediaStreamPushConfig{
		url:             option.URL,
		mediaMode:       mediaMode,
		directionListen: listen,
		directionSpeak:  speak,
		custom:          option.Custom,
	}, nil
}

// runMediaStreamPush performs the background setup of a push stream and, on success, runs
// the relay until the stream ends. Every failure path logs its own reason (never seen by the
// customer) and counts promMediaStreamPushTotal; a failure after the external media channel
// was created also stops it so nothing is left running.
func (h *callHandler) runMediaStreamPush(ctx context.Context, callID uuid.UUID, cfg mediaStreamPushConfig) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "runMediaStreamPush",
		"call_id": callID,
	})

	ctx, cancel := context.WithTimeout(ctx, mediaStreamSetupBudget)
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, mediaStreamCustomerDialBudget)
	custConn, err := h.mediaStreamDialCustomer(dialCtx, cfg.url)
	dialCancel()
	if err != nil {
		log.Errorf("Could not dial the push target. step: customer_dial, err: %v", err)
		promMediaStreamPushTotal.WithLabelValues("customer_dial_failed").Inc()
		return
	}

	// the per-call limit is checked again here, right before the external media is created
	// (the check in the action covers only the moment the action ran).
	if current, errGet := h.Get(ctx, callID); errGet != nil {
		log.Errorf("Could not get the call. step: limit_check, err: %v", errGet)
		promMediaStreamPushTotal.WithLabelValues("external_media_start_failed").Inc()
		_ = custConn.Close()
		return
	} else if len(current.ExternalMediaIDs) >= defaultMaxExternalMediaPerCall {
		log.Errorf("The call has reached the maximum number of external medias. step: limit_check, count: %d", len(current.ExternalMediaIDs))
		promMediaStreamPushTotal.WithLabelValues("limit_reached").Inc()
		_ = custConn.Close()
		return
	}

	streamID := h.utilHandler.UUIDCreate()
	em, err := h.externalMediaHandler.Start(
		ctx,
		streamID,
		externalmedia.ReferenceTypeCall,
		callID,
		"INCOMING",
		externalmedia.EncapsulationNone,
		externalmedia.TransportWebsocket,
		"", // transportData
		mediaStreamConnectionType,
		mediaStreamExternalMediaFormat,
		cfg.directionListen.ExternalMediaDirection(),
		cfg.directionSpeak.ExternalMediaDirection(),
	)
	if err != nil {
		log.Errorf("Could not start the external media. step: external_media_start, err: %v", err)
		promMediaStreamPushTotal.WithLabelValues("external_media_start_failed").Inc()
		_ = custConn.Close()
		return
	}

	if _, errAdd := h.AddExternalMediaID(ctx, callID, em.ID); errAdd != nil {
		log.Errorf("Could not register the external media on the call. step: register, err: %v", errAdd)
		promMediaStreamPushTotal.WithLabelValues("register_failed").Inc()
		h.stopMediaStreamExternalMedia(ctx, em.ID)
		_ = custConn.Close()
		return
	}

	astConn, err := h.mediaStreamDialAsterisk(ctx, em.MediaURI)
	if err != nil {
		log.Errorf("Could not dial asterisk. step: asterisk_dial, external_media_id: %s, err: %v", em.ID, err)
		promMediaStreamPushTotal.WithLabelValues("asterisk_dial_failed").Inc()
		h.stopMediaStreamExternalMedia(ctx, em.ID)
		_ = custConn.Close()
		return
	}

	promMediaStreamPushTotal.WithLabelValues("ok").Inc()
	log.Debugf("Push stream is up. external_media_id: %s, stream_id: %s", em.ID, streamID)

	relay := streamrelay.New(astConn, custConn, streamrelay.Config{
		StreamID:        streamID.String(),
		ReferenceType:   streamrelay.ReferenceTypeCall,
		ReferenceID:     callID.String(),
		MediaMode:       cfg.mediaMode,
		DirectionListen: cfg.directionListen,
		DirectionSpeak:  cfg.directionSpeak,
		Custom:          cfg.custom,
	})

	// cancel's timeout (mediaStreamSetupBudget) only bounds the setup above; the relay
	// itself must run until the Asterisk channel ends, so it gets a context that is not
	// bound by that budget. The stream ends on its own once the channel is hung up
	// (external_media_stop or the call ending), which closes the Asterisk websocket and
	// makes the relay's own reader return.
	relay.Run(context.WithoutCancel(ctx))

	// the stream ended (customer closed, error, or the channel ended): remove the external
	// media record so it no longer counts toward the per-call limit. If the channel was
	// already stopped (external_media_stop, call end) this finds nothing and only logs.
	h.stopMediaStreamExternalMedia(ctx, em.ID)
}

// stopMediaStreamExternalMedia stops the external media of a push stream, best effort, on a
// context detached from ctx with its own short budget.
func (h *callHandler) stopMediaStreamExternalMedia(ctx context.Context, externalMediaID uuid.UUID) {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mediaStreamCleanupBudget)
	defer cancel()

	if _, err := h.externalMediaHandler.Stop(stopCtx, externalMediaID); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":              "stopMediaStreamExternalMedia",
			"external_media_id": externalMediaID,
		}).Debugf("Could not stop the external media (it may have already ended). err: %v", err)
	}
}
