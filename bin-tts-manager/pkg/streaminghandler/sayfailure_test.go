package streaminghandler

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"testing"

	"github.com/aws/smithy-go"
	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"monorepo/bin-tts-manager/internal/ttsconfig"
	"monorepo/bin-tts-manager/models/streaming"
)

// sayFailureKey is the key of one series in a snapshot.
func sayFailureKey(vendor streaming.VendorName, reason string) string {
	return string(vendor) + "/" + reason
}

// snapshotSayFailures reads the counter of every vendor x reason series. The counter is global, so a
// test compares a snapshot with the state after the action.
func snapshotSayFailures() map[string]float64 {
	res := map[string]float64{}
	for _, vendor := range sayFailureVendors {
		for _, reason := range sayFailureReasons {
			res[sayFailureKey(vendor, reason)] = testutil.ToFloat64(promSayFailureTotal.WithLabelValues(string(vendor), reason))
		}
	}

	return res
}

// expectSayFailures fails when a series changed in any other way than want (key to increase).
func expectSayFailures(t *testing.T, before map[string]float64, want map[string]float64) {
	t.Helper()

	after := snapshotSayFailures()
	for key, b := range before {
		if got := after[key] - b; got != want[key] {
			t.Errorf("Wrong match. series %s. expect increase: %v, got: %v", key, want[key], got)
		}
	}
}

func Test_sayFailureSeries(t *testing.T) {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("could not gather: %v", err)
	}

	found := false
	for _, family := range families {
		if family.GetName() != "tts_manager_say_failure_total" {
			continue
		}
		found = true

		if got := len(family.GetMetric()); got != 16 {
			t.Errorf("Wrong match. expect: 16 series, got: %d", got)
		}

		seen := map[string]bool{}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if len(labels) != 2 {
				t.Errorf("Wrong match. expect: the labels vendor and reason, got: %v", labels)
			}
			seen[labels["vendor"]+"/"+labels["reason"]] = true
		}

		for _, vendor := range []string{"elevenlabs", "gcp", "aws", "piper"} {
			for _, reason := range []string{"quota_exceeded", "auth_failed", "unavailable", "other"} {
				if !seen[vendor+"/"+reason] {
					t.Errorf("Wrong match. series %s/%s does not exist", vendor, reason)
				}
			}
		}
	}

	if !found {
		t.Fatal("Wrong match. the metric tts_manager_say_failure_total is not registered")
	}
}

func Test_initSayFailureSeries(t *testing.T) {
	// a fresh vector: the initialization must create every series with 0 and count nothing
	original := promSayFailureTotal
	defer func() { promSayFailureTotal = original }()

	promSayFailureTotal = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "x_total"}, []string{"vendor", "reason"})
	initSayFailureSeries()

	if got := testutil.CollectAndCount(promSayFailureTotal); got != 16 {
		t.Errorf("Wrong match. expect: 16 series, got: %d", got)
	}
	for key, value := range snapshotSayFailures() {
		if value != 0 {
			t.Errorf("Wrong match. series %s. expect: 0, got: %v", key, value)
		}
	}
}

func Test_reportSayFailure(t *testing.T) {
	idA := uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000a1")
	idB := uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000b2")

	t.Run("one count per message", func(t *testing.T) {
		before := snapshotSayFailures()
		st := &streaming.Streaming{}
		st.SetMessageID(idA)

		reportSayFailure(st, streaming.VendorNamePiper, sayFailureReasonUnavailable)
		reportSayFailure(st, streaming.VendorNamePiper, sayFailureReasonUnavailable)
		st.SetMessageID(idB)
		reportSayFailure(st, streaming.VendorNamePiper, sayFailureReasonOther)

		expectSayFailures(t, before, map[string]float64{"piper/unavailable": 1, "piper/other": 1})
	})

	t.Run("nil message counts every failure", func(t *testing.T) {
		before := snapshotSayFailures()
		st := &streaming.Streaming{}

		reportSayFailure(st, streaming.VendorNameAWS, sayFailureReasonOther)
		reportSayFailure(st, streaming.VendorNameAWS, sayFailureReasonOther)

		expectSayFailures(t, before, map[string]float64{"aws/other": 2})
	})

	t.Run("nil streaming counts", func(t *testing.T) {
		before := snapshotSayFailures()

		reportSayFailure(nil, streaming.VendorNameGCP, sayFailureReasonAuthFailed)

		expectSayFailures(t, before, map[string]float64{"gcp/auth_failed": 1})
	})
}

