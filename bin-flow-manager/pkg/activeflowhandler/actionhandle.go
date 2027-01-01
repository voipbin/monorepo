package activeflowhandler

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"

	amaicall "monorepo/bin-ai-manager/models/aicall"

	cfconferencecall "monorepo/bin-conference-manager/models/conferencecall"

	conversationmedia "monorepo/bin-conversation-manager/models/media"
	conversationmessage "monorepo/bin-conversation-manager/models/message"

	kmkase "monorepo/bin-contact-manager/models/kase"

	mmmessage "monorepo/bin-message-manager/models/message"

	qmqueuecall "monorepo/bin-queue-manager/models/queuecall"

	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	wmwebhook "monorepo/bin-webhook-manager/models/webhook"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/flow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// actionHandleGotoLoop handles goto action's loop condition.
// it updates the loop_count.
func (h *activeflowHandler) actionHandleGotoLoop(ctx context.Context, af *activeflow.Activeflow, act *action.Action, opt *action.OptionGoto) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleGotoLoop",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	// find action
	_, orgAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, act.ID, false)
	if err != nil {
		return errors.Wrapf(err, "could not get the original action.")
	}

	// find goto action
	targetStackID, targetAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, opt.TargetID, false)
	if err != nil {
		return errors.Wrapf(err, "could not find the goto target action.")
	}

	opt.LoopCount--
	raw, err := json.Marshal(opt)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the goto option.")
	}

	if errUnmarshal := json.Unmarshal(raw, &orgAction.Option); errUnmarshal != nil {
		return errors.Wrapf(errUnmarshal, "could not unmarshal the option.")
	}
	// the unmarshal merges into the existing map and loop_count is omitempty,
	// so a count of 0 would leave the previous value. set it explicitly.
	orgAction.Option["loop_count"] = opt.LoopCount
	af.ForwardStackID = targetStackID
	af.ForwardActionID = targetAction.ID
	if err := h.updateStackProgress(ctx, af); err != nil {
		return errors.Wrapf(err, "could not update the active flow after appending the patched actions.")
	}

	return nil
}

// actionHandleFetch handles action patch with active flow.
// it downloads the actions from the given action(patch) and append it to the active flow.
func (h *activeflowHandler) actionHandleFetch(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleFetch",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	// patch the actions from the remote
	fetchedActions, err := h.actionHandler.ActionFetchGet(ctx, act, af.ID, af.ReferenceID)
	if err != nil {
		return errors.Wrapf(err, "could not fetch the actions from the remote.")
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, uuid.Nil, fetchedActions); errPush != nil {
		return errors.Wrapf(errPush, "could not push the actions to the stack.")
	}

	return nil
}

// actionHandleFetchFlow handles action patch_flow with active flow.
// it downloads the actions from the given action(patch) and append it to the active flow.
func (h *activeflowHandler) actionHandleFetchFlow(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleFetchFlow",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmp, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option.")
	}

	var option action.OptionFetchFlow
	if err := json.Unmarshal(tmp, &option); err != nil {
		return errors.Wrapf(err, "could not unmarshal the option.")
	}

	// patch the actions from the flow
	fetchedActions, err := h.actionGetsFromFlow(ctx, option.FlowID, af.CustomerID)
	if err != nil {
		return errors.Wrapf(err, "could not get actions from the flow. flow_id: %s", option.FlowID)
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, uuid.Nil, fetchedActions); errPush != nil {
		return errors.Wrapf(errPush, "could not push the actions to the stack")
	}

	return nil
}

// actionHandleConditionCallDigits handles action condition_call_digits with active flow.
// it checks the received digits and sets the forward action id.
func (h *activeflowHandler) actionHandleConditionCallDigits(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConditionCallDigits",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmp, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option.")
	}

	var opt action.OptionConditionCallDigits
	if err := json.Unmarshal(tmp, &opt); err != nil {
		return errors.Wrapf(err, "could not unmarshal the option.")
	}
	log.WithField("option", opt).Debugf("Detail option.")

	// gets the received digits
	digits, err := h.reqHandler.CallV1CallGetDigits(ctx, af.ReferenceID)
	if err != nil {
		return errors.Wrapf(err, "could not get digits.")
	}
	log.Debugf("Received digits. digits: %s", digits)

	// check the conditions
	if opt.Length != 0 && len(digits) >= opt.Length {
		log.Debugf("Condition matched length. len: %d", opt.Length)
		return nil
	} else if opt.Key != "" && strings.Contains(digits, opt.Key) {
		log.Debugf("Condition matched key. key: %s", opt.Key)
		return nil
	}

	targetStackID, targetAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, opt.FalseTargetID, false)
	if err != nil {
		return errors.Wrapf(err, "could not find false target action.")
	}

	// failed
	log.Debugf("Could not match the condition. Move to the false target. false_target_id: %s", opt.FalseTargetID)
	af.ForwardStackID = targetStackID
	af.ForwardActionID = targetAction.ID
	if err := h.updateStackProgress(ctx, af); err != nil {
		return errors.Wrapf(err, "could not update the active flow after appending the patched actions.")
	}

	return nil
}

