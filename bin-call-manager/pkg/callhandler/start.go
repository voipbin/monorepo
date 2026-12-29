package callhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	amagent "monorepo/bin-agent-manager/models/agent"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmflow "monorepo/bin-flow-manager/models/flow"

	nmnumber "monorepo/bin-number-manager/models/number"
	rmroute "monorepo/bin-route-manager/models/route"

	uuid "github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/common"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/stasismetric"
)

// list of application name
const (
	applicationAMD = "amd"
)

// list of domain types
const (
	domainTypeNone       = "none"
	domainTypeConference = "conference"
	domainTypePSTN       = "pstn"
	domainTypeSIP        = "sip"
	domainTypeRegistrar  = "registrar"
	domainTypeTrunk      = "trunk"
)

// pjsip endpoints
const (
	pjsipEndpointOutgoing       = "call-out"
	pjsipEndpointOutgoingDirect = "call-out-direct-"
)

// default sip service option variables
const (
	DefaultSipServiceOptionConfbridgeID = "037a20b9-d11d-4b63-a135-ae230cafd495" // default conference ID for conference@sip-service
)

// Start starts the call handle service
func (h *callHandler) Start(ctx context.Context, cn *channel.Channel) error {

	// check the stasis's context
	chCtx, ok := cn.StasisData[channel.StasisDataTypeContext]
	if !ok {
		logrus.Errorf("Could not get channel context. stasis_data: %v", cn.StasisData)
		return fmt.Errorf("no context found")
	}

	switch channel.Context(chCtx) {

	case channel.ContextCallService:
		return h.startContextServiceCall(ctx, cn)

	case channel.ContextCallIncoming:
		return h.startContextIncomingCall(ctx, cn)

	case channel.ContextCallOutgoing:
		return h.startContextOutgoingCall(ctx, cn)

	case channel.ContextRecording:
		return h.startContextRecording(ctx, cn)

	case channel.ContextExternalSnoop:
		return h.startContextExternalSoop(ctx, cn)

	case channel.ContextExternalMedia:
		return h.startContextExternalMedia(ctx, cn)

	case channel.ContextJoinCall:
		return h.startContextJoinCall(ctx, cn)

	case channel.ContextApplication:
		return h.startContextApplication(ctx, cn)

	case channel.ContextCallRecovery:
		return h.startContextCallRecovery(ctx, cn)

	default:
		return fmt.Errorf("no route found for stasisstart. channel_id: %s, stasis_data: %v", cn.ID, cn.StasisData)
	}
}

// startContextServiceCall handles contextFromServiceCall context type of StasisStart event.
func (h *callHandler) startContextServiceCall(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startContextServiceCall",
		"channel_id": cn.ID,
	})
	log.Infof("Executing startHandlerContextFromServiceCall. context: %s", cn.StasisData[channel.StasisDataTypeContext])

	fromContext := cn.StasisData[channel.StasisDataTypeContextFrom]
	switch fromContext {
	case serviceContextAMD:
		return h.startServiceFromAMD(ctx, cn.ID, cn.StasisData)
	default:
		return h.startServiceFromDefault(ctx, cn.ID, cn.StasisData)
	}
}

// startContextRecording handles contextFromServiceCall context type of StasisStart event.
func (h *callHandler) startContextRecording(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startHandlerContextRecording",
		"channel_id": cn.ID,
	})
	log.Infof("Executing startHandlerContextRecording. channel_id: %s", cn.ID)

	referenceType := cn.StasisData[channel.StasisDataTypeReferenceType]
	referenceID := cn.StasisData[channel.StasisDataTypeReferenceID]
	recordingID := cn.StasisData[channel.StasisDataTypeRecordingID]
	name := cn.StasisData[channel.StasisDataTypeRecordingName]
	format := cn.StasisData[channel.StasisDataTypeRecordingFormat]
	duration, _ := strconv.Atoi(cn.StasisData[channel.StasisDataTypeRecordingDuration])
	silence, _ := strconv.Atoi(cn.StasisData[channel.StasisDataTypeRecordingEndOfSilence])
	endKey := cn.StasisData[channel.StasisDataTypeRecordingEndOfKey]
	direction := cn.StasisData[channel.StasisDataTypeRecordingDirection]

	// parse recording name
	recordingName := fmt.Sprintf("%s_%s", name, direction)
	if errRecord := h.channelHandler.Record(ctx, cn.ID, recordingName, format, duration, silence, false, endKey, "fail"); errRecord != nil {
		log.Errorf("Could not start the recording. channel_id: %s, recording_name: %s, err: %v", cn.ID, recordingName, errRecord)
		return errors.Wrap(errRecord, "could not start the recording")
	}
	log.Infof("Recording started. id: %s, name: %s, reference_type: %s, reference_id: %s", recordingID, recordingName, referenceType, referenceID)

	return nil
}

