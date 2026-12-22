package messagehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"

	wcmessage "monorepo/bin-webchat-manager/models/message"
)

// SendByAgent sends the message of a person of the customer to the given conversation. Only the poppy
// conversation tells the sender apart. The other types send it as Send does.
func (h *messageHandler) SendByAgent(ctx context.Context, cv *conversation.Conversation, text string, medias []media.Media, agentID uuid.UUID) (*message.Message, error) {
	if cv.Type == conversation.TypePoppy {
		// the medias are not sent, as in Send.
		return h.sendPoppy(ctx, cv, text, agentID)
	}

	return h.Send(ctx, cv, text, medias)
}

// Send sends the message to the given conversation
func (h *messageHandler) Send(ctx context.Context, cv *conversation.Conversation, text string, medias []media.Media) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "SendToConversation",
		"conversation": cv,
		"text":         text,
		"medias":       medias,
	})
	log.Debugf("Sending a message to the conversation. conversation_id: %s, reference_type: %s", cv.ID, cv.Type)

	// only the sms type of conversation sends medias. The other types ignore them as before, and
	// the message record must not claim an attachment that was never sent.
	if len(medias) > 0 && cv.Type != conversation.TypeMessage {
		log.Warnf("The conversation type does not send medias. Ignoring them. conversation_id: %s, reference_type: %s, media_count: %d", cv.ID, cv.Type, len(medias))
		medias = []media.Media{}
	}

	switch cv.Type {
	case conversation.TypeLine:
		return h.sendLine(ctx, cv, text, medias)

	case conversation.TypeMessage:
		return h.sendSMS(ctx, cv, text, medias)

	case conversation.TypeWhatsApp:
		return h.sendWhatsApp(ctx, cv, text)

	case conversation.TypeWebchat:
		return h.sendWebchat(ctx, cv, text)

	case conversation.TypeKakaoTalk:
		return h.sendKakaoTalk(ctx, cv, text)

	case conversation.TypeEmail:
		return h.sendEmail(ctx, cv, text)

	case conversation.TypePoppy:
		return h.sendPoppy(ctx, cv, text, uuid.Nil)

	default:
		log.Errorf("Unsupported reference type. reference_type: %s", cv.Type)
		return nil, fmt.Errorf("unsupported reference type. reference_type: %s", cv.Type)
	}
}

// sendSMS sends the message to the sms type of conversation.
func (h *messageHandler) sendSMS(ctx context.Context, cv *conversation.Conversation, text string, medias []media.Media) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "sendSMS",
		"conversation": cv,
		"text":         text,
		"medias":       medias,
	})

	// a media is sent by its storage file id. A media without one cannot be sent, and sending the
	// text alone would silently drop the attachment, so reject it before anything is created.
	for _, m := range medias {
		if m.ID == uuid.Nil {
			return nil, cerrors.InvalidArgument(commonoutline.ServiceNameConversationManager, "MEDIA_ID_REQUIRED", "A media needs a valid storage file id in id.")
		}
	}

	// create a sent message
	messageID := h.utilHandler.UUIDCreate()
	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)
	res, err := h.Create(ctx, MessageCreateArgs{
		ID:             messageID,
		CustomerID:     cv.CustomerID,
		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusProgressing,
		ReferenceType:  message.ReferenceTypeMessage,
		ReferenceID:    messageID,
		Text:           text,
		Medias:         medias,
		Source:         source,
		Destination:    destination,
	})
	if err != nil {
		log.Errorf("Could not create a message. err: %v", err)
		return nil, err
	}

	if errSend := h.smsHandler.Send(ctx, cv, messageID, text, medias); errSend != nil {
		log.Errorf("Could not send the message. err: %v", errSend)
		_, _ = h.UpdateStatus(ctx, res.ID, message.StatusFailed)
		return nil, errSend
	}

	return res, nil
}

