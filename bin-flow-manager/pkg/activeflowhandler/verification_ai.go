package activeflowhandler

import (
	"context"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The verification that an AI starts. See
// bin-ai-manager/docs/plans/2026-12-29-voip-1876-ai-verification-design.md. It reuses the send, reserve and attempt
// functions of the verification actions, with their limits. Logging rule: nothing here logs a text, a pressed key, a
// code or a full phone number or email address.

// verificationAIMessage is the sms of a verification of an AI.
const verificationAIMessage = "Your verification code is " + verification.CodePlaceholder

// verificationAIDigitSettle is the wait before a complete input of keys is read, so a key that was pressed earlier and
// is handled later still counts. The tests set it to 0.
var verificationAIDigitSettle = time.Second

// verificationAIReference is a checked reference of a verification.
type verificationAIReference struct {
	referenceType verification.ReferenceType
	referenceID   uuid.UUID
	customerID    uuid.UUID
	activeflowID  uuid.UUID

	// limitID is the holder of the daily limit of the sends: the widget of the conversation, or the customer for a
	// call, so that calling again does not reset it.
	limitID uuid.UUID

	// phone is the number of the other party of a call, empty when the call has none that can get an sms.
	phone string
}

// verificationAIResolve checks that the reference belongs to the customer and can be verified. It returns nil without
// an error when it can not. An error means that this is not known.
func (h *activeflowHandler) verificationAIResolve(ctx context.Context, log *logrus.Entry, customerID uuid.UUID, referenceType verification.ReferenceType, referenceID uuid.UUID) (*verificationAIReference, error) {
	if customerID == uuid.Nil || referenceID == uuid.Nil {
		return nil, nil
	}
	res := &verificationAIReference{referenceType: referenceType, referenceID: referenceID, customerID: customerID}

	switch referenceType {
	case verification.ReferenceTypeCall:
		c, err := h.reqHandler.CallV1CallGet(ctx, referenceID)
		if err != nil {
			return nil, errors.Wrap(err, "could not get the call")
		}
		if c.ID != referenceID || c.CustomerID != customerID || c.TMDelete != nil {
			return nil, nil
		}
		switch c.Status {
		case cmcall.StatusHangup, cmcall.StatusTerminating, cmcall.StatusCanceling:
			return nil, nil
		}

		other := c.Source
		if c.Direction == cmcall.DirectionOutgoing {
			other = c.Destination
		}
		if other.Type == commonaddress.TypeTel {
			if phone, ok := smsCodeNormalizePhone(other.Target); ok {
				res.phone = phone
			}
		}
		res.limitID = customerID

	case verification.ReferenceTypeConversation:
		widgetID, reason := h.smsCodeResolveConversation(ctx, log, &activeflow.Activeflow{
			Identity:      verificationAIIdentity(uuid.Nil, customerID),
			ReferenceType: activeflow.ReferenceTypeConversation,
			ReferenceID:   referenceID,
		})
		switch reason {
		case "":
			res.limitID = widgetID
		case verification.ReasonNotSupported:
			return nil, nil
		default:
			return nil, errors.Errorf("could not check the conversation. reason: %s", reason)
		}

	default:
		return nil, nil
	}

	return res, nil
}

// verificationAIVerified returns the verified values of the reference from the store. A state that has expired is not
// verified.
func (h *activeflowHandler) verificationAIVerified(ctx context.Context, referenceID uuid.UUID) (*verification.AIStatusResult, error) {
	now := smsCodeNow().UTC()
	st, err := h.db.VerificationStatusGet(ctx, referenceID, now)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification state")
	}

	res := &verification.AIStatusResult{}
	if st.State == verification.StateVerified && st.PhoneNumber != "" && now.Before(st.ExpireAt) {
		res.PhoneNumber = st.PhoneNumber
	}
	if st.Email != nil && st.Email.State == verification.StateVerified && st.Email.Email != "" && now.Before(st.Email.ExpireAt) {
		res.Email = st.Email.Email
	}
	res.Verified = res.PhoneNumber != "" || res.Email != ""
	logredact.Register(res.PhoneNumber)
	logredact.RegisterEmail(res.Email)

	return res, nil
}

