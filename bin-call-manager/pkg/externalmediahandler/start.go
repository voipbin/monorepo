package externalmediahandler

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/externalmedia"
)

// Start starts the external media processing
func (h *externalMediaHandler) Start(
	ctx context.Context,
	id uuid.UUID,
	referenceType externalmedia.ReferenceType,
	referenceID uuid.UUID,
	externalHost string,
	encapsulation externalmedia.Encapsulation,
	transport externalmedia.Transport,
	transportData string,
	connectionType string,
	format string,
	directionListen externalmedia.Direction,
	directionSpeak externalmedia.Direction,
) (*externalmedia.ExternalMedia, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "Start",
		"reference_type": referenceType,
		"reference_id":   referenceID,
	})
	log.Debug("Creating the external media.")

	if id == uuid.Nil {
		log.Debugf("The requested id is empty. Generate a new id.")
		id = h.utilHandler.UUIDCreate()
	}

	promExternalMediaStartTotal.WithLabelValues(string(referenceType), string(encapsulation)).Inc()

	switch referenceType {
	case externalmedia.ReferenceTypeCall:
		return h.startReferenceTypeCall(ctx, id, referenceID, externalHost, encapsulation, transport, transportData, connectionType, format, directionListen, directionSpeak)

	case externalmedia.ReferenceTypeCallJoin:
		return h.startReferenceTypeCallJoin(ctx, id, referenceID, externalHost, encapsulation, transport, transportData, connectionType, format, directionListen, directionSpeak)

	case externalmedia.ReferenceTypeConfbridge:
		return h.startReferenceTypeConfbridge(ctx, id, referenceID, externalHost, encapsulation, transport, transportData, connectionType, format)

	default:
		return nil, fmt.Errorf("unsupported reference type")
	}
}

// startReferenceTypeCall starts the external media processing
func (h *externalMediaHandler) startReferenceTypeCall(
	ctx context.Context,
	id uuid.UUID,
	callID uuid.UUID,
	externalHost string,
	encapsulation externalmedia.Encapsulation,
	transport externalmedia.Transport,
	transportData string,
	connectionType string,
	format string,
	directionListen externalmedia.Direction,
	directionSpeak externalmedia.Direction,
) (*externalmedia.ExternalMedia, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "startReferenceTypeCall",
		"id":      id,
		"call_id": callID,
	})
	log.Debug("Creating the external media for call type.")

	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err != nil {
		log.Errorf("Could not get a call info. err: %v", err)
		return nil, errors.Wrapf(err, "could not get call info for call_id: %s", callID)
	}

	// get channel
	ch, err := h.channelHandler.Get(ctx, c.ChannelID)
	if err != nil {
		log.Errorf("Could not get channel info. err: %v", err)
		return nil, errors.Wrapf(err, "could not get channel info for channel_id: %s", c.ChannelID)
	}

	// injected audio (speak out) is recorded in the `out` recording only when the external media
	// channel is a member of the call bridge, because a snoop spy never sees snoop whisper audio.
	eligible, reason := isCallBridgeEligible(c, externalHost, directionListen, directionSpeak)
	if eligible {
		log.Infof("Starting the external media in the call bridge. call_id: %s, path: call_bridge", c.ID)
		return h.startReferenceTypeCallBridge(ctx, id, c, ch, externalHost, encapsulation, transport, transportData, connectionType, format, directionListen, directionSpeak)
	}
	log.Infof("Starting the external media with the snoop channel. call_id: %s, path: snoop, reason: %s", c.ID, reason)

	// create a bridge
	bridgeID := h.utilHandler.UUIDCreate().String()
	bridgeName := fmt.Sprintf("reference_type=%s,reference_id=%s", bridge.ReferenceTypeCallSnoop, c.ID)
	br, err := h.bridgeHandler.Start(ctx, ch.AsteriskID, bridgeID, bridgeName, []bridge.Type{bridge.TypeMixing, bridge.TypeProxyMedia})
	if err != nil {
		log.Errorf("Could not create a bridge for external media. error: %v", err)
		return nil, err
	}

	// set app args for snoop channel
	appArgs := fmt.Sprintf("%s=%s,%s=%s,%s=%s,%s=%s",
		channel.StasisDataTypeContextType, channel.ContextTypeCall,
		channel.StasisDataTypeContext, channel.ContextExternalSnoop,
		channel.StasisDataTypeCallID, c.ID,
		channel.StasisDataTypeBridgeID, br.ID,
	)

	// create snoop channel
	snoopID := h.utilHandler.UUIDCreate().String()
	tmp, err := h.channelHandler.StartSnoop(ctx, ch.ID, snoopID, appArgs, channel.SnoopDirection(directionListen), channel.SnoopDirection(directionSpeak))
	if err != nil {
		log.Errorf("Could not create a snoop channel for the external media. error: %v", err)
		_ = h.bridgeHandler.Destroy(ctx, br.ID)
		return nil, err
	}
	log.WithField("snoop_channel", tmp).Debugf("Created a new snoop channel. channel_id: %s", tmp.ID)

	// start external media
	res, err := h.startExternalMedia(
		ctx,
		id,
		ch.AsteriskID,
		br.ID,
		"",
		externalmedia.ReferenceTypeCall,
		c.ID,
		externalHost,
		encapsulation,
		transport,
		transportData,
		connectionType,
		format,
		directionListen,
		directionSpeak,
	)
	if err != nil {
		log.Errorf("Could not start the external media. err: %v", err)
		_, _ = h.channelHandler.HangingUp(ctx, tmp.ID, ari.ChannelCauseNormalClearing)
		_ = h.bridgeHandler.Destroy(ctx, br.ID)
		return nil, err
	}

	return res, nil
}

