package engine_openai_handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/cenkalti/backoff"
	"github.com/sashabaranov/go-openai"
)

func (h *engineOpenaiHandler) Send(ctx context.Context, req *openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
	return h.send(ctx, req)
}

// send resolves the key once, before the first attempt, and the retries use the client built with
// it. The backoff does not take a context, so a request that started before a key rotation keeps
// the old key for up to its one minute of retries; the next call uses the new key. A 4xx other
// than 408 and 429 is not retried: its error is returned at once, as the client made it.
func (h *engineOpenaiHandler) send(ctx context.Context, req *openai.ChatCompletionRequest) (*openai.ChatCompletionResponse, error) {
	client, err := h.newClient(ctx)
	if err != nil {
		return nil, err
	}

	expBackoff := backoff.NewExponentialBackOff()
	expBackoff.InitialInterval = 1 * time.Second
	expBackoff.MaxInterval = 10 * time.Second
	expBackoff.MaxElapsedTime = 1 * time.Minute

	var resp openai.ChatCompletionResponse
	operation := func() error {
		var errOp error
		resp, errOp = client.CreateChatCompletion(ctx, *req)
		if errOp != nil && isPermanentError(errOp) {
			return backoff.Permanent(errOp)
		}
		return errOp
	}

	if errRetry := backoff.Retry(operation, expBackoff); errRetry != nil {
		return nil, errRetry
	}

	return &resp, nil
}

// isPermanentError reports whether the provider answered with a status that a retry of the same
// request can not change: a 4xx other than 408 and 429. The status of a RequestError is read
// first, because it can wrap an APIError that carries no status. An error without a status (the
// network, a response that could not be read) is not permanent.
func isPermanentError(err error) bool {
	var status int
	var reqErr *openai.RequestError
	var apiErr *openai.APIError
	switch {
	case errors.As(err, &reqErr):
		status = reqErr.HTTPStatusCode
	case errors.As(err, &apiErr):
		status = apiErr.HTTPStatusCode
	}

	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}