// actionHandleConditionCallStatus handles action condition_call_status with active flow.
// it checks the call's status and sets the forward action id.
func (h *activeflowHandler) actionHandleConditionCallStatus(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConditionCallStatus",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmp, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option.")
	}

	var opt action.OptionConditionCallStatus
	if err := json.Unmarshal(tmp, &opt); err != nil {
		return errors.Wrapf(err, "could not unmarshal the option.")
	}
	log.WithField("option", opt).Debugf("Detail option.")

	// gets the call
	c, err := h.reqHandler.CallV1CallGet(ctx, af.ReferenceID)
	if err != nil {
		return errors.Wrapf(err, "could not get call.")
	}
	log.WithField("call", c).Debugf("Received call info. call_id: %s", c.ID)

	// match the condition
	if string(opt.Status) == string(c.Status) {
		log.Debugf("Condtion matched status. status: %s", opt.Status)
		return nil
	}

	targetStackID, targetAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, opt.FalseTargetID, false)
	if err != nil {
		return errors.Wrapf(err, "could not find false target action.")
	}
	log.Debugf("Could not match the condition. Forward to the false target. target_stack_id:%s, target_action_id: %s", targetStackID, targetAction.ID)

	// failed
	af.ForwardStackID = targetStackID
	af.ForwardActionID = targetAction.ID
	if err := h.updateStackProgress(ctx, af); err != nil {
		return errors.Wrapf(err, "could not update the activeflow after appended the patched actions.")
	}

	return nil
}

// actionHandleConditionDatetime handles action condition_datetime with activeflow.
// it checks the current datetime and sets the forward action id.
func (h *activeflowHandler) actionHandleConditionDatetime(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConditionDatetime",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmp, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option.")
	}

	var opt action.OptionConditionDatetime
	if err := json.Unmarshal(tmp, &opt); err != nil {
		return errors.Wrapf(err, "could not unmarshal the option.")
	}
	log.WithField("option", opt).Debugf("Detail option.")

	// get current time
	current := time.Now().UTC()
	log.Debugf("Current time. datetime: %s", current.String())

	match := true

	// check the weekdays
	// if the option has weekdays, we need to check this first.
	if len(opt.Weekdays) != 0 {
		match = false
		weekday := int(current.Weekday())
		for _, day := range opt.Weekdays {
			if day == weekday {
				match = true
				break
			}
		}

		if !match {
			log.Debugf("The weekday does not match. weekdays: %v, current: %d", opt.Weekdays, weekday)
		}
	}

	// check month
	if match {
		if opt.Month > 0 {
			res := compareCondition(opt.Condition, opt.Month, int(current.Month()))
			if !res {
				match = false
			}
		}

		if !match {
			log.Debugf("The month does not match. condition: %s, month: %d, current: %d", opt.Condition, opt.Month, current.Month())
		}
	}

	// check day
	if match {
		if opt.Day > 0 {
			res := compareCondition(opt.Condition, opt.Day, current.Day())
			if !res {
				match = false
			}
		}

		if !match {
			log.Debugf("The day does not match. condition: %s, day: %d, current: %d", opt.Condition, opt.Day, current.Day())
		}
	}

	// check hour
	if match {
		if opt.Hour >= 0 {
			res := compareCondition(opt.Condition, opt.Hour, current.Hour())
			if !res {
				match = false
			}
		}

		if !match {
			log.Debugf("The hour does not match. condition: %s, hour: %d, current: %d", opt.Condition, opt.Hour, current.Hour())
		}
	}

	// check minute
	if match {
		if opt.Minute >= 0 {
			res := compareCondition(opt.Condition, opt.Minute, current.Minute())
			if !res {
				match = false
			}
		}

		if !match {
			log.Debugf("The minute does not match. condition: %s, minute: %d, current: %d", opt.Condition, opt.Minute, current.Minute())
		}
	}

	// it matched all conditions.
	// nothing to do here.
	if match {
		return nil
	}

	// could not pass the match conditions.
	// gets the false target action
	targetStackID, targetAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, opt.FalseTargetID, false)
	if err != nil {
		return errors.Wrapf(err, "could not find false target action.")
	}

	// sets the false target action
	log.Debugf("Could not match the condition. Move to the false target. false_target_id: %s", opt.FalseTargetID)
	af.ForwardStackID = targetStackID
	af.ForwardActionID = targetAction.ID
	if err := h.updateStackProgress(ctx, af); err != nil {
		return errors.Wrapf(err, "could not update the active flow after appending the patched actions.")
	}

	return nil
}

// actionHandleConditionVariable handles action condition_variable with activeflow.
// it checks the given variable and sets the forward action id.
func (h *activeflowHandler) actionHandleConditionVariable(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConditionVariable",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmp, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionConditionVariable
	if err := json.Unmarshal(tmp, &opt); err != nil {
		log.Errorf("Could not unmarshal the option. err: %v", err)
		return err
	}
	log.WithField("option", opt).Debugf("Detail option.")

	match := false
	switch opt.ValueType {
	case action.OptionConditionVariableTypeString:
		match = compareCondition(opt.Condition, opt.Variable, opt.ValueString)

	case action.OptionConditionVariableTypeNumber:
		tmp, err := strconv.ParseFloat(opt.Variable, 32)
		if err != nil {
			log.Errorf("Could not parse the variable. err: %v", err)
			break
		}
		match = compareCondition(opt.Condition, float32(tmp), opt.ValueNumber)

	case action.OptionConditionVariableTypeLength:
		match = compareCondition(opt.Condition, len(opt.Variable), opt.ValueLength)
	}

	if match {
		return nil
	}

	// could not pass the match conditions.
	// gets the false target action
	targetStackID, targetAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, opt.FalseTargetID, false)
	if err != nil {
		log.Errorf("Could not find false target action. err: %v", err)
		return err
	}

	// sets the false target action
	log.Debugf("Could not match the condition. Move to the false target. false_target_id: %s", opt.FalseTargetID)
	af.ForwardStackID = targetStackID
	af.ForwardActionID = targetAction.ID
	if err := h.updateStackProgress(ctx, af); err != nil {
		return errors.Wrapf(err, "could not update the active flow after appending the patched actions")
	}

	return nil
}