// callJoinStartBudget is the time the call_join start may take before its result is discarded.
// The callers (tts-manager, interpret-manager) give up after the requestTimeoutDefault of bin-common-handler
// (3 seconds, a private constant that is copied here, so the two can drift apart). 200 ms is left for the
// transport and the response. The budget counts from the entry of startReferenceTypeCallJoin, which is later
// than the moment the caller sent the request, so a result that finishes close to the budget can still
// reach a caller that has given up, and the in flight request of a single step is never cancelled
// (cancelling it would leave a channel in Asterisk that the database does not know).
const callJoinStartBudget = 2800 * time.Millisecond

// callJoinCleanupTimeout bounds each step of the cleanup of a start that finished after its budget.
const callJoinCleanupTimeout = 3 * time.Second

// externalHostIncoming is the external host literal used by the platform services (pipecat, tts, transcribe)
// for the websocket server mode.
const externalHostIncoming = "INCOMING"

// isCallBridgeEligible returns true when the external media can join the call bridge directly.
// Otherwise it returns false with the first failed condition.
func isCallBridgeEligible(c *call.Call, externalHost string, listen externalmedia.Direction, speak externalmedia.Direction) (bool, string) {
	if speak != externalmedia.DirectionOut {
		return false, "speak direction is not out"
	}
	if listen != externalmedia.DirectionNone && listen != externalmedia.DirectionIn {
		return false, "listen direction is not none or in"
	}
	if externalHost != externalHostIncoming {
		return false, "external host is not platform internal"
	}
	if c.Status != call.StatusProgressing {
		return false, "call is not progressing"
	}
	if c.BridgeID == "" {
		return false, "call has no bridge"
	}
	if c.ConfbridgeID != uuid.Nil {
		return false, "call is in a conference"
	}
	if c.MasterCallID != uuid.Nil {
		return false, "call is the slave leg of a connect"
	}
	if len(c.ChainedCallIDs) != 0 {
		return false, "call is the master leg of a connect"
	}
	if c.GroupcallID != uuid.Nil {
		return false, "call is a groupcall leg"
	}

	return true, ""
}

// startReferenceTypeCallBridge starts the external media as a member of the call bridge.
// No snoop channel and no extra bridge are created, so there is nothing to clean up on failure,
// and the call bridge is never destroyed on this path.
func (h *externalMediaHandler) startReferenceTypeCallBridge(
	ctx context.Context,
	id uuid.UUID,
	c *call.Call,
	ch *channel.Channel,
	externalHost string,
	encapsulation externalmedia.Encapsulation,
	transport externalmedia.Transport,
	transportData string,
	connectionType string,
	format string,
	directionListen externalmedia.Direction,
	directionSpeak externalmedia.Direction,
) (*externalmedia.ExternalMedia, error) {
	// startExternalMedia logs and cleans up its own failures.
	return h.startExternalMedia(
		ctx,
		id,
		ch.AsteriskID,
		c.BridgeID,
		"",
		externalmedia.ReferenceTypeCall,
		c.ID,
		externalHost,
		encapsulation,
		transport,
		transportData,
		connectionType,
		format,
		directionListen,
		directionSpeak,
	)
}