// startContextExternalSoop handles contextExternalSnoop context type of StasisStart event.
func (h *callHandler) startContextExternalSoop(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startHandlerContextExternalSnoop",
		"channel_id": cn.ID,
	})
	log.Infof("Executing startHandlerContextExternalSnoop. channel_id: %s", cn.ID)

	callID := cn.StasisData[channel.StasisDataTypeCallID]
	bridgeID := cn.StasisData[channel.StasisDataTypeBridgeID]
	log = log.WithFields(logrus.Fields{
		"call_id":   callID,
		"bridge_id": bridgeID,
	})
	log.Debugf("Parsed info. call_id: %s, bridge_id: %s", callID, bridgeID)

	// put the channel to the bridge
	if errJoin := h.bridgeHandler.ChannelJoin(ctx, bridgeID, cn.ID, "", false, false); errJoin != nil {
		log.Errorf("Could not add the external snoop channel to the bridge. channel_id: %s, err: %v", cn.ID, errJoin)
		return errors.Wrap(errJoin, "could not set a call type for channel")
	}

	return nil
}

// startContextExternalMedia handles contextExternalMedia context type of StasisStart event.
func (h *callHandler) startContextExternalMedia(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startHandlerContextExternalMedia",
		"channel_id": cn.ID,
	})
	log.Infof("Executing startHandlerContextExternalMedia. channel_id: %s", cn.ID)

	externalMediaID := uuid.FromStringOrNil(cn.StasisData[channel.StasisDataTypeExternalMediaID])
	em, err := h.externalMediaHandler.Get(ctx, externalMediaID)
	if err != nil {
		log.Errorf("Could not find external media. external_media_id: %s, err: %v", externalMediaID, err)
		return errors.Wrap(err, "could not find external media")
	}

	bridgeID := em.BridgeID
	log.Debugf("Parsed info. external_media_id: %s, bridge: %s", em.ID, bridgeID)
	log = log.WithField("bridge_id", bridgeID)

	// put the channel to the bridge
	if errJoin := h.bridgeHandler.ChannelJoin(ctx, bridgeID, cn.ID, "", false, false); errJoin != nil {
		log.Errorf("Could not add the external media channel to the bridge. err: %v", errJoin)
		return errors.Wrap(errJoin, "could not add the external media channel to the bridge")
	}

	return nil
}

// startContextJoinCall handles contextJoinCall context type of StasisStart event.
func (h *callHandler) startContextJoinCall(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startContextJoinCall",
		"channel_id": cn.ID,
	})
	log.Infof("Executing startHandlerContextJoin. channel_id: %s", cn.ID)

	confbridgeID := cn.StasisData[channel.StasisDataTypeConfbridgeID]
	callID := cn.StasisData[channel.StasisDataTypeCallID]
	bridgeID := cn.StasisData[channel.StasisDataTypeBridgeID]
	log.Debugf("Parsed info. call_id: %s, bridge_id: %s, confbridge_id: %s", callID, bridgeID, confbridgeID)

	// put the channel to the bridge
	if errJoin := h.bridgeHandler.ChannelJoin(ctx, bridgeID, cn.ID, "", false, false); errJoin != nil {
		log.Errorf("Could not add the external snoop channel to the bridge. err: %v", errJoin)
		return errors.Wrap(errJoin, "could not add the external snoop channel to the channel")
	}

	// the caller of a connect to a linear agent waits until its last phone stopped ringing.
	timeout := defaultDialTimeout
	if h.connectHandler != nil {
		timeout = max(timeout, h.connectHandler.JoinTimeout(ctx, uuid.FromStringOrNil(confbridgeID), uuid.FromStringOrNil(callID)))
	}

	// dial to the destination
	if errDial := h.channelHandler.Dial(ctx, cn.ID, "", timeout); errDial != nil {
		log.Errorf("Could not dial the channel to the destination. channel_id: %s, err: %v", cn.ID, errDial)
		return errors.Wrap(errDial, "could not dial the channel to the destination")
	}

	// log only, after the join path is done so it never delays the dial.
	h.warnExternalMembersInCallBridge(ctx, callID, bridgeID)

	return nil
}