func Test_classifyHTTPStatus(t *testing.T) {
	tests := map[int]string{
		401: sayFailureReasonAuthFailed,
		403: sayFailureReasonAuthFailed,
		402: sayFailureReasonQuotaExceeded,
		429: sayFailureReasonQuotaExceeded,
		408: sayFailureReasonUnavailable,
		500: sayFailureReasonUnavailable,
		503: sayFailureReasonUnavailable,
		400: sayFailureReasonOther,
		404: sayFailureReasonOther,
		422: sayFailureReasonOther,
	}
	for code, want := range tests {
		if got := classifyHTTPStatus(code); got != want {
			t.Errorf("Wrong match. status %d. expect: %s, got: %s", code, want, got)
		}
	}
}

func Test_classifyElevenlabsCode(t *testing.T) {
	tests := map[string]string{
		"quota_exceeded":               sayFailureReasonQuotaExceeded,
		"QUOTA_EXCEEDED":               sayFailureReasonQuotaExceeded,
		"too_many_concurrent_requests": sayFailureReasonQuotaExceeded,
		"invalid_api_key":              sayFailureReasonAuthFailed,
		"needs_authorization":          sayFailureReasonAuthFailed,
		"system_busy":                  sayFailureReasonUnavailable,
		"voice_not_found":              sayFailureReasonOther,
		"some text the server made up": sayFailureReasonOther,
		"":                             sayFailureReasonOther,
	}
	for code, want := range tests {
		if got := classifyElevenlabsCode(code); got != want {
			t.Errorf("Wrong match. code %q. expect: %s, got: %s", code, want, got)
		}
	}
}

func Test_classifyElevenlabsRead(t *testing.T) {
	closeErr := func(code int, text string) error { return &websocket.CloseError{Code: code, Text: text} }

	tests := []struct {
		name string
		err  error

		wantReason    string
		wantCount     bool
		wantAmbiguous bool
	}{
		{"nil error of the closed channel", nil, "", false, false},
		{"normal closure", closeErr(websocket.CloseNormalClosure, "bye"), "", false, false},
		{"going away", closeErr(websocket.CloseGoingAway, ""), "", false, false},
		{"closed connection of our own terminate", fmt.Errorf("read tcp: %w", net.ErrClosed), "", false, false},
		{"closed connection of our own terminate (sentinel only)", net.ErrClosed, "", false, false},
		{"closed connection text", errors.New("read tcp 203.0.113.1: use of closed network connection"), "", false, false},
		{"quota text", closeErr(websocket.ClosePolicyViolation, "This request exceeds your Quota"), sayFailureReasonQuotaExceeded, true, false},
		{"policy violation with unknown text", closeErr(websocket.ClosePolicyViolation, "Maximum simultaneous contexts exceeded"), sayFailureReasonOther, true, false},
		{"policy violation without text", closeErr(websocket.ClosePolicyViolation, ""), sayFailureReasonOther, true, false},
		{"internal error", closeErr(websocket.CloseInternalServerErr, ""), sayFailureReasonUnavailable, true, false},
		{"service restart", closeErr(websocket.CloseServiceRestart, ""), sayFailureReasonUnavailable, true, false},
		{"try again later", closeErr(websocket.CloseTryAgainLater, ""), sayFailureReasonUnavailable, true, false},
		{"bad gateway", closeErr(closeBadGateway, ""), sayFailureReasonUnavailable, true, false},
		{"no status", closeErr(websocket.CloseNoStatusReceived, ""), sayFailureReasonUnavailable, true, true},
		{"abnormal closure", closeErr(websocket.CloseAbnormalClosure, "unexpected EOF"), sayFailureReasonUnavailable, true, true},
		{"tls handshake", closeErr(websocket.CloseTLSHandshake, ""), sayFailureReasonUnavailable, true, true},
		{"protocol error", closeErr(websocket.CloseProtocolError, ""), sayFailureReasonOther, true, false},
		{"wrapped close error", errors.Wrap(closeErr(websocket.ClosePolicyViolation, "quota"), "read"), sayFailureReasonQuotaExceeded, true, false},
		{"network error", errors.New("read: connection reset by peer"), sayFailureReasonUnavailable, true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, count, ambiguous := classifyElevenlabsRead(tt.err)
			if reason != tt.wantReason || count != tt.wantCount || ambiguous != tt.wantAmbiguous {
				t.Errorf("Wrong match. expect: %q %v %v, got: %q %v %v", tt.wantReason, tt.wantCount, tt.wantAmbiguous, reason, count, ambiguous)
			}
		})
	}
}

