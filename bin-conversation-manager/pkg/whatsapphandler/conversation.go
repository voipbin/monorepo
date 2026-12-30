package whatsapphandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"

	"monorepo/bin-conversation-manager/internal/convtitle"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
)

// getOrCreateConversation returns the conversation of the waID for the account,
// or creates a new one and sets its account.
func (h *whatsappHandler) getOrCreateConversation(
	ctx context.Context,
	ac *account.Account,
	waID string,
	selfTarget string,
	senderName string,
) (*conversation.Conversation, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "whatsapphandler.getOrCreateConversation",
		"account_id": ac.ID,
		"wa_id":      waID,
	})

	found, err := h.findConversation(ctx, ac, waID, selfTarget)
	if err != nil {
		return nil, errors.Wrap(err, "getOrCreateConversation: find conversation")
	}
	if found != nil {
		log.Debugf("Found existing conversation. conversation_id: %s", found.ID)
		return found, nil
	}

	// Build peer address
	peer := commonaddress.Address{
		Type:       commonaddress.TypeWhatsApp,
		Target:     waID,
		TargetName: senderName,
	}
	self := commonaddress.Address{
		Type:       commonaddress.TypeWhatsApp,
		Target:     selfTarget,
		TargetName: "Me",
	}

	name, detail := convtitle.Build(conversation.TypeWhatsApp, peer)

	cv, err := h.reqHandler.ConversationV1ConversationCreate(
		ctx,
		ac.CustomerID,
		name,
		detail,
		conversation.TypeWhatsApp,
		waID,
		self,
		peer,
	)
	if err != nil {
		return nil, errors.Wrap(err, "getOrCreateConversation: create conversation")
	}
	log.Debugf("Created new conversation. conversation_id: %s", cv.ID)

	// Persist account_id — ConversationCreate does not accept it directly.
	return h.setAccount(ctx, cv, ac.ID), nil
}

// findConversation returns the conversation of the waID for the account, or nil when there is none.
// The conversation of the account wins. Otherwise a conversation without an account whose self number
// is the receiving number, or else one without a self number, is adopted. A conversation of another
// account is never used.
func (h *whatsappHandler) findConversation(ctx context.Context, ac *account.Account, waID string, selfTarget string) (*conversation.Conversation, error) {
	cvs, err := h.reqHandler.ConversationV1ConversationList(ctx, "", listSize, map[conversation.Field]any{
		conversation.FieldCustomerID: ac.CustomerID,
		conversation.FieldType:       conversation.TypeWhatsApp,
		conversation.FieldDialogID:   waID,
		conversation.FieldDeleted:    false,
	})
	if err != nil {
		return nil, errors.Wrap(err, "could not list conversations")
	}

	self := normalizeNumber(selfTarget)

	// the list is newest first. the lookup is case-insensitive in the database, the dialog id is not.
	var sameSelf, emptySelf *conversation.Conversation
	for i := range cvs {
		c := cvs[i]
		if c.DialogID != waID {
			continue
		}
		if c.AccountID == ac.ID {
			return &c, nil
		}
		if c.AccountID != uuid.Nil {
			continue
		}

		switch {
		case normalizeNumber(c.Self.Target) == self:
			if sameSelf == nil {
				sameSelf = &c
			}
		case c.Self.Target == "":
			if emptySelf == nil {
				emptySelf = &c
			}
		}
	}

	switch {
	case sameSelf != nil:
		return h.setAccount(ctx, sameSelf, ac.ID), nil
	case emptySelf != nil:
		return h.setAccount(ctx, emptySelf, ac.ID), nil
	default:
		return nil, nil
	}
}

// normalizeNumber returns the number in the form in which a conversation stores it.
func normalizeNumber(target string) string {
	// the normalization returns the input when it can not normalize it.
	res, _ := commonaddress.NormalizeTarget(commonaddress.TypeWhatsApp, target)
	return res
}

// setAccount sets the account of the conversation. On a failure the conversation is returned without
// an account: the message is still stored, no flow runs for it, and the next message tries again.
func (h *whatsappHandler) setAccount(ctx context.Context, cv *conversation.Conversation, accountID uuid.UUID) *conversation.Conversation {
	res, err := h.reqHandler.ConversationV1ConversationUpdate(ctx, cv.ID, map[conversation.Field]any{
		conversation.FieldAccountID: accountID,
	})
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":            "whatsapphandler.setAccount",
			"conversation_id": cv.ID,
			"account_id":      accountID,
		}).Warnf("Could not set the account of the conversation. err: %v", err)
		return cv
	}

	// the update answers through the cache, which may still hold the previous value.
	res.AccountID = accountID

	return res
}

// isDuplicate reports whether the customer of the account received the WhatsApp message already.
// A failed lookup counts as not received, so that the message is not lost.
func (h *whatsappHandler) isDuplicate(ctx context.Context, ac *account.Account, wamid string) bool {
	ms, err := h.reqHandler.ConversationV1MessageList(ctx, "", listSize, map[message.Field]any{
		message.FieldCustomerID:    ac.CustomerID,
		message.FieldReferenceType: message.ReferenceTypeWhatsApp,
		message.FieldDirection:     message.DirectionIncoming,
		message.FieldTransactionID: wamid,
	})
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":       "whatsapphandler.isDuplicate",
			"account_id": ac.ID,
		}).Warnf("Could not check the duplicate. Storing the message. err: %v", err)
		return false
	}

	// the lookup is case-insensitive in the database, the message id is case sensitive.
	for _, m := range ms {
		if m.TransactionID == wamid {
			return true
		}
	}

	return false
}