// startContextIncomingCall handles contextIncomingCall context type of StasisStart event.
func (h *callHandler) startContextIncomingCall(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "startContextIncomingCall",
		"asterisk_id": cn.AsteriskID,
		"channel_id":  cn.ID,
	})
	log.Infof("Executing startHandlerContextIncomingCall. data: %v", cn.StasisData)

	// set the call durationtimeout
	stage := stasismetric.Start(stasismetric.StageDelayedHangupSet)
	_, err := h.channelHandler.HangingUpWithDelay(ctx, cn.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration)
	stage.Done()
	if err != nil {
		// could not send the delayed hangup request.
		// but we don't do anything here. just write log.
		log.Errorf("Could not send the channel hangup request for callprogress timeout. err: %v", err)
	}

	// get domain type
	domainType := getDomainTypeIncomingCall(cn.StasisData[channel.StasisDataTypeDomain])
	switch domainType {
	case domainTypeConference:
		return h.startIncomingDomainTypeConference(ctx, cn)

	case domainTypePSTN:
		return h.startIncomingDomainTypePSTN(ctx, cn)

	case domainTypeSIP:
		return h.startIncomingDomainTypeSIP(ctx, cn)

	case domainTypeTrunk:
		return h.startIncomingDomainTypeTrunk(ctx, cn)

	case domainTypeRegistrar:
		return h.startIncomingDomainTypeRegistrar(ctx, cn)

	default:
		// no route found. the incoming call is rejected here, like the other rejected incoming calls (404, destination not found).
		// it is an expected result of an external input (an unknown domain), not an error of the service.
		log.Infof("Rejecting the incoming call. no domain type handler matches. domain_type: %v, domain: %q", domainType, cn.StasisData[channel.StasisDataTypeDomain])
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination)
		return nil
	}
}

// startContextOutgoingCall handles contextOutgoingCall context type of StasisStart event.
func (h *callHandler) startContextOutgoingCall(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "startContextOutgoingCall",
		"asterisk_id": cn.AsteriskID,
		"channel_id":  cn.ID,
	})
	log.Infof("Executing startContextOutgoingCall. channel_id: %s, data: %v", cn.ID, cn.StasisData)

	// get
	callID := uuid.FromStringOrNil(cn.StasisData[channel.StasisDataTypeCallID])
	if callID == uuid.Nil {
		log.Errorf("Could not get call_id info.")
		return fmt.Errorf("could not get correct call_id")
	}
	log = log.WithField("call_id", callID.String())

	// set the call durationtimeout
	stage := stasismetric.Start(stasismetric.StageDelayedHangupSet)
	_, err := h.channelHandler.HangingUpWithDelay(ctx, cn.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration)
	stage.Done()
	if err != nil {
		// could not send the delayed hangup request.
		// but we don't do anything here. just write log.
		log.Errorf("Could not send the channel hangup request for callprogress timeout. err: %v", err)
	}

	// create call bridge
	stage = stasismetric.Start(stasismetric.StageBridgeAdd)
	bridgeID, err := h.addCallBridge(ctx, cn, callID, h.utilHandler.UUIDCreate().String())
	stage.Done()
	if err != nil {
		log.Errorf("Could not add the channel to the join bridge. err: %v", err)
		_, _ = h.HangingUp(ctx, callID, call.HangupReasonNormal)
		return errors.Wrap(err, "could not add the channel to the join bridge")
	}

	stage = stasismetric.Start(stasismetric.StageBridgeIDSet)
	errSet := h.db.CallSetBridgeID(ctx, callID, bridgeID)
	stage.Done()
	if errSet != nil {
		log.Errorf("Could not set call bridge id. err: %v", errSet)
		// the call does not know the bridge, so the hangup cannot destroy it.
		_ = h.bridgeHandler.Destroy(ctx, bridgeID)
		_, _ = h.HangingUp(ctx, callID, call.HangupReasonNormal)
		return errors.Wrap(errSet, "could not set call bridge id")
	}

	// dial
	stage = stasismetric.Start(stasismetric.StageDial)
	errDial := h.channelHandler.Dial(ctx, cn.ID, cn.ID, getDialTimeoutSeconds(cn))
	stage.Done()
	if errDial != nil {
		log.Errorf("Could not dial the channel. err: %v", errDial)
		_, _ = h.HangingUp(ctx, callID, call.HangupReasonNormal)
		return errors.Wrap(errDial, "could not dial the channel")
	}

	return nil
}

// getDialTimeoutSeconds returns the dial timeout of the outgoing channel in seconds.
// An absent or unusable stasis value gives the default: the result is never 0.
func getDialTimeoutSeconds(cn *channel.Channel) int {
	ms, err := strconv.Atoi(cn.StasisData[channel.StasisDataTypeDialTimeout])
	if err != nil {
		return defaultDialTimeout
	}

	return call.DialTimeoutSeconds(ms, defaultDialTimeout)
}

