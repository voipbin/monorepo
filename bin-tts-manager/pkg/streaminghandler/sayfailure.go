package streaminghandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/smithy-go"
	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"monorepo/bin-tts-manager/internal/ttsconfig"
	"monorepo/bin-tts-manager/models/streaming"
)

// The reasons of tts_manager_say_failure_total. The set is closed: the label never carries the text
// of a provider answer. A new value needs a decision of the alert owner, because the alert rules
// are written against this list.
const (
	sayFailureReasonQuotaExceeded = "quota_exceeded" // the provider refuses for a limit (credits, rate, concurrency)
	sayFailureReasonAuthFailed    = "auth_failed"    // the provider refuses the credentials, or they are not available
	sayFailureReasonUnavailable   = "unavailable"    // the provider could not be reached or answered with a server error
	sayFailureReasonOther         = "other"          // any other failure
)

// sayFailureVendors and sayFailureReasons are the label values whose series are created at start.
var (
	sayFailureVendors = []streaming.VendorName{
		streaming.VendorNameElevenlabs,
		streaming.VendorNameGCP,
		streaming.VendorNameAWS,
		streaming.VendorNamePiper,
	}
	sayFailureReasons = []string{
		sayFailureReasonQuotaExceeded,
		sayFailureReasonAuthFailed,
		sayFailureReasonUnavailable,
		sayFailureReasonOther,
	}
)

// say_failure_total counts the say messages that failed because of the TTS provider, by vendor and
// reason. One failed message is counted once, however many signals it produced.
var promSayFailureTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Namespace: metricsNamespace,
		Name:      "say_failure_total",
		Help:      "Total number of streaming say messages that failed at the TTS provider, by vendor and reason.",
	},
	[]string{"vendor", "reason"},
)

// initSayFailureSeries creates every vendor x reason series with 0, so that the first failure is
// seen by increase() instead of being the first sample of a new series.
func initSayFailureSeries() {
	for _, vendor := range sayFailureVendors {
		for _, reason := range sayFailureReasons {
			promSayFailureTotal.WithLabelValues(string(vendor), reason).Add(0)
		}
	}
}

// reportSayFailure counts one failed say message of the vendor, if the failure of the current
// message of the streaming was not counted yet (Streaming.ClaimSayFailure). A nil streaming only
// happens in tests and is counted without the mark.
func reportSayFailure(st *streaming.Streaming, vendor streaming.VendorName, reason string) {
	if st != nil && !st.ClaimSayFailure() {
		return
	}

	promSayFailureTotal.WithLabelValues(string(vendor), reason).Inc()
}

// ctxDone tells whether the context of an operation is done: a cancel (SayStop, hang-up, request
// deadline) is never a provider failure.
func ctxDone(ctx context.Context) bool {
	return ctx != nil && ctx.Err() != nil
}

// classifyHTTPStatus maps the HTTP status of a provider answer to a reason.
func classifyHTTPStatus(code int) string {
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return sayFailureReasonAuthFailed
	case code == http.StatusPaymentRequired || code == http.StatusTooManyRequests:
		return sayFailureReasonQuotaExceeded
	case code == http.StatusRequestTimeout || code >= 500:
		return sayFailureReasonUnavailable
	default:
		return sayFailureReasonOther
	}
}

// isNetworkError tells whether the error comes from the network layer (dial, read, DNS, an HTTP
// client) or is a timeout. net.Error is not used on its own: a file error such as a missing
// credential file satisfies it too.
func isNetworkError(err error) bool {
	var opErr *net.OpError
	var dnsErr *net.DNSError
	var urlErr *url.Error

	return errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.As(err, &urlErr) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF)
}

// classifyInitError maps the failure of a vendor Init (connect, credentials) to a reason. The
// boolean is false when there is nothing to count: no error, or the cancel of the request.
func classifyInitError(vendor streaming.VendorName, err error) (string, bool) {
	if err == nil || errors.Is(err, context.Canceled) {
		return "", false
	}
	if errors.Is(err, ttsconfig.ErrKeyUnavailable) {
		return sayFailureReasonAuthFailed, true
	}

	switch vendor {
	case streaming.VendorNameElevenlabs:
		return classifyElevenlabsConnectError(err), true
	case streaming.VendorNameGCP:
		return classifyGCPError(err), true
	case streaming.VendorNameAWS:
		return classifyAWSError(err), true
	default:
		return sayFailureReasonOther, true
	}
}

