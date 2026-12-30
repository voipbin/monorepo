package linehandler

import (
	"context"
	"encoding/json"
	"fmt"

	commonaddress "monorepo/bin-common-handler/models/address"

	"github.com/gofrs/uuid"
	"github.com/line/line-bot-sdk-go/v7/linebot"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
)

// Hook handles received line message.
// A webhook whose signature can not be verified with the channel secret of the account is rejected
// before anything of it is read or stored.
func (h *lineHandler) Hook(ctx context.Context, ac *account.Account, data []byte, signature string) ([]*HookResult, error) {
	if ac.TMDelete != nil {
		return nil, fmt.Errorf("the account is deleted. account_id: %s", ac.ID)
	}

	if errVerify := verifySignature(ac.Secret, data, signature); errVerify != nil {
		logrus.WithFields(logrus.Fields{
			"func":       "Hook",
			"account_id": ac.ID,
		}).Warnf("Rejected the LINE webhook. reason: %v", errVerify)
		return nil, fmt.Errorf("could not verify the signature: %w", errVerify)
	}

	log := logrus.WithFields(logrus.Fields{
		"func":       "Hook",
		"account_id": ac.ID,
		"data":       data,
	})

	tmp := &struct {
		Events []*linebot.Event `json:"events"`
	}{}

	if errUnmarshal := unmarshalEvents(data, tmp); errUnmarshal != nil {
		log.Errorf("Could not unmarshal the data. err: %v", errUnmarshal)
		return nil, errUnmarshal
	}

	budget := &waitBudget{left: h.budget}
	results := []*HookResult{}
	for _, e := range tmp.Events {
		if e == nil {
			log.Warnf("Received an empty event. Skipping.")
			continue
		}

		r, err := h.hookEventHandle(ctx, ac, budget, e)
		if err != nil {
			log.Errorf("Could not handle the message. err: %v", err)
			continue
		}
		if r != nil {
			results = append(results, r)
		}
	}

	return results, nil
}

// unmarshalEvents decodes the webhook body and converts any decoder failure into an error.
func unmarshalEvents(data []byte, v any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("could not decode the events. err: %v", r)
		}
	}()

	return json.Unmarshal(data, v)
}

// hookEventHandle handles the received line event.
func (h *lineHandler) hookEventHandle(ctx context.Context, ac *account.Account, budget *waitBudget, e *linebot.Event) (*HookResult, error) {
	if e == nil {
		return nil, fmt.Errorf("event is empty")
	}

	log := logrus.WithFields(logrus.Fields{
		"func":       "hookEventHandle",
		"account_id": ac.ID,
		"event":      e,
	})

	switch e.Type {
	case linebot.EventTypeFollow:
		if errHook := h.hookEventTypeFollow(ctx, ac, budget, e); errHook != nil {
			log.Errorf("Could not handle the line event follow. err: %v", errHook)
			return nil, errHook
		}
		return nil, nil

	case linebot.EventTypeMessage:
		r, err := h.hookEventTypeMessage(ctx, ac, budget, e)
		if err != nil {
			log.Errorf("Could not handle the line event message. err: %v", err)
			return nil, err
		}
		return r, nil

	default:
		log.Errorf("Unsupported event type. event_type: %s", e.Type)
		return nil, fmt.Errorf("unsupported event type. event_type: %s", e.Type)
	}
}

// hookEventTypeFollow handles line's follow event.
func (h *lineHandler) hookEventTypeFollow(ctx context.Context, ac *account.Account, budget *waitBudget, e *linebot.Event) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "hookEventTypeFollow",
		"account_id": ac.ID,
		"event":      e,
	})
	log.Debugf("Handleing the Line follow.")

	// get dialog id
	dialogID := h.getDialogID(e)
	if dialogID == "" {
		return fmt.Errorf("could not get dialog id. dialog_id: %s", dialogID)
	}

	// only a one to one chat gets a new conversation.
	if e.Source.Type != linebot.EventSourceTypeUser {
		return nil
	}

	release := h.lock(ctx, budget, lockKey(ac, dialogID))
	defer release()

	cv, err := h.findConversation(ctx, ac, dialogID)
	if err != nil {
		return err
	}
	if cv != nil {
		return nil
	}

	if _, err := h.createConversation(ctx, ac, budget, dialogID); err != nil {
		return err
	}

	return nil
}

