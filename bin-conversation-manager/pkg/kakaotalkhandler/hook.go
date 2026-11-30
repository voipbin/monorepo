package kakaotalkhandler

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/internal/convtitle"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
)

const (
	eventMessage = "message"
	msgTypeText  = "TEXT"

	// listSize is the page size of the lookups under the lock.
	listSize = 10
)

// webhookPayload is the counseling-talk message webhook body of the dealer.
type webhookPayload struct {
	MsgKey    string `json:"msgKey"`
	UserKey   string `json:"userKey"`
	SenderKey string `json:"senderKey"`
	MsgType   string `json:"msgType"`
	Content   string `json:"content"` // deprecated by the dealer, used when contents is empty
	Contents  []struct {
		Comment string `json:"comment"`
	} `json:"contents"`
}

func webhookUnauthenticated() error {
	return cerrors.Unauthenticated(commonoutline.ServiceNameConversationManager, ReasonWebhookUnauthenticated, "The webhook could not be authenticated.")
}

func webhookFailed(detail string) error {
	return cerrors.Unavailable(commonoutline.ServiceNameConversationManager, ReasonWebhookFailed, detail)
}

// secretEqual compares the secrets as digests in constant time, so that the length does not leak.
func secretEqual(a, b string) bool {
	da := sha256.Sum256([]byte(a))
	db := sha256.Sum256([]byte(b))

	return subtle.ConstantTimeCompare(da[:], db[:]) == 1
}

// text returns the text of the payload.
func (p *webhookPayload) text() string {
	parts := make([]string, 0, len(p.Contents))
	for _, c := range p.Contents {
		if c.Comment != "" {
			parts = append(parts, c.Comment)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n")
	}

	return p.Content
}

// Hook authenticates the webhook, and stores the inbound text message with its conversation.
//
// Every check fails closed and nothing is stored before the checks pass. The returned results are
// the stored messages (a duplicate or an ignored event gives none).
func (h *kakaotalkHandler) Hook(ctx context.Context, ac *account.Account, pathSecret string, event string, rawData []byte) ([]*HookResult, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "kakaotalkhandler.Hook",
		"account_id": ac.ID,
	})

	// 1. the stored values must be usable.
	senderKey, errKey := senderKeyOf(ac)
	if ac.TMDelete != nil || errKey != nil || senderKey == "" || !secretValid(ac.Secret) {
		return nil, webhookUnauthenticated()
	}

	// 2. the path secret.
	if !secretEqual(pathSecret, ac.Secret) {
		return nil, webhookUnauthenticated()
	}

	// 3. only the message event is processed.
	if event != eventMessage {
		log.Debugf("Ignoring the event. event: %s", event)
		return nil, nil
	}

	// 4. the payload.
	var payload webhookPayload
	if err := json.Unmarshal(rawData, &payload); err != nil {
		return nil, webhookFailed("The payload could not be decoded.")
	}
	if !secretEqual(payload.SenderKey, senderKey) {
		return nil, webhookUnauthenticated()
	}
	if payload.MsgKey == "" {
		return nil, webhookFailed("The message key is missing.")
	}
	if payload.UserKey == "" || utf8.RuneCountInString(payload.UserKey) > maxUserKeyLength {
		return nil, webhookFailed("The user key is invalid.")
	}

	text := payload.text()
	if payload.MsgType != msgTypeText || text == "" {
		log.Debugf("Ignoring the message type. msg_type: %s", safeCode(payload.MsgType))
		return nil, nil
	}

	// 5. one webhook at a time per user.
	token := uuid.Must(uuid.NewV4()).String()
	lockKey := "conversation:kakaotalk:" + ac.ID.String() + ":" + payload.UserKey
	if err := h.lock(ctx, lockKey, token); err != nil {
		return nil, err
	}
	defer func() {
		// the request context may be over when this runs, so the release does not follow its cancellation.
		relCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := h.locker.HookLockRelease(relCtx, lockKey, token); err != nil {
			log.Errorf("Could not release the lock. err: %v", err)
		}
	}()

	// 6. duplicate check, conversation and message.
	r, err := h.store(ctx, ac, &payload, text)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, nil
	}

	return []*HookResult{r}, nil
}

// lock takes the lock of the key, waiting up to the lock wait.
func (h *kakaotalkHandler) lock(ctx context.Context, key string, token string) error {
	deadline := time.Now().Add(h.lockWait)
	for {
		ok, err := h.locker.HookLockTry(ctx, key, token, h.lockTTL)
		if err != nil {
			return webhookFailed("Could not take the lock.")
		}
		if ok {
			return nil
		}

		if !time.Now().Add(h.lockStep).Before(deadline) {
			return webhookFailed("The lock is busy.")
		}
		select {
		case <-ctx.Done():
			return webhookFailed("The request is over.")
		case <-time.After(h.lockStep):
		}
	}
}