// actionHandleConferenceJoin handles action conference_join with active flow.
// it gets the given conference's flow and replace it.
func (h *activeflowHandler) actionHandleConferenceJoin(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConferenceJoin",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	log.Debugf("Action detail. action: %v", act)

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionConferenceJoin
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the conference_join option. err: %v", err)
		return err
	}
	log = log.WithField("conference_id", opt.ConferenceID)

	if af.ReferenceType != activeflow.ReferenceTypeCall {
		log.Errorf("Wrong type of reference. Only reference type call is supported. reference_type: %s", af.ReferenceType)
		return fmt.Errorf("wrong reference type. reference_type: %s", af.ReferenceType)
	}

	if errVerify := h.verifyConference(ctx, af, opt.ConferenceID); errVerify != nil {
		return errVerify
	}

	sv, err := h.reqHandler.ConferenceV1ServiceTypeConferencecallStart(ctx, af.ID, opt.ConferenceID, cfconferencecall.ReferenceTypeCall, af.ReferenceID)
	if err != nil {
		log.Errorf("Could not start the service. err: %v", err)
		return errors.Wrap(err, "Could not start the service.")
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, sv.ID, sv.PushActions); errPush != nil {
		log.Errorf("Could not push the actions to the stack. err: %v", errPush)
		return errPush
	}

	return nil
}

// actionHandleConnect handles action connect with active flow.
func (h *activeflowHandler) actionHandleConnect(ctx context.Context, af *activeflow.Activeflow) (resErr error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConnect",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionConnect
	if errMarshal := json.Unmarshal(tmpOption, &opt); errMarshal != nil {
		log.Errorf("Could not unmarshal the connect option. err: %v", errMarshal)
		return fmt.Errorf("could not unmarshal the connect option. err: %w", errMarshal)
	}

	// create a confbridge for connect
	cb, err := h.reqHandler.CallV1ConfbridgeCreate(ctx, af.CustomerID, af.ID, cmconfbridge.ReferenceTypeCall, af.ReferenceID, cmconfbridge.TypeConnect)
	if err != nil {
		log.Errorf("Could not create a confbridge for connect. err: %v", err)
		return errors.Wrap(err, "could not create a confbridge for connect")
	}
	log = log.WithFields(logrus.Fields{
		"confbridge_id": cb.ID,
	})
	log.WithField("confbridge", cb).Debug("Created confbridge for connect.")

	// the real-time interpretation is optional and never delays or fails the connect
	if created := h.connectInterpretStart(ctx, af, cb.ID, &opt); created != nil {
		// a connect that fails from here on takes the interpretation with it
		defer func() {
			if resErr != nil {
				h.connectInterpretAbort(ctx, cb.ID, created)
			}
		}()
	}

	tmpActions := []action.Action{
		{
			Type: action.TypeConfbridgeJoin,
			Option: action.ConvertOption(action.OptionConfbridgeJoin{
				ConfbridgeID: cb.ID,
			}),
		},
		{
			Type: action.TypeHangup,
		},
	}

	// create a flow for connect call
	f, err := h.reqHandler.FlowV1FlowCreate(ctx, af.CustomerID, flow.TypeFlow, "tmp", "tmp flow for action connect", tmpActions, uuid.Nil, false)
	if err != nil {
		log.Errorf("Could not create a temporary flow for connect. err: %v", err)
		return fmt.Errorf("could not create a call flow. err: %v", err) //nolint:errorlint // keep the error opaque: wrapping would let a typed upstream error change the RPC response from the legacy 400
	}

	// get call create options
	earlyExecution := opt.EarlyMedia

	// a single extension destination may also be answered by the app through a push notification.
	ring := h.connectPushRingStart(ctx, af, cb.ID, f.ID, &opt)

	// create a call for connect. connect=true: the call of this activeflow waits for these legs, and call-manager
	// releases it when none of them can answer anymore.
	resCalls, resGroupcalls, err := h.reqHandler.CallV1CallsCreate(ctx, f.CustomerID, f.ID, af.ReferenceID, &opt.Source, opt.Destinations, earlyExecution, true, opt.Anonymous, nil, nil, 0)
	pushOnly := false
	if err != nil {
		if !ring.pushOnlyAllowed(err) {
			log.Errorf("Could not create a outgoing call for connect. err: %v", err)
			h.connectPushRingClose(ctx, ring)
			return err
		}

		// no registered contact, but the app can answer: the caller waits in the confbridge for the push.
		log.Infof("The extension has no registered contact. Continuing with the push ring session only. session_id: %s", ring.sessionID)
		pushOnly = true
	}
	log.WithFields(logrus.Fields{
		"calls":      resCalls,
		"groupcalls": resGroupcalls,
	}).Debugf("Created outgoing calls for connect. call_count: %d, groupcall_count: %d", len(resCalls), len(resGroupcalls))

	if !pushOnly && len(resCalls) == 0 && len(resGroupcalls) == 0 {
		log.WithFields(logrus.Fields{
			"calls":      resCalls,
			"groupcalls": resGroupcalls,
		}).Errorf("Could not create any outgoing calls or groupcalls for connect.")
		return fmt.Errorf("could not create any outgoing calls")
	}

	// create push actions for activeflow
	// put original call into the created conference
	pushActions := []action.Action{
		{
			ID:   h.utilHandler.UUIDCreate(),
			Type: action.TypeConfbridgeJoin,
			Option: action.ConvertOption(action.OptionConfbridgeJoin{
				ConfbridgeID: cb.ID,
			}),
		},
	}

	if !pushOnly && len(resGroupcalls) == 0 && opt.RelayReason {
		// get reference id
		// we consider the first call of get the reference
		referenceID := resCalls[0].ID
		log.Debugf("The connect action has relay reason option enabled. Adding the hangup relay action. reference_id: %s", referenceID)

		optHangup := action.OptionHangup{
			ReferenceID: referenceID,
		}
		optStringHangup, err := json.Marshal(optHangup)
		if err != nil {
			log.Errorf("Could not marshal the confbridge join option. err: %v", err)
			return fmt.Errorf("could not marshal the confbridge join option. err: %w", err)
		}

		actionHangupRelay := action.Action{
			ID:   h.utilHandler.UUIDCreate(),
			Type: action.TypeHangup,
		}
		if errUnmarshal := json.Unmarshal(optStringHangup, &actionHangupRelay.Option); errUnmarshal != nil {
			return errors.Wrapf(errUnmarshal, "could not unmarshal the option. err: %v", errUnmarshal)
		}

		pushActions = append(pushActions, actionHangupRelay)
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, uuid.Nil, pushActions); errPush != nil {
		log.Errorf("Could not push the actions to the stack. err: %v", errPush)
		return errPush
	}

	return nil
}

