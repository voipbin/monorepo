package servicehandler

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	commonaddress "monorepo/bin-common-handler/models/address"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"github.com/sirupsen/logrus"
)

// Limits of the text message codes, per client address, per phone number and per configuration.
const (
	poppyCodeLifetime   = 5 * time.Minute
	poppyCodeTries      = 3
	poppyCodesPerFlow   = 3
	poppyResendInterval = 30 * time.Second

	poppyPhoneHourLimit   = 5
	poppyPhoneDayLimit    = 10
	poppyAddressHourLimit = 10
	poppyAddressDayLimit  = 30

	poppyPhoneTypedMax = 24
)

// positions of the limits of one send
const (
	poppyLimitResend = iota
	poppyLimitPhoneHour
	poppyLimitPhoneDay
	poppyLimitAddressHour
	poppyLimitAddressDay
	poppyLimitConfigDay
)

// the metric label of each limit of one send
var poppyLimitNames = [...]string{
	poppyLimitResend:      poppymetrics.LimitResend,
	poppyLimitPhoneHour:   poppymetrics.LimitPhoneHour,
	poppyLimitPhoneDay:    poppymetrics.LimitPhoneDay,
	poppyLimitAddressHour: poppymetrics.LimitAddressHour,
	poppyLimitAddressDay:  poppymetrics.LimitAddressDay,
	poppyLimitConfigDay:   poppymetrics.LimitConfigDay,
}

// reasons of the message service that say that the destination can not be texted
var poppyDestinationReasons = []string{"DESTINATION_NOT_WHITELISTED", "DESTINATION_TYPE_INVALID", "DESTINATION_INVALID"}

// poppySMSText is the whole message. It fits one segment and holds nothing from the agent.
func poppySMSText(code string) string {
	return code + " is your sign-in code. It expires in 5 minutes. Do not share it."
}

// poppyNormalizePhone reads a typed phone number.
func poppyNormalizePhone(v string) string {
	return strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "").Replace(strings.TrimSpace(v))
}

func poppyNewCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", fmt.Errorf("could not generate a code: %w", err)
	}

	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (h *serviceHandler) poppySendLimits(f *poppySignInFlow, phone string) []poppy.Limit {
	id := f.env.p.ID.String()
	date := h.utilHandler.TimeNow().UTC().Format("2006-01-02")

	daily := f.env.p.SignInDailySendLimit
	if daily <= 0 {
		daily = pmpoppy.DefaultSignInDailyLimit
	}

	return []poppy.Limit{
		poppyLimitResend:      {Key: "resend." + poppyHash(id, phone), Max: 1, Window: poppyResendInterval},
		poppyLimitPhoneHour:   {Key: "phone_hour." + poppyHash(phone), Max: poppyPhoneHourLimit, Window: time.Hour},
		poppyLimitPhoneDay:    {Key: "phone_day." + poppyHash(phone), Max: poppyPhoneDayLimit, Window: 24 * time.Hour},
		poppyLimitAddressHour: {Key: "address_hour." + poppyHash(f.caller.Address), Max: poppyAddressHourLimit, Window: time.Hour},
		poppyLimitAddressDay:  {Key: "address_day." + poppyHash(f.caller.Address), Max: poppyAddressDayLimit, Window: 24 * time.Hour},
		poppyLimitConfigDay:   {Key: "config_day." + poppyHash(id, date), Max: daily, Window: 24 * time.Hour},
	}
}

// poppyInputPage is the input page of the method of the flow, with the typed value and a problem.
func poppyInputPage(f *poppySignInFlow, typed string, problem poppy.PageError) *poppy.Page {
	if f.flow.Step == poppy.FlowStepEmail {
		return poppyEmailPage(f, typed, problem)
	}

	return poppyPhonePage(f, typed, problem)
}

// poppyPhonePage is the phone page with the typed value and a problem.
func poppyPhonePage(f *poppySignInFlow, typed string, problem poppy.PageError) *poppy.Page {
	res := f.page(poppy.ScreenPhone)
	res.PhoneValue = poppyTruncate(typed, poppyPhoneTypedMax)
	res.Error = problem

	return res
}

// poppyNoMoreCodes is the page of a flow that used all its codes.
func (h *serviceHandler) poppyNoMoreCodes(f *poppySignInFlow) *poppy.Page {
	res := h.poppyCurrent(f)
	switch res.Screen {
	case poppy.ScreenCode:
		res.Note = poppy.PageNoteNoMoreCodes
	case poppy.ScreenPhone, poppy.ScreenEmail:
		return f.withReturn(f.page(poppyGoneScreen(f.flow)))
	}

	return res
}

