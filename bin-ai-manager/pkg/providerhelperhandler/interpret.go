package providerhelperhandler

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sashabaranov/go-openai"
	"github.com/sirupsen/logrus"

	"monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-ai-manager/pkg/builderhandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// Interpret runs one interpretation.
//
// ORDER (as the Assistant Builder): key check, ValidateRequest, semaphore, daily counter, model call. A request
// that is invalid or refused for load is never counted. Everything from the counter on is counted, including a
// model failure.
//
// The returned error never carries the request, the model's answer or the provider's error text.
func (h *providerHelperHandler) Interpret(ctx context.Context, customerID uuid.UUID, req *providerhelper.InterpretRequest) (resp *providerhelper.InterpretResponse, err error) {
	start := time.Now()
	log := logrus.WithFields(logrus.Fields{
		"func":        "Interpret",
		"customer_id": customerID,
	})
	defer func() { promProviderHelperDuration.Observe(time.Since(start).Seconds()) }()

	configured, errKey := h.keyConfigured(ctx)
	if errKey != nil {
		log.WithError(errKey).Warn("Could not read the provider helper key.")
		return nil, h.fail(log, resultKeyError, cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonUnavailable, "the provider helper could not read its key, try again"))
	}
	if !configured {
		return nil, h.fail(log, resultUnavailable, cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonNotConfigured, "the provider helper is not available"))
	}

	if errValidate := providerhelper.ValidateRequest(req); errValidate != nil {
		return nil, h.fail(log, resultInvalidArgument, errValidate)
	}
	log = log.WithField("step_count", len(req.Steps))

	select {
	case h.sem <- struct{}{}:
	default:
		return nil, h.fail(log, resultBusy, cerrors.ResourceExhausted(commonoutline.ServiceNameAIManager, providerhelper.ReasonBusy, "the provider helper is busy, try again shortly"))
	}
	defer func() { <-h.sem }()

	count, errCount := h.cache.ProviderHelperCountIncr(ctx, customerID, dailyWindow)
	if errCount != nil {
		// Fail closed: an unmetered helper is unbounded platform spend. The cache error text is not carried on.
		log.WithField("error_kind", "counter").Error("Could not count the provider helper call.")
		return nil, h.fail(log, resultUnavailable, cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonUnavailable, "the provider helper is not available"))
	}
	if count > int64(h.opts.DailyLimit) {
		return nil, h.fail(log, resultDailyLimit, cerrors.ResourceExhausted(commonoutline.ServiceNameAIManager, providerhelper.ReasonDailyLimit, "the daily limit of the provider helper has been reached"))
	}

	content, errCall := h.callModel(ctx, req)
	if errCall != nil {
		return nil, h.mapError(log, errCall)
	}

	parsed, errParse := parseAnswer(content)
	if errParse != nil {
		return nil, h.fail(log, resultInvalidResponse, invalidResponse())
	}
	res, errCheck := providerhelper.ValidateResponse(req, parsed)
	if errCheck != nil {
		return nil, h.fail(log, resultInvalidResponse, invalidResponse())
	}

	promProviderHelperTotal.WithLabelValues(resultOK).Inc()
	log.WithField("suggestion_count", len(res.Suggestions)).Debug("Finished the provider helper call.")
	return res, nil
}

// errTruncated and errEmpty are internal markers; they carry no model text.
var (
	errTruncated = errors.New("providerhelper: response truncated")
	errEmpty     = errors.New("providerhelper: empty response")
)

// callModel makes the single model call and returns the answer text.
func (h *providerHelperHandler) callModel(ctx context.Context, req *providerhelper.InterpretRequest) (string, error) {
	if h.sender == nil {
		return "", errors.New("providerhelper: sender is nil")
	}
	msgs, err := buildMessages(SystemPrompt, req)
	if err != nil {
		return "", err
	}
	chatReq := &openai.ChatCompletionRequest{
		Model:          h.cfg.Model,
		MaxTokens:      h.cfg.MaxOutputTokens,
		Messages:       msgs,
		ResponseFormat: &openai.ChatCompletionResponseFormat{Type: openai.ChatCompletionResponseFormatTypeJSONObject},
	}
	if h.cfg.ReasoningEffort != "" {
		chatReq.ReasoningEffort = h.cfg.ReasoningEffort
	}

	callCtx := ctx
	if h.cfg.LLMTimeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, h.cfg.LLMTimeout)
		defer cancel()
	}

	resp, err := h.sender.SendOnce(callCtx, chatReq)
	if err != nil {
		if errors.Is(err, builderhandler.ErrKeyUnavailable) {
			return "", builderhandler.ErrKeyUnavailable
		}
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return "", builderhandler.ErrTimeout
		}
		return "", &builderhandler.LLMError{Code: builderhandler.ClassifyLLMError(err)}
	}
	if resp == nil || len(resp.Choices) == 0 {
		return "", errEmpty
	}
	choice := resp.Choices[0]
	if choice.FinishReason == openai.FinishReasonLength {
		return "", errTruncated
	}
	return choice.Message.Content, nil
}

func invalidResponse() error {
	return cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonResponseInvalid, "the provider helper gave an unusable answer, try again")
}

func timeoutError() error {
	return cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonTimeout, "the provider helper took too long, try again")
}

// mapError turns a model call error into the reasons of the helper. Only fixed words reach the log.
func (h *providerHelperHandler) mapError(log *logrus.Entry, err error) error {
	var llm *builderhandler.LLMError
	switch {
	case errors.Is(err, builderhandler.ErrKeyUnavailable):
		log.Warn("Could not read the provider helper key.")
		return h.fail(log, resultKeyError, cerrors.Unavailable(commonoutline.ServiceNameAIManager, providerhelper.ReasonUnavailable, "the provider helper could not read its key, try again"))

	case errors.Is(err, builderhandler.ErrTimeout):
		return h.fail(log, resultTimeout, timeoutError())

	case errors.As(err, &llm):
		log = log.WithField("llm_error", llm.Code)
		switch llm.Code {
		case "timeout":
			return h.fail(log, resultTimeout, timeoutError())
		case "auth":
			// The platform's own key was refused, so every customer is affected.
			log.Error("The provider helper's model provider refused the platform key.")
		}
		return h.fail(log, resultLLMError, invalidResponse())

	case errors.Is(err, errTruncated), errors.Is(err, errEmpty):
		return h.fail(log, resultInvalidResponse, invalidResponse())

	default:
		// Programming errors (nil sender, marshal). Do not carry the error text.
		return h.fail(log, resultLLMError, cerrors.Internal(commonoutline.ServiceNameAIManager, providerhelper.ReasonUnavailable, "the provider helper failed"))
	}
}

// fail counts the result, logs it without any input, and returns the error.
func (h *providerHelperHandler) fail(log *logrus.Entry, result string, err error) error {
	promProviderHelperTotal.WithLabelValues(result).Inc()
	log.WithField("result", result).Info("The provider helper call did not succeed.")
	return err
}
