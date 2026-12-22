package conversationhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/messagehandler"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	mmmessage "monorepo/bin-message-manager/models/message"
)

// MessageSend sends the message
func (h *conversationHandler) MessageSend(ctx context.Context, conversationID uuid.UUID, text string, medias []media.Media) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "MessageSend",
		"conversation_id": conversationID,
		"text":            text,
		"medias":          medias,
	})
	log.Debugf("MessageSend detail. conversation_id: %s", conversationID)

	// get conversation
	cv, err := h.Get(ctx, conversationID)
	if err != nil {
		log.Errorf("Could not get conversation. err: %v", err)
		return nil, err
	}

	// send to conversation
	m, err := h.messageHandler.Send(ctx, cv, text, medias)
	if err != nil {
		log.Errorf("Could not send the message correctly. err: %v", err)
		return nil, err
	}

	return m, nil
}

// MessageSendByAgent sends the message of an agent to the conversation. A poppy conversation takes
// the sender as a person when the agent belongs to the customer of the conversation.
func (h *conversationHandler) MessageSendByAgent(ctx context.Context, conversationID uuid.UUID, text string, medias []media.Media, agentID uuid.UUID) (*message.Message, error) {
	cv, err := h.Get(ctx, conversationID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the conversation. conversation_id: %s", conversationID)
	}

	if cv.Type == conversation.TypePoppy {
		ag, errAgent := h.reqHandler.AgentV1AgentGet(ctx, agentID)
		if errAgent != nil {
			return nil, errors.Wrapf(errAgent, "could not get the agent. agent_id: %s", agentID)
		}
		if ag.CustomerID == cv.CustomerID {
			return h.messageHandler.SendByAgent(ctx, cv, text, medias, agentID)
		}
	}

	return h.messageHandler.Send(ctx, cv, text, medias)
}

// executeActiveflow creates and executes an activeflow for the given conversation, given a non-nil flowID.
// Returns nil if flowID is uuid.Nil (no flow configured for this conversation source).
func (h *conversationHandler) executeActiveflow(ctx context.Context, cv *conversation.Conversation, m *message.Message, flowID uuid.UUID) error {
	return h.executeActiveflowWithVariables(ctx, cv, m, flowID, nil)
}

// executeActiveflowWithVariables is executeActiveflow that also writes the reserved poppy variables of the
// request before the activeflow runs. The values are not logged.
func (h *conversationHandler) executeActiveflowWithVariables(ctx context.Context, cv *conversation.Conversation, m *message.Message, flowID uuid.UUID, poppyVariables map[string]string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":            "executeActiveflow",
		"conversation_id": cv.ID,
		"message_id":      m.ID,
		"flow_id":         flowID,
	})

	if flowID == uuid.Nil {
		log.Debugf("No flow configured. Skipping activeflow.")
		return nil
	}

	af, errCreate := h.reqHandler.FlowV1ActiveflowCreate(
		ctx,
		uuid.Nil,
		m.CustomerID,
		flowID,
		fmactiveflow.ReferenceTypeConversation,
		m.ConversationID,
		uuid.Nil,
		nil,
		"",
		fmactiveflow.WebhookMethodNone,
	)
	if errCreate != nil {
		return errors.Wrapf(errCreate, "could not create activeflow. flow_id: %s", flowID)
	}

	if errVariable := h.setVariables(ctx, af.ID, cv, m); errVariable != nil {
		return errors.Wrapf(errVariable, "could not set variables. activeflow_id: %s", af.ID)
	}

	// written last: the values of the message are substituted when they are set, so a message can not copy
	// these variables into another one.
	if len(poppyVariables) > 0 {
		if errVariable := h.reqHandler.FlowV1VariableSetPoppyVariables(ctx, af.ID, poppyVariables); errVariable != nil {
			return errors.Wrapf(errVariable, "could not set poppy variables. activeflow_id: %s", af.ID)
		}
	}

	if errExecute := h.reqHandler.FlowV1ActiveflowExecute(ctx, af.ID); errExecute != nil {
		return errors.Wrapf(errExecute, "could not execute activeflow. activeflow_id: %s", af.ID)
	}

	log.WithField("activeflow_id", af.ID).Debugf("Executed activeflow.")
	return nil
}