// store stores the message under the lock. It returns nil, nil for a duplicate.
func (h *kakaotalkHandler) store(ctx context.Context, ac *account.Account, p *webhookPayload, text string) (*HookResult, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "kakaotalkhandler.store",
		"account_id": ac.ID,
	})

	// duplicate check. The database compares case-insensitively, so the key is compared exactly here.
	existing, err := h.reqHandler.ConversationV1MessageList(ctx, "", listSize, map[message.Field]any{
		message.FieldCustomerID:    ac.CustomerID,
		message.FieldDirection:     message.DirectionIncoming,
		message.FieldTransactionID: p.MsgKey,
		message.FieldDeleted:       false,
	})
	if err != nil {
		return nil, webhookFailed("Could not check the duplicate.")
	}
	for _, m := range existing {
		if m.TransactionID == p.MsgKey {
			log.Debugf("Duplicate message key. Skipping.")
			return nil, nil
		}
	}

	cv, err := h.getOrCreateConversation(ctx, ac, p.UserKey)
	if err != nil {
		return nil, err
	}

	m, err := h.reqHandler.ConversationV1MessageCreate(
		ctx,
		uuid.Nil,
		cv.CustomerID,
		cv.ID,
		message.DirectionIncoming,
		message.StatusDone,
		message.ReferenceTypeKakaoTalk,
		uuid.Nil,
		p.MsgKey,
		text,
		[]media.Media{},
		cv.Peer,
		cv.Self,
	)
	if err != nil {
		log.Errorf("Could not create the message. err: %v", err)
		return nil, webhookFailed("Could not create the message.")
	}

	return &HookResult{Conversation: cv, Message: m}, nil
}

// getOrCreateConversation returns the conversation of the user, creating (or adopting) it under the lock.
func (h *kakaotalkHandler) getOrCreateConversation(ctx context.Context, ac *account.Account, userKey string) (*conversation.Conversation, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "kakaotalkhandler.getOrCreateConversation",
		"account_id": ac.ID,
	})

	cvs, err := h.reqHandler.ConversationV1ConversationList(ctx, "", listSize, map[conversation.Field]any{
		conversation.FieldCustomerID: ac.CustomerID,
		conversation.FieldType:       conversation.TypeKakaoTalk,
		conversation.FieldDialogID:   userKey,
		conversation.FieldDeleted:    false,
	})
	if err != nil {
		return nil, webhookFailed("Could not list the conversations.")
	}

	for i := range cvs {
		c := cvs[i]
		// the lookup is case-insensitive in the database, the user key is case sensitive.
		if c.DialogID != userKey {
			continue
		}
		if c.AccountID == ac.ID {
			return &c, nil
		}
		if c.AccountID == uuid.Nil {
			// the first account_id update of a previous run failed. adopt it.
			return h.setAccount(ctx, c.ID, ac.ID)
		}
	}

	peer := commonaddress.Address{
		Type:   commonaddress.TypeKakaoTalk,
		Target: userKey,
	}
	self := commonaddress.Address{
		Type:       commonaddress.TypeKakaoTalk,
		Target:     ac.ID.String(),
		TargetName: "Me",
	}
	name, detail := convtitle.Build(conversation.TypeKakaoTalk, peer)

	cv, err := h.reqHandler.ConversationV1ConversationCreate(ctx, ac.CustomerID, name, detail, conversation.TypeKakaoTalk, userKey, self, peer)
	if err != nil {
		log.Errorf("Could not create the conversation. err: %v", err)
		return nil, webhookFailed("Could not create the conversation.")
	}

	return h.setAccount(ctx, cv.ID, ac.ID)
}

// setAccount sets the account id of the conversation. ConversationCreate does not accept it.
func (h *kakaotalkHandler) setAccount(ctx context.Context, conversationID uuid.UUID, accountID uuid.UUID) (*conversation.Conversation, error) {
	res, err := h.reqHandler.ConversationV1ConversationUpdate(ctx, conversationID, map[conversation.Field]any{
		conversation.FieldAccountID: accountID,
	})
	if err != nil {
		logrus.WithField("conversation_id", conversationID).Errorf("Could not set the account of the conversation. err: %v", errors.Cause(err))
		return nil, webhookFailed("Could not update the conversation.")
	}

	return res, nil
}