// actionHandleGoto handles action goto with active flow.
func (h *activeflowHandler) actionHandleGoto(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleGoto",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionGoto
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not marshal the goto action's option. err: %v", err)
		return err
	}

	if opt.LoopCount <= 0 {
		log.Debugf("Loop over. Move to the next action. loop_count: %d", opt.LoopCount)
		return nil
	}

	if err := h.actionHandleGotoLoop(ctx, af, act, &opt); err != nil {
		log.Errorf("Could not update the active flow for action goto. err: %v", err)
		return err
	}
	return nil
}

// actionHandleTranscribeRecording handles transcribe_recording
func (h *activeflowHandler) actionHandleTranscribeRecording(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleTranscribeRecording",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionTranscribeRecording
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		return errors.Wrapf(err, "could not unmarshal the transcribe_recording option. err: %v", err)
	}

	if opt.Direction == "" {
		opt.Direction = string(tmtranscribe.DirectionBoth)
	}

	if af.ReferenceType != activeflow.ReferenceTypeCall {
		// nothing to do.
		log.Errorf("Invalid reference type. Currently, support the call type only. reference_type: %s", af.ReferenceType)
		return nil
	}

	c, err := h.reqHandler.CallV1CallGet(ctx, af.ReferenceID)
	if err != nil {
		return errors.Wrapf(err, "could not get the call. err: %v", err)
	}

	// start the transcriptions of the recordings. the action does not wait for them, and a
	// recording that could not be started does not stop the others.
	var errs []error
	for _, recordingID := range c.RecordingIDs {
		tmp, err := h.reqHandler.TranscribeV1TranscribeStartAsync(
			ctx,
			uuid.Nil,
			af.CustomerID,
			af.ID,
			opt.OnEndFlowID,
			tmtranscribe.ReferenceTypeRecording,
			recordingID,
			opt.Language,
			tmtranscribe.Direction(opt.Direction),
			tmtranscribe.Provider(opt.Provider),
			30000,
		)
		if err != nil {
			errs = append(errs, errors.Wrapf(err, "could not start the recording transcription. recording_id: %s", recordingID))
			continue
		}
		log.WithField("transcribes", tmp).Debugf("Started the recording transcription. transcribe_id: %s, recording_id: %s", tmp.ID, recordingID)
	}

	return stderrors.Join(errs...)
}

// actionHandleTranscribeStart handles transcribe_start
func (h *activeflowHandler) actionHandleTranscribeStart(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleTranscribeStart",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	if af.ReferenceType != activeflow.ReferenceTypeCall {
		log.Errorf("Unsupported reference type. reference_type: %s", af.ReferenceType)
		return nil
	}

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionTranscribeStart
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the transcribe_start option. err: %v", err)
		return err
	}

	if opt.Direction == "" {
		opt.Direction = string(tmtranscribe.DirectionBoth)
	}

	// transcribe start
	trans, err := h.reqHandler.TranscribeV1TranscribeStart(
		ctx,
		uuid.Nil,
		af.CustomerID,
		af.ID,
		opt.OnEndFlowID,
		tmtranscribe.ReferenceTypeCall,
		af.ReferenceID,
		opt.Language,
		tmtranscribe.Direction(opt.Direction),
		tmtranscribe.Provider(opt.Provider),
		30000,
	)
	if err != nil {
		log.Errorf("Could not handle the call recording to text correctly. err: %v", err)
		return err
	}

	log.Debugf("The streaming transcribe has started. transcribe: %v", trans)
	return nil
}

// actionHandleQueueJoin handles queue_join action type.
func (h *activeflowHandler) actionHandleQueueJoin(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleQueueJoin",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionQueueJoin
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the queue_join option. err: %v", err)
		return err
	}
	log = log.WithField("queue_id", opt.QueueID)

	if errVerify := h.verifyQueue(ctx, af, opt.QueueID); errVerify != nil {
		return errVerify
	}

	sv, err := h.reqHandler.QueueV1ServiceTypeQueuecallStart(ctx, opt.QueueID, af.ID, qmqueuecall.ReferenceTypeCall, af.ReferenceID)
	if err != nil {
		log.Errorf("Could not start the service. err: %v", err)
		return errors.Wrap(err, "Could not start the service.")
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, sv.ID, sv.PushActions); errPush != nil {
		log.Errorf("Could not push the actions to the stack. err: %v", errPush)
		return errPush
	}

	// update the queuecall status to waiting.
	// updating the status to waiting after push the stack is important.
	// becasue in case of execute the exit action immediately after status set to waiting
	// it is possible to causing the race condition.
	// to avoid the race condition, we have change the status after push the stack.
	_, err = h.reqHandler.QueueV1QueuecallUpdateStatusWaiting(ctx, sv.ID)
	if err != nil {
		log.Errorf("Could not update the queuecall status to waiting. err: %v", err)
		return errors.Wrap(err, "Could not update the queuecall status to waiting.")
	}

	return nil
}