// VerificationAIGet tells whether the person of the reference is verified. A reference that can not be verified is not
// verified.
func (h *activeflowHandler) VerificationAIGet(ctx context.Context, customerID uuid.UUID, referenceType verification.ReferenceType, referenceID uuid.UUID) (*verification.AIStatusResult, error) {
	log := logrus.WithFields(logrus.Fields{"func": "VerificationAIGet", "reference_type": referenceType, "reference_id": referenceID})

	ref, err := h.verificationAIResolve(ctx, log, customerID, referenceType, referenceID)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return &verification.AIStatusResult{}, nil
	}

	return h.verificationAIVerified(ctx, referenceID)
}

// VerificationAIStart starts the verification that an AI asked for.
func (h *activeflowHandler) VerificationAIStart(ctx context.Context, customerID uuid.UUID, referenceType verification.ReferenceType, referenceID uuid.UUID, activeflowID uuid.UUID, method verification.Method) (*verification.AIResult, error) {
	log := logrus.WithFields(logrus.Fields{"func": "VerificationAIStart", "reference_type": referenceType, "reference_id": referenceID, "method": method})

	notSupported := &verification.AIResult{Status: verification.AIStatusNotSupported, Method: method}
	if method != verification.MethodSMS && method != verification.MethodEmail {
		return notSupported, nil
	}
	if referenceType == verification.ReferenceTypeCall && method != verification.MethodSMS {
		return notSupported, nil
	}

	ref, err := h.verificationAIResolve(ctx, log, customerID, referenceType, referenceID)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return notSupported, nil
	}
	ref.activeflowID = activeflowID

	verified, err := h.verificationAIVerified(ctx, referenceID)
	if err != nil {
		return nil, err
	}
	if verified.Verified {
		target := verified.PhoneNumber
		if target == "" {
			target = verified.Email
		}
		return &verification.AIResult{Status: verification.AIStatusVerified, Method: method, Target: verificationAIMask(target)}, nil
	}

	s, err := h.db.VerificationAISessionGet(ctx, referenceType, referenceID)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification session")
	}

	if referenceType == verification.ReferenceTypeConversation {
		if s != nil && s.Phase == verification.AIPhaseCode && s.Method == method {
			return &verification.AIResult{Status: verification.AIStatusCodeRequired, Method: method, Target: s.Target}, nil
		}
		return h.verificationAIAskContact(ctx, ref, method, "", s)
	}

	switch {
	case s == nil || s.Phase == verification.AIPhaseDone:
		if ref.phone == "" {
			return h.verificationAIAskContact(ctx, ref, method, "", nil)
		}
		return h.verificationAISend(ctx, log, ref, method, ref.phone, nil)

	case s.Phase == verification.AIPhaseCode:
		// the caller did not get the code, the number can not receive an sms or a typed number was wrong: another
		// number is typed. The waiting code stays usable.
		if smsCodeNow().UTC().Sub(time.UnixMilli(s.IssuedAt)) >= verification.Cooldown {
			return h.verificationAIAskContact(ctx, ref, method, "", s)
		}
		return &verification.AIResult{Status: verification.AIStatusCodeRequired, Method: method, Target: s.Target}, nil
	}

	return &verification.AIResult{Status: verification.AIStatusContactRequired, Method: method}, nil
}

// verificationAIPending returns the method of the code that is waiting in the session, or an empty string.
func verificationAIPending(s *verification.AISession) verification.Method {
	switch {
	case s == nil:
		return ""
	case s.Phase == verification.AIPhaseCode:
		return s.Method
	case s.Phase == verification.AIPhaseContact:
		return s.Pending
	}
	return ""
}

// verificationAIAskContact moves the session to the wait for the phone number or the email address. A code that is
// waiting in the earlier session is kept.
func (h *activeflowHandler) verificationAIAskContact(ctx context.Context, ref *verificationAIReference, method verification.Method, reason string, waiting *verification.AISession) (*verification.AIResult, error) {
	s := &verification.AISession{Method: method, Phase: verification.AIPhaseContact, CodeLength: verification.CodeLengthDefault}
	if pending := verificationAIPending(waiting); pending != "" {
		s.Pending, s.Target, s.Destination, s.IssuedAt = pending, waiting.Target, waiting.Destination, waiting.IssuedAt
	}
	if err := h.db.VerificationAISessionSet(ctx, ref.referenceType, ref.referenceID, s); err != nil {
		return nil, errors.Wrap(err, "could not set the verification session")
	}

	return &verification.AIResult{Status: verification.AIStatusContactRequired, Method: method, Reason: reason}, nil
}