// hookEventTypeMessage handles line's message type event.
// It returns no result for a duplicate, and for a message that is not text: that one is stored, but
// runs no flow.
func (h *lineHandler) hookEventTypeMessage(ctx context.Context, ac *account.Account, budget *waitBudget, e *linebot.Event) (*HookResult, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "hookEventTypeMessage",
		"account_id": ac.ID,
		"event":      e,
	})
	log.WithField("event", e).Debugf("Handleing the Line message.")

	if e.Message == nil {
		return nil, fmt.Errorf("event has no supported message")
	}

	// get reference id
	dialogID := h.getDialogID(e)
	if dialogID == "" {
		return nil, fmt.Errorf("could not get reference id. dialog_id: %s", dialogID)
	}

	release := h.lock(ctx, budget, lockKey(ac, dialogID))
	defer release()

	messageID := getMessageID(e.Message)
	if messageID != "" && h.isDuplicate(ctx, ac, messageID) {
		log.Debugf("Duplicate message. Skipping. message_id: %s", messageID)
		return nil, nil
	}

	cv, err := h.findConversation(ctx, ac, dialogID)
	if err != nil {
		return nil, err
	}
	if cv == nil {
		// a group or multi person chat gets no new conversation.
		if e.Source.Type != linebot.EventSourceTypeUser {
			return nil, fmt.Errorf("could not find conversation. dialog_id: %s", dialogID)
		}
		cv, err = h.createConversation(ctx, ac, budget, dialogID)
		if err != nil {
			return nil, err
		}
	}

	// get datatype and data
	text := ""
	medias := []media.Media{}
	isText := false

	switch m := e.Message.(type) {
	case *linebot.TextMessage:
		text = m.Text
		isText = true

	default:
		log.Infof("Unsupported messate type. Storing it without the content. message_type: %s", e.Message.Type())
	}

	m, err := h.reqHandler.ConversationV1MessageCreate(
		ctx,
		uuid.Nil,
		cv.CustomerID,
		cv.ID,
		message.DirectionIncoming,
		message.StatusDone,
		message.ReferenceTypeLine,
		uuid.Nil,
		messageID,
		text,
		medias,
		// Inbound: source = remote (cv.Peer), destination = us (cv.Self).
		cv.Peer,
		cv.Self,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not create a message")
	}
	log.WithField("message", m).Debugf("Created a new message. message_id: %s", m.ID)

	if !isText {
		return nil, nil
	}

	return &HookResult{
		Conversation: cv,
		Message:      m,
	}, nil
}

// lockKey returns the key of the lock of the account's dialog.
func lockKey(ac *account.Account, dialogID string) string {
	return "conversation:line:" + ac.ID.String() + ":" + dialogID
}

// getMessageID returns the LINE message id of the message.
func getMessageID(m linebot.Message) string {
	switch v := m.(type) {
	case *linebot.TextMessage:
		return v.ID
	case *linebot.ImageMessage:
		return v.ID
	case *linebot.VideoMessage:
		return v.ID
	case *linebot.AudioMessage:
		return v.ID
	case *linebot.FileMessage:
		return v.ID
	case *linebot.LocationMessage:
		return v.ID
	case *linebot.StickerMessage:
		return v.ID
	}

	return ""
}

// getDialogID returns a reference id
func (h *lineHandler) getDialogID(e *linebot.Event) string {
	if e.Source == nil {
		return ""
	}

	switch e.Source.Type {
	case linebot.EventSourceTypeUser:
		return e.Source.UserID
	case linebot.EventSourceTypeGroup:
		return e.Source.GroupID
	case linebot.EventSourceTypeRoom:
		return e.Source.RoomID
	}

	return ""
}

// GetPeer returns a participant
func (h *lineHandler) GetPeer(ctx context.Context, ac *account.Account, userID string) (*commonaddress.Address, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "getParticipant",
		"account_id": ac.ID,
		"user_id":    userID,
	})
	log.Debug("Getting the participant info.")

	c, err := h.getClient(ctx, ac)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get client")
	}

	profile := c.GetProfile(userID)
	if profile == nil {
		return nil, fmt.Errorf("could not get profile. user_id: %s", userID)
	}

	tmp, err := profile.WithContext(ctx).Do()
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get profile info")
	}

	res := &commonaddress.Address{
		Type:       commonaddress.TypeLine,
		Target:     userID,
		TargetName: tmp.DisplayName,
	}

	return res, nil
}