// sendWhatsApp sends a message via the WhatsApp Business Cloud API.
func (h *messageHandler) sendWhatsApp(ctx context.Context, cv *conversation.Conversation, text string) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "sendWhatsApp",
		"conversation_id": cv.ID,
	})

	ac, err := h.accountHandler.Get(ctx, cv.AccountID)
	if err != nil {
		return nil, errors.Wrap(err, "could not get account")
	}

	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)
	tmp, err := h.Create(ctx, MessageCreateArgs{
		ID:             uuid.Nil,
		CustomerID:     cv.CustomerID,
		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusProgressing,
		ReferenceType:  message.ReferenceTypeWhatsApp,
		ReferenceID:    uuid.Nil,
		Text:           text,
		Source:         source,
		Destination:    destination,
	})
	if err != nil {
		log.Errorf("Could not create message. err: %v", err)
		return nil, err
	}

	wamid, err := h.whatsappHandler.Send(ctx, cv, ac, text)
	if err != nil {
		log.Errorf("Could not send WhatsApp message. err: %v", err)
		_, _ = h.UpdateStatus(ctx, tmp.ID, message.StatusFailed)
		return nil, err
	}

	res, err := h.UpdateStatus(ctx, tmp.ID, message.StatusDone)
	if err != nil {
		log.Errorf("Could not update message status. err: %v", err)
		return nil, err
	}

	// Persist wamid for deduplication and status correlation.
	if errUpd := h.db.MessageUpdate(ctx, res.ID, map[message.Field]any{
		message.FieldTransactionID: wamid,
	}); errUpd != nil {
		log.Warnf("Could not persist wamid. message_id: %s, wamid: %s, err: %v", res.ID, wamid, errUpd)
	}

	log.Debugf("Sent WhatsApp message. wamid: %s", wamid)
	return res, nil
}

// sendWebchat sends the message to the webchat type of conversation, via
// bin-webchat-manager (the sole owner of the webchat Session/Message
// thread). cv.Peer.Target holds the webchat Session ID (see
// conversationhandler.eventWebchat's Self=Widget/Peer=Session convention).
// The message is persisted locally here (ID = webchat-manager's own
// returned message ID) so the flow-manager caller gets a durable response
// right away.
//
// Idempotency note: bin-webchat-manager fires the corresponding
// webchat_message_created (outbound) event asynchronously, which
// conversation-manager's own subscribeHandler processes via
// messageEventSentWebchat -- and that path can race this one and win,
// persisting the same wm.ID first. Guard both directions of the race: if
// the row is already there (event handler won), return it instead of
// erroring on a duplicate-key insert; if h.db.MessageCreate itself hits a
// duplicate-key error (race lost mid-call), fall back to a Get rather than
// surfacing an error for a message that was, in fact, delivered.
func (h *messageHandler) sendWebchat(ctx context.Context, cv *conversation.Conversation, text string) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "sendWebchat",
		"conversation": cv,
		"text":         text,
	})

	sessionID, err := uuid.FromString(cv.Peer.Target)
	if err != nil {
		log.Errorf("Could not parse the session id. err: %v", err)
		return nil, errors.Wrapf(err, "could not parse the session id. target: %s", cv.Peer.Target)
	}

	wm, err := h.reqHandler.WebchatV1MessageCreate(ctx, cv.CustomerID, sessionID, wcmessage.DirectionOutbound, uuid.Nil, text)
	if err != nil {
		log.Errorf("Could not send the webchat message. err: %v", err)
		return nil, err
	}

	// The subscribed webchat_message_created (outbound) event may have
	// already persisted this same wm.ID via messageEventSentWebchat --
	// check first so we don't attempt a doomed duplicate insert.
	if existing, errGet := h.Get(ctx, wm.ID); errGet == nil {
		return existing, nil
	}

	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)
	res, err := h.Create(ctx, MessageCreateArgs{
		ID:             wm.ID,
		CustomerID:     cv.CustomerID,
		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusDone,
		ReferenceType:  message.ReferenceTypeWebchat,
		ReferenceID:    wm.ID,
		Text:           text,
		Source:         source,
		Destination:    destination,
	})
	if err != nil {
		// The event handler may have won the race between our Get
		// above and this Create -- if so, the failure is a
		// duplicate-key insert for a message that was, in fact,
		// delivered. Fall back to a re-Get instead of erroring out.
		if strings.Contains(err.Error(), "Duplicate entry") || strings.Contains(err.Error(), "UNIQUE constraint failed") {
			if existing, errGet := h.Get(ctx, wm.ID); errGet == nil {
				return existing, nil
			}
		}
		log.Errorf("Could not create a message. err: %v", err)
		return nil, err
	}

	return res, nil
}