// verificationAIIssue sends a code with the functions of the actions. The reason is empty on success.
func (h *activeflowHandler) verificationAIIssue(ctx context.Context, log *logrus.Entry, ref *verificationAIReference, method verification.Method, destination string) verification.IssueReason {
	af := &activeflow.Activeflow{
		Identity:      verificationAIIdentity(ref.activeflowID, ref.customerID),
		ReferenceType: activeflow.ReferenceType(ref.referenceType),
		ReferenceID:   ref.referenceID,
	}

	if method == verification.MethodEmail {
		run := &emailVerificationRun{log: log, af: af, opt: action.OptionEmailVerification{}, limit: verification.ConversationMax, visitor: true}
		return h.emailCodeIssueRun(ctx, run, ref.limitID, destination, true).reason
	}

	return h.smsCodeIssueRun(ctx, log, af, ref.limitID, &smsCodeIssueInput{
		PhoneNumber: destination,
		Message:     verificationAIMessage,
		CodeLength:  verification.CodeLengthDefault,
		CodeTimeout: verification.VisitorCodeTimeoutDefault * time.Second,
		Redacted:    true,
	}, false).Reason
}

// verificationAISend sends a code to the destination and moves the session.
func (h *activeflowHandler) verificationAISend(ctx context.Context, log *logrus.Entry, ref *verificationAIReference, method verification.Method, destination string, waiting *verification.AISession) (*verification.AIResult, error) {
	reason := h.verificationAIIssue(ctx, log, ref, method, destination)
	target := verificationAIMask(destination)

	switch reason {
	case "":
		s := &verification.AISession{
			Method:      method,
			Phase:       verification.AIPhaseCode,
			Target:      target,
			Destination: destination,
			CodeLength:  verification.CodeLengthDefault,
			IssuedAt:    smsCodeNow().UTC().UnixMilli(),
		}
		if err := h.db.VerificationAISessionSet(ctx, ref.referenceType, ref.referenceID, s); err != nil {
			return nil, errors.Wrap(err, "could not set the verification session")
		}
		return &verification.AIResult{Status: verification.AIStatusCodeRequired, Method: method, Target: target}, nil

	case verification.ReasonAlreadyVerified:
		return &verification.AIResult{Status: verification.AIStatusVerified, Method: method}, nil

	case verification.ReasonInvalidNumber, verification.ReasonDestNotAllowed, verification.ReasonInvalidEmail:
		// another number or address can be typed.
		res, err := h.verificationAIAskContact(ctx, ref, method, string(reason), waiting)
		if err != nil {
			return nil, err
		}
		return res, nil
	}

	// a limit or a failure: the session stays as it is, so a code that is waiting can still be typed.
	return &verification.AIResult{Status: verification.AIStatusFailed, Method: method, Reason: string(reason), Target: target}, nil
}

// verificationAIResume moves the session back to the wait for the code that was sent earlier.
func (h *activeflowHandler) verificationAIResume(ctx context.Context, ref *verificationAIReference, s *verification.AISession) (*verification.AISession, error) {
	if s.Phase != verification.AIPhaseContact {
		return s, nil
	}
	res := *s
	res.Method, res.Phase, res.Pending = s.Pending, verification.AIPhaseCode, ""
	if err := h.db.VerificationAISessionSet(ctx, ref.referenceType, ref.referenceID, &res); err != nil {
		return nil, errors.Wrap(err, "could not set the verification session")
	}

	return &res, nil
}