// MessageEventReceived is the handler for the received message event
func (h *conversationHandler) MessageEventReceived(ctx context.Context, m *mmmessage.Message) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "MessageEventReceived",
		"message": m,
	})

	// Skip messages without a source address.
	if m.Source == nil {
		log.Warnf("Message has no source address. Skipping.")
		return nil
	}

	if len(m.Targets) > 1 {
		// something's wrong. but just log it
		log.Warnf("Received message with multiple targets. targets: %v", m.Targets)
	}

	// this is received message event handler
	// it's hard to imagine that the message is sent to multiple targets
	// but we need to handle it
	for _, target := range m.Targets {
		self := target.Destination
		peer := *m.Source

		// get or create a conversation
		cv, err := h.GetOrCreateBySelfAndPeer(
			ctx,
			m.CustomerID,
			conversation.TypeMessage,
			"", // because it's sms conversation, there is no dialog id
			self,
			peer,
		)
		if err != nil {
			return errors.Wrapf(err, "Could not get conversation")
		}
		log.WithField("conversation", cv).Debugf("Found conversation. conversation_id: %s", cv.ID)

		// create a new conversation message
		source, destination := messagehandler.DeriveEndpoints(cv, message.DirectionIncoming)
		convMsg, err := h.messageHandler.Create(ctx, messagehandler.MessageCreateArgs{
			ID:             m.ID,
			CustomerID:     cv.CustomerID,
			ConversationID: cv.ID,
			Direction:      message.DirectionIncoming,
			Status:         message.StatusDone,
			ReferenceType:  message.ReferenceTypeMessage,
			ReferenceID:    m.ID,
			Text:           m.Text,
			Medias:         []media.Media{},
			Source:         source,
			Destination:    destination,
			CaseID:         caseIDHint(cv),
		})
		if err != nil {
			return errors.Wrapf(err, "Could not create a message")
		}
		log.WithField("message", convMsg).Debugf("Create a message. message_id: %s", convMsg.ID)

		mode := h.getExecuteMode(cv)
		switch mode {
		case ExecuteModeAgent:
			if errAgent := h.runExecuteModeAgent(ctx, cv, convMsg); errAgent != nil {
				return errors.Wrapf(errAgent, "could not run agent mode. message_id: %s", convMsg.ID)
			}
		case ExecuteModeFlow:
			if errFlow := h.runExecuteModeFlow(ctx, cv, convMsg); errFlow != nil {
				return errors.Wrapf(errFlow, "could not run flow mode. message_id: %s", convMsg.ID)
			}
		case ExecuteModeNone:
			// reserved; no-op
		default:
			return fmt.Errorf("unknown execute mode: %s", mode)
		}
	}

	return nil
}

// MessageSend sends the message
func (h *conversationHandler) MessageEventSent(ctx context.Context, m *mmmessage.Message) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "MessageEventSent",
		"message": m,
	})

	// Skip messages without a source address.
	if m.Source == nil {
		log.Warnf("Message has no source address. Skipping.")
		return nil
	}

	for _, target := range m.Targets {
		self := *m.Source
		peer := target.Destination

		// get or create a conversation
		cv, err := h.GetOrCreateBySelfAndPeer(
			ctx,
			m.CustomerID,
			conversation.TypeMessage,
			"", // because it's sms conversation, there is no dialog id
			self,
			peer,
		)
		if err != nil {
			return errors.Wrapf(err, "Could not get conversation")
		}
		log.WithField("conversation", cv).Debugf("Found conversation. conversation_id: %s", cv.ID)

		// create a new conversation message
		tmp, err := h.messageHandler.Get(ctx, m.ID)
		if err != nil {
			source, destination := messagehandler.DeriveEndpoints(cv, message.DirectionOutgoing)
			m, err := h.messageHandler.Create(ctx, messagehandler.MessageCreateArgs{
				ID:             m.ID,
				CustomerID:     cv.CustomerID,
				ConversationID: cv.ID,
				Direction:      message.DirectionOutgoing,
				Status:         message.StatusDone,
				ReferenceType:  message.ReferenceTypeMessage,
				ReferenceID:    m.ID,
				Text:           m.Text,
				Medias:         []media.Media{},
				Source:         source,
				Destination:    destination,
				CaseID:         caseIDHint(cv),
			})
			if err != nil {
				return errors.Wrapf(err, "Could not create a message")
			}
			log.WithField("message", m).Debugf("Create a message. message_id: %s", m.ID)
		} else {
			log.WithField("message", tmp).Debugf("Found message. Updating the message status. message_id: %s", tmp.ID)
			updated, err := h.messageHandler.UpdateStatus(ctx, tmp.ID, message.StatusDone)
			if err != nil {
				return errors.Wrapf(err, "Could not update the message")
			}

			log.WithField("message", updated).Debugf("Updated message. message_id: %s", updated.ID)
		}
	}

	return nil
}