func Test_classifyElevenlabsConnectError(t *testing.T) {
	handshake := func(statusCode int, code string) error {
		return errors.Wrap(&elevenlabsHandshakeError{Status: statusCode, Code: code, Err: websocket.ErrBadHandshake}, "failed to connect")
	}

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"body code wins over the status", handshake(401, "quota_exceeded"), sayFailureReasonQuotaExceeded},
		{"401 without a code", handshake(401, ""), sayFailureReasonAuthFailed},
		{"401 with an unknown code", handshake(401, "something_else"), sayFailureReasonAuthFailed},
		{"403", handshake(403, ""), sayFailureReasonAuthFailed},
		{"429", handshake(429, ""), sayFailureReasonQuotaExceeded},
		{"503", handshake(503, ""), sayFailureReasonUnavailable},
		{"404", handshake(404, ""), sayFailureReasonOther},
		{"dial error", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, sayFailureReasonUnavailable},
		{"deadline", context.DeadlineExceeded, sayFailureReasonUnavailable},
		{"nothing known", errors.New("the elevenlabs key supplier is not set"), sayFailureReasonOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyElevenlabsConnectError(tt.err); got != tt.want {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.want, got)
			}
		})
	}
}

func Test_elevenlabsErrorCode(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"frame error", `{"error":"quota_exceeded"}`, "quota_exceeded"},
		{"http detail object", `{"detail":{"status":"invalid_api_key","message":"x"}}`, "invalid_api_key"},
		{"detail string", `{"detail":"Not authorized"}`, ""},
		{"detail array of a 422", `{"detail":[{"loc":["body"],"msg":"x"}]}`, ""},
		{"truncated json", `{"detail":{"status":"quota_exc`, ""},
		{"not json", `refused`, ""},
		{"empty", ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := elevenlabsErrorCode(strings.NewReader(tt.body)); got != tt.want {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.want, got)
			}
		})
	}
}

func Test_classifyGCP(t *testing.T) {
	grpcErr := func(code codes.Code) error { return status.Error(code, "text of the server") }

	t.Run("recv refusals", func(t *testing.T) {
		tests := []struct {
			name   string
			err    error
			want   string
			counts bool
		}{
			{"resource exhausted", grpcErr(codes.ResourceExhausted), sayFailureReasonQuotaExceeded, true},
			{"permission denied", grpcErr(codes.PermissionDenied), sayFailureReasonAuthFailed, true},
			{"unauthenticated", grpcErr(codes.Unauthenticated), sayFailureReasonAuthFailed, true},
			{"wrapped", errors.Wrap(grpcErr(codes.ResourceExhausted), "recv"), sayFailureReasonQuotaExceeded, true},
			{"unavailable is not a refusal on recv", grpcErr(codes.Unavailable), "", false},
			{"idle end code", grpcErr(codes.Aborted), "", false},
			{"out of range", grpcErr(codes.OutOfRange), "", false},
			{"canceled", grpcErr(codes.Canceled), "", false},
			{"eof", io.EOF, "", false},
			{"context canceled", context.Canceled, "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, counts := classifyGRPCRefusal(tt.err)
				if got != tt.want || counts != tt.counts {
					t.Errorf("Wrong match. expect: %q %v, got: %q %v", tt.want, tt.counts, got, counts)
				}
			})
		}
	})

	t.Run("say add and init", func(t *testing.T) {
		tests := []struct {
			name string
			err  error
			want string
		}{
			{"resource exhausted", grpcErr(codes.ResourceExhausted), sayFailureReasonQuotaExceeded},
			{"wrapped permission denied", errors.Wrap(grpcErr(codes.PermissionDenied), "send"), sayFailureReasonAuthFailed},
			{"unavailable", grpcErr(codes.Unavailable), sayFailureReasonUnavailable},
			{"deadline", grpcErr(codes.DeadlineExceeded), sayFailureReasonUnavailable},
			{"send eof", errors.Wrap(io.EOF, "failed to send text"), sayFailureReasonUnavailable},
			{"network", &net.OpError{Op: "dial", Err: errors.New("refused")}, sayFailureReasonUnavailable},
			{"invalid argument", grpcErr(codes.InvalidArgument), sayFailureReasonOther},
			{"credentials error", errors.New("could not find default credentials"), sayFailureReasonOther},
			{"missing credential file", errors.Wrap(&fs.PathError{Op: "open", Path: "adc.json", Err: fs.ErrNotExist}, "could not create GCP TTS client"), sayFailureReasonOther},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := classifyGCPError(tt.err); got != tt.want {
					t.Errorf("Wrong match. expect: %s, got: %s", tt.want, got)
				}
			})
		}
	})
}

type fakeHTTPStatusError struct{ code int }

