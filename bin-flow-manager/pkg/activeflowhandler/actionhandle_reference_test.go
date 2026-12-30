package activeflowhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	amai "monorepo/bin-ai-manager/models/ai"
	amteam "monorepo/bin-ai-manager/models/team"
	cmcall "monorepo/bin-call-manager/models/call"
	cmrecording "monorepo/bin-call-manager/models/recording"
	commonidentity "monorepo/bin-common-handler/models/identity"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	qmqueue "monorepo/bin-queue-manager/models/queue"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
)

var (
	refOtherCustomerID = uuid.FromStringOrNil("b1a7c3de-0001-4a57-9d1f-3f1f3a000001")
	refResourceID      = uuid.FromStringOrNil("b1a7c3de-0002-4a57-9d1f-3f1f3a000002")
)

// Test_actionReferencedResourceOwner verifies that an action does not start anything when the
// resource it names belongs to another customer, or cannot be read. The mock is strict: a start or
// send request fails the test.
func Test_actionReferencedResourceOwner(t *testing.T) {
	errLookup := errors.New("lookup failed")
	other := commonidentity.Identity{ID: refResourceID, CustomerID: refOtherCustomerID}

	tests := []struct {
		name       string
		actionType action.Type
		option     map[string]any
		expect     func(ctx context.Context, m *cov90Mocks, err error)
		handle     func(h *activeflowHandler, ctx context.Context, af *activeflow.Activeflow) error
	}{
		{
			"ai_talk with an ai",
			action.TypeAITalk,
			map[string]any{"assistance_type": "ai", "assistance_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().AIV1AIGet(ctx, refResourceID).Return(&amai.AI{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAITalk,
		},
		{
			"ai_talk with the deprecated ai_id",
			action.TypeAITalk,
			map[string]any{"ai_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().AIV1AIGet(ctx, refResourceID).Return(&amai.AI{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAITalk,
		},
		{
			"ai_talk with a team",
			action.TypeAITalk,
			map[string]any{"assistance_type": "team", "assistance_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().AIV1TeamGet(ctx, refResourceID).Return(&amteam.Team{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAITalk,
		},
		{
			"ai_task",
			action.TypeAITask,
			map[string]any{"assistance_type": "ai", "assistance_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().AIV1AIGet(ctx, refResourceID).Return(&amai.AI{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAITask,
		},
		{
			"ai_summary of a call",
			action.TypeAISummary,
			map[string]any{"reference_type": "call", "reference_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().CallV1CallGet(ctx, refResourceID).Return(&cmcall.Call{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAISummary,
		},
		{
			"ai_summary of a conference",
			action.TypeAISummary,
			map[string]any{"reference_type": "conference", "reference_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().ConferenceV1ConferenceGet(ctx, refResourceID).Return(&cfconference.Conference{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAISummary,
		},
		{
			"ai_summary of a transcribe",
			action.TypeAISummary,
			map[string]any{"reference_type": "transcribe", "reference_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().TranscribeV1TranscribeGet(ctx, refResourceID).Return(&tmtranscribe.Transcribe{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAISummary,
		},
		{
			"ai_summary of a recording",
			action.TypeAISummary,
			map[string]any{"reference_type": "recording", "reference_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().CallV1RecordingGet(ctx, refResourceID).Return(&cmrecording.Recording{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleAISummary,
		},
		{
			"queue_join",
			action.TypeQueueJoin,
			map[string]any{"queue_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().QueueV1QueueGet(ctx, refResourceID).Return(&qmqueue.Queue{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleQueueJoin,
		},
		{
			"conference_join",
			action.TypeConferenceJoin,
			map[string]any{"conference_id": refResourceID.String()},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().ConferenceV1ConferenceGet(ctx, refResourceID).Return(&cfconference.Conference{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleConferenceJoin,
		},
		{
			"synchronous conversation_send",
			action.TypeConversationSend,
			map[string]any{"conversation_id": refResourceID.String(), "text": "synthetic text", "sync": true},
			func(ctx context.Context, m *cov90Mocks, err error) {
				m.req.EXPECT().ConversationV1ConversationGet(ctx, refResourceID).Return(&cvconversation.Conversation{Identity: other}, err)
			},
			(*activeflowHandler).actionHandleConversationSend,
		},
	}

	for _, tt := range tests {
		for _, lookup := range []struct {
			name string
			err  error
		}{{"other customer", nil}, {"lookup failure", errLookup}} {
			t.Run(tt.name+" "+lookup.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				defer mc.Finish()
				ctx := context.Background()

				h, m := newCov90Handler(mc)
				af := newCov90Activeflow(activeflow.ReferenceTypeCall, tt.actionType, tt.option)
				tt.expect(ctx, m, lookup.err)

				err := tt.handle(h, ctx, af)
				if err == nil {
					t.Fatal("Wrong match. expect: error, got: nil")
				}
				if lookup.err != nil && !errors.Is(err, errLookup) {
					t.Errorf("The cause must be kept. got: %v", err)
				}
			})
		}
	}
}

// Test_actionReferencedResourceOwnerAsyncSend verifies that the asynchronous conversation_send
// does not send to a conversation of another customer. The flow goes on as with an unknown id.
func Test_actionReferencedResourceOwnerAsyncSend(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	ctx := context.Background()

	h, m := newCov90Handler(mc)
	af := newCov90Activeflow(activeflow.ReferenceTypeConversation, action.TypeConversationSend, map[string]any{"conversation_id": refResourceID.String(), "text": "synthetic text"})

	looked := make(chan struct{})
	m.req.EXPECT().ConversationV1ConversationGet(ctx, refResourceID).DoAndReturn(
		func(context.Context, uuid.UUID) (*cvconversation.Conversation, error) {
			defer close(looked)
			return &cvconversation.Conversation{Identity: commonidentity.Identity{ID: refResourceID, CustomerID: refOtherCustomerID}}, nil
		})

	if err := h.actionHandleConversationSend(ctx, af); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	waitCov90(t, looked)
	// leave the goroutine the time to make a send request, which the strict mock would refuse
	time.Sleep(100 * time.Millisecond)
}

// Test_actionReferencedResourceUnsupported verifies that a type which cannot be checked starts nothing.
func Test_actionReferencedResourceUnsupported(t *testing.T) {
	tests := []struct {
		name       string
		actionType action.Type
		option     map[string]any
		handle     func(h *activeflowHandler, ctx context.Context, af *activeflow.Activeflow) error
	}{
		{"assistance type", action.TypeAITalk, map[string]any{"assistance_type": "unknown", "assistance_id": refResourceID.String()}, (*activeflowHandler).actionHandleAITalk},
		{"summary reference type", action.TypeAISummary, map[string]any{"reference_type": "unknown", "reference_id": refResourceID.String()}, (*activeflowHandler).actionHandleAISummary},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, _ := newCov90Handler(mc)
			af := newCov90Activeflow(activeflow.ReferenceTypeCall, tt.actionType, tt.option)
			if err := tt.handle(h, context.Background(), af); err == nil {
				t.Error("Wrong match. expect: error, got: nil")
			}
		})
	}
}