// verificationAIAttempt checks a code and moves the session.
func (h *activeflowHandler) verificationAIAttempt(ctx context.Context, ref *verificationAIReference, s *verification.AISession, code string) (*verification.AIResult, error) {
	var result verification.VerifyResult
	var remaining int
	now := smsCodeNow().UTC()
	logredact.Register(code)

	if s.Method == verification.MethodEmail {
		v, err := h.db.VerificationEmailAttempt(ctx, ref.referenceID, code, verification.ConversationMax, now)
		if err != nil {
			return nil, errors.Wrap(err, "could not check the code")
		}
		result, remaining = v.Result, v.RemainingAttempts
	} else {
		v, err := h.db.VerificationAttempt(ctx, ref.referenceID, code, verification.ConversationMax, now)
		if err != nil {
			return nil, errors.Wrap(err, "could not check the code")
		}
		result, remaining = v.Result, v.RemainingAttempts
	}

	res := &verification.AIResult{Method: s.Method, Target: s.Target, Reason: string(result)}
	next := *s
	switch result {
	case verification.ResultSuccess, verification.ResultAlreadyVerified:
		res.Status, res.Reason = verification.AIStatusVerified, ""
		next.Phase = verification.AIPhaseDone

	case verification.ResultMismatch:
		res.Status, res.RemainingAttempts = verification.AIStatusCodeRequired, remaining
		return res, nil

	default:
		// locked, expired or gone: a new code can be asked for, within the limits.
		res.Status = verification.AIStatusFailed
		next.Phase = verification.AIPhaseContact
		next.Target, next.Destination = "", ""
	}

	if err := h.db.VerificationAISessionSet(ctx, ref.referenceType, ref.referenceID, &next); err != nil {
		return nil, errors.Wrap(err, "could not set the verification session")
	}

	return res, nil
}

// VerificationAIInput handles a webchat message of a conversation that an AI talks in. A consumed message must not
// reach the AI: its variable is emptied, and an error means that the AI must not run.
func (h *activeflowHandler) VerificationAIInput(ctx context.Context, customerID uuid.UUID, conversationID uuid.UUID, activeflowID uuid.UUID) (*verification.AIResult, error) {
	log := logrus.WithFields(logrus.Fields{"func": "VerificationAIInput", "conversation_id": conversationID, "activeflow_id": activeflowID})
	pass := &verification.AIResult{}

	s, err := h.db.VerificationAISessionGet(ctx, verification.ReferenceTypeConversation, conversationID)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification session")
	}
	if s == nil || s.Phase == verification.AIPhaseDone {
		return pass, nil
	}

	ref, err := h.verificationAIResolve(ctx, log, customerID, verification.ReferenceTypeConversation, conversationID)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return nil, errors.New("the conversation can not be verified")
	}
	ref.activeflowID = activeflowID

	af := &activeflow.Activeflow{Identity: verificationAIIdentity(activeflowID, customerID), ReferenceID: conversationID}
	vars, err := h.variableHandler.Get(ctx, activeflowID)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the variables")
	}
	// the variables must be the ones of a run of this conversation.
	if vars.Variables[variableActiveflowReferenceID] != conversationID.String() {
		return nil, errors.New("the activeflow is not of the conversation")
	}
	text, err := h.emailVisitorText(ctx, af)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the visitor message")
	}

	var contact, code string
	switch s.Phase {
	case verification.AIPhaseContact:
		contact = verificationAIContact(text, s.Method)
		if contact == "" {
			if s.Pending == "" {
				return pass, nil
			}
			found, long := verificationAICode(text, s.CodeLength)
			if !long {
				return pass, nil
			}
			code = found
		}

	case verification.AIPhaseCode:
		contact = verificationAIContact(text, s.Method)
		if contact != "" && contact == s.Destination {
			// the address or number of the waiting code stands with the code: the code is checked.
			if found, _ := verificationAICode(verificationAIWithoutContact(text), s.CodeLength); found != "" {
				contact, code = "", found
			}
		}
		if contact == "" && code == "" {
			found, long := verificationAICode(text, s.CodeLength)
			if !long {
				return pass, nil
			}
			code = found
		}

	default:
		return nil, errors.Errorf("unknown verification phase: %s", s.Phase)
	}

	// the message is consumed. It is removed from the variable before anything is done with it.
	logredact.Register(text)
	if errSet := h.variableHandler.SetVariable(ctx, activeflowID, map[string]string{verificationVariableText: ""}); errSet != nil {
		return nil, errors.Wrap(errSet, "could not remove the text of the visitor")
	}

	verified, err := h.verificationAIVerified(ctx, conversationID)
	if err != nil {
		return nil, err
	}

	var res *verification.AIResult
	switch {
	case verified.Verified:
		// another step, for example a flow action, verified the conversation in the meantime.
		res = &verification.AIResult{Status: verification.AIStatusVerified, Method: s.Method, Target: s.Target}
		next := *s
		next.Phase = verification.AIPhaseDone
		err = h.db.VerificationAISessionSet(ctx, verification.ReferenceTypeConversation, conversationID, &next)
	case contact != "":
		res, err = h.verificationAISend(ctx, log, ref, s.Method, contact, s)
	case code != "":
		var current *verification.AISession
		if current, err = h.verificationAIResume(ctx, ref, s); err == nil {
			res, err = h.verificationAIAttempt(ctx, ref, current, code)
		}
	default:
		res = &verification.AIResult{Status: verification.AIStatusCodeRequired, Method: s.Method, Target: s.Target}
	}
	if err != nil {
		return nil, err
	}

	res.Consumed = true
	res.Message = strings.TrimSpace(verificationAIRedact(text))
	log.Infof("Handled the verification input. status: %s, reason: %s", res.Status, res.Reason)

	return res, nil
}

