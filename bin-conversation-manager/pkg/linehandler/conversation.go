package linehandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"

	"monorepo/bin-conversation-manager/internal/convtitle"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
)

// findConversation returns the conversation of the dialog for the account, or nil when there is none.
// A conversation without an account is adopted. A conversation of another account is never used.
func (h *lineHandler) findConversation(ctx context.Context, ac *account.Account, dialogID string) (*conversation.Conversation, error) {
	cvs, err := h.reqHandler.ConversationV1ConversationList(ctx, "", listSize, map[conversation.Field]any{
		conversation.FieldCustomerID: ac.CustomerID,
		conversation.FieldType:       conversation.TypeLine,
		conversation.FieldDialogID:   dialogID,
		conversation.FieldDeleted:    false,
	})
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get conversations")
	}

	// the lookup is case-insensitive in the database, the dialog id is case sensitive.
	var unassigned *conversation.Conversation
	for i := range cvs {
		c := cvs[i]
		if c.DialogID != dialogID {
			continue
		}
		if c.AccountID == ac.ID {
			return &c, nil
		}
		if c.AccountID == uuid.Nil && unassigned == nil {
			unassigned = &c
		}
	}
	if unassigned == nil {
		return nil, nil
	}

	return h.setAccount(ctx, unassigned, ac.ID), nil
}

// createConversation creates the conversation of a one to one dialog.
func (h *lineHandler) createConversation(ctx context.Context, ac *account.Account, budget *waitBudget, userID string) (*conversation.Conversation, error) {
	peer := h.getPeerWithinBudget(ctx, ac, budget, userID)
	self := commonaddress.Address{
		Type:       commonaddress.TypeLine,
		Target:     "",
		TargetName: "Me",
	}

	name, detail := convtitle.Build(conversation.TypeLine, peer)
	res, err := h.reqHandler.ConversationV1ConversationCreate(
		ctx,
		ac.CustomerID,
		name,
		detail,
		conversation.TypeLine,
		userID,
		self,
		peer,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not create a conversation")
	}
	logrus.WithField("conversation_id", res.ID).Debugf("Created a new conversation.")

	return h.setAccount(ctx, res, ac.ID), nil
}

// getPeerWithinBudget returns the peer of the user. Without a profile in time it has no name.
func (h *lineHandler) getPeerWithinBudget(ctx context.Context, ac *account.Account, budget *waitBudget, userID string) commonaddress.Address {
	log := logrus.WithFields(logrus.Fields{
		"func":       "getPeerWithinBudget",
		"account_id": ac.ID,
	})
	res := commonaddress.Address{
		Type:   commonaddress.TypeLine,
		Target: userID,
	}

	timeout := min(h.profileTimeout, budget.left)
	if timeout <= 0 {
		log.Warnf("No time left for the profile lookup. Going on without the name.")
		return res
	}

	start := time.Now()
	defer budget.spend(start)

	profileCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	peer, err := h.GetPeer(profileCtx, ac, userID)
	if err != nil {
		log.Warnf("Could not get the participant info. Going on without the name. err: %v", err)
		return res
	}

	return *peer
}

// setAccount sets the account of the conversation, which ConversationCreate does not accept.
// On a failure the conversation is returned without an account: the message is still stored, no flow
// runs for it, and the next event of the dialog tries again.
func (h *lineHandler) setAccount(ctx context.Context, cv *conversation.Conversation, accountID uuid.UUID) *conversation.Conversation {
	res, err := h.reqHandler.ConversationV1ConversationUpdate(ctx, cv.ID, map[conversation.Field]any{
		conversation.FieldAccountID: accountID,
	})
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":            "setAccount",
			"conversation_id": cv.ID,
			"account_id":      accountID,
		}).Warnf("Could not set the account of the conversation. err: %v", err)
		return cv
	}

	// the update answers through the cache, which may still hold the previous value.
	res.AccountID = accountID

	return res
}

// isDuplicate reports whether the LINE message was stored already. A failed lookup counts as not
// stored, so that the message is not lost.
func (h *lineHandler) isDuplicate(ctx context.Context, ac *account.Account, messageID string) bool {
	ms, err := h.reqHandler.ConversationV1MessageList(ctx, "", listSize, map[message.Field]any{
		message.FieldCustomerID:    ac.CustomerID,
		message.FieldReferenceType: message.ReferenceTypeLine,
		message.FieldDirection:     message.DirectionIncoming,
		message.FieldTransactionID: messageID,
	})
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":       "isDuplicate",
			"account_id": ac.ID,
		}).Warnf("Could not check the duplicate. Storing the message. err: %v", err)
		return false
	}

	for _, m := range ms {
		if m.TransactionID == messageID {
			return true
		}
	}

	return false
}
