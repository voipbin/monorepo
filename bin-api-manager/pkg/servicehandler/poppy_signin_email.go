package servicehandler

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-flow-manager/models/verification"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"golang.org/x/text/unicode/norm"
)

const (
	poppyEmailSubject        = "Your sign-in code"
	poppyEmailNameMax        = 64
	poppyEmailTypedMax       = 254
	poppyReasonEmailRejected = "EMAIL_DESTINATION_INVALID"
)

// a text that a mail program may show as a link: a scheme, "www.", a name with a top level domain or an
// IPv4 address. It is applied to the compatibility form of the text, so full width letters and dots count.
var regPoppyLinkLike = regexp.MustCompile(`(?i)://|www\.|\b(mailto|tel|sms):|[\p{L}\p{M}\p{N}-]+\.\p{L}[\p{L}\p{M}]+|([0-9]{1,3}\.){3}[0-9]{1,3}`)

// the metric label of each limit of one email send
var poppyEmailLimitNames = [...]string{
	poppyLimitResend:      poppymetrics.LimitResend,
	poppyLimitPhoneHour:   poppymetrics.LimitEmailHour,
	poppyLimitPhoneDay:    poppymetrics.LimitEmailDay,
	poppyLimitAddressHour: poppymetrics.LimitAddressHour,
	poppyLimitAddressDay:  poppymetrics.LimitAddressDay,
	poppyLimitConfigDay:   poppymetrics.LimitConfigDay,
}

// poppyEmailName is the organization name as the email may carry it: one line without control or
// direction characters, at most 64 characters. It is empty when the name looks like a link.
func poppyEmailName(p *pmpoppy.Poppy) string {
	name := pmpoppy.EffectiveOrganizationName(strings.TrimSpace(p.OrganizationName), p.Name)
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.In(r, unicode.Cf):
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	// the ideographic full stop separates the labels of a host name like a dot
	if regPoppyLinkLike.MatchString(strings.ReplaceAll(norm.NFKC.String(name), "\u3002", ".")) {
		return ""
	}

	return poppyTruncate(name, poppyEmailNameMax)
}

// poppyEmailText is the whole email. It holds nothing from the agent and no link. A name that ends with
// a period does not get another one.
func poppyEmailText(p *pmpoppy.Poppy, code string) string {
	name := poppyEmailName(p)
	if name == "" {
		return poppySMSText(code)
	}

	return code + " is your sign-in code for " + strings.TrimSuffix(name, ".") + ".\n\n" +
		"It expires in 5 minutes. Do not share it.\n" +
		"If you did not ask for this code, you can ignore this email."
}

// poppyEmailPage is the email page with the typed value and a problem.
func poppyEmailPage(f *poppySignInFlow, typed string, problem poppy.PageError) *poppy.Page {
	res := f.page(poppy.ScreenEmail)
	res.EmailValue = poppyTruncate(typed, poppyEmailTypedMax)
	res.Error = problem

	return res
}

// poppyEmailSendLimits are the limits of one email send. The address limits count the address without
// its "+" part; the limits of the client address and of the configuration are those of a text message.
func (h *serviceHandler) poppyEmailSendLimits(f *poppySignInFlow, address string) []poppy.Limit {
	id := f.env.p.ID.String()
	key := verification.EmailLimitKey(address)

	res := h.poppySendLimits(f, "")
	res[poppyLimitResend].Key = "resend." + poppyHash(id, "email", key)
	res[poppyLimitPhoneHour] = poppy.Limit{Key: "email_hour." + poppyHash(key), Max: poppyPhoneHourLimit, Window: time.Hour}
	res[poppyLimitPhoneDay] = poppy.Limit{Key: "email_day." + poppyHash(key), Max: poppyPhoneDayLimit, Window: 24 * time.Hour}

	return res
}

// poppySendEmail sends a code to the address, under the same rules as poppySend: the address, the code
// and its tries are stored together only after the send succeeded. The address is never logged.
func (h *serviceHandler) poppySendEmail(ctx context.Context, f *poppySignInFlow, typed string, resend bool) (*poppy.Page, error) {
	log := logrus.WithFields(logrus.Fields{"func": "poppySendEmail", "poppy_id": f.env.p.ID, "client_id": f.flow.ClientID})

	address, ok := pmpoppy.NormalizeSignInEmail(typed)
	if !ok {
		return poppyEmailPage(f, typed, poppy.PageErrorInvalidEmail), nil
	}

	if f.flow.CodesSent >= poppyCodesPerFlow {
		poppymetrics.EmailLimit(poppymetrics.LimitFlow)
		log.Infof("A limit refused the sign-in code. limit: %s", poppymetrics.LimitFlow)
		return h.poppyNoMoreCodes(f), nil
	}

	release, err := h.poppyTakeSendLease(ctx, f)
	if err != nil {
		return nil, err
	}

	limits := h.poppyEmailSendLimits(f, address)
	refused, wait, err := h.poppyReserve(ctx, limits...)
	if err != nil {
		poppymetrics.EmailSend(poppymetrics.SMSLimitUnavailable)
		log.Infof("Did not send the sign-in code. result: %s", poppymetrics.SMSLimitUnavailable)
		if errRelease := release(true, nil); errRelease != nil {
			return nil, errRelease
		}
		return f.withReturn(f.page(poppy.ScreenCantSend)), nil
	}
	if refused >= 0 {
		poppymetrics.EmailLimit(poppyEmailLimitNames[refused])
		log.Infof("A limit refused the sign-in code. limit: %s", poppyEmailLimitNames[refused])
		if errRelease := release(true, nil); errRelease != nil {
			return nil, errRelease
		}
		return h.poppyRefusedSend(f, typed, refused, wait), nil
	}

	code, err := poppyNewCode()
	if err != nil {
		return nil, err
	}
	// the redacted send keeps the subject and the body out of the email record and its events
	_, errSend := h.reqHandler.EmailV1EmailSendRedacted(
		ctx,
		f.env.p.CustomerID,
		uuid.Nil,
		[]commonaddress.Address{{Type: commonaddress.TypeEmail, Target: address}},
		poppyEmailSubject,
		poppyEmailText(f.env.p, code),
	)
	if errSend != nil {
		reason := poppyReason(errSend)
		refusedDestination := reason == poppyReasonEmailRejected
		result := poppymetrics.SMSFailed
		if refusedDestination {
			result = poppymetrics.EmailRefusedDestination
		}
		poppymetrics.EmailSend(result)
		log.Infof("Could not send the sign-in code. result: %s, reason: %s", result, reason)
		if refusedDestination {
			h.poppyReleaseNumber(ctx, limits)
		}
		if errRelease := release(false, nil); errRelease != nil {
			return nil, errRelease
		}
		if refusedDestination {
			return poppyEmailPage(f, typed, poppy.PageErrorEmailNotSupported), nil
		}

		return h.poppyFailedSend(f, resend), nil
	}

	poppymetrics.EmailSend(poppymetrics.SMSSent)
	log.Infof("Sent the sign-in code.")

	if err := release(false, func(flow *poppy.Flow) {
		flow.Step = poppy.FlowStepEmailCode
		flow.Email = address
		flow.Phone = ""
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