// actionHandleBranch handles branch action type.
func (h *activeflowHandler) actionHandleBranch(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleBranch",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionBranch
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the branch option. err: %v", err)
		return err
	}

	// get variable
	v, err := h.variableHandler.Get(ctx, af.ID)
	if err != nil {
		log.Errorf("Could not get variable. err: %v", err)
		return err
	}

	// get target variable
	tmpVar := opt.Variable
	if tmpVar == "" {
		log.Debugf("The option has no variable. Setting a default. variable: %s", action.OptionBranchVariableDefault)
		tmpVar = action.OptionBranchVariableDefault
	}
	targetVar := v.Variables[tmpVar]

	// reset the variable
	variables := map[string]string{
		tmpVar: "",
	}
	log.Debugf("Resetting a variable. variable: %s", tmpVar)
	if errVar := h.variableHandler.SetVariable(ctx, af.ID, variables); errVar != nil {
		if errors.Is(errVar, variablehandler.ErrReservedVariableKey) {
			log.Warnf("Skipped the reset of a reserved variable. But Keep going the flow. err: %v", errVar)
		} else {
			log.Errorf("Could not reset the variable. But Keep going the flow. err: %v", errVar)
		}
	}

	targetID, ok := opt.TargetIDs[targetVar]
	if !ok {
		targetID = opt.DefaultTargetID
		log.Debugf("Input digit is not listed in the branch. variable: %s, variable_value: %s, default_target_id: %s", tmpVar, targetVar, targetID)
	}

	targetStackID, targetAction, err := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, targetID, false)
	if err != nil {
		log.Errorf("Could not get target action. err: %v", err)
		return err
	}

	af.ForwardStackID = targetStackID
	af.ForwardActionID = targetAction.ID
	if errSet := h.updateStackProgress(ctx, af); errSet != nil {
		log.Errorf("Could not update the active flow. err: %v", errSet)
		return err
	}

	return nil
}

// actionHandleMessageSend handles message_send action type.
func (h *activeflowHandler) actionHandleMessageSend(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleMessageSend",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionMessageSend
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the message_send option. err: %v", err)
		return err
	}

	// send message. Without medias message-manager chooses sms, or mms for a long text. With medias the
	// message goes to the mms route, and the files are validated against the customer by message-manager.
	var tmp *mmmessage.Message
	if len(opt.Medias) == 0 {
		tmp, err = h.reqHandler.MessageV1MessageSend(ctx, uuid.Nil, af.CustomerID, opt.Source, opt.Destinations, opt.Text)
	} else {
		tmp, err = h.reqHandler.MessageV1MessageSendMMS(ctx, uuid.Nil, af.CustomerID, opt.Source, opt.Destinations, opt.Text, opt.Medias)
	}
	if err != nil {
		log.Errorf("Could not send the message correctly. err: %v", err)
		return err
	}
	log.WithField("message", tmp).Debugf("Send the message correctly. message_id: %s", tmp.ID)

	return nil
}

// actionHandleCall handles action call with active flow.
func (h *activeflowHandler) actionHandleCall(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleCall",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionCall
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the option. err: %v", err)
		return fmt.Errorf("could not unmarshal the option. err: %w", err)
	}

	// decided before anything is created: a failure leaves no temporary flow behind.
	anonymous, destinations, err := h.resolveCallActionAnonymous(ctx, af, &opt)
	if err != nil {
		return err
	}

	flowID := opt.FlowID
	if flowID == uuid.Nil {
		// create a flow
		tmpFlow, err := h.reqHandler.FlowV1FlowCreate(ctx, af.CustomerID, flow.TypeFlow, "", "", opt.Actions, uuid.Nil, false)
		if err != nil {
			log.Errorf("Could not create a temporary flow for connect. err: %v", err)
			return fmt.Errorf("could not create a call flow. err: %v", err) //nolint:errorlint // keep the error opaque: wrapping would let a typed upstream error change the RPC response from the legacy 400
		}
		log.WithField("flow", tmpFlow).Debugf("Created a temp flow. flow_id: %s", tmpFlow.ID)

		flowID = tmpFlow.ID
	}

	masterCallID := uuid.Nil
	if opt.Chained && af.ReferenceType == activeflow.ReferenceTypeCall {
		masterCallID = af.ReferenceID
	}

	resCalls, resGroupcalls, err := h.reqHandler.CallV1CallsCreate(ctx, af.CustomerID, flowID, masterCallID, opt.Source, destinations, opt.EarlyExecution, false, anonymous, nil, nil, 0)
	if err != nil {
		log.Errorf("Could not create a outgoing call for connect. err: %v", err)
		return err
	}
	log.WithFields(logrus.Fields{
		"calls":      resCalls,
		"groupcalls": resGroupcalls,
	}).Debugf("Created outgoing calls for action call. call_count: %d, groupcall_count: %d", len(resCalls), len(resGroupcalls))

	return nil
}