// startContextApplication handles contextApplication context type of StasisStart event.
func (h *callHandler) startContextApplication(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startHandlerContextApplication",
		"channel_id": cn.ID,
	})

	appName := cn.StasisData[channel.StasisDataTypeApplicationName]
	log.Debugf("Parsed application info. application: %s", appName)

	switch appName {
	case applicationAMD:
		return h.applicationHandleAMD(ctx, cn.ID, cn.StasisData)

	default:
		log.Errorf("Could not find correct event handler. app_name: %s", appName)
		return fmt.Errorf("could not find correct event handler. app_name: %s", appName)
	}
}

// startContextCallRecovery handles context call-recovery context type of StasisStart event.
// It only dials the recovery channel. The channel takes the call over after the remote answered
// (recoverySwitch, on the channel's Up state).
func (h *callHandler) startContextCallRecovery(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startContextCallRecovery",
		"channel_id": cn.ID,
		"call_id":    cn.StasisData[channel.StasisDataTypeCallID],
	})
	log.Infof("Executing startContextCallRecovery. channel_id: %s", cn.ID)

	// dial to the destination
	if errDial := h.channelHandler.Dial(ctx, cn.ID, "", defaultDialTimeout); errDial != nil {
		// an undialled channel in the stasis is owned by no call. hang it up here; a redelivery would only re-dial.
		log.Errorf("Could not dial the recovery channel. Hanging up the channel. channel_id: %s, err: %v", cn.ID, errDial)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNormalClearing)
		return nil
	}

	return nil
}

// recoverySwitch moves the call from its old channel to the answered recovery channel (VOIP-1556).
// The DB switch is committed first and is conditional (the call must still be progressing and owned by the
// old channel), so of several deliveries of the Up event only one creates the bridge and runs the action.
// Handled outcomes return nil; only an error with no side effect is returned for redelivery.
func (h *callHandler) recoverySwitch(ctx context.Context, cn *channel.Channel) error {
	callID := uuid.FromStringOrNil(cn.StasisData[channel.StasisDataTypeCallID])
	oldChannelID := cn.StasisData[channel.StasisDataTypeRecoveryChannelID]
	log := logrus.WithFields(logrus.Fields{
		"func":           "recoverySwitch",
		"channel_id":     cn.ID,
		"call_id":        callID,
		"old_channel_id": oldChannelID,
	})

	// commit first, before touching the Asterisk.
	bridgeID := h.utilHandler.UUIDCreate().String()
	switched, errSwitch := h.db.CallSetChannelIDAndBridgeIDIfOwned(ctx, callID, oldChannelID, cn.ID, bridgeID)
	if errSwitch != nil {
		log.Errorf("Could not switch the call to the recovery channel. Checking the call. err: %v", errSwitch)
	}
	if !switched {
		// not switched, or the update failed (it may have applied). decide from the committed state.
		c, err := h.db.CallGetFromDB(ctx, callID)
		if err != nil && !errors.Is(err, dbhandler.ErrNotFound) {
			return errors.Wrapf(err, "could not get the call after a refused switch. call_id: %s", callID)
		}
		if err == nil && c.ChannelID == cn.ID {
			// another delivery of this event, or the failed update itself, already switched the call.
			log.Infof("The call is already owned by the recovery channel. call_id: %s, channel_id: %s", callID, cn.ID)
			return nil
		}

		// the call was hung up, is hanging up, or is owned by another channel. end the recovery leg only.
		log.Infof("Refused the call recovery switch. Hanging up the recovery channel. call_id: %s, channel_id: %s", callID, cn.ID)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNormalClearing)
		return nil
	}
	log.Infof("Switched the call to the recovery channel. call_id: %s, channel_id: %s, bridge_id: %s", callID, cn.ID, bridgeID)

	// the call is owned by the recovery channel now. from here a failure ends the recovery channel,
	// whose destroy records the call's hangup.
	if _, errBridge := h.addCallBridge(ctx, cn, callID, bridgeID); errBridge != nil {
		log.Errorf("Could not add the recovery channel to the call bridge. Hanging up the channel. err: %v", errBridge)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNormalClearing)
		return nil
	}

	// the call duration limit restarts on the recovery channel.
	if _, errDelay := h.channelHandler.HangingUpWithDelay(ctx, cn.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration); errDelay != nil {
		log.Warnf("Could not set the call duration timeout on the recovery channel. err: %v", errDelay)
	}

	c, err := h.db.CallGetFromDB(ctx, callID)
	if err != nil {
		log.Errorf("Could not get the switched call. Hanging up the call. err: %v", err)
		_, _ = h.HangingUp(ctx, callID, call.HangupReasonNormal)
		return nil
	}
	if c.Status != call.StatusProgressing || c.ChannelID != cn.ID {
		log.Infof("The call ended before its action could resume. call_id: %s, status: %s", c.ID, c.Status)
		return nil
	}

	// the current action runs again on the recovery channel.
	if errExecute := h.actionExecute(ctx, c); errExecute != nil {
		log.Errorf("Could not execute the action for the recovered call. Hanging up the call. err: %v", errExecute)
		_, _ = h.HangingUp(ctx, callID, call.HangupReasonNormal)
		return nil
	}

	return nil
}