// startReferenceTypeCallJoin starts the external media on the join channel of the call.
// It reads only the given call, its bridge and the channels of that bridge. The snoop channel (whisper only,
// or spy in only) and its private mixing bridge are created for this external media and are the only objects touched.
// The duration of every step is logged in one line when the start ends.
func (h *externalMediaHandler) startReferenceTypeCallJoin(
	ctx context.Context,
	id uuid.UUID,
	callID uuid.UUID,
	externalHost string,
	encapsulation externalmedia.Encapsulation,
	transport externalmedia.Transport,
	transportData string,
	connectionType string,
	format string,
	directionListen externalmedia.Direction,
	directionSpeak externalmedia.Direction,
) (*externalmedia.ExternalMedia, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "startReferenceTypeCallJoin",
		"id":      id,
		"call_id": callID,
	})
	log.Debug("Creating the external media for call_join type.")

	began := time.Now()
	budget := h.callJoinBudget
	if budget <= 0 {
		budget = callJoinStartBudget
	}

	// the step durations and the result are logged when the function ends, for every return path.
	result := "rejected"
	var tCallGet, tLookup, tBridge, tSnoop, tExternalMedia time.Duration
	lapStart := began
	lap := func() time.Duration {
		now := time.Now()
		d := now.Sub(lapStart)
		lapStart = now
		return d
	}
	defer func() {
		log.Infof("The call_join start finished. result: %s, total_ms: %d, call_get_ms: %d, join_lookup_ms: %d, bridge_start_ms: %d, snoop_start_ms: %d, external_media_start_ms: %d",
			result, time.Since(began).Milliseconds(), tCallGet.Milliseconds(), tLookup.Milliseconds(), tBridge.Milliseconds(), tSnoop.Milliseconds(), tExternalMedia.Milliseconds())
	}()

	// the snoop of the call_join path is created with the requested directions, so the stored record always
	// equals the real media. Only whisper out (listen none, speak out) and spy in (listen in, speak none) are
	// supported. Reject any other combination before anything is created.
	isWhisperOut := directionListen == externalmedia.DirectionNone && directionSpeak == externalmedia.DirectionOut
	isSpyIn := directionListen == externalmedia.DirectionIn && directionSpeak == externalmedia.DirectionNone
	if !isWhisperOut && !isSpyIn {
		return nil, fmt.Errorf("the call_join type supports only (listen none, speak out) and (listen in, speak none). call_id: %s, direction_listen: %q, direction_speak: %q", callID, directionListen, directionSpeak)
	}

	result = "failed_call_get"
	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err != nil {
		log.Errorf("Could not get a call info. err: %v", err)
		return nil, errors.Wrapf(err, "could not get call info for call_id: %s", callID)
	}
	tCallGet = lap()

	result = "rejected"
	if c.Status != call.StatusProgressing {
		return nil, fmt.Errorf("the call is not progressing. call_id: %s, status: %s", c.ID, c.Status)
	}
	if c.BridgeID == "" {
		return nil, fmt.Errorf("the call has no bridge. call_id: %s", c.ID)
	}
	if c.ConfbridgeID == uuid.Nil {
		return nil, fmt.Errorf("the call is not in a confbridge. call_id: %s", c.ID)
	}

	// find the join channel of the call from the bridge the call already knows.
	result = "failed_join_lookup"
	joinCh, err := h.FindJoinChannel(ctx, c)
	if err != nil {
		log.Errorf("Could not find the join channel. err: %v", err)
		return nil, err
	}
	tLookup = lap()

	// create a private bridge for the snoop channel and the external media
	result = "failed_bridge_start"
	bridgeID := h.utilHandler.UUIDCreate().String()
	bridgeName := fmt.Sprintf("reference_type=%s,reference_id=%s", bridge.ReferenceTypeCallSnoop, c.ID)
	br, err := h.bridgeHandler.Start(ctx, joinCh.AsteriskID, bridgeID, bridgeName, []bridge.Type{bridge.TypeMixing, bridge.TypeProxyMedia})
	if err != nil {
		log.Errorf("Could not create a bridge for external media. error: %v", err)
		return nil, err
	}
	tBridge = lap()

	appArgs := fmt.Sprintf("%s=%s,%s=%s,%s=%s,%s=%s",
		channel.StasisDataTypeContextType, channel.ContextTypeCall,
		channel.StasisDataTypeContext, channel.ContextExternalSnoop,
		channel.StasisDataTypeCallID, c.ID,
		channel.StasisDataTypeBridgeID, br.ID,
	)

	// whisper out: the injected audio goes into the join channel, nothing is spied.
	// spy in: the audio the join channel receives is read, nothing is injected.
	result = "failed_snoop_start"
	snoopID := h.utilHandler.UUIDCreate().String()
	tmp, err := h.channelHandler.StartSnoop(ctx, joinCh.ID, snoopID, appArgs, channel.SnoopDirection(directionListen), channel.SnoopDirection(directionSpeak))
	if err != nil {
		log.Errorf("Could not create a snoop channel for the external media. error: %v", err)
		_ = h.bridgeHandler.Destroy(ctx, br.ID)
		return nil, err
	}
	log.WithField("snoop_channel", tmp).Debugf("Created a new snoop channel. channel_id: %s", tmp.ID)
	tSnoop = lap()

	result = "failed_external_media_start"
	res, err := h.startExternalMedia(
		ctx,
		id,
		joinCh.AsteriskID,
		br.ID,
		"",
		externalmedia.ReferenceTypeCallJoin,
		c.ID,
		externalHost,
		encapsulation,
		transport,
		transportData,
		connectionType,
		format,
		directionListen,
		directionSpeak,
	)
	if err != nil {
		log.Errorf("Could not start the external media. err: %v", err)
		_, _ = h.channelHandler.HangingUp(ctx, tmp.ID, ari.ChannelCauseNormalClearing)
		_ = h.bridgeHandler.Destroy(ctx, br.ID)
		return nil, err
	}
	tExternalMedia = lap()

	// the caller gives up after its own timeout and nothing tells this handler. A start that finished after the
	// budget would leave a snoop channel and an external media nobody uses, so drop what was created.
	if time.Since(began) > budget {
		result = "budget_exceeded"
		log.Errorf("The call_join start took longer than the budget. Dropping the created resources. budget_ms: %d", budget.Milliseconds())
		h.cleanupLateCallJoin(ctx, res, joinCh.AsteriskID, tmp.ID, br.ID)
		return nil, fmt.Errorf("the call_join start exceeded the budget. call_id: %s, budget: %s", c.ID, budget)
	}

	result = "ok"
	return res, nil
}

