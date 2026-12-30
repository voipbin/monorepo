package servicehandler

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/sirupsen/logrus"

	hmhook "monorepo/bin-hook-manager/models/hook"
	"monorepo/bin-hook-manager/pkg/hookpath"
)

// Conversation handles message receive for conversation
func (h *serviceHandler) Conversation(ctx context.Context, r *http.Request) (string, error) {
	log := logrus.WithFields(
		logrus.Fields{
			"func": "Conversation",
		},
	)

	data := []byte{}
	if r.Body != nil {
		var err error
		data, err = io.ReadAll(r.Body)
		if err != nil {
			return "", fmt.Errorf("could not read request body: %w", err)
		}
	}

	// Only the path and query are sent. The host is not used downstream, and joining it in front of
	// the path makes the string unparsable when the Host header carries a port (for example, an
	// upstream address forwarded by a reverse proxy).
	req := &hmhook.Hook{
		ReceivedURI:       r.URL.RequestURI(),
		ReceivedData:      data,
		ReceivedMethod:    r.Method,
		ReceivedSignature: webhookSignature(r),
	}

	// the received uri and the body can hold the webhook secret and customer messages, so neither is logged.
	log.WithFields(logrus.Fields{
		"method":   r.Method,
		"path":     hookpath.Redact(r.URL.Path),
		"data_len": len(data),
	}).Debugf("Sending a hook message.")

	if r.Method == http.MethodGet {
		challenge, err := h.reqHandler.ConversationV1HookGet(ctx, req)
		if err != nil {
			return "", fmt.Errorf("could not send the hook get: %w", err)
		}
		return challenge, nil
	}

	if err := h.reqHandler.ConversationV1Hook(ctx, req); err != nil {
		return "", fmt.Errorf("could not send the hook: %w", err)
	}

	return "", nil
}

// webhookSignature returns the signature header of a conversation webhook: the one of Meta
// (WhatsApp), else the one of LINE. It is only forwarded; the receiving service verifies it with
// the secret of the account.
func webhookSignature(r *http.Request) string {
	if res := r.Header.Get("X-Hub-Signature-256"); res != "" {
		return res
	}

	return r.Header.Get("X-Line-Signature")
}