// actionHandleVariableSet handles action variable_set with active flow.
func (h *activeflowHandler) actionHandleVariableSet(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleVariableSet",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionVariableSet
	if errUnmarshal := json.Unmarshal(tmpOption, &opt); errUnmarshal != nil {
		log.Errorf("Could not unmarshal the option. err: %v", errUnmarshal)
		return fmt.Errorf("could not unmarshal the option. err: %w", errUnmarshal)
	}

	if verification.IsReservedKey(opt.Key) {
		// only the verification writes these keys. The action is skipped and the flow goes on.
		log.Warnf("Skipped the variable_set action of a verification variable.")
		return nil
	}

	variables := map[string]string{
		opt.Key: opt.Value,
	}
	if errVariable := h.variableHandler.SetVariable(ctx, af.ID, variables); errVariable != nil {
		if errors.Is(errVariable, variablehandler.ErrReservedVariableKey) {
			// the key is reserved by the platform. The action is skipped and the flow goes on.
			log.Warnf("Skipped the variable_set action of a reserved variable. err: %v", errVariable)
			return nil
		}
		return fmt.Errorf("could not set varialbe. err: %w", errVariable)
	}

	return nil
}

// actionHandleWebhookSend handles action webhook_send with active flow.
func (h *activeflowHandler) actionHandleWebhookSend(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleWebhookSend",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionWebhookSend
	if errUnmarshal := json.Unmarshal(tmpOption, &opt); errUnmarshal != nil {
		log.Errorf("Could not unmarshal the option. err: %v", errUnmarshal)
		return fmt.Errorf("could not unmarshal the option. err: %w", errUnmarshal)
	}
	log.Debugf("Sending webhook message. message: %s", opt.Data)

	if opt.Sync {
		if errSend := h.reqHandler.WebhookV1WebhookSendToDestination(ctx, af.CustomerID, opt.URI, wmwebhook.MethodType(opt.Method), wmwebhook.DataType(opt.DataType), []byte(opt.Data)); errSend != nil {
			log.Errorf("Could not send the webhook correctly on sync mode. err: %v", errSend)
		}
	} else {
		go func() {
			if errSend := h.reqHandler.WebhookV1WebhookSendToDestination(ctx, af.CustomerID, opt.URI, wmwebhook.MethodType(opt.Method), wmwebhook.DataType(opt.DataType), []byte(opt.Data)); errSend != nil {
				log.Errorf("Could not send the webhook correctlyon async mode. err: %v", errSend)
			}
		}()
	}

	return nil
}

// actionHandleConversationSend handles conversation_send action type.
func (h *activeflowHandler) actionHandleConversationSend(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleConversationSend",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionConversationSend
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the conversation_send option. err: %v", err)
		return err
	}

	// send a request
	send := func() (*conversationmessage.Message, error) {
		if errVerify := h.verifyConversation(ctx, af, opt.ConversationID); errVerify != nil {
			return nil, errVerify
		}
		return h.reqHandler.ConversationV1MessageSend(ctx, opt.ConversationID, opt.Text, []conversationmedia.Media{})
	}

	if opt.Sync {
		res, err := send()
		if err != nil {
			log.Errorf("Could not send the conversation_send request. err: %v", err)
			return err
		}
		log.WithField("message", res).Debugf("Sent the conversation message correctly. message_id: %s", res.ID)
	} else {
		go func() {
			res, err := send()
			if err != nil {
				log.Errorf("Could not send the conversation_send request. err: %v", err)
				return
			}
			log.WithField("message", res).Debugf("Sent the conversation message correctly. message_id: %s", res.ID)
		}()
	}

	return nil
}

// actionHandleAITalk handles action ai_talk with activeflow.
// it starts ai talk service.
func (h *activeflowHandler) actionHandleAITalk(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleAITalk",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionAITalk
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the ai_talk option. err: %v", err)
		return err
	}

	referenceType := amaicall.ReferenceTypeCall
	if af.ReferenceType == activeflow.ReferenceTypeConversation {
		referenceType = amaicall.ReferenceTypeConversation
	}

	// start service
	assistanceType, assistanceID := opt.GetAssistanceTypeAndID()
	if errVerify := h.verifyAssistance(ctx, af, assistanceType, assistanceID); errVerify != nil {
		return errVerify
	}

	sv, err := h.reqHandler.AIV1ServiceTypeAIcallStart(ctx, assistanceType, assistanceID, af.ID, referenceType, af.ReferenceID, opt.Duration, 30000)
	if err != nil {
		return errors.Wrap(err, "Could not start the service.")
	}
	log.WithField("service", sv).Debugf("Started service. service_type: %s, service_id: %s", sv.Type, sv.ID)

	// a conversation with nothing left to do does not wait for the ai session: the activeflow goes
	// on and ends, and the session stays open for the replies and the next messages.
	if h.isConversationDoneAfterAITalk(af) {
		log.Debugf("Nothing follows the ai_talk. Not waiting for the service. service_id: %s", sv.ID)
		return nil
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, sv.ID, sv.PushActions); errPush != nil {
		log.Errorf("Could not push the actions to the stack. err: %v", errPush)
		return errors.Wrapf(errPush, "Could not push the actions to the stack.")
	}

	return nil
}

// isConversationDoneAfterAITalk reports whether a conversation activeflow has nothing left to do
// after its current ai_talk action: no next action or a stop, and no on_complete_flow. A next action
// that cannot be determined reports false.
func (h *activeflowHandler) isConversationDoneAfterAITalk(af *activeflow.Activeflow) bool {
	if af.ReferenceType != activeflow.ReferenceTypeConversation || af.OnCompleteFlowID != uuid.Nil {
		return false
	}

	// GetNextAction deletes the stacks it returns from out of the given map, so it gets a copy.
	stackID, next := h.stackmapHandler.GetNextAction(maps.Clone(af.StackMap), af.CurrentStackID, af.CurrentAction.ID, false)
	if next.ID == action.IDFinish {
		// a failed lookup returns the finish action too, with an empty stack id
		return stackID == stack.IDMain
	}

	return next.Type == action.TypeStop
}

