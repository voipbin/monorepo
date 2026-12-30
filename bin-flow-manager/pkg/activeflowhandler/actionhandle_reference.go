package activeflowhandler

import (
	"context"
	"fmt"

	amaicall "monorepo/bin-ai-manager/models/aicall"
	amsummary "monorepo/bin-ai-manager/models/summary"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-flow-manager/models/activeflow"
)

// The verify functions below check that a resource named by an action option belongs to the
// customer of the activeflow. An action calls them before it starts or sends anything. A resource
// of another customer is reported like a resource which does not exist.

// verifyReferenceCustomer compares the customer of a referenced resource with the activeflow's.
func verifyReferenceCustomer(af *activeflow.Activeflow, kind string, id uuid.UUID, customerID uuid.UUID) error {
	if customerID != af.CustomerID {
		return fmt.Errorf("the %s was not found. id: %s", kind, id)
	}
	return nil
}

// verifyAssistance verifies the ai or the team of an ai_talk or ai_task action.
func (h *activeflowHandler) verifyAssistance(ctx context.Context, af *activeflow.Activeflow, assistanceType amaicall.AssistanceType, assistanceID uuid.UUID) error {
	switch assistanceType {
	case amaicall.AssistanceTypeAI:
		tmp, err := h.reqHandler.AIV1AIGet(ctx, assistanceID)
		if err != nil {
			return errors.Wrapf(err, "could not get the ai. ai_id: %s", assistanceID)
		}
		return verifyReferenceCustomer(af, "ai", assistanceID, tmp.CustomerID)

	case amaicall.AssistanceTypeTeam:
		tmp, err := h.reqHandler.AIV1TeamGet(ctx, assistanceID)
		if err != nil {
			return errors.Wrapf(err, "could not get the team. team_id: %s", assistanceID)
		}
		return verifyReferenceCustomer(af, "team", assistanceID, tmp.CustomerID)

	default:
		return fmt.Errorf("unsupported assistance type. assistance_type: %s", assistanceType)
	}
}

// verifySummaryReference verifies the reference of an ai_summary action.
func (h *activeflowHandler) verifySummaryReference(ctx context.Context, af *activeflow.Activeflow, referenceType amsummary.ReferenceType, referenceID uuid.UUID) error {
	switch referenceType {
	case amsummary.ReferenceTypeCall:
		tmp, err := h.reqHandler.CallV1CallGet(ctx, referenceID)
		if err != nil {
			return errors.Wrapf(err, "could not get the call. call_id: %s", referenceID)
		}
		return verifyReferenceCustomer(af, "call", referenceID, tmp.CustomerID)

	case amsummary.ReferenceTypeConference:
		return h.verifyConference(ctx, af, referenceID)

	case amsummary.ReferenceTypeTranscribe:
		tmp, err := h.reqHandler.TranscribeV1TranscribeGet(ctx, referenceID)
		if err != nil {
			return errors.Wrapf(err, "could not get the transcribe. transcribe_id: %s", referenceID)
		}
		return verifyReferenceCustomer(af, "transcribe", referenceID, tmp.CustomerID)

	case amsummary.ReferenceTypeRecording:
		tmp, err := h.reqHandler.CallV1RecordingGet(ctx, referenceID)
		if err != nil {
			return errors.Wrapf(err, "could not get the recording. recording_id: %s", referenceID)
		}
		return verifyReferenceCustomer(af, "recording", referenceID, tmp.CustomerID)

	default:
		return fmt.Errorf("unsupported reference type. reference_type: %s", referenceType)
	}
}

// verifyConference verifies a conference reference.
func (h *activeflowHandler) verifyConference(ctx context.Context, af *activeflow.Activeflow, conferenceID uuid.UUID) error {
	tmp, err := h.reqHandler.ConferenceV1ConferenceGet(ctx, conferenceID)
	if err != nil {
		return errors.Wrapf(err, "could not get the conference. conference_id: %s", conferenceID)
	}
	return verifyReferenceCustomer(af, "conference", conferenceID, tmp.CustomerID)
}

// verifyQueue verifies the queue of a queue_join action.
func (h *activeflowHandler) verifyQueue(ctx context.Context, af *activeflow.Activeflow, queueID uuid.UUID) error {
	tmp, err := h.reqHandler.QueueV1QueueGet(ctx, queueID)
	if err != nil {
		return errors.Wrapf(err, "could not get the queue. queue_id: %s", queueID)
	}
	return verifyReferenceCustomer(af, "queue", queueID, tmp.CustomerID)
}

// verifyConversation verifies the conversation of a conversation_send action.
func (h *activeflowHandler) verifyConversation(ctx context.Context, af *activeflow.Activeflow, conversationID uuid.UUID) error {
	tmp, err := h.reqHandler.ConversationV1ConversationGet(ctx, conversationID)
	if err != nil {
		return errors.Wrapf(err, "could not get the conversation. conversation_id: %s", conversationID)
	}
	return verifyReferenceCustomer(af, "conversation", conversationID, tmp.CustomerID)
}
