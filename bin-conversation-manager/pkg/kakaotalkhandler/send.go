package kakaotalkhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/account"
)

const sendPath = "/api/comm/v1/cstalk/plain"

const providerOK = "A000"

type sendRequest struct {
	UserKey   string `json:"userKey"`
	SenderKey string `json:"senderKey"`
	MsgType   string `json:"msgType"`
	Message   string `json:"message"`
	Ref       string `json:"ref"`
}

type sendResponse struct {
	Common struct {
		AuthCode string `json:"authCode"`
	} `json:"common"`
	Data struct {
		Code   string `json:"code"`
		MsgKey string `json:"msgKey"`
	} `json:"data"`
}

func providerUnavailable(detail string) error {
	return cerrors.Unavailable(commonoutline.ServiceNameConversationManager, ReasonProviderUnavailable, detail)
}

func sendRejected(detail string) error {
	return cerrors.FailedPrecondition(commonoutline.ServiceNameConversationManager, ReasonSendRejected, detail)
}

// Send sends the plain text message to the user of the counseling session and returns the dealer message key.
//
// The token, the sender key, the user key and the text are never written to a log or an error message.
func (h *kakaotalkHandler) Send(ctx context.Context, ac *account.Account, userKey string, text string, ref string) (string, error) {
	senderKey, err := senderKeyOf(ac)
	if err != nil || senderKey == "" || ac.Token == "" {
		return "", cerrors.FailedPrecondition(commonoutline.ServiceNameConversationManager, ReasonAccountInvalid, "The account is not usable for sending.")
	}

	body, err := json.Marshal(&sendRequest{
		UserKey:   userKey,
		SenderKey: senderKey,
		MsgType:   "TEXT",
		Message:   text,
		Ref:       ref,
	})
	if err != nil {
		return "", providerUnavailable("Could not build the request.")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+sendPath, bytes.NewReader(body))
	if err != nil {
		return "", providerUnavailable("Could not build the request.")
	}
	req.Header.Set("Authorization", "ApiKey "+ac.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	res, err := h.httpClient.Do(req)
	if err != nil {
		// the error text can carry the request url and is not needed by the caller.
		return "", providerUnavailable(fmt.Sprintf("The dealer request failed. err_type: %T", err))
	}
	defer func() { _ = res.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return "", providerUnavailable("Could not read the dealer response.")
	}

	switch {
	case res.StatusCode >= 500:
		return "", providerUnavailable(fmt.Sprintf("The dealer answered with an error. status: %d", res.StatusCode))
	case res.StatusCode >= 400:
		return "", sendRejected(fmt.Sprintf("The dealer rejected the request. status: %d", res.StatusCode))
	case res.StatusCode < 200 || res.StatusCode >= 300:
		return "", providerUnavailable(fmt.Sprintf("The dealer answered with an unexpected status. status: %d", res.StatusCode))
	}

	if len(data) > maxResponseBytes {
		return "", providerUnavailable("The dealer response is too large.")
	}

	var resp sendResponse
	if errUnmarshal := json.Unmarshal(data, &resp); errUnmarshal != nil {
		return "", providerUnavailable("The dealer response is not valid.")
	}

	if resp.Common.AuthCode != providerOK {
		return "", sendRejected(fmt.Sprintf("The dealer rejected the request. auth_code: %s", safeCode(resp.Common.AuthCode)))
	}
	if resp.Data.Code != providerOK {
		return "", sendRejected(fmt.Sprintf("The dealer rejected the message. code: %s", safeCode(resp.Data.Code)))
	}
	if resp.Data.MsgKey == "" {
		return "", sendRejected("The dealer answered without a message key.")
	}

	return resp.Data.MsgKey, nil
}

// safeCode returns the dealer result code only when it has the plain code shape, so that
// a hostile or broken answer cannot put arbitrary text into an error message.
func safeCode(code string) string {
	if len(code) == 0 || len(code) > 16 {
		return "unknown"
	}
	for _, r := range code {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '_':
		default:
			return "unknown"
		}
	}

	return code
}