// actionHandleStop handles action stop with activeflow.
func (h *activeflowHandler) actionHandleStop(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleStop",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	actions := []action.Action{
		action.ActionFinish,
	}

	// push the actions
	if errPush := h.PushStack(ctx, af, uuid.Nil, actions); errPush != nil {
		log.Errorf("Could not push the actions to the stack. err: %v", errPush)
		return errPush
	}

	return nil
}

// actionHandleEmailSend handles action email_send with activeflow.
func (h *activeflowHandler) actionHandleEmailSend(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleEmailSend",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionEmailSend
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the option. err: %v", err)
		return err
	}

	// send message
	tmp, err := h.reqHandler.EmailV1EmailSend(ctx, af.CustomerID, af.ID, opt.Destinations, opt.Subject, opt.Content, opt.Attachments)
	if err != nil {
		log.Errorf("Could not send an email correctly. err: %v", err)
		return err
	}
	log.Debugf("Send an email correctly. email_id: %s", tmp.ID)

	return nil
}

// actionHandleAISummary handles action ai_summary with activeflow.
// it starts ai summary service.
func (h *activeflowHandler) actionHandleAISummary(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleAISummary",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionAISummary
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		return errors.Wrapf(err, "Could not unmarshal the option. err: %v", err)
	}

	if errVerify := h.verifySummaryReference(ctx, af, opt.ReferenceType, opt.ReferenceID); errVerify != nil {
		return errVerify
	}

	// start service
	sv, err := h.reqHandler.AIV1ServiceTypeSummaryStart(
		ctx,
		af.CustomerID,
		af.ID,
		opt.OnEndFlowID,
		opt.ReferenceType,
		opt.ReferenceID,
		opt.Language,
		60000,
	)
	if err != nil {
		return errors.Wrap(err, "Could not start the service.")
	}
	log.WithField("service", sv).Debugf("Started service. service_type: %s, service_id: %s", sv.Type, sv.ID)

	// push the actions
	if errPush := h.PushStack(ctx, af, sv.ID, sv.PushActions); errPush != nil {
		return errors.Wrapf(errPush, "Could not push the actions to the stack.")
	}

	return nil
}

// actionHandleBlock handles action block with activeflow.
func (h *activeflowHandler) actionHandleBlock(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleBlock",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	return nil
}

// actionHandleAITask handles action ai_task with activeflow.
// it starts ai task service.
func (h *activeflowHandler) actionHandleAITask(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleAITask",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	act := &af.CurrentAction

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the option. err: %v", err)
	}

	var opt action.OptionAITask
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("Could not unmarshal the ai_task option. err: %v", err)
		return err
	}

	// start service
	assistanceType, assistanceID := opt.GetAssistanceTypeAndID()
	if errVerify := h.verifyAssistance(ctx, af, assistanceType, assistanceID); errVerify != nil {
		return errVerify
	}

	sv, err := h.reqHandler.AIV1ServiceTypeTaskStart(ctx, assistanceType, assistanceID, af.ID)
	if err != nil {
		return errors.Wrap(err, "Could not start the service.")
	}
	log.WithField("service", sv).Debugf("Started service. service_type: %s, service_id: %s", sv.Type, sv.ID)

	// push the actions
	if errPush := h.PushStack(ctx, af, sv.ID, sv.PushActions); errPush != nil {
		log.Errorf("Could not push the actions to the stack. err: %v", errPush)
		return errors.Wrapf(errPush, "Could not push the actions to the stack.")
	}

	return nil
}

// crmIneligiblePeerTypes lists address types that never represent a
// re-identifiable external contact (customer). bin-contact-manager decides the
// eligibility with an allow-list of its own address types, and this deny-list
// is a copy that stops the flow before it asks for a contact: it cannot be
// imported cross-service, so bin-flow-manager and bin-ai-manager each carry
// their own copy. The poppy peer is an agent-chosen pseudonym and is not a contact.
var crmIneligiblePeerTypes = map[commonaddress.Type]struct{}{
	commonaddress.TypeNone:       {}, // zero-value/unknown-direction peer -- never a real contact (VOIP-1243 round-review fix)
	commonaddress.TypeAgent:      {},
	commonaddress.TypeAI:         {},
	commonaddress.TypeAITeam:     {},
	commonaddress.TypeConference: {},
	commonaddress.TypeExtension:  {},
	commonaddress.TypeSIP:        {},
	commonaddress.TypePoppy:      {}, // agent-chosen pseudonymous User ID
}

// isCRMEligiblePeer reports whether the given peer address type can ever
// represent an external, re-identifiable contact (see design VOIP-1243 §5.2).
func isCRMEligiblePeer(peerType commonaddress.Type) bool {
	_, ineligible := crmIneligiblePeerTypes[peerType]
	return !ineligible
}

// deriveEndpointsForCase resolves which address is the remote peer and
// which is our local endpoint based on the call direction. Mirrors
// contacthandler.deriveEndpoints's logic but is its own separate
// implementation in bin-flow-manager (contacthandler.deriveEndpoints is
// unexported in a different service and cannot be imported) -- see design
// VOIP-1243 §5.2.
//
//   - incoming: the remote party is the source (they called us)
//   - outgoing: the remote party is the destination (we called them)
//   - unknown:  both are zero values
func deriveEndpointsForCase(direction string, source, dest commonaddress.Address) (peer commonaddress.Address, self commonaddress.Address) {
	switch direction {
	case "incoming":
		return source, dest
	case "outgoing":
		return dest, source
	default:
		return commonaddress.Address{}, commonaddress.Address{}
	}
}