// cleanupLateCallJoin removes what a call_join start created after its caller had given up.
// Every step is tried whatever happened to the steps before it, each with its own timeout and a context
// that outlives the request. The external media is never added to call.ExternalMediaIDs, so there is no parent to update.
// The channel-left-bridge handler may clean the snoop channel and its bridge too. HangingUpWithAsteriskID treats
// an already gone channel as done, and a failed Destroy is only logged.
func (h *externalMediaHandler) cleanupLateCallJoin(ctx context.Context, em *externalmedia.ExternalMedia, snoopAsteriskID string, snoopChannelID string, snoopBridgeID string) {
	log := logrus.WithFields(logrus.Fields{
		"func":              "cleanupLateCallJoin",
		"external_media_id": em.ID,
	})
	base := context.WithoutCancel(ctx)

	step := func(name string, fn func(ctx context.Context) error) {
		cctx, cancel := context.WithTimeout(base, callJoinCleanupTimeout)
		defer cancel()
		if err := fn(cctx); err != nil {
			log.Errorf("Could not clean up the late call_join start. step: %s, err: %v", name, err)
		}
	}

	step("external_media_channel", func(c context.Context) error {
		return h.channelHandler.HangingUpWithAsteriskID(c, em.AsteriskID, em.ChannelID, ari.ChannelCauseNormalClearing)
	})
	step("external_media_record", func(c context.Context) error {
		return h.db.ExternalMediaDelete(c, em.ID)
	})
	step("snoop_channel", func(c context.Context) error {
		return h.channelHandler.HangingUpWithAsteriskID(c, snoopAsteriskID, snoopChannelID, ari.ChannelCauseNormalClearing)
	})
	step("snoop_bridge", func(c context.Context) error {
		return h.bridgeHandler.Destroy(c, snoopBridgeID)
	})
}

// ErrJoinChannelNotFound is returned by FindJoinChannel when the call bridge holds no join channel.
var ErrJoinChannelNotFound = errors.New("the call has no join channel")