// sendEmail sends the message via bin-email-manager, the sole owner of email
// delivery, provider selection, and account credentials.
//
// conversation-manager is a broker for email, not a source of truth: it does
// not create or persist the outgoing message itself here. The durable
// conversation message is created asynchronously by
// conversationHandler.EmailEventSent when it receives email-manager's
// email_created event for this send, and its status is later reconciled by
// EmailEventUpdated from email-manager's email_updated event (see
// pkg/conversationhandler/email.go). The *message.Message returned here is a
// non-persisted projection for the immediate caller; the durable row that
// eventually lands in the conversation carries its own DB-assigned ID.
//
// Because that DB-assigned ID does not exist yet, the projection's ID is set
// to the email's own ID (also carried in ReferenceID) rather than left as
// the zero UUID: callers (e.g. bin-api-manager's send response) must not see
// a "00000000-...-0000" id. This is a synthetic stand-in, not the eventual
// message row's primary key -- look the message up via the conversation's
// message list (or the shared TransactionID) once EmailEventSent has
// materialized it, not by re-fetching this ID.
func (h *messageHandler) sendEmail(ctx context.Context, cv *conversation.Conversation, text string) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "sendEmail",
		"conversation": cv,
		"text":         text,
	})

	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)

	res, err := h.reqHandler.EmailV1EmailSend(ctx, cv.CustomerID, uuid.Nil, []commonaddress.Address{destination}, "", text, nil)
	if err != nil {
		log.Errorf("Could not send the email. err: %v", err)
		return nil, err
	}

	// Same composite key EmailEventSent/EmailEventUpdated use to correlate the
	// eventually-materialized conversation message to this email.
	normalizedPeer, _ := commonaddress.NormalizeTarget(destination.Type, destination.Target)
	txID := res.ID.String() + ":" + normalizedPeer

	return &message.Message{
		Identity: commonidentity.Identity{
			ID:         res.ID,
			CustomerID: cv.CustomerID,
		},
		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusProgressing,
		ReferenceType:  message.ReferenceTypeEmail,
		ReferenceID:    res.ID,
		TransactionID:  txID,
		Text:           text,
		Source:         source,
		Destination:    destination,
	}, nil
}

// sendLine sends the message to the line type of conversation.
func (h *messageHandler) sendLine(ctx context.Context, cv *conversation.Conversation, text string, medias []media.Media) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "sendLine",
		"conversation": cv,
		"text":         text,
		"medias":       medias,
	})

	// get account
	ac, err := h.accountHandler.Get(ctx, cv.AccountID)
	if err != nil {
		log.Errorf("Could not get account. err: %v", err)
		return nil, errors.Wrap(err, "could not get account")
	}

	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)
	tmp, err := h.Create(ctx, MessageCreateArgs{
		ID:             uuid.Nil,
		CustomerID:     cv.CustomerID,
		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusProgressing,
		ReferenceType:  message.ReferenceTypeLine,
		ReferenceID:    uuid.Nil,
		Text:           text,
		Medias:         medias,
		Source:         source,
		Destination:    destination,
	})
	if err != nil {
		log.Errorf("Could not create a message. err: %v", err)
		return nil, err
	}

	if errSend := h.lineHandler.Send(ctx, cv, ac, text, medias); errSend != nil {
		log.Errorf("Could not send the message. err: %v", errSend)
		_, _ = h.UpdateStatus(ctx, tmp.ID, message.StatusFailed)
		return nil, errSend
	}

	res, err := h.UpdateStatus(ctx, tmp.ID, message.StatusDone)
	if err != nil {
		log.Errorf("Could not update the message status. err: %v", err)
		return nil, err
	}

	return res, nil
}

// kakaotalkSessionDuration is the period after the last customer message in which the counseling session is
// treated as open. The dealer is the final judge and rejects a send outside its own session.
const kakaotalkSessionDuration = 30 * 24 * time.Hour

func kakaotalkError(build func(commonoutline.ServiceName, string, string) *cerrors.VoipbinError, reason string, detail string) error {
	return build(commonoutline.ServiceNameConversationManager, reason, detail)
}