// actionHandleCaseCreate handles action case_create with activeflow.
// It creates a new contact CRM case for the current call/conversation
// reference. This is a non-critical action: every error path below logs
// and returns nil, never propagates up to abort the activeflow (see
// design VOIP-1243 §5.2/§7/§8).
func (h *activeflowHandler) actionHandleCaseCreate(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleCaseCreate",
		"activeflow_id": af.ID,
	})
	log.WithField("action", af.CurrentAction).Debugf("Executing action handle. type: %s, action_id: %s", af.CurrentAction.Type, af.CurrentAction.ID)

	tmpOption, err := json.Marshal(af.CurrentAction.Option)
	if err != nil {
		log.Errorf("could not marshal the option. err: %v", err)
		return nil
	}
	var opt action.OptionCaseCreate
	if err := json.Unmarshal(tmpOption, &opt); err != nil {
		log.Errorf("could not unmarshal the case_create option. err: %v", err)
		return nil
	}

	var self, peer commonaddress.Address
	var referenceType string

	switch af.ReferenceType {
	case activeflow.ReferenceTypeCall:
		c, errGet := h.reqHandler.CallV1CallGet(ctx, af.ReferenceID)
		if errGet != nil {
			log.Errorf("could not get call. err: %v", errGet)
			return nil
		}
		peer, self = deriveEndpointsForCase(string(c.Direction), c.Source, c.Destination)
		referenceType = kmkase.ReferenceTypeCall

	case activeflow.ReferenceTypeConversation:
		cv, errGet := h.reqHandler.ConversationV1ConversationGet(ctx, af.ReferenceID)
		if errGet != nil {
			log.Errorf("could not get conversation. err: %v", errGet)
			return nil
		}
		peer, self = cv.Peer, cv.Self
		referenceType = kmkase.ReferenceTypeConversationMessage

	default:
		// Deliberate scope limit (design VOIP-1243 §2/§5.2): a Case's
		// peer/reference_type only has a defined derivation for a live
		// call or live conversation. Every other reference type is a
		// silent no-op: log a warning, create no Case, do not error the
		// activeflow.
		log.Warnf("case_create is not supported for reference_type: %s", af.ReferenceType)
		return nil
	}

	// CRM-eligibility check: a legitimate skip, not a failure.
	if !isCRMEligiblePeer(peer.Type) {
		log.Debugf("peer type is not CRM-eligible; skipping case_create. peer_type: %s", peer.Type)
		return nil
	}

	// Activeflow-scoped dedup (design VOIP-1243 §3.5): check the
	// activeflow's own variable store BEFORE calling ContactV1CaseCreate.
	if v, errVar := h.reqHandler.FlowV1VariableGet(ctx, af.ID); errVar == nil && v != nil {
		if existingCaseID, ok := v.Variables["contact_case_id"]; ok && existingCaseID != "" {
			log.Debugf("a case already exists for this activeflow; skipping case_create. contact_case_id: %s", existingCaseID)
			return nil
		}
	} // a FlowV1VariableGet error itself is non-fatal here -- fall through and let ContactV1CaseCreate's own ErrDuplicate backstop catch it if a duplicate does exist

	peerTarget, errNormalize := commonaddress.NormalizeTarget(peer.Type, peer.Target)
	if errNormalize != nil {
		log.WithError(errNormalize).Warnf("could not normalize peer target; using raw value. peer_type: %s", peer.Type)
		peerTarget = peer.Target
	}
	peerAddr := peer
	peerAddr.Target = peerTarget // override with the normalized value; TargetName/Name/Detail pass through unchanged

	// Case.ReferenceID is the actual internal id of the resource that
	// af.ReferenceType points at (e.g. the call id or conversation id) --
	// NOT a user-supplied value. It is auto-derived from the activeflow
	// itself, mirroring the same call/conversation lookup used above to
	// compute referenceType (design VOIP-1243 §2/§6.6, corrected). af.ReferenceID
	// can legitimately be uuid.Nil for activeflows with no backing resource,
	// in which case an empty string is passed rather than the zero-UUID string.
	referenceID := ""
	if af.ReferenceID != uuid.Nil {
		referenceID = af.ReferenceID.String()
	}

	res, errCreate := h.reqHandler.ContactV1CaseCreate(ctx, af.CustomerID, self, peerAddr, referenceType, opt.Name, opt.Detail, referenceID)
	if errCreate != nil {
		// Covers BOTH cerrors.AlreadyExists and cerrors.Unavailable (design
		// VOIP-1243 §3.3/§3.5/§8). Neither is escalated, retried, or
		// distinguished here -- both are simply logged and the activeflow
		// continues without a new Case.
		log.Errorf("could not create case. err: %v", errCreate)
		return nil
	}
	if errSet := h.reqHandler.FlowV1VariableSetVariable(ctx, af.ID, map[string]string{"contact_case_id": res.ID.String()}); errSet != nil {
		log.Errorf("could not set contact_case_id variable. err: %v", errSet) // best-effort; the Case itself was created successfully regardless
	}
	if opt.Note != "" {
		if _, errNote := h.reqHandler.ContactV1CaseNoteCreate(ctx, af.CustomerID, res.ID, "system", nil, opt.Note); errNote != nil {
			log.Errorf("could not create initial case note. err: %v", errNote)
		}
	}
	return nil
}