// ===== ElevenLabs =====

// closeBadGateway is the WebSocket close code 1014, which gorilla has no name for.
const closeBadGateway = 1014

// elevenlabsHandshakeError is the refusal of the WebSocket handshake: the HTTP status of the answer
// and the error code of its JSON body, when there is one.
type elevenlabsHandshakeError struct {
	Status int
	Code   string
	Err    error
}

func (e *elevenlabsHandshakeError) Error() string { return e.Err.Error() }
func (e *elevenlabsHandshakeError) Unwrap() error { return e.Err }

// elevenlabsErrorCode returns the error code of an ElevenLabs JSON error body, either {"error": ...}
// (the WebSocket frames) or {"detail": {"status": ...}} (the HTTP answers). Only a short prefix is
// read and the result is used for the lookup only, never as a label.
func elevenlabsErrorCode(body io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(body, 4096))
	if err != nil {
		return ""
	}

	var v struct {
		Error  string          `json:"error"`
		Detail json.RawMessage `json:"detail"`
	}
	if errUnmarshal := json.Unmarshal(data, &v); errUnmarshal != nil {
		return ""
	}
	if v.Error != "" {
		return v.Error
	}

	var detail struct {
		Status string `json:"status"`
	}
	if errUnmarshal := json.Unmarshal(v.Detail, &detail); errUnmarshal != nil {
		return ""
	}
	return detail.Status
}

// classifyElevenlabsCode maps an ElevenLabs error code (the error field of a JSON frame) to a
// reason; an unknown code is other.
func classifyElevenlabsCode(code string) string {
	switch strings.ToLower(code) {
	case "quota_exceeded", "too_many_concurrent_requests":
		return sayFailureReasonQuotaExceeded
	case "invalid_api_key", "needs_authorization":
		return sayFailureReasonAuthFailed
	case "system_busy":
		return sayFailureReasonUnavailable
	default:
		return sayFailureReasonOther
	}
}

// classifyElevenlabsConnectError maps a failure of the WebSocket connect: the error code of the
// refusal first, then its HTTP status, then the network layer.
func classifyElevenlabsConnectError(err error) string {
	var he *elevenlabsHandshakeError
	if errors.As(err, &he) {
		if reason := classifyElevenlabsCode(he.Code); reason != sayFailureReasonOther {
			return reason
		}
		return classifyHTTPStatus(he.Status)
	}

	if isNetworkError(err) {
		return sayFailureReasonUnavailable
	}
	return sayFailureReasonOther
}

// classifyElevenlabsRead maps the error that ended the read of the ElevenLabs socket to a reason.
// count is false for what is not a failure of the provider: a nil error (the closed error channel),
// a normal close, and the closed connection that our own terminate leaves behind. ambiguous is true
// for a signal that can also mean that an idle connection was dropped (a network error that is not a
// close, close 1005, 1006, 1015); the caller counts it only after real text was sent.
// The text of the close is a secondary signal: 1008 is a policy violation in general (for example
// too many open contexts), not only the quota.
func classifyElevenlabsRead(err error) (reason string, count bool, ambiguous bool) {
	if err == nil {
		return "", false, false
	}
	if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
		return "", false, false
	}
	if errors.Is(err, net.ErrClosed) || strings.Contains(err.Error(), "use of closed network connection") {
		return "", false, false
	}

	var ce *websocket.CloseError
	if errors.As(err, &ce) {
		if strings.Contains(strings.ToLower(ce.Text), "quota") {
			return sayFailureReasonQuotaExceeded, true, false
		}

		switch ce.Code {
		case websocket.CloseNoStatusReceived, websocket.CloseAbnormalClosure, websocket.CloseTLSHandshake:
			return sayFailureReasonUnavailable, true, true
		case websocket.CloseInternalServerErr, websocket.CloseServiceRestart, websocket.CloseTryAgainLater, closeBadGateway:
			return sayFailureReasonUnavailable, true, false
		default:
			return sayFailureReasonOther, true, false
		}
	}

	return sayFailureReasonUnavailable, true, true
}