// FindJoinChannel returns the join channel of the call.
// The channels of the call bridge are read by id (the bridge knows them), because a list query by type and bridge
// cannot end early when exactly one channel matches and reads the whole channel table instead.
// An ambiguous state (several join channels) and a missing join channel are errors.
func (h *externalMediaHandler) FindJoinChannel(ctx context.Context, c *call.Call) (*channel.Channel, error) {
	br, err := h.bridgeHandler.Get(ctx, c.BridgeID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the call bridge. call_id: %s, bridge_id: %s", c.ID, c.BridgeID)
	}

	// the bridge can list a channel id twice when an entered-bridge event is handled twice.
	// A channel that cannot be read stops the lookup: the join channel state is not known then.
	// Get waits up to its own timeout for a row that does not exist, which only happens for an inconsistent
	// record, because a channel row is soft deleted and stays.
	seen := map[string]bool{}
	joins := []*channel.Channel{}
	for _, channelID := range br.ChannelIDs {
		if seen[channelID] {
			continue
		}
		seen[channelID] = true

		ch, errGet := h.channelHandler.Get(ctx, channelID)
		if errGet != nil {
			return nil, errors.Wrapf(errGet, "could not get the channel of the call bridge. call_id: %s, channel_id: %s", c.ID, channelID)
		}

		if ch.Type == channel.TypeJoin && ch.TMDelete == nil && ch.BridgeID == c.BridgeID {
			joins = append(joins, ch)
		}
	}

	if len(joins) == 0 {
		return nil, errors.Wrapf(ErrJoinChannelNotFound, "call_id: %s", c.ID)
	}
	if len(joins) > 1 {
		return nil, fmt.Errorf("the call has more than one join channel. call_id: %s, count: %d", c.ID, len(joins))
	}

	return joins[0], nil
}

// startReferenceTypeConfbridge starts the external media processing reference type
func (h *externalMediaHandler) startReferenceTypeConfbridge(
	ctx context.Context,
	id uuid.UUID,
	confbridgeID uuid.UUID,
	externalHost string,
	encapsulation externalmedia.Encapsulation,
	transport externalmedia.Transport,
	transportData string,
	connectionType string,
	format string,
) (*externalmedia.ExternalMedia, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeConfbridge",
		"confbridge_id": confbridgeID,
		"external_host": externalHost,
	})
	log.Debug("Creating the external media for confbridge type.")

	// get confbridge
	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, confbridgeID)
	if err != nil {
		log.Errorf("Could not get confbridge info")
		return nil, err
	}
	log.WithField("confbridge", cb).Debugf("Found confbridge info. confbridge_id: %s", cb.ID)

	// get bridge
	br, err := h.bridgeHandler.Get(ctx, cb.BridgeID)
	if err != nil {
		log.Errorf("Could not get bridge info. err: %v", err)
		return nil, err
	}
	log.WithField("bridge", br).Debugf("Found bridge info. bridge_id: %s", br.ID)

	// start external media
	res, err := h.startExternalMedia(
		ctx,
		id,
		br.AsteriskID,
		br.ID,
		"", // playbackID is not used in confbridge
		externalmedia.ReferenceTypeConfbridge,
		cb.ID,
		externalHost,
		encapsulation,
		transport,
		transportData,
		connectionType,
		format,
		externalmedia.DirectionBoth, // confbridge is always both direction
		externalmedia.DirectionBoth, // confbridge is always both direction
	)
	if err != nil {
		log.Errorf("Could not start the external media. err: %v", err)
		return nil, err
	}

	return res, nil
}

