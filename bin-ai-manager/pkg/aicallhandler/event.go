package aicallhandler

import (
	"context"
	"fmt"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmdtmf "monorepo/bin-call-manager/models/dtmf"
	fmverification "monorepo/bin-flow-manager/models/verification"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// EventCMConfbridgeJoined handles the call-manager's confbridge_joined event
func (h *aicallHandler) EventCMConfbridgeJoined(ctx context.Context, evt *cmconfbridge.EventConfbridgeJoined) {
	// get aicall
	cc, err := h.GetByReferenceID(ctx, evt.JoinedCallID)
	if err != nil {
		return
	}

	if cc.Status == aicall.StatusTerminated || cc.Status == aicall.StatusTerminating {
		return
	}

	_, err = h.ProcessStart(ctx, cc)
	if err != nil {
		return
	}
}

// EventCMCallHangup handles the call-manager's confbridge_leaved event
func (h *aicallHandler) EventCMConfbridgeLeaved(ctx context.Context, evt *cmconfbridge.EventConfbridgeLeaved) {
	// get aicall
	cc, err := h.GetByReferenceID(ctx, evt.LeavedCallID)
	if err != nil {
		return
	}

	if cc.ConfbridgeID != evt.ID {
		return
	}

	_, err = h.ProcessTerminate(ctx, cc.ID)
	if err != nil {
		return
	}
}

// EventCMCallHangup handles the call-manager's call_hangup event
func (h *aicallHandler) EventCMCallHangup(ctx context.Context, evt *cmcall.Call) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "EventCMCallHangup",
		"call_id": evt.ID,
	})

	// The event's id is unvalidated wire input. A zero id addresses no call,
	// and both lookups below would then match on a nil-uuid column value that
	// is the DEFAULT for unrelated rows -- so reject it here, once, ahead of
	// either path (review round 1 security finding MEDIUM-2).
	if evt.ID == uuid.Nil {
		log.Warn("Ignoring a call hangup event with a nil call id.")
		return
	}

	// Existing path, unchanged: the AIcall whose reference IS this call.
	//
	// A terminate failure stays NON-FATAL -- the listening-AIcall teardown
	// below must still run, and the call is gone either way -- but it is no
	// longer INVISIBLE (review round 2 finding LOW-2). A silently discarded
	// error here leaves an AIcall stuck in progressing with nothing in the log
	// to explain it.
	if cc, err := h.GetByReferenceID(ctx, evt.ID); err == nil {
		if _, errTerminate := h.ProcessTerminate(ctx, cc.ID); errTerminate != nil {
			log.Warnf("Could not terminate the aicall on call hangup. aicall_id: %s, err: %v", cc.ID, errTerminate)
		}
	}

	// New path: every contact_case AIcall LISTENING to this call.
	//
	// A second lookup is genuinely required, not a nicety. For an Insight
	// AIcall, ReferenceID is the CASE id, so GetByReferenceID can never find a
	// listening AIcall from a call id -- which is exactly why listen_call_id
	// exists as an indexed column.
	h.stopListenByCallID(ctx, evt.ID)
}

func (h *aicallHandler) EventCMDTMFReceived(ctx context.Context, evt *cmdtmf.DTMF) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "EventCMDTMFReceived",
		"dtmf_id": evt.ID,
	})

	// get aicall
	cc, err := h.GetByReferenceID(ctx, evt.CallID)
	if err != nil {
		log.Errorf("Could not get aicall by reference id. err: %v", err)
		return
	}

	var messageText string
	switch {
	case evt.Verification == nil:
		messageText = fmt.Sprintf("type: %s\ndigit: %s\nduration: %d\n", defaultDTMFEvent, evt.Digit, evt.Duration)

	case evt.Verification.Status == fmverification.AIStatusNone:
		// a key of an input of the verification that is not complete. The AI never gets such a key.
		return

	default:
		messageText = verificationNotice(evt.Verification)
	}
	log.WithField("message_len", len(messageText)).Debugf("Prepared the dtmf message to send to the aicall.")

	_, err = h.SendReferenceTypeCall(ctx, cc, message.RoleUser, messageText, true, true)
	if err != nil {
		log.Errorf("Could not send dtmf message to aicall. err: %v", err)
		return
	}
	log.Debugf("Sent the dtmf message to the aicall.")
}

func (h *aicallHandler) EventPMPipecatcallInitialized(ctx context.Context, evt *pmpipecatcall.Pipecatcall) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "EventPMPipecatcallInitialized",
		"pipecatcall_id": evt.ID,
	})

	if evt.ReferenceType != pmpipecatcall.ReferenceTypeAICall {
		// nothing to do
		return
	}

	// get aicall
	cc, err := h.Get(ctx, evt.ReferenceID)
	if err != nil {
		log.Errorf("Could not get aicall info. err: %v", err)
		return
	}

	log.Debugf("The aicall's pipecatcall has initiated. aicall_id: %s, pipecatcall_id: %s", cc.ID, evt.ID)

	if cc.ReferenceType != aicall.ReferenceTypeCall {
		return
	}

	log.Debugf("Stopping currently playing media. aicall_id: %s, call_id: %s", cc.ID, cc.ReferenceID)
	if errStop := h.reqHandler.CallV1CallMediaStop(ctx, cc.ReferenceID); errStop != nil {
		log.Errorf("Could not stop the media on the call during pipecatcall initialization. err: %v", errStop)
		return
	}
}

// EventPMPipecatcallTerminated handles the pipecat-manager's pipecatcall_terminated event for a
// voice aicall. The event also follows a normal termination and a caller hangup; the termination
// claim of ProcessTerminate makes those cases no-ops, so only a session that ended on its own (the
// AI runner ended, its websocket closed or the Asterisk websocket closed) terminates the aicall
// here and moves the flow on.
//
// Chat references (conversation, contact_case) are handled by messagehandler and are not touched.
func (h *aicallHandler) EventPMPipecatcallTerminated(ctx context.Context, evt *pmpipecatcall.Pipecatcall) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "EventPMPipecatcallTerminated",
		"pipecatcall_id": evt.ID,
	})

	if evt.ReferenceType != pmpipecatcall.ReferenceTypeAICall {
		return
	}

	cc, err := h.Get(ctx, evt.ReferenceID)
	if err != nil {
		log.Errorf("Could not get the aicall. err: %v", err)
		return
	}

	if cc.ReferenceType != aicall.ReferenceTypeCall {
		return
	}

	// an event of an older pipecatcall of this aicall does not end the current one
	if cc.PipecatcallID != evt.ID {
		log.Debugf("The event is not of the current pipecatcall. aicall_id: %s, current_pipecatcall_id: %s", cc.ID, cc.PipecatcallID)
		return
	}

	if cc.Status == aicall.StatusTerminated || cc.Status == aicall.StatusTerminating {
		return
	}

	log.Infof("The pipecatcall of the voice aicall has terminated. Terminating the aicall. aicall_id: %s", cc.ID)
	if _, errTerminate := h.ProcessTerminate(ctx, cc.ID); errTerminate != nil {
		log.Warnf("Could not terminate the aicall after its pipecatcall terminated. aicall_id: %s, err: %v", cc.ID, errTerminate)
	}
}