// addCallBridge creates a call bridge with the given bridge id and put the channel into the join bridge.
func (h *callHandler) addCallBridge(ctx context.Context, cn *channel.Channel, callID uuid.UUID, bridgeID string) (string, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "addCallBridge",
		"call_id":    callID,
		"channel_id": cn.ID,
	})

	// CreateBridge initializes a new bridge for the call.
	//
	// We explicitly set the bridge type to "mixing,video_sfu" to bypass Asterisk's
	// Smart Bridge optimization. By default, Asterisk may downgrade a standard
	// "mixing" bridge to a "simple_bridge" to save CPU resources if there are few
	// participants or no active RTP streams.
	//
	// A "simple_bridge" lacks an internal timing source (clocking) and relies entirely
	// on incoming RTP packets to drive the media pipeline. If a base channel is alone
	// in the bridge or the caller goes silent, the media loop halts. Consequently,
	// any audio injected via ARI 'snoop' (e.g., for whisper functionality) will be
	// delayed, jittery, or completely dropped.
	//
	// Appending "video_sfu" forces Asterisk to allocate the "bridge_softmix" engine
	// immediately. The softmix engine utilizes its own internal timer (e.g.,
	// res_timing_timerfd) to continuously pump empty audio frames every 20ms.
	// This guarantees a stable, uninterrupted media clock, allowing seamless whisper
	// and snoop audio injections regardless of the base channel's actual media state.
	bridgeName := fmt.Sprintf("reference_type=%s,reference_id=%s", bridge.ReferenceTypeCall, callID)
	tmp, err := h.bridgeHandler.Start(ctx, cn.AsteriskID, bridgeID, bridgeName, []bridge.Type{bridge.TypeMixing, bridge.TypeVideoSFU})
	if err != nil {
		log.Errorf("Could not create a bridge for call bridge. bridge_id: %s, error: %v", bridgeID, err)
		return "", err
	}
	log.WithField("bridge", tmp).Debugf("Created a call bridge. bridge_id: %s", tmp.ID)

	// add the channel to the bridge
	if errJoin := h.bridgeHandler.ChannelJoin(ctx, bridgeID, cn.ID, "", false, false); errJoin != nil {
		log.Errorf("Could not add the channel to the join bridge. error: %v", errJoin)
		_ = h.bridgeHandler.Destroy(ctx, bridgeID)
		return "", errJoin
	}

	return bridgeID, nil
}

// getDomainTypeIncomingCall returns the service type for incoming call context
func getDomainTypeIncomingCall(domain string) string {
	// all of the incoming calls are hitting the same context.
	// so we have to distinguish them using the requested domain name.
	switch domain {
	case common.DomainConference:
		return domainTypeConference

	case common.DomainPSTN:
		return domainTypePSTN

	case common.DomainSIP:
		return domainTypeSIP
	}

	if strings.HasSuffix(domain, common.DomainRegistrarSuffix) {
		return domainTypeRegistrar
	}

	if strings.HasSuffix(domain, common.DomainTrunkSuffix) {
		return domainTypeTrunk
	}

	return domainTypeNone
}