// startExternalMedia starts the external media and create external media database record
func (h *externalMediaHandler) startExternalMedia(
	ctx context.Context,
	id uuid.UUID,
	asteriskID string,
	bridgeID string,
	playbackID string,
	referenceType externalmedia.ReferenceType,
	referenceID uuid.UUID,
	externalHost string,
	encapsulation externalmedia.Encapsulation,
	transport externalmedia.Transport,
	transportData string,
	connectionType string,
	format string,
	directionListen externalmedia.Direction,
	directionSpeak externalmedia.Direction,
) (*externalmedia.ExternalMedia, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "startExternalMedia",
		"reference_type": referenceType,
		"reference_id":   referenceID,
	})

	if id == uuid.Nil {
		log.Debugf("The requested id is empty. Generate a new id.")
		id = h.utilHandler.UUIDCreate()
	}

	if encapsulation == "" {
		log.Debugf("The requested external media has no encapsulation. Use the default encapsulation. default_encapsulation: %s", defaultEncapsulation)
		encapsulation = defaultEncapsulation
	}

	if transport == "" {
		log.Debugf("The requested transport has no transport. Use the default. default_transport: %s", defaultTransport)
		transport = defaultTransport
	}

	if connectionType == "" {
		connectionType = defaultConnectionType
	}

	if format == "" {
		log.Debugf("The requested external media has no format. Use the default format. default_encapsulation: %s", defaultFormat)
		format = defaultFormat
	}

	var chData string
	if encapsulation == externalmedia.EncapsulationAudioSocket {
		// because of the audiosocket required to set the channel data as a some random uuid-string,
		// we can not set the key=value pair string.
		// so we are putting the bridge here to put the channel into the bridge easily.
		// create a external media channel
		chData = id.String()
		log.Debugf("The encapsulation is audiosocket. Use the channel id as the channel data in force. ch_data: %s", chData)
	} else {
		chData = fmt.Sprintf("%s=%s,%s=%s,%s=%s,%s=%s,%s=%s,%s=%s",
			channel.StasisDataTypeContextType, channel.ContextTypeCall,
			channel.StasisDataTypeContext, channel.ContextExternalMedia,
			channel.StasisDataTypeBridgeID, bridgeID,
			channel.StasisDataTypeReferenceType, referenceType,
			channel.StasisDataTypeReferenceID, referenceID,
			channel.StasisDataTypeExternalMediaID, id,
		)
	}

	extChannelID := h.utilHandler.UUIDCreate().String()
	em, err := h.Create(
		ctx,
		id,
		asteriskID,
		extChannelID,
		bridgeID,
		playbackID,
		referenceType,
		referenceID,
		"",
		0,
		externalHost,
		encapsulation,
		transport,
		transportData,
		connectionType,
		format,
		directionListen,
		directionSpeak,
		"",
	)
	if err != nil {
		log.Errorf("Could not create a external media. err: %v", err)
		return nil, err
	}
	log.WithField("external_media", em).Debugf("Created a new external media")

	extCh, err := h.channelHandler.StartExternalMedia(
		ctx,
		asteriskID,
		extChannelID,
		externalHost,
		string(encapsulation),
		string(transport),
		transportData,
		connectionType,
		format,
		defaultDirection,
		chData,
		nil,
	)
	if err != nil {
		log.Errorf("Could not create a external media channel. err: %v", err)
		_ = h.db.ExternalMediaDelete(ctx, id)
		return nil, err
	}

	// cleanup helper for failures after Asterisk channel creation
	cleanupOnError := func() {
		_ = h.channelHandler.HangingUpWithAsteriskID(ctx, asteriskID, extChannelID, ari.ChannelCauseNormalClearing)
		_ = h.db.ExternalMediaDelete(ctx, id)
	}

	// parse local localIP and port
	localIP := ""
	localPort := 0
	if tmp, ok := extCh.Data[ChannelValiableExternalMediaLocalAddress].(string); ok {
		localIP = tmp
	}
	if tmp, ok := extCh.Data[ChannelValiableExternalMediaLocalPort].(string); ok {
		localPort, _ = strconv.Atoi(tmp)
	}

	res, err := h.UpdateLocalAddress(ctx, id, localIP, localPort)
	if err != nil {
		log.Errorf("Could not update the local address. err: %v", err)
		cleanupOnError()
		return nil, err
	}

	// For WebSocket transport, construct the media URI from Asterisk's internal address
	if transport == externalmedia.TransportWebsocket {
		connectionID, ok := extCh.Data[ChannelVariableWebSocketConnectionID].(string)
		if !ok || connectionID == "" {
			cleanupOnError()
			return nil, fmt.Errorf("could not get WebSocket connection ID from channel variables")
		}

		asteriskIP, errCache := h.cache.AsteriskAddressInternalGet(ctx, asteriskID)
		if errCache != nil {
			cleanupOnError()
			return nil, errors.Wrapf(errCache, "could not get asterisk internal address. asterisk_id: %s", asteriskID)
		}

		mediaURI := fmt.Sprintf("ws://%s:%d/media/%s", asteriskIP, h.asteriskWSPort, connectionID)
		res.MediaURI = mediaURI

		// persist the updated MediaURI
		if errDB := h.db.ExternalMediaSet(ctx, res); errDB != nil {
			cleanupOnError()
			return nil, errors.Wrapf(errDB, "could not update external media with media URI")
		}
	}

	return res, nil
}
