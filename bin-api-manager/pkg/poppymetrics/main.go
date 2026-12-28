// Package poppymetrics holds the Prometheus metrics of Personal Agent Protocol (Poppy) that the
// routes and the service handler of bin-api-manager count.
//
// Every label value is one of a fixed list. Identifiers of configurations, agents and users are never
// labels.
package poppymetrics

import "github.com/prometheus/client_golang/prometheus"

const namespace = "api_manager"

// label values of the mode of a sign-in
const (
	ModeDirect = "direct"
	ModeDevice = "device"
)

// results of a send of a sign-in code
const (
	SMSSent             = "sent"
	SMSRefusedNumber    = "refused_number"
	SMSFailed           = "failed"
	SMSLimitUnavailable = "limit_unavailable"
)

// EmailRefusedDestination is the result of a send to an address that can not be emailed. The other
// results of an email send are those of a text message.
const EmailRefusedDestination = "refused_destination"

// limits that refuse a send of a sign-in code. An email code is counted under email_hour and
// email_day in place of the phone limits.
const (
	LimitEmailHour = "email_hour"
	LimitEmailDay  = "email_day"

	LimitResend      = "resend"
	LimitPhoneHour   = "phone_hour"
	LimitPhoneDay    = "phone_day"
	LimitAddressHour = "address_hour"
	LimitAddressDay  = "address_day"
	LimitConfigDay   = "config_day"
	LimitFlow        = "flow"
)

// results of the decision of a sign-in
const (
	SignInApproved = "approved"
	SignInDeclined = "declined"
	SignInFailed   = "failed"
)

// reasons of a request for an event stream that got none
const (
	StreamRejectedLimit    = "limit"
	StreamRejectedStopping = "stopping"
)

// other label values
const (
	None = "none"

	ScreenError = "error"

	ResultOK          = "ok"
	ResultIssued      = "issued"
	ResultRateLimited = "rate_limited"
	ResultBusy        = "busy"
	ResultError       = "error"

	GrantTypeAuthorizationCode = "authorization_code"
	GrantTypeDeviceCode        = "device_code"
	GrantTypeRefreshToken      = "refresh_token"
	GrantTypeOther             = "other"
)

var (
	smsSendTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_sms_send_total", Help: "Sends of Poppy sign-in codes by result."},
		[]string{"result"},
	)
	smsLimitTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_sms_limit_total", Help: "Sends of Poppy sign-in codes that a limit refused."},
		[]string{"limit"},
	)
	emailSendTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_email_send_total", Help: "Sends of Poppy sign-in codes by email by result."},
		[]string{"result"},
	)
	emailLimitTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_email_limit_total", Help: "Sends of Poppy sign-in codes by email that a limit refused."},
		[]string{"limit"},
	)
	signInPageTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_sign_in_page_total", Help: "Poppy sign-in pages served."},
		[]string{"mode", "screen", "error", "note"},
	)
	signInFlowTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_sign_in_flow_total", Help: "Poppy sign-in flows started."},
		[]string{"mode"},
	)
	signInTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_sign_in_total", Help: "Poppy sign-in decisions by result."},
		[]string{"mode", "result"},
	)
	tokenTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_token_total", Help: "Answers of the Poppy token endpoint."},
		[]string{"grant_type", "result"},
	)
	deviceAuthorizationTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_device_authorization_total", Help: "Answers of the Poppy device authorization endpoint."},
		[]string{"result"},
	)
	requestAuthTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_request_auth_total", Help: "Checks of the agent of Poppy conversation requests."},
		[]string{"result"},
	)
	eventStreamsOpen = prometheus.NewGauge(
		prometheus.GaugeOpts{Namespace: namespace, Name: "poppy_event_streams_open", Help: "Open Poppy event streams."},
	)
	eventStreamRejectedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_event_stream_rejected_total", Help: "Requests for a Poppy event stream that got none."},
		[]string{"reason"},
	)
)

func init() {
	prometheus.MustRegister(
		smsSendTotal,
		smsLimitTotal,
		emailSendTotal,
		emailLimitTotal,
		signInPageTotal,
		signInFlowTotal,
		signInTotal,
		tokenTotal,
		deviceAuthorizationTotal,
		requestAuthTotal,
		eventStreamsOpen,
		eventStreamRejectedTotal,
	)

	// these series exist from the start, so that an alert sees the first increase
	for _, v := range []string{SMSSent, SMSRefusedNumber, SMSFailed, SMSLimitUnavailable} {
		smsSendTotal.WithLabelValues(v)
	}
	for _, v := range []string{LimitResend, LimitPhoneHour, LimitPhoneDay, LimitAddressHour, LimitAddressDay, LimitConfigDay, LimitFlow} {
		smsLimitTotal.WithLabelValues(v)
	}
	for _, v := range []string{SMSSent, EmailRefusedDestination, SMSFailed, SMSLimitUnavailable} {
		emailSendTotal.WithLabelValues(v)
	}
	for _, v := range []string{LimitResend, LimitEmailHour, LimitEmailDay, LimitAddressHour, LimitAddressDay, LimitConfigDay, LimitFlow} {
		emailLimitTotal.WithLabelValues(v)
	}
}

// Mode returns the mode label of a sign-in.
func Mode(device bool) string {
	if device {
		return ModeDevice
	}

	return ModeDirect
}

func orNone(v string) string {
	if v == "" {
		return None
	}

	return v
}

// SMSSend counts a send of a sign-in code.
func SMSSend(result string) {
	smsSendTotal.WithLabelValues(result).Inc()
}

// SMSLimit counts a send that a limit refused.
func SMSLimit(limit string) {
	smsLimitTotal.WithLabelValues(limit).Inc()
}

// EmailSend counts a send of a sign-in code by email.
func EmailSend(result string) {
	emailSendTotal.WithLabelValues(result).Inc()
}

// EmailLimit counts an email send that a limit refused.
func EmailLimit(limit string) {
	emailLimitTotal.WithLabelValues(limit).Inc()
}

// SignInPage counts a sign-in page. An empty value is none.
func SignInPage(device bool, screen, pageError, note string) {
	signInPageTotal.WithLabelValues(Mode(device), orNone(screen), orNone(pageError), orNone(note)).Inc()
}

// SignInFlow counts a started sign-in flow.
func SignInFlow(device bool) {
	signInFlowTotal.WithLabelValues(Mode(device)).Inc()
}

// SignIn counts the decision of a sign-in.
func SignIn(device bool, result string) {
	signInTotal.WithLabelValues(Mode(device), result).Inc()
}

// Token counts an answer of the token endpoint.
func Token(grantType, result string) {
	tokenTotal.WithLabelValues(grantType, result).Inc()
}

// DeviceAuthorization counts an answer of the device authorization endpoint.
func DeviceAuthorization(result string) {
	deviceAuthorizationTotal.WithLabelValues(result).Inc()
}

// RequestAuth counts a check of the agent of a conversation request.
func RequestAuth(result string) {
	requestAuthTotal.WithLabelValues(result).Inc()
}

// StreamOpened counts an opened event stream.
func StreamOpened() {
	eventStreamsOpen.Inc()
}

// StreamClosed counts a closed event stream.
func StreamClosed() {
	eventStreamsOpen.Dec()
}

// StreamRejected counts a request for an event stream that got none.
func StreamRejected(reason string) {
	eventStreamRejectedTotal.WithLabelValues(reason).Inc()
}