// ===== GCP =====

// grpcCode returns the gRPC code of the error; status.FromError unwraps wrapped errors. An error
// that carries no status has no code (false).
func grpcCode(err error) (codes.Code, bool) {
	if err == nil {
		return codes.OK, false
	}

	st, ok := status.FromError(err)
	if !ok {
		return codes.OK, false
	}

	return st.Code(), true
}

// classifyGRPCRefusal maps the gRPC code of a refusal of the provider to a reason. The boolean is
// false for every other code: OK, Canceled, and the codes the GCP stream ends with when it is idle
// for more than 5 seconds (not verified), which are normal and not a failure.
func classifyGRPCRefusal(err error) (string, bool) {
	code, ok := grpcCode(err)
	if !ok {
		return "", false
	}

	switch code {
	case codes.ResourceExhausted:
		return sayFailureReasonQuotaExceeded, true
	case codes.PermissionDenied, codes.Unauthenticated:
		return sayFailureReasonAuthFailed, true
	default:
		return "", false
	}
}

// classifyGCPError maps an error of the GCP connect or send to a reason. A Send that fails with
// io.EOF only tells that the stream ended; the status is on Recv.
func classifyGCPError(err error) string {
	if reason, ok := classifyGRPCRefusal(err); ok {
		return reason
	}
	if code, ok := grpcCode(err); ok && (code == codes.Unavailable || code == codes.DeadlineExceeded) {
		return sayFailureReasonUnavailable
	}
	if errors.Is(err, io.EOF) || isNetworkError(err) {
		return sayFailureReasonUnavailable
	}
	return sayFailureReasonOther
}

// ===== AWS =====

// classifyAWSError maps an error of AWS Polly to a reason: the error code of the API first, then the
// HTTP status of the answer, then the network layer.
func classifyAWSError(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "ThrottlingException", "TooManyRequestsException":
			return sayFailureReasonQuotaExceeded
		case "AccessDeniedException", "UnrecognizedClientException", "InvalidSignatureException", "ExpiredTokenException":
			return sayFailureReasonAuthFailed
		case "ServiceFailureException", "ServiceUnavailableException":
			return sayFailureReasonUnavailable
		}
	}

	var emptyCreds *credentials.StaticCredentialsEmptyError
	if errors.As(err, &emptyCreds) {
		return sayFailureReasonAuthFailed
	}

	var respErr interface{ HTTPStatusCode() int }
	if errors.As(err, &respErr) {
		if reason := classifyHTTPStatus(respErr.HTTPStatusCode()); reason != sayFailureReasonOther {
			return reason
		}
	}

	if isNetworkError(err) {
		return sayFailureReasonUnavailable
	}
	return sayFailureReasonOther
}

// ===== Piper =====

// piperStatusError is the answer of the local TTS with a status other than 200.
type piperStatusError struct {
	status int
}

func (e *piperStatusError) Error() string {
	return fmt.Sprintf("the local TTS answered with status %d", e.status)
}

// piperRequestError marks a request that could not be built: a local mistake, not the sidecar's. It
// keeps the text of the error it wraps.
type piperRequestError struct {
	err error
}

func (e *piperRequestError) Error() string { return e.err.Error() }
func (e *piperRequestError) Unwrap() error { return e.err }

var (
	// errPiperAudioTooLong marks an answer that is over the bound.
	errPiperAudioTooLong = errors.New("the local TTS audio is too long")
)

// classifyPiperError maps an error of the local TTS synthesis to a reason. Every answer that is not
// 200 and every failure to reach the sidecar or to read its answer is unavailable.
func classifyPiperError(err error) string {
	var requestErr *piperRequestError

	switch {
	case errors.As(err, &requestErr), errors.Is(err, errPiperAudioTooLong):
		return sayFailureReasonOther
	default:
		return sayFailureReasonUnavailable
	}
}