// startIncomingDomainTypeConference handles conference domain type incoming call.
func (h *callHandler) startIncomingDomainTypeConference(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startIncomingDomainTypeConference",
		"channel_id": cn.ID,
	})

	source := h.channelHandler.AddressGetSource(cn, commonaddress.TypeSIP)
	destination := h.channelHandler.AddressGetDestination(cn, commonaddress.TypeConference)
	log = log.WithFields(logrus.Fields{
		"source":      source,
		"destination": destination,
	})
	log.Debugf("Starting startIncomingDomainTypeConference. source_target: %s, destination_target: %s", source.Target, destination.Target)

	conferenceID := uuid.FromStringOrNil(destination.Target)
	log = log.WithFields(logrus.Fields{
		"conference_id": conferenceID,
	})

	// get conference info
	cf, err := h.reqHandler.ConferenceV1ConferenceGet(ctx, conferenceID)
	if err != nil {
		if isNotFoundErr(err) {
			// the destination conference does not exist. an expected rejection of an external input.
			log.Infof("The conference does not exist. Rejecting the incoming call. err: %v", err)
		} else {
			log.Errorf("Could not get conference info. err: %v", err)
		}
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination) // return 404. destination not found
		return nil
	}

	// create temp flow for conference join.
	// the answer action is required to transition the call status from ringing to progressing
	// before joining the conference. without it, the conference-manager health check
	// will terminate the conferencecall because it expects the call to be in progressing status.
	actions := []fmaction.Action{
		{
			Type: fmaction.TypeAnswer,
		},
		{
			Type: fmaction.TypeConferenceJoin,
			Option: fmaction.ConvertOption(fmaction.OptionConferenceJoin{
				ConferenceID: cf.ID,
			}),
		},
	}

	// create flow
	tmpFlow, err := h.reqHandler.FlowV1FlowCreate(
		ctx,
		cf.CustomerID,
		fmflow.TypeFlow,
		"conference incoming handle",
		"auto-generated temp flow for conference joining incoming call",
		actions,
		uuid.Nil,
		false,
	)
	if err != nil {
		log.Errorf("Could not create a temp flow. err: %v", err)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination) // return 404. destination not found
		return nil
	}

	// start the call type flow
	h.startCallTypeFlow(ctx, cn, cf.CustomerID, tmpFlow.ID, source, destination, nil)

	return nil
}

// startIncomingDomainTypePSTN handles flow calltype start.
func (h *callHandler) startIncomingDomainTypePSTN(ctx context.Context, cn *channel.Channel) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startIncomingDomainTypePSTN",
		"channel_id": cn.ID,
	})

	source := h.channelHandler.AddressGetSource(cn, commonaddress.TypeTel)
	destination := h.channelHandler.AddressGetDestination(cn, commonaddress.TypeTel)
	log = log.WithFields(logrus.Fields{
		"source":      source,
		"destination": destination,
	})
	log.Debugf("Starting the flow incoming call handler. source_target: %s, destinaiton_target: %s", source.Target, destination.Target)

	// get number info
	filters := map[nmnumber.Field]any{
		nmnumber.FieldNumber:  destination.Target,
		nmnumber.FieldDeleted: false,
	}
	stage := stasismetric.Start(stasismetric.StageNumberLookup)
	numbs, err := h.reqHandler.NumberV1NumberList(ctx, "", 1, filters)
	stage.Done()
	if err != nil {
		log.Errorf("Could not get numbers info. err: %v", err)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination) // return 404. destination not found
		return nil
	}

	if len(numbs) == 0 {
		log.Infof("No number info found. Rejecting the incoming call. len: %d", len(numbs))
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination) // return 404. destination not found
		return nil
	}

	numb := numbs[0]
	log.WithField("number", numb).Infof("Found number info. number_id: %s", numb.ID)

	// start the call type flow
	h.startCallTypeFlow(ctx, cn, numb.CustomerID, numb.CallFlowID, source, destination, &numb)
	return nil
}

// startCallTypeFlow handles flow calltype start.
func (h *callHandler) startCallTypeFlow(ctx context.Context, cn *channel.Channel, customerID uuid.UUID, flowID uuid.UUID, source *commonaddress.Address, destination *commonaddress.Address, num *nmnumber.Number) {
	h.startCallTypeFlowWithOwner(ctx, cn, customerID, flowID, source, destination, num, nil, nil, map[call.DataType]string{})
}