// sendKakaoTalk sends the text to the user of the KakaoTalk counseling session.
//
// Every check runs before any message row is created, in this order: text, account, session.
// The logger carries only ids: the conversation and the text hold the user key and the message.
func (h *messageHandler) sendKakaoTalk(ctx context.Context, cv *conversation.Conversation, text string) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "sendKakaoTalk",
		"conversation_id": cv.ID,
	})

	// 1. text
	if n := utf8.RuneCountInString(text); n < 1 || n > kakaotalkhandler.TextMaxLength {
		return nil, kakaotalkError(cerrors.InvalidArgument, kakaotalkhandler.ReasonTextInvalid, "The text must be 1 to 1000 characters.")
	}

	// 2. account
	if cv.AccountID == uuid.Nil {
		return nil, kakaotalkError(cerrors.FailedPrecondition, kakaotalkhandler.ReasonAccountMissing, "The conversation has no account to send with.")
	}
	ac, err := h.accountHandler.Get(ctx, cv.AccountID)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
			return nil, kakaotalkError(cerrors.FailedPrecondition, kakaotalkhandler.ReasonAccountInvalid, "The account of the conversation was not found.")
		}
		log.Errorf("Could not get the account. err: %v", err)
		return nil, errors.Wrap(err, "could not get account")
	}
	if ac.TMDelete != nil || ac.Type != account.TypeKakaoTalk || h.kakaotalkHandler.Setup(ctx, ac) != nil {
		return nil, kakaotalkError(cerrors.FailedPrecondition, kakaotalkhandler.ReasonAccountInvalid, "The account of the conversation is not usable for sending.")
	}

	// 3. session
	last, err := h.db.MessageList(ctx, "", 1, map[message.Field]any{
		message.FieldConversationID: cv.ID,
		message.FieldDirection:      message.DirectionIncoming,
		message.FieldDeleted:        false,
	})
	if err != nil {
		log.Errorf("Could not get the last incoming message. err: %v", err)
		return nil, errors.Wrap(err, "could not get the last incoming message")
	}
	now := h.utilHandler.TimeNow()
	if len(last) == 0 || last[0].TMCreate == nil || now == nil || now.Sub(*last[0].TMCreate) >= kakaotalkSessionDuration {
		return nil, kakaotalkError(cerrors.FailedPrecondition, kakaotalkhandler.ReasonSessionNotOpen, "There is no open counseling session with the user.")
	}

	// 4. create, send, status
	messageID := h.utilHandler.UUIDCreate()
	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)
	tmp, err := h.Create(ctx, MessageCreateArgs{
		ID:             messageID,
		CustomerID:     cv.CustomerID,
		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusProgressing,
		ReferenceType:  message.ReferenceTypeKakaoTalk,
		ReferenceID:    uuid.Nil,
		Text:           text,
		Source:         source,
		Destination:    destination,
	})
	if err != nil {
		log.Errorf("Could not create a message. err: %v", err)
		return nil, err
	}

	msgKey, err := h.kakaotalkHandler.Send(ctx, ac, cv.Peer.Target, text, tmp.ID.String())
	if err != nil {
		log.WithField("message_id", tmp.ID).Errorf("Could not send the message. err: %v", err)
		if _, errStatus := h.UpdateStatus(ctx, tmp.ID, message.StatusFailed); errStatus != nil {
			log.WithField("message_id", tmp.ID).Errorf("Could not update the message status to failed. err: %v", errStatus)
		}
		return nil, err
	}

	// the dealer accepted the message. A failure of the bookkeeping below must not become an error,
	// because the caller would retry and send the message twice.
	if errUpdate := h.db.MessageUpdate(ctx, tmp.ID, map[message.Field]any{
		message.FieldTransactionID: msgKey,
		message.FieldStatus:        message.StatusDone,
	}); errUpdate != nil {
		log.WithField("message_id", tmp.ID).Errorf("Could not store the sent state. err: %v", errUpdate)
		tmp.TransactionID = msgKey
		tmp.Status = message.StatusDone
		return tmp, nil
	}

	res, err := h.db.MessageGet(ctx, tmp.ID)
	if err != nil {
		log.WithField("message_id", tmp.ID).Errorf("Could not get the sent message. err: %v", err)
		tmp.TransactionID = msgKey
		tmp.Status = message.StatusDone
		return tmp, nil
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, message.EventTypeMessageUpdated, res)

	return res, nil
}
