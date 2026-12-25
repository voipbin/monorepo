package embedder

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"google.golang.org/genai"
)

// ErrUnusableResponse is returned when the provider answered but the answer holds no usable vector.
var ErrUnusableResponse = errors.New("unusable embedding response")

// IsRateLimited reports whether the provider refused the call because of its quota.
func IsRateLimited(err error) bool {
	var apiErr genai.APIError
	return errors.As(err, &apiErr) && apiErr.Code == http.StatusTooManyRequests
}

// IsRetryable reports whether the same call may succeed later: rate limit, request timeout,
// server error or a transport error.
func IsRetryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrUnusableResponse) {
		return false
	}

	var apiErr genai.APIError
	if !errors.As(err, &apiErr) {
		return true
	}

	return apiErr.Code == http.StatusTooManyRequests || apiErr.Code == http.StatusRequestTimeout || apiErr.Code >= http.StatusInternalServerError
}

// IsRequestError reports whether the failure comes from the request itself, so repeating it is
// not expected to help.
func IsRequestError(err error) bool {
	if errors.Is(err, ErrUnusableResponse) {
		return true
	}

	var apiErr genai.APIError
	if !errors.As(err, &apiErr) {
		return false
	}

	return apiErr.Code >= http.StatusBadRequest && apiErr.Code < http.StatusInternalServerError && !IsRetryable(err)
}

// Describe returns a log safe description of err. The message of an API error is left out
// because the provider may repeat parts of the input in it.
func Describe(err error) string {
	if err == nil {
		return ""
	}

	var apiErr genai.APIError
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("api error. code: %d, status: %s", apiErr.Code, apiErr.Status)
	}

	return err.Error()
}