func (e *fakeHTTPStatusError) Error() string       { return "response error" }
func (e *fakeHTTPStatusError) HTTPStatusCode() int { return e.code }

func Test_classifyAWSError(t *testing.T) {
	api := func(code string) error { return &smithy.GenericAPIError{Code: code, Message: "text of the server"} }

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"throttling", api("ThrottlingException"), sayFailureReasonQuotaExceeded},
		{"too many requests", api("TooManyRequestsException"), sayFailureReasonQuotaExceeded},
		{"access denied", api("AccessDeniedException"), sayFailureReasonAuthFailed},
		{"unrecognized client", api("UnrecognizedClientException"), sayFailureReasonAuthFailed},
		{"signature", api("InvalidSignatureException"), sayFailureReasonAuthFailed},
		{"expired token", api("ExpiredTokenException"), sayFailureReasonAuthFailed},
		{"service failure", api("ServiceFailureException"), sayFailureReasonUnavailable},
		{"service unavailable", api("ServiceUnavailableException"), sayFailureReasonUnavailable},
		{"wrapped code", errors.Wrap(api("ThrottlingException"), "synth"), sayFailureReasonQuotaExceeded},
		{"unknown code without a status", api("TextLengthExceededException"), sayFailureReasonOther},
		{"http 403", &fakeHTTPStatusError{403}, sayFailureReasonAuthFailed},
		{"http 429", &fakeHTTPStatusError{429}, sayFailureReasonQuotaExceeded},
		{"http 500", &fakeHTTPStatusError{500}, sayFailureReasonUnavailable},
		{"http 400", &fakeHTTPStatusError{400}, sayFailureReasonOther},
		{"network", &net.OpError{Op: "dial", Err: errors.New("refused")}, sayFailureReasonUnavailable},
		{"unexpected eof of the stream", io.ErrUnexpectedEOF, sayFailureReasonUnavailable},
		{"anything else", errors.New("boom"), sayFailureReasonOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyAWSError(tt.err); got != tt.want {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.want, got)
			}
		})
	}
}

func Test_classifyPiperError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"status 503", &piperStatusError{status: 503}, sayFailureReasonUnavailable},
		{"status 400", errors.Wrap(&piperStatusError{status: 400}, "failed"), sayFailureReasonUnavailable},
		{"connection failure", errors.New("could not call the local TTS"), sayFailureReasonUnavailable},
		{"request could not be built", &piperRequestError{err: errors.New("bad url")}, sayFailureReasonOther},
		{"audio too long", errPiperAudioTooLong, sayFailureReasonOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyPiperError(tt.err); got != tt.want {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.want, got)
			}
		})
	}
}

func Test_classifyInitError(t *testing.T) {
	halfPair := errors.Wrap(fmt.Errorf("%w: %w", ttsconfig.ErrKeyUnavailable, ttsconfig.ErrAWSPairIncomplete), "create")

	tests := []struct {
		name      string
		vendor    streaming.VendorName
		err       error
		want      string
		wantCount bool
	}{
		{"no error", streaming.VendorNameAWS, nil, "", false},
		{"canceled request", streaming.VendorNameElevenlabs, errors.Wrap(context.Canceled, "init"), "", false},
		{"half aws key pair", streaming.VendorNameAWS, halfPair, sayFailureReasonAuthFailed, true},
		{"elevenlabs refused handshake", streaming.VendorNameElevenlabs, errors.Wrap(&elevenlabsHandshakeError{Status: 429, Err: websocket.ErrBadHandshake}, "connect"), sayFailureReasonQuotaExceeded, true},
		{"elevenlabs without a supplier", streaming.VendorNameElevenlabs, errors.New("the elevenlabs key supplier is not set"), sayFailureReasonOther, true},
		{"gcp unavailable", streaming.VendorNameGCP, errors.Wrap(status.Error(codes.Unavailable, ""), "connect"), sayFailureReasonUnavailable, true},
		{"gcp credentials", streaming.VendorNameGCP, errors.New("could not create GCP TTS client"), sayFailureReasonOther, true},
		{"aws other", streaming.VendorNameAWS, errors.New("failed to create AWS config"), sayFailureReasonOther, true},
		{"piper without an endpoint", streaming.VendorNamePiper, errors.New("the local TTS endpoint is not configured"), sayFailureReasonOther, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, count := classifyInitError(tt.vendor, tt.err)
			if got != tt.want || count != tt.wantCount {
				t.Errorf("Wrong match. expect: %q %v, got: %q %v", tt.want, tt.wantCount, got, count)
			}
		})
	}
}