// startCallTypeFlowWithOwner does startCallTypeFlow with a given owner. When the owner is nil, the owner is resolved from
// the source address. The given owner is used for a call whose owner is known without the source address, like the
// join call of a push ring ticket. The given extra metadata is merged into the metadata the call is created with.
func (h *callHandler) startCallTypeFlowWithOwner(ctx context.Context, cn *channel.Channel, customerID uuid.UUID, flowID uuid.UUID, source *commonaddress.Address, destination *commonaddress.Address, num *nmnumber.Number, owner *callOwner, extraMetadata map[string]any, data map[call.DataType]string) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "startCallTypeFlowWithOwner",
		"channel":     cn,
		"customer_id": customerID,
		"flow_id":     flowID,
		"source":      source,
		"destination": destination,
	})

	// create call id
	id := h.utilHandler.UUIDCreate()

	// validate customer status
	stage := stasismetric.Start(stasismetric.StageCustomerValidate)
	cs, validStatus := h.ValidateCustomerStatusIncoming(ctx, customerID)
	stage.Done()
	if !validStatus {
		log.Errorf("Customer account is not active. Rejecting incoming call. customer_id: %s", customerID)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseCallRejected) // return 403. policy rejection
		return
	}
	log.WithField("customer_id", customerID).Debugf("Retrieved customer info. customer_id: %s", customerID)

	// validate balance
	stage = stasismetric.Start(stasismetric.StageBalanceValidate)
	validBalance := h.ValidateCustomerBalance(ctx, id, customerID, call.DirectionIncoming, *source, *destination)
	stage.Done()
	if !validBalance {
		log.Errorf("Could not pass the balance validation. customer_id: %s", customerID)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNetworkOutOfOrder) // return 500. server error
		return
	}

	// create call bridge
	stage = stasismetric.Start(stasismetric.StageBridgeAdd)
	callBridgeID, err := h.addCallBridge(ctx, cn, id, h.utilHandler.UUIDCreate().String())
	stage.Done()
	if err != nil {
		log.Errorf("Could not add the channel to the join bridge. err: %v", err)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNetworkOutOfOrder) // return 500. server error
		return
	}

	var ownerType commonidentity.OwnerType
	var ownerID uuid.UUID
	if owner != nil {
		ownerType, ownerID = owner.ownerType, owner.ownerID
	} else {
		var errOwner error
		stage = stasismetric.Start(stasismetric.StageOwnerResolve)
		ownerType, ownerID, errOwner = h.getAddressOwner(ctx, customerID, source)
		stage.Done()
		if errOwner != nil {
			log.Errorf("Could not get the address owner. err: %v", errOwner)
		}
	}

	// create activeflow
	stage = stasismetric.Start(stasismetric.StageActiveflowCreate)
	af, err := h.reqHandler.FlowV1ActiveflowCreate(ctx, uuid.Nil, customerID, flowID, fmactiveflow.ReferenceTypeCall, id, uuid.Nil, nil, "", fmactiveflow.WebhookMethodNone)
	stage.Done()
	if err != nil {
		log.Errorf("Could not create an activeflow. err: %v", err)
		// no call exists yet, so the hangup of the channel cannot destroy the call bridge.
		_ = h.bridgeHandler.Destroy(ctx, callBridgeID)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNetworkOutOfOrder) // return 500. server error
		return
	}
	log.WithField("activeflow", af).Debugf("Created an active flow. activeflow_id: %s", af.ID)

	// embed rtp_debug in call metadata at creation time (no post-creation customer fetch needed).
	// inclusive OR: either customer or number can enable RTP debug.
	var callMetadata map[string]any
	rtpDebugEnabled := cs != nil && cs.Metadata.RTPDebug
	if num != nil {
		rtpDebugEnabled = rtpDebugEnabled || num.Metadata.RTPDebug
	}
	if rtpDebugEnabled {
		callMetadata = map[string]any{
			call.MetadataKeyRTPDebug: true,
		}
	}
	if len(extraMetadata) > 0 {
		if callMetadata == nil {
			callMetadata = make(map[string]any, len(extraMetadata))
		}
		for k, v := range extraMetadata {
			callMetadata[k] = v
		}
	}

	// remember a request to hide the caller ID, for the outgoing calls this call causes.
	if isSIPPrivacyHidingCallerID(cn.StasisData[channel.StasisDataTypeSIPPrivacy]) {
		if data == nil {
			data = map[call.DataType]string{}
		}
		data[call.DataTypeCallerIDPrivacyRequested] = "true"
	}

	status := call.GetStatusByChannelState(cn.State)
	stage = stasismetric.Start(stasismetric.StageCallCreate)
	c, err := h.Create(
		ctx,

		id,
		customerID,
		ownerType,
		ownerID,

		cn.ID,
		callBridgeID,

		flowID,
		af.ID,
		uuid.Nil,
		call.TypeFlow,

		uuid.Nil,

		source,
		destination,

		status,

		data,
		af.CurrentAction,
		call.DirectionIncoming,

		uuid.Nil,
		[]rmroute.Route{},

		callMetadata,
	)
	stage.Done()
	if err != nil {
		log.Errorf("Could not create a call info. call_id: %s, err: %v", id, err)
		// no call exists, so the hangup of the channel cannot destroy the call bridge.
		_ = h.bridgeHandler.Destroy(ctx, callBridgeID)
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, ari.ChannelCauseNetworkOutOfOrder) // return 500. server error
		return
	}
	log.WithField("call", c).Debugf("Created a call. call: %s", c.ID)

	// rtp_debug is set in call metadata at creation time (above).
	// Read directly from call metadata — no customer fetch needed.
	if rtpDebug, _ := c.Metadata[call.MetadataKeyRTPDebug].(bool); rtpDebug {
		log.Debugf("RTP debug enabled from call metadata. call_id: %s", c.ID)
		h.rtpDebugStartRecording(ctx, c, cn)
	}

	// set variables
	stage = stasismetric.Start(stasismetric.StageVariablesSet)
	errVariables := h.setVariablesCall(ctx, c)
	stage.Done()
	if errVariables != nil {
		log.Errorf("Could not set variables. err: %v", errVariables)
		// we are hanging up the call here. Because we've created a call above.
		// hangup the call with ari.ChannelCauseNetworkOutOfOrder.
		// this will response the 500.
		_, _ = h.hangingUpWithCause(ctx, c.ID, ari.ChannelCauseNetworkOutOfOrder) // return 500. server error
		return
	}

	// execute the action
	stage = stasismetric.Start(stasismetric.StageActionNext)
	errNext := h.ActionNext(ctx, c)
	stage.Done()
	if errNext != nil {
		// failed execute the action. hanging up the call with the given cause code
		_, _ = h.hangingUpWithCause(ctx, c.ID, ari.ChannelCauseNetworkOutOfOrder) // return 500. server error
		return
	}

}

