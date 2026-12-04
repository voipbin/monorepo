package externalmediahandler

import (
	"context"
	"fmt"
	"strconv"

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

// joinChannelListSize is the page size of the join channel lookup. It is above one so that
// several matches are detected instead of silently picking the first.
const joinChannelListSize = 2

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
// It reads only the given call and its own join channel. The snoop channel (whisper only) and its
// private mixing bridge are created for this external media and are the only objects touched.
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

	// the snoop of the call_join path is always spy none and whisper out, so any other direction
	// would make the stored record differ from the real media. Reject it before anything is created.
	if directionListen != externalmedia.DirectionNone || directionSpeak != externalmedia.DirectionOut {
		return nil, fmt.Errorf("the call_join type supports only listen none and speak out. call_id: %s, direction_listen: %q, direction_speak: %q", callID, directionListen, directionSpeak)
	}

	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err != nil {
		log.Errorf("Could not get a call info. err: %v", err)
		return nil, errors.Wrapf(err, "could not get call info for call_id: %s", callID)
	}

	if c.Status != call.StatusProgressing {
		return nil, fmt.Errorf("the call is not progressing. call_id: %s, status: %s", c.ID, c.Status)
	}
	if c.BridgeID == "" {
		return nil, fmt.Errorf("the call has no bridge. call_id: %s", c.ID)
	}
	if c.ConfbridgeID == uuid.Nil {
		return nil, fmt.Errorf("the call is not in a confbridge. call_id: %s", c.ID)
	}

	// find the join channel of the call. Asking for more than one result detects an ambiguous state.
	filters := map[channel.Field]any{
		channel.FieldType:     channel.TypeJoin,
		channel.FieldBridgeID: c.BridgeID,
		channel.FieldDeleted:  false,
	}
	joins, err := h.channelHandler.List(ctx, joinChannelListSize, "", filters)
	if err != nil {
		log.Errorf("Could not list the join channels. err: %v", err)
		return nil, errors.Wrapf(err, "could not list the join channels. call_id: %s", c.ID)
	}
	if len(joins) == 0 {
		return nil, fmt.Errorf("the call has no join channel. call_id: %s", c.ID)
	}
	if len(joins) > 1 {
		return nil, fmt.Errorf("the call has more than one join channel. call_id: %s, count: %d", c.ID, len(joins))
	}
	joinCh := joins[0]

	// create a private bridge for the snoop channel and the external media
	bridgeID := h.utilHandler.UUIDCreate().String()
	bridgeName := fmt.Sprintf("reference_type=%s,reference_id=%s", bridge.ReferenceTypeCallSnoop, c.ID)
	br, err := h.bridgeHandler.Start(ctx, joinCh.AsteriskID, bridgeID, bridgeName, []bridge.Type{bridge.TypeMixing, bridge.TypeProxyMedia})
	if err != nil {
		log.Errorf("Could not create a bridge for external media. error: %v", err)
		return nil, err
	}

	appArgs := fmt.Sprintf("%s=%s,%s=%s,%s=%s,%s=%s",
		channel.StasisDataTypeContextType, channel.ContextTypeCall,
		channel.StasisDataTypeContext, channel.ContextExternalSnoop,
		channel.StasisDataTypeCallID, c.ID,
		channel.StasisDataTypeBridgeID, br.ID,
	)

	// whisper only snoop: the injected audio goes into the join channel, nothing is spied
	snoopID := h.utilHandler.UUIDCreate().String()
	tmp, err := h.channelHandler.StartSnoop(ctx, joinCh.ID, snoopID, appArgs, channel.SnoopDirectionNone, channel.SnoopDirectionOut)
	if err != nil {
		log.Errorf("Could not create a snoop channel for the external media. error: %v", err)
		_ = h.bridgeHandler.Destroy(ctx, br.ID)
		return nil, err
	}
	log.WithField("snoop_channel", tmp).Debugf("Created a new snoop channel. channel_id: %s", tmp.ID)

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

	return res, nil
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
