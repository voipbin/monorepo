package conversationhandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"
)

// Hook handles hooked event
func (h *conversationHandler) Hook(ctx context.Context, uri string, method string, signature string, data []byte) error {
	// the body can hold customer messages, so only its length is logged.
	log := logrus.WithFields(logrus.Fields{
		"func":     "Hook",
		"data_len": len(data),
	})

	// "/v1.0/conversation/accounts/<account_id>[?query]" (path and query only; the host is not part of the uri)
	u, err := url.Parse(uri)
	if err != nil {
		// the url.Error carries the whole uri, which can include a verify token. Do not wrap it.
		log.Debugf("Could not parse the hook uri.")
		return fmt.Errorf("could not parse the hook uri")
	}

	// /v1.0/conversation/accounts/<account_id>
	tmpVals := strings.Split(u.Path, "/")
	if len(tmpVals) < 5 {
		log.Debugf("Wrong hook request. Could not get customerID.")
		return fmt.Errorf("no customer info found")
	}
	accountID := uuid.FromStringOrNil(tmpVals[4])

	// the path of a KakaoTalk hook carries the webhook secret, so only the part up to the account id is logged.
	log = log.WithField("uri_path", strings.Join(tmpVals[:5], "/"))
	log.Debugf("Hook detail. account_id: %s", accountID)

	// the KakaoTalk hook is told apart by its path, before the account is loaded, so that an
	// account lookup failure can be answered as such.
	kakaotalk := isKakaoTalkPath(tmpVals)

	// get account info
	ac, err := h.accountHandler.Get(ctx, accountID)
	if err != nil {
		log.Errorf("Could not get account info. err: %v", err)
		if kakaotalk {
			return kakaotalkAccountError(err)
		}
		return errors.Wrap(err, "could not get account info")
	}

	if kakaotalk && ac.Type != account.TypeKakaoTalk {
		log.Errorf("The kakaotalk path of a wrong account type. account_type: %s", ac.Type)
		return kakaotalkUnauthenticated()
	}

	switch ac.Type {
	case account.TypeLine:
		// line message
		if errEvent := h.hookLine(ctx, ac, data, signature); errEvent != nil {
			log.Errorf("Could not handle the event type line. err: %v", errEvent)
			return errEvent
		}

	case account.TypeWhatsApp:
		if errHook := h.hookWhatsApp(ctx, ac, data, signature); errHook != nil {
			log.Errorf("Could not handle WhatsApp hook. err: %v", errHook)
			return errHook
		}

	case account.TypeKakaoTalk:
		if errHook := h.hookKakaoTalk(ctx, ac, tmpVals[5:], data); errHook != nil {
			log.Errorf("Could not handle KakaoTalk hook. err: %v", errHook)
			return errHook
		}

	default:
		log.Errorf("Unsupported account type. account_type: %s", ac.Type)
		return fmt.Errorf("unsupported account type. account_type: %s", ac.Type)
	}

	return nil
}

// isKakaoTalkPath returns true when the path segments hold the "cstalk" segment after the account id.
// The path is the decoded path, and empty segments are ignored. The same rule is in hook-manager (hookpath.IsKakaoTalk). Change both together.
func isKakaoTalkPath(segments []string) bool {
	if len(segments) < 6 {
		return false
	}
	for _, s := range segments[5:] {
		if s == kakaotalkPathSegment {
			return true
		}
	}

	return false
}

// hookWhatsApp handles the WhatsApp type of hook message
func (h *conversationHandler) hookWhatsApp(ctx context.Context, ac *account.Account, data []byte, signature string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "hookWhatsApp",
		"account_id": ac.ID,
	})

	results, err := h.whatsappHandler.Hook(ctx, ac, data, signature)
	if err != nil {
		log.Errorf("Could not parse WhatsApp message. err: %v", err)
		return err
	}

	for _, r := range results {
		if r.Conversation == nil || r.Message == nil {
			continue
		}
		mode := h.getExecuteMode(r.Conversation)
		switch mode {
		case ExecuteModeAgent:
			if errAgent := h.runExecuteModeAgent(ctx, r.Conversation, r.Message); errAgent != nil {
				return errors.Wrapf(errAgent, "could not run agent mode. account_id: %s", ac.ID)
			}
		case ExecuteModeFlow:
			if errFlow := h.runExecuteModeFlow(ctx, r.Conversation, r.Message); errFlow != nil {
				return errors.Wrapf(errFlow, "could not run flow mode. account_id: %s", ac.ID)
			}
		case ExecuteModeNone:
			// no-op
		default:
			return fmt.Errorf("unknown execute mode: %s", mode)
		}
	}
	return nil
}