// poppyReleaseSend gives the send lease back. A send that was not counted is not one of the codes
// of the flow; apply stores the result of a send that succeeded.
type poppyReleaseSend func(uncount bool, apply func(*poppy.Flow)) error

// poppyTakeSendLease takes the send lease of the flow and counts one of its codes. The release does
// nothing to a flow that another send or another step changed in the meantime.
func (h *serviceHandler) poppyTakeSendLease(ctx context.Context, f *poppySignInFlow) (poppyReleaseSend, error) {
	step := f.flow.Step
	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		now := *h.utilHandler.TimeNow()
		if flow.Step != step || flow.CodesSent >= poppyCodesPerFlow || now.Before(flow.SendingUntil) {
			return false
		}
		flow.SendingUntil = now.Add(poppySendLease)
		flow.CodesSent++
		flow.SendSeq++
		return true
	}); err != nil {
		return nil, err
	}
	seq := f.flow.SendSeq

	return func(uncount bool, apply func(*poppy.Flow)) error {
		return h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
			if flow.SendSeq != seq || flow.Step != step {
				return false
			}
			flow.SendingUntil = time.Time{}
			if uncount {
				flow.CodesSent--
			}
			if apply != nil {
				apply(flow)
			}
			return true
		})
	}, nil
}

// poppySend sends a code to the number. The send holds the lease of the flow, and the number, the
// code and its tries are stored together only after the send succeeded: a code always belongs to
// the number that received it.
func (h *serviceHandler) poppySend(ctx context.Context, f *poppySignInFlow, typed string, resend bool) (*poppy.Page, error) {
	log := logrus.WithFields(logrus.Fields{"func": "poppySend", "poppy_id": f.env.p.ID, "client_id": f.flow.ClientID})

	phone := poppyNormalizePhone(typed)
	if !pmpoppy.IsPhoneNumber(phone) {
		return poppyPhonePage(f, typed, poppy.PageErrorInvalidPhone), nil
	}

	if f.flow.CodesSent >= poppyCodesPerFlow {
		poppymetrics.SMSLimit(poppymetrics.LimitFlow)
		log.Infof("A limit refused the sign-in code. limit: %s", poppymetrics.LimitFlow)
		return h.poppyNoMoreCodes(f), nil
	}

	release, err := h.poppyTakeSendLease(ctx, f)
	if err != nil {
		return nil, err
	}

	limits := h.poppySendLimits(f, phone)
	refused, wait, err := h.poppyReserve(ctx, limits...)
	if err != nil {
		poppymetrics.SMSSend(poppymetrics.SMSLimitUnavailable)
		log.Infof("Did not send the sign-in code. result: %s", poppymetrics.SMSLimitUnavailable)
		if errRelease := release(true, nil); errRelease != nil {
			return nil, errRelease
		}
		return f.withReturn(f.page(poppy.ScreenCantSend)), nil
	}
	if refused >= 0 {
		poppymetrics.SMSLimit(poppyLimitNames[refused])
		log.Infof("A limit refused the sign-in code. limit: %s", poppyLimitNames[refused])
		if errRelease := release(true, nil); errRelease != nil {
			return nil, errRelease
		}
		return h.poppyRefusedSend(f, typed, refused, wait), nil
	}

	code, err := poppyNewCode()
	if err != nil {
		return nil, err
	}
	_, errSend := h.reqHandler.MessageV1MessageSendRedacted(
		ctx,
		h.utilHandler.UUIDCreate(),
		f.env.p.CustomerID,
		&commonaddress.Address{Type: commonaddress.TypeTel, Target: f.env.p.SignInSourceNumber},
		[]commonaddress.Address{{Type: commonaddress.TypeTel, Target: phone}},
		poppySMSText(code),
	)
	if errSend != nil {
		reason := poppyReason(errSend)
		refusedNumber := slices.Contains(poppyDestinationReasons, reason)
		result := poppymetrics.SMSFailed
		if refusedNumber {
			result = poppymetrics.SMSRefusedNumber
		}
		poppymetrics.SMSSend(result)
		log.Infof("Could not send the sign-in code. result: %s, reason: %s", result, reason)
		if refusedNumber {
			h.poppyReleaseNumber(ctx, limits)
		}
		if errRelease := release(false, nil); errRelease != nil {
			return nil, errRelease
		}
		if refusedNumber {
			return poppyPhonePage(f, typed, poppy.PageErrorNumberNotSupported), nil
		}

		return h.poppyFailedSend(f, resend), nil
	}

	poppymetrics.SMSSend(poppymetrics.SMSSent)
	log.Infof("Sent the sign-in code.")

	if err := release(false, func(flow *poppy.Flow) {
		flow.Step = poppy.FlowStepCode
		flow.Phone = phone
		flow.CodeHash = poppyHash(f.id, code)
		flow.CodeExpire = h.utilHandler.TimeNow().Add(poppyCodeLifetime)
		flow.Tries = poppyCodeTries
	}); err != nil {
		return nil, err
	}

	res := f.page(poppy.ScreenCode)
	if resend {
		res.Note = poppy.PageNoteResent
	}

	return res, nil
}