// callOwner is the owner of a call that is known by the caller of startCallTypeFlowWithOwner.
type callOwner struct {
	ownerType commonidentity.OwnerType
	ownerID   uuid.UUID
}

// getAddressOwner returns the given address's owner
func (h *callHandler) getAddressOwner(ctx context.Context, customerID uuid.UUID, addr *commonaddress.Address) (commonidentity.OwnerType, uuid.UUID, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "getAddressOwner",
		"customer_id": customerID,
		"address":     addr,
	})

	var tmp *amagent.Agent
	var err error

	if addr.Type == commonaddress.TypeAgent {
		id := uuid.FromStringOrNil(addr.Target)
		tmp, err = h.reqHandler.AgentV1AgentGet(ctx, id)
		if err != nil {
			log.Errorf("Could not get owner info. err: %v", err)
			return commonidentity.OwnerTypeNone, uuid.Nil, err
		}
	} else {
		// normalize the lookup key so it matches the canonical stored target
		// (loss-proof + idempotent; original kept on non-normalizable)
		normalized := *addr
		normalized.Target, _ = commonaddress.NormalizeTarget(normalized.Type, normalized.Target)
		tmp, err = h.reqHandler.AgentV1AgentGetByCustomerIDAndAddress(ctx, 1000, customerID, normalized)
		if err != nil {
			if isNotFoundErr(err) {
				// the address is not an agent's address (e.g. a PSTN number). it is the normal result for most calls.
				log.Debugf("The address has no agent owner. err: %v", err)
			} else {
				log.Errorf("Could not get agent info. err: %v", err)
			}
			return commonidentity.OwnerTypeNone, uuid.Nil, nil
		}
	}

	if tmp == nil {
		return commonidentity.OwnerTypeNone, uuid.Nil, nil
	}

	return commonidentity.OwnerTypeAgent, tmp.ID, nil
}

// warnExternalMembersInCallBridge logs a warning when a join channel entered a call bridge that still holds
// external media channels. Best effort and log only: lookup errors are ignored.
func (h *callHandler) warnExternalMembersInCallBridge(ctx context.Context, callID string, bridgeID string) {
	br, err := h.bridgeHandler.Get(ctx, bridgeID)
	if err != nil {
		logrus.Debugf("Could not get the bridge for the external member check. bridge_id: %s, err: %v", bridgeID, err)
		return
	}
	if br == nil || br.ReferenceType != bridge.ReferenceTypeCall {
		return
	}

	externals := []string{}
	for _, channelID := range br.ChannelIDs {
		member, errGet := h.channelHandler.Get(ctx, channelID)
		if errGet == nil && member.Type == channel.TypeExternal {
			externals = append(externals, member.ID)
		}
	}
	if len(externals) > 0 {
		logrus.WithFields(logrus.Fields{
			"func":      "warnExternalMembersInCallBridge",
			"call_id":   callID,
			"bridge_id": bridgeID,
		}).Warnf("A join channel entered the call bridge that holds external media channels. external_channels: %v", externals)
	}
}