// HookVerify handles WhatsApp webhook verification challenge
func (h *conversationHandler) HookVerify(ctx context.Context, uri string, mode string, verifyToken string, challenge string) (string, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "HookVerify",
	})

	// Parse account_id from URI path: /v1.0/conversation/accounts/<account_id>
	u, err := url.Parse(uri)
	if err != nil {
		// the url.Error carries the whole uri, which includes hub.verify_token. Do not wrap it.
		log.Debugf("Could not parse the hook verify uri.")
		return "", fmt.Errorf("could not parse the hook verify uri")
	}
	tmpVals := strings.Split(u.Path, "/")
	if len(tmpVals) < 5 {
		log.Debugf("Wrong hook verify request. Could not get accountID.")
		return "", fmt.Errorf("could not parse account_id from the uri path")
	}
	accountID := uuid.FromStringOrNil(tmpVals[4])

	// the path after the account id can carry a webhook secret, so it is not logged.
	log = log.WithField("uri_path", strings.Join(tmpVals[:5], "/"))

	ac, err := h.accountHandler.Get(ctx, accountID)
	if err != nil {
		log.Errorf("Could not get account. err: %v", err)
		return "", errors.Wrap(err, "could not get account")
	}

	if ac.Type != account.TypeWhatsApp {
		return "", fmt.Errorf("unsupported account type for webhook verification: %s", ac.Type)
	}

	return h.whatsappHandler.VerifyWebhook(ctx, ac, mode, verifyToken, challenge)
}

// hookLine handle the line type of hook message.
// A failure of one result is logged and does not stop the other results: LINE does not send the
// webhook again.
func (h *conversationHandler) hookLine(ctx context.Context, ac *account.Account, data []byte, signature string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "hookLine",
		"account_id": ac.ID,
	})

	// parse messages and get results back
	results, err := h.lineHandler.Hook(ctx, ac, data, signature)
	if err != nil {
		log.Errorf("Could not parse the message. err: %v", err)
		return err
	}

	for _, r := range results {
		if r.Conversation == nil || r.Message == nil {
			continue
		}

		mode := h.getExecuteMode(r.Conversation)
		switch mode {
		case ExecuteModeAgent:
			if errAgent := h.runExecuteModeAgent(ctx, r.Conversation, r.Message); errAgent != nil {
				log.Errorf("Could not run agent mode. conversation_id: %s, err: %v", r.Conversation.ID, errAgent)
			}
		case ExecuteModeFlow:
			if errFlow := h.runExecuteModeFlow(ctx, r.Conversation, r.Message); errFlow != nil {
				log.Errorf("Could not run flow mode. conversation_id: %s, err: %v", r.Conversation.ID, errFlow)
			}
		case ExecuteModeNone:
			// reserved; no-op
		default:
			log.Errorf("Unknown execute mode. mode: %s", mode)
		}
	}

	return nil
}

// kakaotalkPathSegment is the path segment the dealer appends to the registered webhook url.
const kakaotalkPathSegment = "cstalk"

func kakaotalkUnauthenticated() error {
	return cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookUnauthenticated, "The webhook could not be authenticated.")
}

// kakaotalkAccountError maps a failure of the account lookup of a KakaoTalk hook.
// A missing account is an authentication failure. Any other failure is retryable.
func kakaotalkAccountError(err error) error {
	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
		return kakaotalkUnauthenticated()
	}
	if stderrors.Is(err, dbhandler.ErrNotFound) {
		return kakaotalkUnauthenticated()
	}

	return cerrors.Unavailable(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookFailed, "Could not get the account.")
}

// hookKakaoTalk handles the KakaoTalk type of hook message.
// rest is the path after the account id: <secret>/cstalk/<event>.
//
// A failure to start the flow is logged and not returned: the message is stored already, so a dealer
// retry would be skipped as a duplicate and could not start the flow anyway.
func (h *conversationHandler) hookKakaoTalk(ctx context.Context, ac *account.Account, rest []string, data []byte) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "hookKakaoTalk",
		"account_id": ac.ID,
	})

	segments := make([]string, 0, len(rest))
	for _, s := range rest {
		if s != "" {
			segments = append(segments, s)
		}
	}
	if len(segments) != 3 || segments[1] != kakaotalkPathSegment {
		return kakaotalkUnauthenticated()
	}

	results, err := h.kakaotalkHandler.Hook(ctx, ac, segments[0], segments[2], data)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.As(err, &ve) {
			return err
		}
		return cerrors.Unavailable(commonoutline.ServiceNameConversationManager, kakaotalkhandler.ReasonWebhookFailed, "Could not process the webhook.")
	}

	for _, r := range results {
		if r.Conversation == nil || r.Message == nil {
			continue
		}

		switch mode := h.getExecuteMode(r.Conversation); mode {
		case ExecuteModeAgent:
			if errAgent := h.runExecuteModeAgent(ctx, r.Conversation, r.Message); errAgent != nil {
				log.Errorf("Could not run agent mode. err: %v", errAgent)
			}
		case ExecuteModeFlow:
			if errFlow := h.runExecuteModeFlow(ctx, r.Conversation, r.Message); errFlow != nil {
				log.Errorf("Could not run flow mode. err: %v", errFlow)
			}
		case ExecuteModeNone:
			// no-op
		default:
			log.Errorf("Unknown execute mode. mode: %s", mode)
		}
	}

	return nil
}