// poppyReleaseNumber takes back the counts of a number the message service refused: nothing was
// sent, so the number and the configuration get their count back. The client address does not.
func (h *serviceHandler) poppyReleaseNumber(ctx context.Context, limits []poppy.Limit) {
	released := []poppy.Limit{limits[poppyLimitResend], limits[poppyLimitPhoneHour], limits[poppyLimitPhoneDay], limits[poppyLimitConfigDay]}
	if err := h.cacheHandler.PoppyLimitRelease(ctx, released); err != nil {
		logrus.WithField("func", "poppyReleaseNumber").Errorf("Could not release the limits. err: %v", err)
	}
}

// poppyFailedSend is the page of a send that failed for another reason.
func (h *serviceHandler) poppyFailedSend(f *poppySignInFlow, resend bool) *poppy.Page {
	// the code that was sent before still works
	if res := h.poppyCurrent(f); resend && res.Screen == poppy.ScreenCode {
		res.Note = poppy.PageNoteTryAgain
		return res
	}

	return f.withReturn(f.page(poppy.ScreenCantSend))
}

// poppyRefusedSend is the page of a send that a limit refused.
func (h *serviceHandler) poppyRefusedSend(f *poppySignInFlow, typed string, refused int, wait time.Duration) *poppy.Page {
	// the code page is kept when a code of this flow is still with the user
	current := h.poppyCurrent(f)
	onCodePage := f.flow.Step == poppy.FlowStepCode || f.flow.Step == poppy.FlowStepEmailCode

	switch {
	case refused == poppyLimitConfigDay && onCodePage:
		current.Note = poppy.PageNoteDailyLimit
		return current
	case refused == poppyLimitConfigDay:
		return f.withReturn(f.page(poppy.ScreenDailyLimit))
	case onCodePage:
		current.Note = poppy.PageNoteResendWait
		current.Wait = wait
		return current
	default:
		res := poppyInputPage(f, typed, poppy.PageErrorTooManyRequests)
		res.Wait = wait
		return res
	}
}

// poppyVerify checks the code of the text message or email. A Device flow approves in the same step.
func (h *serviceHandler) poppyVerify(ctx context.Context, f *poppySignInFlow, typed string) (*poppy.Page, error) {
	code := strings.ReplaceAll(strings.TrimSpace(typed), " ", "")

	// The comparison and its effect are one swap: a wrong code takes a try and a right one moves the
	// flow on. A right code keeps its try, so that it can be submitted again after a failed approval.
	matched := false
	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		now := *h.utilHandler.TimeNow()
		if (flow.Step != poppy.FlowStepCode && flow.Step != poppy.FlowStepEmailCode) || flow.Tries <= 0 || !now.Before(flow.CodeExpire) || now.Before(flow.SendingUntil) {
			return false
		}
		matched = hmac.Equal([]byte(flow.CodeHash), []byte(poppyHash(f.id, code)))
		switch {
		case !matched:
			flow.Tries--
		case flow.Device:
			flow.Step = poppy.FlowStepApproving
			flow.ApprovingUntil = now.Add(poppyApproveLease)
		case flow.Step == poppy.FlowStepEmailCode:
			flow.Step = poppy.FlowStepEmailVerified
		default:
			flow.Step = poppy.FlowStepVerified
		}
		return true
	}); err != nil {
		return nil, err
	}

	if !matched {
		res := h.poppyCurrent(f)
		if res.Screen == poppy.ScreenCode {
			res.Error = poppy.PageErrorWrongCode
			res.TriesLeft = f.flow.Tries
		}
		return res, nil
	}

	if f.flow.Device {
		return h.poppyApproveDevice(ctx, f)
	}

	return f.page(poppy.ScreenApprove), nil
}