// VerificationAIDigit handles a key that the other party of a call pressed. A consumed key must not reach the AI or
// the variables.
func (h *activeflowHandler) VerificationAIDigit(ctx context.Context, customerID uuid.UUID, callID uuid.UUID, digit string, pressed time.Time) (*verification.AIResult, error) {
	log := logrus.WithFields(logrus.Fields{"func": "VerificationAIDigit", "call_id": callID})
	pass := &verification.AIResult{}

	s, err := h.db.VerificationAISessionGet(ctx, verification.ReferenceTypeCall, callID)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification session")
	}
	if s == nil {
		return pass, nil
	}

	ref, err := h.verificationAIResolve(ctx, log, customerID, verification.ReferenceTypeCall, callID)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return pass, nil
	}

	if len(digit) != 1 || strings.IndexByte("0123456789*#", digit[0]) < 0 {
		return &verification.AIResult{Consumed: s.Phase != verification.AIPhaseDone}, nil
	}

	now := smsCodeNow().UTC()
	if pressed.IsZero() {
		pressed = now
	}
	pressedMS := pressed.UnixMilli()

	added, err := h.db.VerificationAIDigitAdd(ctx, verification.ReferenceTypeCall, callID, pressedMS, digit, now)
	if err != nil {
		return nil, errors.Wrap(err, "could not add the key")
	}
	switch added {
	case verification.DigitResultNone:
		return pass, nil
	case verification.DigitResultReady:
	default:
		return &verification.AIResult{Consumed: true}, nil
	}

	time.Sleep(verificationAIDigitSettle)

	input, err := h.db.VerificationAIDigitClaim(ctx, verification.ReferenceTypeCall, callID, pressedMS)
	if err != nil {
		return nil, errors.Wrap(err, "could not claim the keys")
	}
	if input == "" {
		return &verification.AIResult{Consumed: true}, nil
	}

	// the phase is read again: the claim belongs to the phase of the session at that time.
	s, err = h.db.VerificationAISessionGet(ctx, verification.ReferenceTypeCall, callID)
	if err != nil {
		return nil, errors.Wrap(err, "could not get the verification session")
	}
	if s == nil {
		return &verification.AIResult{Consumed: true}, nil
	}

	var res *verification.AIResult
	entered := strings.ReplaceAll(input, "#", "")
	if s.Phase == verification.AIPhaseContact && (s.Pending == "" || len(entered) != s.CodeLength) {
		// the number is typed with the country code and ends with '#'.
		res, err = h.verificationAISend(ctx, log, ref, s.Method, "+"+entered, s)
	} else {
		// a code that was sent earlier ends with '#' while the session asks for a number.
		var current *verification.AISession
		if current, err = h.verificationAIResume(ctx, ref, s); err == nil {
			res, err = h.verificationAIAttempt(ctx, ref, current, entered)
		}
	}
	if err != nil {
		return nil, err
	}
	res.Consumed = true
	log.Infof("Handled the verification input. status: %s, reason: %s", res.Status, res.Reason)

	return res, nil
}

// verificationAIIdentity builds the identity of the activeflow that carries the ids to the functions of the actions.
func verificationAIIdentity(id uuid.UUID, customerID uuid.UUID) commonidentity.Identity {
	return commonidentity.Identity{ID: id, CustomerID: customerID}
}
