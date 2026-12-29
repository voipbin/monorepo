package aicallhandler

import (
	"context"
	"errors"
	"fmt"
	"monorepo/bin-ai-manager/internal/config"
	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/models/team"
	"monorepo/bin-ai-manager/models/tool"
	"monorepo/bin-ai-manager/pkg/aihandler"
	"monorepo/bin-ai-manager/pkg/cachehandler"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	"monorepo/bin-ai-manager/pkg/mcpserverhandler"
	"monorepo/bin-ai-manager/pkg/mcptoolhandler"
	"monorepo/bin-ai-manager/pkg/messagehandler"
	"monorepo/bin-ai-manager/pkg/participanthandler"
	"monorepo/bin-ai-manager/pkg/teamhandler"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cmcustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmvariable "monorepo/bin-flow-manager/models/variable"
	fmverification "monorepo/bin-flow-manager/models/verification"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"
	reflect "reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	gomock "go.uber.org/mock/gomock"
)

func Test_startReferenceTypeCall(t *testing.T) {
	tests := []struct {
		name string

		ai             *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		activeflowID   uuid.UUID
		referenceID    uuid.UUID

		responseConfbridge        *cmconfbridge.Confbridge
		responseUUIDPipecatcallID uuid.UUID
		responseUUIDAIcallID      uuid.UUID
		responseAIcall            *aicall.AIcall
		responseMessages          []*message.Message
		responsePipecatcall       *pmpipecatcall.Pipecatcall

		expectAIcall              *aicall.AIcall
		expectVariables           map[string]string
		expectPipecatcallMessages []map[string]any
		expectLLMType             pmpipecatcall.LLMType
		expectLLMMessages         *message.Message
		expectSTTType             pmpipecatcall.STTType
		expectTTSType             pmpipecatcall.TTSType
		expectTTSVoiceID          string
		expectRes                 *aicall.AIcall
	}{
		{
			name: "normal",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				EngineModel: "openai.gpt-5",
				InitPrompt:  "hello, this is init prompt message.",
				TTSType:     ai.TTSTypeElevenLabs,
				TTSVoiceID:  "21m00Tcm4TlvDq8ikWAM",
				STTType:     ai.STTTypeDeepgram,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
			activeflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
			referenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),

			responseConfbridge: &cmconfbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				},
			},
			responseUUIDPipecatcallID: uuid.FromStringOrNil("a4e5c7ae-b539-11f0-ac68-c38f244d145b"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("a6cd01d0-d785-467f-9069-684e46cc2644"),
			responseAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a6cd01d0-d785-467f-9069-684e46cc2644"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
				AIEngineModel:  ai.EngineModel("openai.gpt-5"),
				AITTSType:      ai.TTSTypeElevenLabs,
				AITTSVoiceID:   "21m00Tcm4TlvDq8ikWAM",
				AISTTType:      ai.STTTypeDeepgram,
				ActiveflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
				ReferenceType:  aicall.ReferenceTypeCall,
				ReferenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),
				ConfbridgeID:   uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				PipecatcallID:  uuid.FromStringOrNil("a4e5c7ae-b539-11f0-ac68-c38f244d145b"),

				STTLanguage: "en-US",
				Status:      aicall.StatusInitiating,
			},
			responseMessages: []*message.Message{
				{
					Role:    "assistant",
					Content: "test assistant message.",
				},
			},
			responsePipecatcall: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a4e5c7ae-b539-11f0-ac68-c38f244d145b"),
				},
			},

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a6cd01d0-d785-467f-9069-684e46cc2644"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
				AIEngineModel:  "openai.gpt-5",
				ActiveflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
				ReferenceType:  aicall.ReferenceTypeCall,
				ReferenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),
				ConfbridgeID:   uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				PipecatcallID:  uuid.FromStringOrNil("a4e5c7ae-b539-11f0-ac68-c38f244d145b"),

				STTLanguage: "en-US",
				Status:      aicall.StatusInitiating,
			},
			expectVariables: map[string]string{
				variableID:            "a6cd01d0-d785-467f-9069-684e46cc2644",
				variableAIID:          "a4107e6e-f06d-11ef-9b7a-03c848b3bb41",
				variableAIEngineModel: "openai.gpt-5",
				variableConfbridgeID:  "ec6d153d-dd5a-4eef-bc27-8fcebe100704",

				variableSTTLanguage:   "en-US",
				variablePipecatcallID: "a4e5c7ae-b539-11f0-ac68-c38f244d145b",
			},
			expectLLMType: pmpipecatcall.LLMType("openai.gpt-5"),
			expectLLMMessages: &message.Message{
				Role:    message.RoleSystem,
				Content: "hello, this is init prompt message.",
			},
			expectPipecatcallMessages: []map[string]any{
				{"role": "assistant", "content": "test assistant message."},
			},
			expectTTSType:    pmpipecatcall.TTSTypeElevenLabs,
			expectTTSVoiceID: "21m00Tcm4TlvDq8ikWAM",
			expectSTTType:    pmpipecatcall.STTTypeDeepgram,
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a6cd01d0-d785-467f-9069-684e46cc2644"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
				AIEngineModel:  ai.EngineModel("openai.gpt-5"),
				AITTSType:      ai.TTSTypeElevenLabs,
				AITTSVoiceID:   "21m00Tcm4TlvDq8ikWAM",
				AISTTType:      ai.STTTypeDeepgram,
				ActiveflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
				ReferenceType:  aicall.ReferenceTypeCall,
				ReferenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),
				ConfbridgeID:   uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				PipecatcallID:  uuid.FromStringOrNil("a4e5c7ae-b539-11f0-ac68-c38f244d145b"),

				STTLanguage: "en-US",
				Status:      aicall.StatusInitiating,
			},
		},
		{
			name: "with participant handler",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				EngineModel: "openai.gpt-5",
				InitPrompt:  "hello, this is init prompt message.",
				TTSType:     ai.TTSTypeElevenLabs,
				TTSVoiceID:  "21m00Tcm4TlvDq8ikWAM",
				STTType:     ai.STTTypeDeepgram,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
			activeflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
			referenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),

			responseConfbridge: &cmconfbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				},
			},
			responseUUIDPipecatcallID: uuid.FromStringOrNil("b4e5c7ae-b539-11f0-ac68-c38f244d145b"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("b6cd01d0-d785-467f-9069-684e46cc2644"),
			responseAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b6cd01d0-d785-467f-9069-684e46cc2644"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
				AIEngineModel:  ai.EngineModel("openai.gpt-5"),
				AITTSType:      ai.TTSTypeElevenLabs,
				AITTSVoiceID:   "21m00Tcm4TlvDq8ikWAM",
				AISTTType:      ai.STTTypeDeepgram,
				ActiveflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
				ReferenceType:  aicall.ReferenceTypeCall,
				ReferenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),
				ConfbridgeID:   uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				PipecatcallID:  uuid.FromStringOrNil("b4e5c7ae-b539-11f0-ac68-c38f244d145b"),
				STTLanguage:    "en-US",
				Status:         aicall.StatusInitiating,
			},
			responseMessages: []*message.Message{
				{
					Role:    "assistant",
					Content: "test assistant message.",
				},
			},
			responsePipecatcall: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b4e5c7ae-b539-11f0-ac68-c38f244d145b"),
				},
			},

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b6cd01d0-d785-467f-9069-684e46cc2644"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
				AIEngineModel:  "openai.gpt-5",
				ActiveflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
				ReferenceType:  aicall.ReferenceTypeCall,
				ReferenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),
				ConfbridgeID:   uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				PipecatcallID:  uuid.FromStringOrNil("b4e5c7ae-b539-11f0-ac68-c38f244d145b"),
				STTLanguage:    "en-US",
				Status:         aicall.StatusInitiating,
			},
			expectVariables: map[string]string{
				variableID:            "b6cd01d0-d785-467f-9069-684e46cc2644",
				variableAIID:          "a4107e6e-f06d-11ef-9b7a-03c848b3bb41",
				variableAIEngineModel: "openai.gpt-5",
				variableConfbridgeID:  "ec6d153d-dd5a-4eef-bc27-8fcebe100704",
				variableSTTLanguage:   "en-US",
				variablePipecatcallID: "b4e5c7ae-b539-11f0-ac68-c38f244d145b",
			},
			expectLLMType: pmpipecatcall.LLMType("openai.gpt-5"),
			expectLLMMessages: &message.Message{
				Role:    message.RoleSystem,
				Content: "hello, this is init prompt message.",
			},
			expectPipecatcallMessages: []map[string]any{
				{"role": "assistant", "content": "test assistant message."},
			},
			expectTTSType:    pmpipecatcall.TTSTypeElevenLabs,
			expectTTSVoiceID: "21m00Tcm4TlvDq8ikWAM",
			expectSTTType:    pmpipecatcall.STTTypeDeepgram,
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b6cd01d0-d785-467f-9069-684e46cc2644"),
					CustomerID: uuid.FromStringOrNil("483054da-13f5-42de-a785-dc20598726c1"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("a4107e6e-f06d-11ef-9b7a-03c848b3bb41"),
				AIEngineModel:  ai.EngineModel("openai.gpt-5"),
				AITTSType:      ai.TTSTypeElevenLabs,
				AITTSVoiceID:   "21m00Tcm4TlvDq8ikWAM",
				AISTTType:      ai.STTTypeDeepgram,
				ActiveflowID:   uuid.FromStringOrNil("a47265a2-f06d-11ef-8317-2bf92ae88a9d"),
				ReferenceType:  aicall.ReferenceTypeCall,
				ReferenceID:    uuid.FromStringOrNil("a4a663fc-f06d-11ef-aeb9-6b2d8f0da3ac"),
				ConfbridgeID:   uuid.FromStringOrNil("ec6d153d-dd5a-4eef-bc27-8fcebe100704"),
				PipecatcallID:  uuid.FromStringOrNil("b4e5c7ae-b539-11f0-ac68-c38f244d145b"),
				STTLanguage:    "en-US",
				Status:         aicall.StatusInitiating,
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			if tt.name == "with participant handler" {
				mockParticipant := participanthandler.NewMockParticipantHandler(mc)
				mockParticipant.EXPECT().Create(gomock.Any(), gomock.Any(), tt.ai.ID).Return(nil).Times(1)
				h.participantHandler = mockParticipant
			}
			ctx := context.Background()

			mockReq.EXPECT().CallV1ConfbridgeCreate(ctx, cmcustomer.IDAIManager, tt.activeflowID, cmconfbridge.ReferenceTypeAI, tt.ai.ID, cmconfbridge.TypeConference).Return(tt.responseConfbridge, nil)

			// startAIcall
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDPipecatcallID)
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDAIcallID)
			mockDB.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, gomock.Any()).Return(tt.responseAIcall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
			mockMessage.EXPECT().Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&message.Message{}, nil)

			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.activeflowID, tt.expectVariables).Return(nil)
			// startInitMessages + buildPromptSnapshots both substitute the AI init prompt
			mockReq.EXPECT().FlowV1VariableSubstitute(ctx, tt.responseAIcall.ActiveflowID, tt.ai.InitPrompt).Return(tt.ai.InitPrompt, nil).Times(2)

			// startPipecatcall
			mockMessage.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(tt.responseAIcall.ID)).Return([]*message.Message{}, nil)
			mockMessage.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(tt.responseAIcall.ID)).Return(tt.responseMessages, nil)
			mockReq.EXPECT().PipecatV1PipecatcallStart(
				ctx,
				tt.responseAIcall.PipecatcallID,
				tt.responseAIcall.CustomerID,
				tt.responseAIcall.ActiveflowID,
				pmpipecatcall.ReferenceTypeAICall,
				tt.responseAIcall.ID,
				tt.expectLLMType,
				tt.expectPipecatcallMessages,
				tt.expectSTTType,
				tt.responseAIcall.STTLanguage,
				tt.expectTTSType,
				"",
				tt.expectTTSVoiceID,
			).Return(tt.responsePipecatcall, nil)

			res, err := h.startReferenceTypeCall(ctx, uuid.Nil, tt.ai, tt.assistanceType, tt.assistanceID, tt.activeflowID, tt.referenceID, nil, uuid.Nil)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			time.Sleep(100 * time.Millisecond)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_startReferenceTypeNone(t *testing.T) {
	tests := []struct {
		name string

		ai             *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID

		responseUUIDPipecatcallID uuid.UUID
		responseUUIDAIcallID      uuid.UUID
		responseAIcall            *aicall.AIcall

		expectAIcall *aicall.AIcall
		expectRes    *aicall.AIcall
	}{
		{
			name: "normal",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("1d758ff0-f06f-11ef-bcb1-1ff1f3691915"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				InitPrompt:  "hello, this is init prompt message.",
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("1d758ff0-f06f-11ef-bcb1-1ff1f3691915"),

			responseUUIDPipecatcallID: uuid.FromStringOrNil("78a31220-b465-11f0-a3f2-b77bb59ccdcd"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("1e1a95ea-f06f-11ef-b98e-cf0423a1e383"),
			responseAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("1e1a95ea-f06f-11ef-b98e-cf0423a1e383"),
				},
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("1e1a95ea-f06f-11ef-b98e-cf0423a1e383"),
				},
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			// startAIcall
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDPipecatcallID)
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDAIcallID)
			mockDB.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, gomock.Any()).Return(tt.responseAIcall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
			mockMessage.EXPECT().Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes().Return(&message.Message{}, nil)

			mockDB.EXPECT().AIcallUpdate(ctx, tt.responseAIcall.ID, gomock.Any()).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, tt.responseAIcall.ID).Return(tt.responseAIcall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.responseAIcall.CustomerID, aicall.EventTypeStatusProgressing, tt.responseAIcall)

			res, err := h.startReferenceTypeNone(ctx, uuid.Nil, tt.ai, tt.assistanceType, tt.assistanceID, uuid.Nil, nil, uuid.Nil)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			time.Sleep(100 * time.Millisecond)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_startReferenceTypeConversation(t *testing.T) {
	// ensure idle threshold is set deterministically for cases that depend on it
	config.SetAIcallConversationIdleTimeoutHoursForTest(24)

	freshTM := time.Now().Add(-1 * time.Hour)
	expiredTM := time.Now().Add(-25 * time.Hour)

	type mocks struct {
		util      *utilhandler.MockUtilHandler
		req       *requesthandler.MockRequestHandler
		notify    *notifyhandler.MockNotifyHandler
		db        *dbhandler.MockDBHandler
		ai        *aihandler.MockAIHandler
		team      *teamhandler.MockTeamHandler
		message   *messagehandler.MockMessageHandler
		mcpServer *mcpserverhandler.MockMcpServerHandler
		mcpTool   *mcptoolhandler.MockMcpToolHandler
	}

	tests := []struct {
		name string

		ai             *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		activeflowID   uuid.UUID
		referenceID    uuid.UUID

		mockSetup func(ctx context.Context, m *mocks)

		expectRes *aicall.AIcall

		// expectErr — when true, the function MUST return a non-nil error
		// AND res MUST be nil. expectRes is ignored when expectErr is true,
		// but expectErrSubstring (when set) MUST be a substring of err.Error().
		expectErr          bool
		expectErrSubstring string

		// wireMcpHandlers — when true, the MCP server/tool handlers are
		// injected so refreshMcpToolMap actually runs and the sub-case can
		// assert WHICH AI's whitelist reaches the tool map. Leaving them nil
		// is what let the reuse half of D28 be re-introduced with every test
		// still passing.
		wireMcpHandlers bool

		// expectIdleExpiredInc — when true, the idle-expired counter
		// (promAIcallIdleExpiredTotal) MUST increment by exactly 1 across
		// the call. When false, it MUST NOT change.
		expectIdleExpiredInc bool
	}{
		{
			name: "reuse: alive previous pipecat — interrupt invoked",

			// Wired so the reuse branch's MCP refresh actually runs on a PLAIN AI
			// aicall: this is what makes the team gate at start.go:370 observable
			// here (without it the resolver would fetch the AI a second time).
			wireMcpHandlers: true,

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				InitPrompt:  "hello, this is init prompt message.",
				STTLanguage: "en-US",
				// `a` IS the governing AI for a plain AI aicall, so exactly one
				// server fetch must happen and no team lookup at all.
				McpServerIDs: []uuid.UUID{uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")},
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("d184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				existingAIcallID := uuid.FromStringOrNil("d1319db4-30dd-11f0-8747-a7f601e136a5")
				oldPCC := uuid.FromStringOrNil("aaaaaaaa-0001-11f0-aaaa-aaaaaaaaaaaa")
				newPCC := uuid.FromStringOrNil("017c1c12-b737-11f0-80ad-032b0dde6a93")
				existing := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         existingAIcallID,
						CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					// Explicitly AI-typed. These reuse fixtures used to leave this at
					// the zero value, which hit the resolver's fail-closed default
					// and made the team gate unobservable on the reuse path.
					AssistanceType: aicall.AssistanceTypeAI,
					AssistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					AIEngineModel:  "openai.gpt-5-nano",
					Status:         aicall.StatusProgressing,
					TMUpdate:       &freshTM,
					PipecatcallID:  oldPCC,
				}
				pipecatcall := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{ID: oldPCC},
					HostID:   "host1",
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("3f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "test user message.",
					},
				}, nil)

				// GetByReferenceID returns existing reusable AIcall
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existing, nil)

				// interruptPreviousPipecatcall: get -> ping ok -> terminate
				m.req.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), oldPCC).Return(pipecatcall, nil)
				m.req.EXPECT().PipecatV1Ping(gomock.Any(), "host1").Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminate(gomock.Any(), "host1", oldPCC).Return(nil, nil)

				// new pipecatcall ID + atomic UpdatePipecatcallIDAndActiveflowID
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.db.EXPECT().AIcallUpdateIfActive(ctx, existingAIcallID, map[aicall.Field]any{
					aicall.FieldPipecatcallID: newPCC,
					aicall.FieldActiveflowID:  uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
				}).Return(int64(1), nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)

				// conversation message create
				// The refresh runs on a plain AI aicall: exactly ONE server fetch,
				// governed by `a` itself. No team or member lookup is registered,
				// so removing the reuse branch's team gate fails here.
				m.mcpServer.EXPECT().Get(ctx, uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")).Return(&mcpserver.McpServer{
					Identity: commonidentity.Identity{CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"), ID: uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")},
					Status:   mcpserver.StatusActive,
				}, nil)
				m.mcpTool.EXPECT().ListTools(ctx, uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")).Return([]mcptoolhandler.McpTool{
					{Name: "ai_tool"},
				}, nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existingAIcallID, gomock.Any()).Return(nil)

				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "test user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					existing.PipecatcallID,
					existing.CustomerID,
					existing.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					existing.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d1319db4-30dd-11f0-8747-a7f601e136a5"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
				AIEngineModel:  "openai.gpt-5-nano",
				Status:         aicall.StatusProgressing,
				TMUpdate:       &freshTM,
				PipecatcallID:  uuid.FromStringOrNil("aaaaaaaa-0001-11f0-aaaa-aaaaaaaaaaaa"),
			},
		},
		{
			name: "a consumed verification message is stored as the notice, not as the text of the visitor",

			// Wired so the reuse branch's MCP refresh actually runs on a PLAIN AI
			// aicall: this is what makes the team gate at start.go:370 observable
			// here (without it the resolver would fetch the AI a second time).
			wireMcpHandlers: true,

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				InitPrompt:  "hello, this is init prompt message.",
				STTLanguage: "en-US",
				// `a` IS the governing AI for a plain AI aicall, so exactly one
				// server fetch must happen and no team lookup at all.
				McpServerIDs: []uuid.UUID{uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")},
				ToolNames:    []tool.ToolName{tool.ToolNameRequestVerification},
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("d184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				existingAIcallID := uuid.FromStringOrNil("d1319db4-30dd-11f0-8747-a7f601e136a5")
				oldPCC := uuid.FromStringOrNil("aaaaaaaa-0001-11f0-aaaa-aaaaaaaaaaaa")
				newPCC := uuid.FromStringOrNil("017c1c12-b737-11f0-80ad-032b0dde6a93")
				existing := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         existingAIcallID,
						CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					// Explicitly AI-typed. These reuse fixtures used to leave this at
					// the zero value, which hit the resolver's fail-closed default
					// and made the team gate unobservable on the reuse path.
					AssistanceType: aicall.AssistanceTypeAI,
					AssistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					AIEngineModel:  "openai.gpt-5-nano",
					Status:         aicall.StatusProgressing,
					TMUpdate:       &freshTM,
					PipecatcallID:  oldPCC,
				}
				pipecatcall := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{ID: oldPCC},
					HostID:   "host1",
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("3f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VerificationInput(ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return(&fmverification.AIResult{Consumed: true, Status: fmverification.AIStatusVerified, Message: "it is [removed]"}, nil)
				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "test user message.",
					},
				}, nil)

				// GetByReferenceID returns existing reusable AIcall
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existing, nil)

				// interruptPreviousPipecatcall: get -> ping ok -> terminate
				m.req.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), oldPCC).Return(pipecatcall, nil)
				m.req.EXPECT().PipecatV1Ping(gomock.Any(), "host1").Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminate(gomock.Any(), "host1", oldPCC).Return(nil, nil)

				// new pipecatcall ID + atomic UpdatePipecatcallIDAndActiveflowID
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.db.EXPECT().AIcallUpdateIfActive(ctx, existingAIcallID, map[aicall.Field]any{
					aicall.FieldPipecatcallID: newPCC,
					aicall.FieldActiveflowID:  uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
				}).Return(int64(1), nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)

				// conversation message create
				// The refresh runs on a plain AI aicall: exactly ONE server fetch,
				// governed by `a` itself. No team or member lookup is registered,
				// so removing the reuse branch's team gate fails here.
				m.mcpServer.EXPECT().Get(ctx, uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")).Return(&mcpserver.McpServer{
					Identity: commonidentity.Identity{CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"), ID: uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")},
					Status:   mcpserver.StatusActive,
				}, nil)
				m.mcpTool.EXPECT().ListTools(ctx, uuid.FromStringOrNil("a8888888-0002-11f0-9999-999999999999")).Return([]mcptoolhandler.McpTool{
					{Name: "ai_tool"},
				}, nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existingAIcallID, gomock.Any()).Return(nil)

				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "type: VERIFICATION_EVENT\nstatus: verified\nmessage: it is [removed]\n", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					existing.PipecatcallID,
					existing.CustomerID,
					existing.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					existing.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d1319db4-30dd-11f0-8747-a7f601e136a5"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
				AIEngineModel:  "openai.gpt-5-nano",
				Status:         aicall.StatusProgressing,
				TMUpdate:       &freshTM,
				PipecatcallID:  uuid.FromStringOrNil("aaaaaaaa-0001-11f0-aaaa-aaaaaaaaaaaa"),
			},
		},
		{
			name: "reuse: dead previous pipecat — interrupt skipped after ping",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("d184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				existingAIcallID := uuid.FromStringOrNil("b1319db4-30dd-11f0-8747-a7f601e136a5")
				oldPCC := uuid.FromStringOrNil("bbbbbbbb-0001-11f0-bbbb-bbbbbbbbbbbb")
				newPCC := uuid.FromStringOrNil("117c1c12-b737-11f0-80ad-032b0dde6a93")
				existing := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         existingAIcallID,
						CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					AIEngineModel: "openai.gpt-5-nano",
					Status:        aicall.StatusProgressing,
					TMUpdate:      &freshTM,
					PipecatcallID: oldPCC,
				}
				pipecatcall := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{ID: oldPCC},
					HostID:   "host2",
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("4f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "another user message.",
					},
				}, nil)

				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existing, nil)

				// interruptPreviousPipecatcall: get -> ping fails -> NO terminate
				m.req.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), oldPCC).Return(pipecatcall, nil)
				m.req.EXPECT().PipecatV1Ping(gomock.Any(), "host2").Return(context.DeadlineExceeded)
				// no PipecatV1PipecatcallTerminate expectation

				// new pipecatcall ID + atomic UpdatePipecatcallIDAndActiveflowID
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.db.EXPECT().AIcallUpdateIfActive(ctx, existingAIcallID, map[aicall.Field]any{
					aicall.FieldPipecatcallID: newPCC,
					aicall.FieldActiveflowID:  uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
				}).Return(int64(1), nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)

				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "another user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					existing.PipecatcallID,
					existing.CustomerID,
					existing.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					existing.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b1319db4-30dd-11f0-8747-a7f601e136a5"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				AIEngineModel: "openai.gpt-5-nano",
				Status:        aicall.StatusProgressing,
				TMUpdate:      &freshTM,
				PipecatcallID: uuid.FromStringOrNil("bbbbbbbb-0001-11f0-bbbb-bbbbbbbbbbbb"),
			},
		},
		{
			name: "fresh: GetByReferenceID returns error — startAIcallByMessaging path",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("c0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("c184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				newPCC := uuid.FromStringOrNil("cccccccc-0001-11f0-cccc-cccccccccccc")
				newAIcallID := uuid.FromStringOrNil("cccccccc-0002-11f0-cccc-cccccccccccc")
				createdAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
					AIEngineModel: ai.EngineModelOpenaiGPT5,
					Status:        aicall.StatusInitiating,
				}
				progressingAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
					AIEngineModel: ai.EngineModelOpenaiGPT5,
					Status:        aicall.StatusProgressing,
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("5f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "fresh user message.",
					},
				}, nil)

				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(nil, errors.New("not found"))

				// startAIcallByMessaging internal calls: pipecatcall id + create
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.util.EXPECT().UUIDCreate().Return(newAIcallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(createdAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

				// setActiveflowVariables
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)

				// startInitMessages — system prompt only (no init prompt set)
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// UpdateStatus -> Progressing
				m.db.EXPECT().AIcallUpdate(ctx, newAIcallID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(progressingAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingAIcall.CustomerID, aicall.EventTypeStatusProgressing, progressingAIcall)

				// conversation message create
				m.message.EXPECT().Create(ctx, uuid.Nil, progressingAIcall.CustomerID, progressingAIcall.ID, progressingAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "fresh user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					progressingAIcall.PipecatcallID,
					progressingAIcall.CustomerID,
					progressingAIcall.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					progressingAIcall.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("cccccccc-0002-11f0-cccc-cccccccccccc"),
					CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
				AIEngineModel: ai.EngineModelOpenaiGPT5,
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "guard: existing aicall of another customer is ignored, not touched, fresh one is created",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("c0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("c184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				newPCC := uuid.FromStringOrNil("cccccccc-0001-11f0-cccc-cccccccccccc")
				newAIcallID := uuid.FromStringOrNil("cccccccc-0002-11f0-cccc-cccccccccccc")
				createdAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
					AIEngineModel: ai.EngineModelOpenaiGPT5,
					Status:        aicall.StatusInitiating,
				}
				progressingAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
					AIEngineModel: ai.EngineModelOpenaiGPT5,
					Status:        aicall.StatusProgressing,
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("5f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "fresh user message.",
					},
				}, nil)

				foreignIdle := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("cccccccc-0099-11f0-cccc-cccccccccccc"),
						CustomerID: uuid.FromStringOrNil("cdbecf3a-0000-11ef-bb0a-bfec64e31a47"),
					},
					Status:        aicall.StatusProgressing,
					TMUpdate:      &expiredTM,
					PipecatcallID: uuid.FromStringOrNil("cccccccc-0098-11f0-cccc-cccccccccccc"),
				}
				// The lookup is scoped to the AI's customer. A row of another
				// customer is not reused and, although idle-expired, is not
				// terminated: no UpdateStatus / interrupt expectation exists for it.
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"), gomock.Any()).Return(foreignIdle, nil)

				// startAIcallByMessaging internal calls: pipecatcall id + create
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.util.EXPECT().UUIDCreate().Return(newAIcallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(createdAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

				// setActiveflowVariables
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)

				// startInitMessages — system prompt only (no init prompt set)
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// UpdateStatus -> Progressing
				m.db.EXPECT().AIcallUpdate(ctx, newAIcallID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(progressingAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingAIcall.CustomerID, aicall.EventTypeStatusProgressing, progressingAIcall)

				// conversation message create
				m.message.EXPECT().Create(ctx, uuid.Nil, progressingAIcall.CustomerID, progressingAIcall.ID, progressingAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "fresh user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					progressingAIcall.PipecatcallID,
					progressingAIcall.CustomerID,
					progressingAIcall.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					progressingAIcall.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("cccccccc-0002-11f0-cccc-cccccccccccc"),
					CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
				AIEngineModel: ai.EngineModelOpenaiGPT5,
				Status:        aicall.StatusProgressing,
			},
		},
		{
			// Verifies that a transient DB failure on UpdateStatus(Progressing)
			// does NOT drop the user's message: the function logs a warning and
			// proceeds with messageHandler.Create + startPipecatcall using the
			// freshly created AIcall (still at StatusInitiating). The status
			// field is observability-only and AIcall behavior is correct
			// regardless.
			name: "fresh path: UpdateStatus fails — proceeds anyway",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("c0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("c184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				newPCC := uuid.FromStringOrNil("cccccccc-1001-11f0-cccc-cccccccccccc")
				newAIcallID := uuid.FromStringOrNil("cccccccc-1002-11f0-cccc-cccccccccccc")
				createdAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
					AIEngineModel: ai.EngineModelOpenaiGPT5,
					Status:        aicall.StatusInitiating,
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("5f97dd3a-c663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "fresh user message — update fails.",
					},
				}, nil)

				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(nil, errors.New("not found"))

				// startAIcallByMessaging internal calls
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.util.EXPECT().UUIDCreate().Return(newAIcallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(createdAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())

				// setActiveflowVariables
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)

				// startInitMessages — system prompt only (no init prompt set)
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// UpdateStatus -> Progressing FAILS at AIcallUpdate (no Get / PublishWebhookEvent follow-up).
				// Per fix: log warn, do NOT fail the request. Subsequent calls should still happen
				// against the createdAIcall (still StatusInitiating since update failed).
				m.db.EXPECT().AIcallUpdate(ctx, newAIcallID, gomock.Any()).Return(errors.New("transient db error"))

				// conversation message create — proceeds despite UpdateStatus failure
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "fresh user message — update fails.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall — proceeds despite UpdateStatus failure
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(createdAIcall.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(createdAIcall.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					createdAIcall.PipecatcallID,
					createdAIcall.CustomerID,
					createdAIcall.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					createdAIcall.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			// Returned AIcall is the pre-update copy (StatusInitiating) since UpdateStatus failed
			// and res was not reassigned.
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("cccccccc-1002-11f0-cccc-cccccccccccc"),
					CustomerID: uuid.FromStringOrNil("cdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				ActiveflowID:  uuid.FromStringOrNil("c15ae476-30dd-11f0-87af-67d3c47111a7"),
				AIEngineModel: ai.EngineModelOpenaiGPT5,
				Status:        aicall.StatusInitiating,
			},
		},
		{
			name: "fresh: existing AIcall is StatusTerminated — recreate",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("e0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("edbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("e0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("e15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("e184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				oldAIcallID := uuid.FromStringOrNil("dddddddd-0001-11f0-dddd-dddddddddddd")
				oldPCC := uuid.FromStringOrNil("dddddddd-0099-11f0-dddd-dddddddddddd")
				newPCC := uuid.FromStringOrNil("eeeeeeee-0001-11f0-eeee-eeeeeeeeeeee")
				newAIcallID := uuid.FromStringOrNil("eeeeeeee-0002-11f0-eeee-eeeeeeeeeeee")
				existingTerminated := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         oldAIcallID,
						CustomerID: uuid.FromStringOrNil("edbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					Status:        aicall.StatusTerminated,
					TMUpdate:      &freshTM,
					PipecatcallID: oldPCC,
				}
				createdAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("edbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID: uuid.FromStringOrNil("e15ae476-30dd-11f0-87af-67d3c47111a7"),
					Status:       aicall.StatusInitiating,
				}
				progressingAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("edbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID: uuid.FromStringOrNil("e15ae476-30dd-11f0-87af-67d3c47111a7"),
					Status:       aicall.StatusProgressing,
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("6f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "post-terminated user message.",
					},
				}, nil)

				// GetByReferenceID returns terminated AIcall
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existingTerminated, nil)

				// NO interruptPreviousPipecatcall (idle-expiry branch is short-circuited because status is already StatusTerminated)
				// NO UpdateStatus(StatusTerminated) on the old AIcall

				// startAIcallByMessaging
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.util.EXPECT().UUIDCreate().Return(newAIcallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(createdAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// UpdateStatus -> Progressing on new AIcall
				m.db.EXPECT().AIcallUpdate(ctx, newAIcallID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(progressingAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingAIcall.CustomerID, aicall.EventTypeStatusProgressing, progressingAIcall)

				// conversation message create
				m.message.EXPECT().Create(ctx, uuid.Nil, progressingAIcall.CustomerID, progressingAIcall.ID, progressingAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "post-terminated user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					progressingAIcall.PipecatcallID,
					progressingAIcall.CustomerID,
					progressingAIcall.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					progressingAIcall.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("eeeeeeee-0002-11f0-eeee-eeeeeeeeeeee"),
					CustomerID: uuid.FromStringOrNil("edbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				ActiveflowID: uuid.FromStringOrNil("e15ae476-30dd-11f0-87af-67d3c47111a7"),
				Status:       aicall.StatusProgressing,
			},
		},
		{
			name: "fresh: idle-expired AIcall — terminate then recreate",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("f0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("fdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("f0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("f15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("f184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				oldAIcallID := uuid.FromStringOrNil("a1111111-0001-11f0-aaaa-aaaaaaaaaaaa")
				oldPCC := uuid.FromStringOrNil("a1111111-0099-11f0-aaaa-aaaaaaaaaaaa")
				newPCC := uuid.FromStringOrNil("a2222222-0001-11f0-aaaa-aaaaaaaaaaaa")
				newAIcallID := uuid.FromStringOrNil("a2222222-0002-11f0-aaaa-aaaaaaaaaaaa")
				existingIdle := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         oldAIcallID,
						CustomerID: uuid.FromStringOrNil("fdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					Status:        aicall.StatusProgressing,
					TMUpdate:      &expiredTM,
					PipecatcallID: oldPCC,
				}
				terminatedOld := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         oldAIcallID,
						CustomerID: uuid.FromStringOrNil("fdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					Status:        aicall.StatusTerminated,
					PipecatcallID: oldPCC,
				}
				createdAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("fdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID: uuid.FromStringOrNil("f15ae476-30dd-11f0-87af-67d3c47111a7"),
					Status:       aicall.StatusInitiating,
				}
				progressingAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("fdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					ActiveflowID: uuid.FromStringOrNil("f15ae476-30dd-11f0-87af-67d3c47111a7"),
					Status:       aicall.StatusProgressing,
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("7f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "after-idle user message.",
					},
				}, nil)

				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existingIdle, nil)

				// idle-expiry branch: UpdateStatus(StatusTerminated) on the OLD AIcall
				m.util.EXPECT().TimeNow().DoAndReturn(func() *time.Time { now := time.Now(); return &now })
				m.db.EXPECT().AIcallUpdate(ctx, oldAIcallID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, oldAIcallID).Return(terminatedOld, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, terminatedOld.CustomerID, aicall.EventTypeStatusTerminated, terminatedOld)

				// startAIcallByMessaging
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.util.EXPECT().UUIDCreate().Return(newAIcallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(createdAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// UpdateStatus -> Progressing on the NEW AIcall
				m.db.EXPECT().AIcallUpdate(ctx, newAIcallID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(progressingAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingAIcall.CustomerID, aicall.EventTypeStatusProgressing, progressingAIcall)

				// conversation message create
				m.message.EXPECT().Create(ctx, uuid.Nil, progressingAIcall.CustomerID, progressingAIcall.ID, progressingAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "after-idle user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					progressingAIcall.PipecatcallID,
					progressingAIcall.CustomerID,
					progressingAIcall.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					progressingAIcall.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a2222222-0002-11f0-aaaa-aaaaaaaaaaaa"),
					CustomerID: uuid.FromStringOrNil("fdbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				ActiveflowID: uuid.FromStringOrNil("f15ae476-30dd-11f0-87af-67d3c47111a7"),
				Status:       aicall.StatusProgressing,
			},
			expectIdleExpiredInc: true,
		},
		{
			name: "team smoke: reuse + alive previous pipecat",

			wireMcpHandlers: true,

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				STTLanguage: "en-US",
				// The start-member AI bound at entry whitelists a DIFFERENT
				// server, and no expectation is registered for it: if it ever
				// governed the refresh, gomock would reject the unexpected fetch.
				McpServerIDs: []uuid.UUID{uuid.FromStringOrNil("a8888888-0009-11f0-9999-999999999999")},
			},
			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("d184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				existingAIcallID := uuid.FromStringOrNil("a3333333-0001-11f0-9999-999999999999")
				oldPCC := uuid.FromStringOrNil("a3333333-0099-11f0-9999-999999999999")
				newPCC := uuid.FromStringOrNil("a4444444-0001-11f0-9999-999999999999")
				teamID := uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef")
				memberID := uuid.FromStringOrNil("a5555555-0001-11f0-9999-999999999999")
				memberAIID := uuid.FromStringOrNil("a6666666-0001-11f0-9999-999999999999")
				curServerID := uuid.FromStringOrNil("a8888888-0001-11f0-9999-999999999999")
				existing := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         existingAIcallID,
						CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					AssistanceType:  aicall.AssistanceTypeTeam,
					AssistanceID:    teamID,
					AIEngineModel:   "openai.gpt-5-nano", // stale snapshot; resolveTeamMemberForSend overrides it
					Status:          aicall.StatusProgressing,
					TMUpdate:        &freshTM,
					PipecatcallID:   oldPCC,
					CurrentMemberID: memberID,
				}
				pipecatcall := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{ID: oldPCC},
					HostID:   "host-team",
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("8f97dd3a-b663-11f0-b2ae-0b46e18cb363"),
					},
				}

				// a team conversation passes the message through the verification first.
				m.req.EXPECT().FlowV1VerificationInput(ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return(&fmverification.AIResult{}, nil)

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "team user message.",
					},
				}, nil)

				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existing, nil)

				// interruptPreviousPipecatcall: alive
				m.req.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), oldPCC).Return(pipecatcall, nil)
				m.req.EXPECT().PipecatV1Ping(gomock.Any(), "host-team").Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminate(gomock.Any(), "host-team", oldPCC).Return(nil, nil)

				// new pipecatcall ID + atomic UpdatePipecatcallIDAndActiveflowID
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.db.EXPECT().AIcallUpdateIfActive(ctx, existingAIcallID, map[aicall.Field]any{
					aicall.FieldPipecatcallID: newPCC,
					aicall.FieldActiveflowID:  uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
				}).Return(int64(1), nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)

				// resolveTeamMemberForSend: refresh AIEngineModel from current member's AI.
				// CurrentMemberID matches a team member, so no fallback / no UpdateCurrentMemberID call.
				m.team.EXPECT().Get(ctx, teamID).Return(&team.Team{
					Identity:      commonidentity.Identity{ID: teamID},
					StartMemberID: uuid.FromStringOrNil("a7777777-0001-11f0-9999-999999999999"),
					Members: []team.Member{
						{ID: memberID, AIID: memberAIID},
					},
				}, nil)
				// Twice: once for resolveActiveAIForMcp (the MCP tool map must be built
				// from the CURRENT member's whitelist, not the start member's), once for
				// resolveTeamMemberForSend's engine-model override.
				// The CURRENT member's AI whitelists curServerID. The start
				// member's AI (never fetched on this path) whitelists a
				// different server, so the tool map below proves which AI
				// governed the refresh.
				m.ai.EXPECT().Get(ctx, memberAIID).Return(&ai.AI{
					Identity:     commonidentity.Identity{CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"), ID: memberAIID},
					EngineModel:  "grok.grok-3", // resolved engine model overrides the stale snapshot
					McpServerIDs: []uuid.UUID{curServerID},
				}, nil).Times(2)

				// refreshMcpToolMap -> resolveMcpToolMap, driven by whichever AI the
				// reuse branch chose. Only the CURRENT member's server is set
				// up, so a start-member refresh is rejected by gomock as an
				// unexpected fetch of the start member's server. That aborts the
				// test goroutine inside discoverMcpTools, so the callback below never
				// runs on that mutation -- it is the assertion that catches a
				// refresh which reaches the persist step with the wrong contents
				// (an empty map, or a map missing the current member's server).
				m.mcpServer.EXPECT().Get(ctx, curServerID).Return(&mcpserver.McpServer{
					Identity: commonidentity.Identity{CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"), ID: curServerID},
					Status:   mcpserver.StatusActive,
				}, nil)
				m.mcpTool.EXPECT().ListTools(ctx, curServerID).Return([]mcptoolhandler.McpTool{
					{Name: "cur_tool"},
				}, nil)
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existingAIcallID, gomock.Any()).
					DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[aicall.Field]any) error {
						metadata, ok := fields[aicall.FieldMetadata].(map[string]any)
						if !ok {
							t.Errorf("metadata field missing from the tool-map update")
							return nil
						}
						toolMap, ok := metadata[aicall.MetaKeyMcpToolMap].(map[string]aicall.McpToolRef)
						if !ok {
							t.Errorf("mcp tool map missing from the metadata")
							return nil
						}
						// D28: the map MUST be built from the CURRENT member's
						// whitelist. A start-member map would be empty here.
						found := false
						for _, ref := range toolMap {
							if ref.ServerID == curServerID {
								found = true
							}
						}
						if !found {
							t.Errorf("tool map was not built from the current member's server. want: %s, got: %v", curServerID, toolMap)
						}
						return nil
					})

				// resolveActiveAIForMcp also walks the team to reach the current member.
				m.team.EXPECT().Get(ctx, teamID).Return(&team.Team{
					Identity:      commonidentity.Identity{ID: teamID},
					StartMemberID: uuid.FromStringOrNil("a7777777-0001-11f0-9999-999999999999"),
					Members: []team.Member{
						{ID: memberID, AIID: memberAIID},
					},
				}, nil)

				// resolveActiveAIIDFromAIcall: get team to find CurrentMemberID's AIID.
				m.team.EXPECT().Get(ctx, teamID).Return(&team.Team{
					Identity:      commonidentity.Identity{ID: teamID},
					StartMemberID: uuid.FromStringOrNil("a7777777-0001-11f0-9999-999999999999"),
					Members: []team.Member{
						{ID: memberID, AIID: memberAIID},
					},
				}, nil)

				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "team user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					existing.PipecatcallID,
					existing.CustomerID,
					existing.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					existing.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a3333333-0001-11f0-9999-999999999999"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				AssistanceType:  aicall.AssistanceTypeTeam,
				AssistanceID:    uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
				AIEngineModel:   "grok.grok-3", // overridden by resolveTeamMemberForSend
				Status:          aicall.StatusProgressing,
				TMUpdate:        &freshTM,
				PipecatcallID:   uuid.FromStringOrNil("a3333333-0099-11f0-9999-999999999999"),
				CurrentMemberID: uuid.FromStringOrNil("a5555555-0001-11f0-9999-999999999999"),
			},
		},
		{
			// D28 degraded: the resolver cannot reach the team, so it returns
			// nil and the reuse branch keeps the start-member `a`. The refresh
			// MUST still run: skipping it would leave a previous member's stale
			// tool map in place, which is the state D28 exists to prevent.
			name: "team degraded: team unfetchable — refresh still runs with the start-member AI",

			wireMcpHandlers: true,

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				STTLanguage:  "en-US",
				McpServerIDs: []uuid.UUID{uuid.FromStringOrNil("a9999999-0001-11f0-9999-999999999999")},
			},
			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
			activeflowID:   uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
			referenceID:    uuid.FromStringOrNil("d184c87c-30dd-11f0-8bbf-d773a2d31d73"),

			mockSetup: func(ctx context.Context, m *mocks) {
				existingAIcallID := uuid.FromStringOrNil("a3333333-0002-11f0-9999-999999999999")
				oldPCC := uuid.FromStringOrNil("a3333333-0098-11f0-9999-999999999999")
				newPCC := uuid.FromStringOrNil("a4444444-0002-11f0-9999-999999999999")
				teamID := uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef")
				startServerID := uuid.FromStringOrNil("a9999999-0001-11f0-9999-999999999999")
				existing := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         existingAIcallID,
						CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
					},
					AssistanceType:  aicall.AssistanceTypeTeam,
					AssistanceID:    teamID,
					AIEngineModel:   "openai.gpt-5-nano",
					Status:          aicall.StatusProgressing,
					TMUpdate:        &freshTM,
					PipecatcallID:   oldPCC,
					CurrentMemberID: uuid.FromStringOrNil("a5555555-0002-11f0-9999-999999999999"),
				}
				pipecatcall := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{ID: oldPCC},
					HostID:   "host-degraded",
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("8f97dd3a-b664-11f0-b2ae-0b46e18cb363"),
					},
				}

				// a team conversation passes the message through the verification first.
				m.req.EXPECT().FlowV1VerificationInput(ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return(&fmverification.AIResult{}, nil)

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "degraded user message.",
					},
				}, nil)
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existing, nil)

				m.req.EXPECT().PipecatV1PipecatcallGet(gomock.Any(), oldPCC).Return(pipecatcall, nil)
				m.req.EXPECT().PipecatV1Ping(gomock.Any(), "host-degraded").Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminate(gomock.Any(), "host-degraded", oldPCC).Return(nil, nil)

				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.db.EXPECT().AIcallUpdateIfActive(ctx, existingAIcallID, map[aicall.Field]any{
					aicall.FieldPipecatcallID: newPCC,
					aicall.FieldActiveflowID:  uuid.FromStringOrNil("d15ae476-30dd-11f0-87af-67d3c47111a7"),
				}).Return(int64(1), nil)
				// Twice: once for the reuse branch's re-read, once inside
				// refreshMcpToolMap before it writes the tool map back.
				m.db.EXPECT().AIcallGet(ctx, existingAIcallID).Return(existing, nil).Times(2)

				// Every teamHandler.Get on this path fails: resolveActiveAIForMcp,
				// resolveTeamMemberForSend and resolveActiveAIIDFromAIcall each
				// call it once and each degrades independently.
				m.team.EXPECT().Get(ctx, teamID).Return(nil, fmt.Errorf("team backend down")).AnyTimes()

				// The refresh runs anyway, governed by the start-member `a`.
				m.mcpServer.EXPECT().Get(ctx, startServerID).Return(&mcpserver.McpServer{
					Identity: commonidentity.Identity{CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"), ID: startServerID},
					Status:   mcpserver.StatusActive,
				}, nil)
				m.mcpTool.EXPECT().ListTools(ctx, startServerID).Return([]mcptoolhandler.McpTool{
					{Name: "start_tool"},
				}, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existingAIcallID, gomock.Any()).Return(nil)

				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "degraded user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					existing.PipecatcallID,
					existing.CustomerID,
					existing.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					existing.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a3333333-0002-11f0-9999-999999999999"),
					CustomerID: uuid.FromStringOrNil("1dbecf3a-f06f-11ef-bb0a-bfec64e31a47"),
				},
				AssistanceType: aicall.AssistanceTypeTeam,
				AssistanceID:   uuid.FromStringOrNil("d0f2a050-30dd-11f0-b9f5-6fd58444fdef"),
				// The team was unreachable, so the stale snapshot survives.
				AIEngineModel:   "openai.gpt-5-nano",
				Status:          aicall.StatusProgressing,
				TMUpdate:        &freshTM,
				PipecatcallID:   uuid.FromStringOrNil("a3333333-0098-11f0-9999-999999999999"),
				CurrentMemberID: uuid.FromStringOrNil("a5555555-0002-11f0-9999-999999999999"),
			},
		},
		{
			// FlowV1VariableGet returns an error — function aborts before any
			// downstream work (no GetByReferenceID, no startAIcallByMessaging,
			// no messageHandler.Create, no startPipecatcall). Confirms the
			// error is wrapped with the "could not get the activeflow variables"
			// context.
			name: "error: FlowV1VariableGet fails — aborts before any work",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("0a111111-0000-11f0-aaaa-000000000001"),
					CustomerID: uuid.FromStringOrNil("0a111111-0000-11f0-aaaa-000000000002"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("0a111111-0000-11f0-aaaa-000000000001"),
			activeflowID:   uuid.FromStringOrNil("0a111111-0000-11f0-aaaa-000000000003"),
			referenceID:    uuid.FromStringOrNil("0a111111-0000-11f0-aaaa-000000000004"),

			mockSetup: func(ctx context.Context, m *mocks) {
				// Single FlowV1VariableGet expectation that fails. NO downstream
				// calls of any kind: no AIcallGetByCustomerIDAndReferenceID, no message Create,
				// no PipecatcallStart, no UpdateStatus, etc.
				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(nil, errors.New("flow rpc error"))
			},
			expectErr:          true,
			expectErrSubstring: "could not get the activeflow variables",
		},
		{
			// FlowV1VariableGet succeeds but the returned Variable does not
			// contain the "voipbin.conversation_message.text" key — function
			// returns an error. NO GetByReferenceID, NO messageHandler.Create,
			// NO startPipecatcall.
			name: "error: missing conversation_message.text variable — aborts",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("0b222222-0000-11f0-bbbb-000000000001"),
					CustomerID: uuid.FromStringOrNil("0b222222-0000-11f0-bbbb-000000000002"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("0b222222-0000-11f0-bbbb-000000000001"),
			activeflowID:   uuid.FromStringOrNil("0b222222-0000-11f0-bbbb-000000000003"),
			referenceID:    uuid.FromStringOrNil("0b222222-0000-11f0-bbbb-000000000004"),

			mockSetup: func(ctx context.Context, m *mocks) {
				// FlowV1VariableGet returns Variable without the expected key.
				// NO downstream calls.
				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"some.other.variable": "value",
					},
				}, nil)
			},
			expectErr:          true,
			expectErrSubstring: "could not get the conversation message text from the activeflow variables",
		},
		{
			// Existing AIcall is in StatusTerminating — isAIcallReusable returns
			// false, so the fresh path runs. The idle-expiry branch is short-
			// circuited because Status == StatusTerminating, so NO
			// interruptPreviousPipecatcall, NO idle-expired counter increment,
			// NO UpdateStatus(StatusTerminated) on the old AIcall.
			// startAIcallByMessaging runs and UpdateStatus(StatusProgressing)
			// runs on the freshly created AIcall.
			name: "fresh: existing AIcall is StatusTerminating — recreate (no interrupt, no idle-expiry)",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000001"),
					CustomerID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000002"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000001"),
			activeflowID:   uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000003"),
			referenceID:    uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000004"),

			mockSetup: func(ctx context.Context, m *mocks) {
				oldAIcallID := uuid.FromStringOrNil("0c444444-0000-11f0-cccc-000000000001")
				oldPCC := uuid.FromStringOrNil("0c444444-0000-11f0-cccc-000000000099")
				newPCC := uuid.FromStringOrNil("0c555555-0000-11f0-cccc-000000000001")
				newAIcallID := uuid.FromStringOrNil("0c555555-0000-11f0-cccc-000000000002")

				existingTerminating := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         oldAIcallID,
						CustomerID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000002"),
					},
					Status:        aicall.StatusTerminating,
					TMUpdate:      &freshTM,
					PipecatcallID: oldPCC,
				}
				createdAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000002"),
					},
					ActiveflowID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000003"),
					Status:       aicall.StatusInitiating,
				}
				progressingAIcall := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         newAIcallID,
						CustomerID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000002"),
					},
					ActiveflowID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000003"),
					Status:       aicall.StatusProgressing,
				}
				responsePC := &pmpipecatcall.Pipecatcall{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("0c666666-0000-11f0-cccc-000000000001"),
					},
				}

				m.req.EXPECT().FlowV1VariableGet(ctx, gomock.Any()).Return(&fmvariable.Variable{
					Variables: map[string]string{
						"voipbin.conversation_message.text": "post-terminating user message.",
					},
				}, nil)

				// GetByReferenceID returns the StatusTerminating AIcall.
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), gomock.Any()).Return(existingTerminating, nil)

				// NO interruptPreviousPipecatcall (only happens on reuse path).
				// NO idle-expiry branch — short-circuited by Status == StatusTerminating.
				// NO UpdateStatus(StatusTerminated) on the old AIcall.

				// startAIcallByMessaging on the fresh path
				m.util.EXPECT().UUIDCreate().Return(newPCC)
				m.util.EXPECT().UUIDCreate().Return(newAIcallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(createdAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any())
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, createdAIcall.CustomerID, createdAIcall.ID, createdAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// UpdateStatus -> Progressing on the new AIcall
				m.db.EXPECT().AIcallUpdate(ctx, newAIcallID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, newAIcallID).Return(progressingAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingAIcall.CustomerID, aicall.EventTypeStatusProgressing, progressingAIcall)

				// conversation message create
				m.message.EXPECT().Create(ctx, uuid.Nil, progressingAIcall.CustomerID, progressingAIcall.ID, progressingAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleUser, "post-terminating user message.", nil, "", gomock.Any()).Return(&message.Message{}, nil)

				// startPipecatcall
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(progressingAIcall.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(
					ctx,
					progressingAIcall.PipecatcallID,
					progressingAIcall.CustomerID,
					progressingAIcall.ActiveflowID,
					pmpipecatcall.ReferenceTypeAICall,
					progressingAIcall.ID,
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(responsePC, nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("0c555555-0000-11f0-cccc-000000000002"),
					CustomerID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000002"),
				},
				ActiveflowID: uuid.FromStringOrNil("0c333333-0000-11f0-cccc-000000000003"),
				Status:       aicall.StatusProgressing,
			},
			expectIdleExpiredInc: false, // status == Terminating short-circuits idle-expiry
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			m := &mocks{
				util:    utilhandler.NewMockUtilHandler(mc),
				req:     requesthandler.NewMockRequestHandler(mc),
				notify:  notifyhandler.NewMockNotifyHandler(mc),
				db:      dbhandler.NewMockDBHandler(mc),
				ai:      aihandler.NewMockAIHandler(mc),
				team:    teamhandler.NewMockTeamHandler(mc),
				message: messagehandler.NewMockMessageHandler(mc),

				mcpServer: mcpserverhandler.NewMockMcpServerHandler(mc),
				mcpTool:   mcptoolhandler.NewMockMcpToolHandler(mc),
			}

			h := &aicallHandler{
				utilHandler:    m.util,
				reqHandler:     m.req,
				notifyHandler:  m.notify,
				db:             m.db,
				aiHandler:      m.ai,
				teamHandler:    m.team,
				messageHandler: m.message,
			}

			// refreshMcpToolMap returns early unless BOTH MCP handlers are
			// set. Leaving them nil is what let the reuse half of D28 be
			// re-introduced without any test failing, so a sub-case that
			// asserts which AI governs the tool map must wire them; the
			// others keep them nil and are unaffected.
			if tt.wireMcpHandlers {
				h.mcpServerHandler = m.mcpServer
				h.mcptoolHandler = m.mcpTool
			}
			ctx := context.Background()

			tt.mockSetup(ctx, m)

			// Snapshot the idle-expired counter only for the sub-case that
			// triggers it. Other sub-cases use t.Parallel(), so a strict
			// "no change" assertion would race against the idle-expired
			// sub-test's Inc(). Since promAIcallIdleExpiredTotal is uniquely
			// incremented by the idle-expired branch, we assert delta >= 1
			// for the expecting sub-case and skip the assertion otherwise.
			var beforeIdleExpired float64
			if tt.expectIdleExpiredInc {
				beforeIdleExpired = testutil.ToFloat64(promAIcallIdleExpiredTotal)
			}

			res, err := h.startReferenceTypeConversation(ctx, uuid.Nil, tt.ai, tt.assistanceType, tt.assistanceID, tt.activeflowID, tt.referenceID, nil, uuid.Nil)
			if tt.expectErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tt.expectErrSubstring != "" && !strings.Contains(err.Error(), tt.expectErrSubstring) {
					t.Errorf("expected error containing %q, got: %v", tt.expectErrSubstring, err)
				}
				if res != nil {
					t.Errorf("expected nil res on error, got: %v", res)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			time.Sleep(100 * time.Millisecond)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}

			if tt.expectIdleExpiredInc {
				afterIdleExpired := testutil.ToFloat64(promAIcallIdleExpiredTotal)
				delta := afterIdleExpired - beforeIdleExpired
				if delta < 1 {
					t.Errorf("expected idle-expired counter to increment by at least 1, got delta=%f", delta)
				}
			}
		})
	}
}

func Test_getPipecatcallMessages(t *testing.T) {
	// VOIP-1484 boundary fixtures. The cut is STRICT: the boundary row itself
	// (TMCreate == boundary) is the first system row of the current session and
	// must survive.
	sessionBoundary := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	beforeBoundary := sessionBoundary.Add(-1 * time.Hour)
	olderBoundary := sessionBoundary.Add(-2 * time.Hour)
	afterBoundary := sessionBoundary.Add(1 * time.Minute)

	tests := []struct {
		name string

		aicall *aicall.AIcall

		responseSystemMessages []*message.Message
		responseMessages       []*message.Message
		expectRes              []map[string]any
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6754cd08-b62a-11f0-b4a3-13e4f1d01c60"),
				},
			},

			responseMessages: []*message.Message{
				{
					Role:    message.RoleSystem,
					Content: "default common system prompt.",
				}, {
					Role:    message.RoleSystem,
					Content: "default initial system prompt.",
				},
			},
			expectRes: []map[string]any{
				{
					"role":    "system",
					"content": "default initial system prompt.",
				},
				{
					"role":    "system",
					"content": "default common system prompt.",
				},
			},
		},
		{
			name: "filters out notification role messages",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6754cd08-b62a-11f0-b4a3-13e4f1d01c60"),
				},
			},

			responseMessages: []*message.Message{
				{
					Role:    message.RoleAssistant,
					Content: "Hello, how can I help?",
				},
				{
					Role:    message.RoleNotification,
					Content: `{"type":"member_switched","from_member":{"name":"Reception"},"to_member":{"name":"Sales"}}`,
				},
				{
					Role:    message.RoleUser,
					Content: "I need help with billing.",
				},
			},
			expectRes: []map[string]any{
				{
					"role":    "user",
					"content": "I need help with billing.",
				},
				{
					"role":    "assistant",
					"content": "Hello, how can I help?",
				},
			},
		},
		{
			// D2 fix part 1 (design doc §4/§6, design review round 3): a
			// role:tool message's content may carry emit_info_card's "blocks"
			// key. It must be stripped when rebuilding the LLM history for a
			// later turn -- the stored DB row itself is untouched (only this
			// read path is filtered).
			name: "strips blocks from role:tool message content on history rebuild",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f47ac10b-58cc-4372-a567-0e02b2c3d479"),
				},
			},

			responseMessages: []*message.Message{
				{
					Role:       message.RoleTool,
					Content:    `{"tool_call_id":"tc-1","result":"success","message":"Displayed an info card titled 'X'.","resource_type":"card","resource_id":"","blocks":[{"type":"info","title":"X","fields":[{"label":"L","value":"V"}]}]}`,
					ToolCallID: "tc-1",
				},
			},
			expectRes: []map[string]any{
				{
					"role":         "tool",
					"content":      `{"message":"Displayed an info card titled 'X'.","resource_id":"","resource_type":"card","result":"success","tool_call_id":"tc-1"}`,
					"tool_call_id": "tc-1",
				},
			},
		},
		{
			// D2 fix part 2 (design doc §4/§6, design review rounds 5-7): the
			// tool-call REQUEST message's Function.Arguments for emit_info_card
			// must be neutered to a placeholder on history rebuild, while the
			// tool_calls entry itself (id/type/name) is preserved. Defense-in-
			// depth (VOIP-1460), not currently API-pairing-load-bearing.
			name: "neuters emit_info_card tool_calls Arguments while keeping the entry",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a1b2c3d4-58cc-4372-a567-0e02b2c3d479"),
				},
			},

			responseMessages: []*message.Message{
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "tc-1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      message.FunctionCallNameEmitInfoCard,
								Arguments: `{"title":"X","fields":[{"label":"L","value":"V"}]}`,
							},
						},
					},
				},
			},
			expectRes: []map[string]any{
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "tc-1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      message.FunctionCallNameEmitInfoCard,
								Arguments: "{}",
							},
						},
					},
				},
			},
		},
		{
			// No-op guard: every other tool's tool_calls Arguments must survive
			// history rebuild untouched.
			name: "leaves non-emit_info_card tool_calls Arguments untouched",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c3d4e5f6-58cc-4372-a567-0e02b2c3d479"),
				},
			},

			responseMessages: []*message.Message{
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "tc-2",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      message.FunctionCallNameGetContactProfile,
								Arguments: `{}`,
							},
						},
					},
				},
			},
			expectRes: []map[string]any{
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "tc-2",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      message.FunctionCallNameGetContactProfile,
								Arguments: `{}`,
							},
						},
					},
				},
			},
		},
		{
			// The combined, most important regression guard (design doc §6):
			// a full card-bearing turn (tool-call request + tool result, both
			// persisted) rebuilt as the NEXT turn's history must show (a) the
			// role:tool entry's content has no "blocks" key, (b) the preceding
			// role:assistant entry's tool_calls[].function.arguments is the
			// placeholder, while (c) that same tool_calls entry is still
			// present with its original id/type/function.name intact. Both
			// fix parts 1+2 must be exercised together, not just individually.
			name: "full card turn: strips blocks and neuters tool_calls together",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b2c3d4e5-58cc-4372-a567-0e02b2c3d479"),
				},
			},

			// mock returns newest-first; the handler reverses to chronological
			// order, so the tool result (created second) is listed first here.
			responseMessages: []*message.Message{
				{
					Role:       message.RoleTool,
					Content:    `{"tool_call_id":"call_card_1","result":"success","message":"Displayed an info card titled 'Contact Summary'.","resource_type":"card","resource_id":"","blocks":[{"type":"info","title":"Contact Summary","fields":[{"label":"Name","value":"Jane Doe"}]}]}`,
					ToolCallID: "call_card_1",
				},
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "call_card_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      message.FunctionCallNameEmitInfoCard,
								Arguments: `{"title":"Contact Summary","fields":[{"label":"Name","value":"Jane Doe"}]}`,
							},
						},
					},
				},
			},
			expectRes: []map[string]any{
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "call_card_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      message.FunctionCallNameEmitInfoCard,
								Arguments: "{}",
							},
						},
					},
				},
				{
					"role":         "tool",
					"content":      `{"message":"Displayed an info card titled 'Contact Summary'.","resource_id":"","resource_type":"card","result":"success","tool_call_id":"call_card_1"}`,
					"tool_call_id": "call_card_1",
				},
			},
		},
		{
			// VOIP-1733. The rows are returned in stored order and getPipecatcallMessages does not reorder
			// them: bin-pipecat-manager restores "result directly after its call" before the provider
			// sees the history. A notification row stored between a call row and its result row is only
			// skipped, so the call and the result stay next to each other in the output.
			name: "notification row between a tool call and its result is skipped",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c1733000-0001-11f0-8888-000000000001"),
				},
			},

			// newest-first
			responseMessages: []*message.Message{
				{Role: message.RoleAssistant, Content: "Your booking is confirmed."},
				{Role: message.RoleTool, Content: `{"result":"success"}`, ToolCallID: "call_get_1"},
				{Role: message.RoleNotification, Content: `{"type":"member_switched"}`},
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "call_get_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "get_variables",
								Arguments: `{}`,
							},
						},
					},
				},
				{Role: message.RoleUser, Content: "Check my booking."},
			},
			expectRes: []map[string]any{
				{"role": "user", "content": "Check my booking."},
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "call_get_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "get_variables",
								Arguments: `{}`,
							},
						},
					},
				},
				{"role": "tool", "content": `{"result":"success"}`, "tool_call_id": "call_get_1"},
				{"role": "assistant", "content": "Your booking is confirmed."},
			},
		},
		{
			// VOIP-1733. A bot sentence stored between an emit_info_card call row and its result row
			// (the order that makes the provider reject the history) is passed through in stored
			// order, and both emit_info_card transformations still apply: the call arguments are
			// replaced by the placeholder and the result loses its "blocks" key.
			name: "sentence stored between a card call and its result keeps stored order and both transformations",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c1733000-0002-11f0-8888-000000000001"),
				},
			},

			// newest-first
			responseMessages: []*message.Message{
				{Role: message.RoleAssistant, Content: "Here is the summary."},
				{
					Role:       message.RoleTool,
					Content:    `{"result":"success","blocks":[{"type":"info","title":"Contact Summary"}]}`,
					ToolCallID: "call_card_2",
				},
				{Role: message.RoleAssistant, Content: "I'll show you now."},
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "call_card_2",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "emit_info_card",
								Arguments: `{"title":"Contact Summary"}`,
							},
						},
					},
				},
				{Role: message.RoleUser, Content: "Show the summary."},
			},
			expectRes: []map[string]any{
				{"role": "user", "content": "Show the summary."},
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "call_card_2",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "emit_info_card",
								Arguments: `{}`,
							},
						},
					},
				},
				{"role": "assistant", "content": "I'll show you now."},
				{"role": "tool", "content": `{"result":"success"}`, "tool_call_id": "call_card_2"},
				{"role": "assistant", "content": "Here is the summary."},
			},
		},
		{
			// VOIP-1733. MCP tools ("mcp_" prefix) and built-in tools in one turn: ids, names and
			// arguments pass through unchanged, and no row is dropped or reordered on this side.
			name: "mcp_ and built-in tool call rows pass through with ids and arguments unchanged",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c1733000-0003-11f0-8888-000000000001"),
				},
			},

			// newest-first
			responseMessages: []*message.Message{
				{Role: message.RoleTool, Content: `{"result":"success"}`, ToolCallID: "call_set_1"},
				{Role: message.RoleTool, Content: `{"result":"success","items":2}`, ToolCallID: "call_mcp_1"},
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "call_set_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "set_variables",
								Arguments: `{"variables":{"choice":"A"}}`,
							},
						},
					},
				},
				{
					Role: message.RoleAssistant,
					ToolCalls: []message.ToolCall{
						{
							ID:   "call_mcp_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "mcp_search_flights",
								Arguments: `{"from":"X","to":"Y"}`,
							},
						},
					},
				},
				{Role: message.RoleUser, Content: "Find flights and save my choice."},
			},
			expectRes: []map[string]any{
				{"role": "user", "content": "Find flights and save my choice."},
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "call_mcp_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "mcp_search_flights",
								Arguments: `{"from":"X","to":"Y"}`,
							},
						},
					},
				},
				{
					"role":    "assistant",
					"content": "",
					"tool_calls": []message.ToolCall{
						{
							ID:   "call_set_1",
							Type: message.ToolTypeFunction,
							Function: message.FunctionCall{
								Name:      "set_variables",
								Arguments: `{"variables":{"choice":"A"}}`,
							},
						},
					},
				},
				{"role": "tool", "content": `{"result":"success","items":2}`, "tool_call_id": "call_mcp_1"},
				{"role": "tool", "content": `{"result":"success"}`, "tool_call_id": "call_set_1"},
			},
		},
		{
			// VOIP-1484. Rows older than the session boundary are dropped from
			// BOTH fetches, and the boundary row itself (TMCreate == boundary,
			// the first system row the refresh wrote) is KEPT -- dropping it
			// would open the new session with no Insight guardrails at all.
			name: "insight session boundary cuts the previous session from both fetches",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1000000-0001-11f0-8888-000000000001"),
				},
				Metadata: map[string]any{
					aicall.MetaKeyInsightSessionStart: sessionBoundary.Format(time.RFC3339Nano),
				},
			},

			responseSystemMessages: []*message.Message{
				{Role: message.RoleSystem, Content: "current system prompt", TMCreate: &sessionBoundary},
				{Role: message.RoleSystem, Content: "previous system prompt", TMCreate: &beforeBoundary},
			},
			responseMessages: []*message.Message{
				{Role: message.RoleAssistant, Content: "new answer", TMCreate: &afterBoundary},
				{Role: message.RoleUser, Content: "new question", TMCreate: &afterBoundary},
				{Role: message.RoleTool, Content: `{"result":"stale"}`, TMCreate: &beforeBoundary},
				{Role: message.RoleUser, Content: "old question", TMCreate: &olderBoundary},
			},
			expectRes: []map[string]any{
				{"role": "system", "content": "current system prompt"},
				{"role": "user", "content": "new question"},
				{"role": "assistant", "content": "new answer"},
			},
		},
		{
			// A boundary newer than every fetched system row would leave the
			// turn with no system prompt at all. Running with a stale prompt is
			// strictly better, so the cut falls back to the full system fetch.
			name: "insight session boundary that leaves no system rows falls back to all of them",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1000000-0002-11f0-8888-000000000001"),
				},
				Metadata: map[string]any{
					aicall.MetaKeyInsightSessionStart: sessionBoundary.Format(time.RFC3339Nano),
				},
			},

			responseSystemMessages: []*message.Message{
				{Role: message.RoleSystem, Content: "init prompt", TMCreate: &beforeBoundary},
				{Role: message.RoleSystem, Content: "system prompt", TMCreate: &olderBoundary},
			},
			responseMessages: []*message.Message{},
			expectRes: []map[string]any{
				{"role": "system", "content": "system prompt"},
				{"role": "system", "content": "init prompt"},
			},
		},
		{
			// An unparsable boundary is a corrupted write. It degrades to full
			// replay (today's behaviour), never to a silently emptied history.
			name: "an unparsable insight session boundary is treated as absent",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1000000-0003-11f0-8888-000000000001"),
				},
				Metadata: map[string]any{
					aicall.MetaKeyInsightSessionStart: "not-a-timestamp",
				},
			},

			responseSystemMessages: []*message.Message{
				{Role: message.RoleSystem, Content: "system prompt", TMCreate: &olderBoundary},
			},
			responseMessages: []*message.Message{
				{Role: message.RoleUser, Content: "old question", TMCreate: &olderBoundary},
			},
			expectRes: []map[string]any{
				{"role": "system", "content": "system prompt"},
				{"role": "user", "content": "old question"},
			},
		},
		{
			// A row with no create timestamp carries no evidence of being old,
			// so it is kept.
			name: "rows with a nil tm_create survive the insight session boundary",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1000000-0004-11f0-8888-000000000001"),
				},
				Metadata: map[string]any{
					aicall.MetaKeyInsightSessionStart: sessionBoundary.Format(time.RFC3339Nano),
				},
			},

			responseSystemMessages: []*message.Message{
				{Role: message.RoleSystem, Content: "system prompt", TMCreate: nil},
			},
			responseMessages: []*message.Message{
				{Role: message.RoleUser, Content: "undated question", TMCreate: nil},
				{Role: message.RoleUser, Content: "old question", TMCreate: &beforeBoundary},
			},
			expectRes: []map[string]any{
				{"role": "system", "content": "system prompt"},
				{"role": "user", "content": "undated question"},
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			mockMessage.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(tt.aicall.ID)).Return(tt.responseSystemMessages, nil)
			mockMessage.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(tt.aicall.ID)).Return(tt.responseMessages, nil)

			res, err := h.getPipecatcallMessages(ctx, tt.aicall)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_getPipecatcallSTTType(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall

		expectRes pmpipecatcall.STTType
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				AISTTType: ai.STTTypeDeepgram,
			},

			expectRes: pmpipecatcall.STTTypeDeepgram,
		},
		{
			name: "stt type is none",

			aicall: &aicall.AIcall{
				AISTTType: ai.STTTypeNone,
			},

			expectRes: defaultPipecatcallSTTType,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}

			res := h.getPipecatcallSTTType(tt.aicall)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_getPipecatcallTTSInfo(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall

		expectResTTSType    pmpipecatcall.TTSType
		expectResTTSVoiceID string
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				AITTSType:    ai.TTSTypeElevenLabs,
				AITTSVoiceID: "c27e27ec-b657-11f0-805c-3b02525581bd",
			},

			expectResTTSType:    pmpipecatcall.TTSTypeElevenLabs,
			expectResTTSVoiceID: "c27e27ec-b657-11f0-805c-3b02525581bd",
		},
		{
			name: "stt type is none and voice id is empty",

			aicall: &aicall.AIcall{
				AITTSType:    ai.TTSTypeNone,
				AITTSVoiceID: "",
			},

			expectResTTSType:    defaultPipecatcallTTSType,
			expectResTTSVoiceID: defaultPipecatcallTTSVoiceID,
		},
		{
			name: "stt type is none",

			aicall: &aicall.AIcall{
				AITTSType:    ai.TTSTypeNone,
				AITTSVoiceID: "c2c1c7a4-b657-11f0-aed1-f74832c7c9dc",
			},

			expectResTTSType:    defaultPipecatcallTTSType,
			expectResTTSVoiceID: "c2c1c7a4-b657-11f0-aed1-f74832c7c9dc",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}

			resTTSType, resTTSVoiceID := h.getPipecatcallTTSInfo(tt.aicall)

			if !reflect.DeepEqual(resTTSType, tt.expectResTTSType) {
				t.Errorf("expected: %v, got: %v", tt.expectResTTSType, resTTSType)
			}
			if !reflect.DeepEqual(resTTSVoiceID, tt.expectResTTSVoiceID) {
				t.Errorf("expected: %v, got: %v", tt.expectResTTSVoiceID, resTTSVoiceID)
			}
		})
	}
}

func Test_startPipecatcall(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall

		responseMessages    []*message.Message
		responsePipecatcall *pmpipecatcall.Pipecatcall

		expectLLMType     pmpipecatcall.LLMType
		expectLLMMessages []map[string]any
		expectSTTType     pmpipecatcall.STTType
		expectTTSType     pmpipecatcall.TTSType
		expectTTSVoiceID  string
		expectRes         *pmpipecatcall.Pipecatcall
	}{
		{
			name: "reference type is call",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6754cd08-b62a-11f0-b4a3-13e4f1d01c60"),
				},
				ReferenceType: aicall.ReferenceTypeCall,
				PipecatcallID: uuid.FromStringOrNil("fa818566-b62b-11f0-b7d9-bf54e3ce1991"),
				AIEngineModel: "openai.gpt-5-nano",
				AITTSType:     ai.TTSTypeElevenLabs,
				AITTSVoiceID:  "fa5c67b8-b62b-11f0-aab5-630972321af9",
				AISTTType:     ai.STTTypeDeepgram,
				STTLanguage:   "en-US",
			},

			responseMessages: []*message.Message{
				{
					Role:    message.RoleSystem,
					Content: "default common system prompt.",
				}, {
					Role:    message.RoleSystem,
					Content: "default initial system prompt.",
				},
			},
			responsePipecatcall: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a14f5408-b62d-11f0-938b-bfe88125c47f"),
				},
			},

			expectLLMType: pmpipecatcall.LLMType("openai.gpt-5-nano"),
			expectLLMMessages: []map[string]any{
				{
					"role":    "system",
					"content": "default initial system prompt.",
				},
				{
					"role":    "system",
					"content": "default common system prompt.",
				},
			},
			expectSTTType:    pmpipecatcall.STTTypeDeepgram,
			expectTTSType:    pmpipecatcall.TTSTypeElevenLabs,
			expectTTSVoiceID: "fa5c67b8-b62b-11f0-aab5-630972321af9",
			expectRes: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a14f5408-b62d-11f0-938b-bfe88125c47f"),
				},
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			mockMessage.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(tt.aicall.ID)).Return([]*message.Message{}, nil)
			mockMessage.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(tt.aicall.ID)).Return(tt.responseMessages, nil)
			mockReq.EXPECT().PipecatV1PipecatcallStart(
				ctx,
				tt.aicall.PipecatcallID,
				tt.aicall.CustomerID,
				tt.aicall.ActiveflowID,
				pmpipecatcall.ReferenceTypeAICall,
				tt.aicall.ID,
				tt.expectLLMType,
				tt.expectLLMMessages,
				tt.expectSTTType,
				tt.aicall.STTLanguage,
				tt.expectTTSType,
				"",
				tt.expectTTSVoiceID,
			).Return(tt.responsePipecatcall, nil)

			res, err := h.startPipecatcall(ctx, tt.aicall)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_startAIcallByRealtime(t *testing.T) {
	tests := []struct {
		name string

		ai             *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		activeflowID   uuid.UUID
		referenceType  aicall.ReferenceType
		referenceID    uuid.UUID
		confbridgeID   uuid.UUID

		isTask          bool
		teamParameter   map[string]any
		currentMemberID uuid.UUID

		// teamMembers + teamMemberAIs drive the team mock setup for
		// AssistanceTypeTeam cases (used by buildPromptSnapshots -> resolveAIForTeam).
		teamMembers   []team.Member
		teamMemberAIs map[uuid.UUID]*ai.AI

		responseUUIDPipecatcallID uuid.UUID
		responseUUIDAIcallID      uuid.UUID

		expectAIcall       *aicall.AIcall
		expectVariables    map[string]string
		expectMessageTexts []string

		expectRes *aicall.AIcall
	}{
		{
			name: "normal",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
					CustomerID: uuid.FromStringOrNil("f9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				InitPrompt:  "You are a helpful assistant.",
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("b30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
			activeflowID:   uuid.FromStringOrNil("b34140c8-b659-11f0-be3a-5fc8a6759b80"),
			referenceType:  aicall.ReferenceTypeCall,
			referenceID:    uuid.FromStringOrNil("b3662e38-b659-11f0-820a-833195d45f7e"),
			confbridgeID:   uuid.FromStringOrNil("b3864e5c-b659-11f0-ab17-6b281e446482"),

			isTask: false,

			responseUUIDPipecatcallID: uuid.FromStringOrNil("b3af613e-b659-11f0-9a72-e3e004fae386"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("b3af613e-b659-11f0-9a72-e3e004fae386"),

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("f9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("b30ecf94-b659-11f0-b8ef-13f90dff9ee8"),

				ActiveflowID:  uuid.FromStringOrNil("b34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("b3662e38-b659-11f0-820a-833195d45f7e"),
				ConfbridgeID:  uuid.FromStringOrNil("b3864e5c-b659-11f0-ab17-6b281e446482"),
				PipecatcallID: uuid.FromStringOrNil("b3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				STTLanguage: "en-US",

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID:   uuid.FromStringOrNil("b30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
							Prompt: "You are a helpful assistant.",
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
				},
			},
			expectVariables: map[string]string{
				"voipbin.aicall.ai_engine_model": "",
				"voipbin.aicall.ai_id":           "b30ecf94-b659-11f0-b8ef-13f90dff9ee8",
				"voipbin.aicall.confbridge_id":   "b3864e5c-b659-11f0-ab17-6b281e446482",

				"voipbin.aicall.id":             "b3af613e-b659-11f0-9a72-e3e004fae386",
				"voipbin.aicall.stt_language":   "en-US",
				"voipbin.aicall.pipecatcall_id": "b3af613e-b659-11f0-9a72-e3e004fae386",
			},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
				"You are a helpful assistant.",
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("f9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("b30ecf94-b659-11f0-b8ef-13f90dff9ee8"),

				ActiveflowID:  uuid.FromStringOrNil("b34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("b3662e38-b659-11f0-820a-833195d45f7e"),
				ConfbridgeID:  uuid.FromStringOrNil("b3864e5c-b659-11f0-ab17-6b281e446482"),
				PipecatcallID: uuid.FromStringOrNil("b3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				STTLanguage: "en-US",

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID:   uuid.FromStringOrNil("b30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
							Prompt: "You are a helpful assistant.",
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
				},
			},
		},
		{
			name: "merge ai and team parameters with key collision - team overrides",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
					CustomerID: uuid.FromStringOrNil("c9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				Parameter: map[string]any{
					"shared_key": "ai_value",
					"ai_only":    "ai_data",
				},
				STTLanguage: "ko-KR",
			},
			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("c40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
			activeflowID:   uuid.FromStringOrNil("c34140c8-b659-11f0-be3a-5fc8a6759b80"),
			referenceType:  aicall.ReferenceTypeCall,
			referenceID:    uuid.FromStringOrNil("c3662e38-b659-11f0-820a-833195d45f7e"),
			confbridgeID:   uuid.FromStringOrNil("c3864e5c-b659-11f0-ab17-6b281e446482"),

			isTask: false,
			teamParameter: map[string]any{
				"shared_key": "team_value",
				"team_only":  "team_data",
			},

			teamMembers: []team.Member{
				{
					ID:   uuid.FromStringOrNil("c5111111-b659-11f0-b8ef-13f90dff9ee8"),
					AIID: uuid.FromStringOrNil("c5222222-b659-11f0-b8ef-13f90dff9ee8"),
				},
			},
			teamMemberAIs: map[uuid.UUID]*ai.AI{
				uuid.FromStringOrNil("c5222222-b659-11f0-b8ef-13f90dff9ee8"): {
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("c5222222-b659-11f0-b8ef-13f90dff9ee8"),
						CustomerID: uuid.FromStringOrNil("c9be93b6-b659-11f0-b961-b32ce4769d7c"),
					},
				},
			},

			responseUUIDPipecatcallID: uuid.FromStringOrNil("c3af613e-b659-11f0-9a72-e3e004fae386"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("c3af613e-b659-11f0-9a72-e3e004fae386"),

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("c9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeTeam,
				AssistanceID:   uuid.FromStringOrNil("c40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
				Parameter: map[string]any{
					"shared_key": "team_value",
					"ai_only":    "ai_data",
					"team_only":  "team_data",
				},

				ActiveflowID:  uuid.FromStringOrNil("c34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("c3662e38-b659-11f0-820a-833195d45f7e"),
				ConfbridgeID:  uuid.FromStringOrNil("c3864e5c-b659-11f0-ab17-6b281e446482"),
				PipecatcallID: uuid.FromStringOrNil("c3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				STTLanguage: "ko-KR",

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID:     uuid.FromStringOrNil("c5222222-b659-11f0-b8ef-13f90dff9ee8"),
							MemberID: uuid.FromStringOrNil("c5111111-b659-11f0-b8ef-13f90dff9ee8"),
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
				},
			},
			expectVariables: map[string]string{
				"voipbin.aicall.ai_engine_model": "",
				"voipbin.aicall.ai_id":           "c40ecf94-b659-11f0-b8ef-13f90dff9ee8",
				"voipbin.aicall.confbridge_id":   "c3864e5c-b659-11f0-ab17-6b281e446482",

				"voipbin.aicall.id":             "c3af613e-b659-11f0-9a72-e3e004fae386",
				"voipbin.aicall.stt_language":   "ko-KR",
				"voipbin.aicall.pipecatcall_id": "c3af613e-b659-11f0-9a72-e3e004fae386",
			},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
				`{"ai_only":"ai_data","shared_key":"team_value","team_only":"team_data"}`,
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("c9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeTeam,
				AssistanceID:   uuid.FromStringOrNil("c40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
				Parameter: map[string]any{
					"shared_key": "team_value",
					"ai_only":    "ai_data",
					"team_only":  "team_data",
				},

				ActiveflowID:  uuid.FromStringOrNil("c34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("c3662e38-b659-11f0-820a-833195d45f7e"),
				ConfbridgeID:  uuid.FromStringOrNil("c3864e5c-b659-11f0-ab17-6b281e446482"),
				PipecatcallID: uuid.FromStringOrNil("c3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				STTLanguage: "ko-KR",

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID:     uuid.FromStringOrNil("c5222222-b659-11f0-b8ef-13f90dff9ee8"),
							MemberID: uuid.FromStringOrNil("c5111111-b659-11f0-b8ef-13f90dff9ee8"),
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
				},
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockTeam := teamhandler.NewMockTeamHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				teamHandler:    mockTeam,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			// buildPromptSnapshots -> resolveAIForTeam for team-typed calls.
			// The team handler uses the caller ctx; AI fetches use a decoupled fetchCtx,
			// so match them with gomock.Any().
			if tt.assistanceType == aicall.AssistanceTypeTeam {
				mockTeam.EXPECT().Get(ctx, tt.assistanceID).Return(&team.Team{
					Members: tt.teamMembers,
				}, nil)
				for _, m := range tt.teamMembers {
					mockAI.EXPECT().Get(gomock.Any(), m.AIID).Return(tt.teamMemberAIs[m.AIID], nil)
				}
			}

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDPipecatcallID)

			// create
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDAIcallID)
			mockDB.EXPECT().AIcallCreate(ctx, tt.expectAIcall).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, tt.responseUUIDAIcallID).Return(tt.expectAIcall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.expectAIcall.CustomerID, aicall.EventTypeStatusInitializing, tt.expectAIcall)

			// setActiveflowVariables
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.expectAIcall.ActiveflowID, tt.expectVariables).Return(nil)

			// startInitMessages + buildPromptSnapshots both substitute the AI init prompt
			if tt.ai.InitPrompt != "" {
				mockReq.EXPECT().FlowV1VariableSubstitute(ctx, tt.activeflowID, tt.ai.InitPrompt).Return(tt.ai.InitPrompt, nil).Times(2)
			}
			// parameter substitution
			if tt.expectAIcall.Parameter != nil {
				paramCount := 0
				for _, v := range tt.expectAIcall.Parameter {
					if _, ok := v.(string); ok {
						paramCount++
					}
				}
				if paramCount > 0 {
					mockReq.EXPECT().FlowV1VariableSubstitute(ctx, tt.activeflowID, gomock.Any()).
						DoAndReturn(func(_ context.Context, _ uuid.UUID, input string) (string, error) {
							return input, nil
						}).Times(paramCount)
				}
			}
			for _, m := range tt.expectMessageTexts {
				mockMessage.EXPECT().Create(ctx, uuid.Nil, tt.expectAIcall.CustomerID, tt.expectAIcall.ID, tt.expectAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, m, nil, "", gomock.Any()).Return(&message.Message{}, nil)
			}

			res, err := h.startAIcallByRealtime(ctx, uuid.Nil, tt.ai, tt.assistanceType, tt.assistanceID, tt.activeflowID, tt.referenceType, tt.referenceID, tt.confbridgeID, tt.isTask, tt.teamParameter, tt.currentMemberID)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

// Test_startAIcallByMessaging_TeamNeverResolvesMcp pins B11: for a
// team-typed AIcall, startAIcallByMessaging must not call resolveMcpToolMap
// (and therefore never reach discoverMcpTools/mcpServerHandler/
// mcptoolHandler) -- `a` here is only the team's START member's AI, so
// resolving its whitelist would write the wrong member's tool map onto a
// team AIcall, whose per-member tools come from a different resolution path
// entirely (resolveActiveAIForMcp / resolveTeamForPython). Wires real
// mcpServerHandler/mcptoolHandler mocks with NO EXPECT() calls set, so
// gomock fails this test if discovery is reached.
func Test_startAIcallByMessaging_TeamNeverResolvesMcp(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockAI := aihandler.NewMockAIHandler(mc)
	mockMessage := messagehandler.NewMockMessageHandler(mc)
	mockSrv := mcpserverhandler.NewMockMcpServerHandler(mc)
	mockTool := mcptoolhandler.NewMockMcpToolHandler(mc)
	mockTeam := teamhandler.NewMockTeamHandler(mc)

	h := &aicallHandler{
		utilHandler:      mockUtil,
		reqHandler:       mockReq,
		notifyHandler:    mockNotify,
		db:               mockDB,
		aiHandler:        mockAI,
		messageHandler:   mockMessage,
		mcpServerHandler: mockSrv,
		mcptoolHandler:   mockTool,
		teamHandler:      mockTeam,
	}
	ctx := context.Background()

	teamAI := &ai.AI{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("a10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
			CustomerID: uuid.FromStringOrNil("a9be93b6-b659-11f0-b961-b32ce4769d7c"),
		},
		EngineModel:  ai.EngineModelOpenaiGPT5,
		McpServerIDs: []uuid.UUID{uuid.Must(uuid.NewV4())}, // would trigger discovery if the gate is missing
	}
	activeflowID := uuid.FromStringOrNil("a34140c8-b659-11f0-be3a-5fc8a6759b80")
	pipecatcallID := uuid.FromStringOrNil("a3af613e-b659-11f0-9a72-e3e004fae386")
	aicallID := pipecatcallID

	mockUtil.EXPECT().UUIDCreate().Return(pipecatcallID)
	mockTeam.EXPECT().Get(gomock.Any(), teamAI.ID).Return(nil, errors.New("boom"))

	expectAIcall := &aicall.AIcall{
		Identity: commonidentity.Identity{
			ID:         aicallID,
			CustomerID: teamAI.CustomerID,
		},
		AssistanceType: aicall.AssistanceTypeTeam,
		AssistanceID:   teamAI.ID,
		AIEngineModel:  ai.EngineModelOpenaiGPT5,
		ActiveflowID:   activeflowID,
		ReferenceType:  aicall.ReferenceTypeConversation,
		PipecatcallID:  pipecatcallID,
		Status:         aicall.StatusInitiating,
		Metadata: map[string]any{
			aicall.MetaKeyPromptSnapshots:  []aicall.PromptSnapshot{},
			aicall.MetaKeyAutoAuditEnabled: false,
			// B11: empty, never resolved for a team-typed AIcall.
			aicall.MetaKeyMcpToolMap: map[string]aicall.McpToolRef{},
		},
	}

	mockUtil.EXPECT().UUIDCreate().Return(aicallID)
	mockDB.EXPECT().AIcallCreate(ctx, expectAIcall).Return(nil)
	mockDB.EXPECT().AIcallGet(ctx, aicallID).Return(expectAIcall, nil)
	mockNotify.EXPECT().PublishWebhookEvent(ctx, expectAIcall.CustomerID, aicall.EventTypeStatusInitializing, expectAIcall)
	mockReq.EXPECT().FlowV1VariableSetVariable(ctx, activeflowID, gomock.Any()).Return(nil)
	mockMessage.EXPECT().Create(ctx, uuid.Nil, expectAIcall.CustomerID, expectAIcall.ID, expectAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, defaultCommonAIcallSystemPrompt, nil, "", gomock.Any()).Return(&message.Message{}, nil)

	_, err := h.startAIcallByMessaging(ctx, uuid.Nil, teamAI, aicall.AssistanceTypeTeam, teamAI.ID, activeflowID, aicall.ReferenceTypeConversation, uuid.Nil, false, nil, uuid.Nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func Test_startAIcallByMessaging(t *testing.T) {
	tests := []struct {
		name string

		ai             *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		activeflowID   uuid.UUID
		referenceType  aicall.ReferenceType
		referenceID    uuid.UUID

		isTask          bool
		teamParameter   map[string]any
		currentMemberID uuid.UUID

		responseUUIDPipecatcallID uuid.UUID
		responseUUIDAIcallID      uuid.UUID

		expectAIcall       *aicall.AIcall
		expectVariables    map[string]string
		expectMessageTexts []string

		expectRes *aicall.AIcall
	}{
		{
			name: "normal - messaging path does not set TTS/STT/VAD",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
					CustomerID: uuid.FromStringOrNil("d9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
				InitPrompt:  "You are a helpful assistant.",
				TTSType:     ai.TTSTypeElevenLabs,
				TTSVoiceID:  "21m00Tcm4TlvDq8ikWAM",
				STTType:     ai.STTTypeDeepgram,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("d30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
			activeflowID:   uuid.FromStringOrNil("d34140c8-b659-11f0-be3a-5fc8a6759b80"),
			referenceType:  aicall.ReferenceTypeConversation,
			referenceID:    uuid.FromStringOrNil("d3662e38-b659-11f0-820a-833195d45f7e"),

			isTask: false,

			responseUUIDPipecatcallID: uuid.FromStringOrNil("d3af613e-b659-11f0-9a72-e3e004fae386"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("d3af613e-b659-11f0-9a72-e3e004fae386"),

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("d9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("d30ecf94-b659-11f0-b8ef-13f90dff9ee8"),

				AIEngineModel: ai.EngineModelOpenaiGPT5,

				ActiveflowID:  uuid.FromStringOrNil("d34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeConversation,
				ReferenceID:   uuid.FromStringOrNil("d3662e38-b659-11f0-820a-833195d45f7e"),
				PipecatcallID: uuid.FromStringOrNil("d3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				STTLanguage: "en-US",

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID:   uuid.FromStringOrNil("d30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
							Prompt: "You are a helpful assistant.",
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
					aicall.MetaKeyMcpToolMap:       map[string]aicall.McpToolRef{},
				},
			},
			expectVariables: map[string]string{
				"voipbin.aicall.ai_engine_model": string(ai.EngineModelOpenaiGPT5),
				"voipbin.aicall.ai_id":           "d30ecf94-b659-11f0-b8ef-13f90dff9ee8",
				"voipbin.aicall.confbridge_id":   uuid.Nil.String(),

				"voipbin.aicall.id":             "d3af613e-b659-11f0-9a72-e3e004fae386",
				"voipbin.aicall.stt_language":   "en-US",
				"voipbin.aicall.pipecatcall_id": "d3af613e-b659-11f0-9a72-e3e004fae386",
			},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
				"You are a helpful assistant.",
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("d9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("d30ecf94-b659-11f0-b8ef-13f90dff9ee8"),

				AIEngineModel: ai.EngineModelOpenaiGPT5,

				ActiveflowID:  uuid.FromStringOrNil("d34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeConversation,
				ReferenceID:   uuid.FromStringOrNil("d3662e38-b659-11f0-820a-833195d45f7e"),
				PipecatcallID: uuid.FromStringOrNil("d3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				STTLanguage: "en-US",

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID:   uuid.FromStringOrNil("d30ecf94-b659-11f0-b8ef-13f90dff9ee8"),
							Prompt: "You are a helpful assistant.",
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
					aicall.MetaKeyMcpToolMap:       map[string]aicall.McpToolRef{},
				},
			},
		},
		{
			name: "with participant handler",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("f10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
					CustomerID: uuid.FromStringOrNil("f9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
				TTSType:     ai.TTSTypeElevenLabs,
				TTSVoiceID:  "21m00Tcm4TlvDq8ikWAM",
				STTType:     ai.STTTypeDeepgram,
				STTLanguage: "en-US",
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("f10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
			activeflowID:   uuid.FromStringOrNil("f34140c8-b659-11f0-be3a-5fc8a6759b80"),
			referenceType:  aicall.ReferenceTypeConversation,
			referenceID:    uuid.FromStringOrNil("f3662e38-b659-11f0-820a-833195d45f7e"),

			isTask: false,

			responseUUIDPipecatcallID: uuid.FromStringOrNil("f3af613e-b659-11f0-9a72-e3e004fae386"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("f3af613e-b659-11f0-9a72-e3e004fae386"),

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("f3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("f9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("f10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
				AIEngineModel:  ai.EngineModelOpenaiGPT5,
				ActiveflowID:   uuid.FromStringOrNil("f34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType:  aicall.ReferenceTypeConversation,
				ReferenceID:    uuid.FromStringOrNil("f3662e38-b659-11f0-820a-833195d45f7e"),
				PipecatcallID:  uuid.FromStringOrNil("f3af613e-b659-11f0-9a72-e3e004fae386"),
				Status:         aicall.StatusInitiating,
				STTLanguage:    "en-US",
				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID: uuid.FromStringOrNil("f10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
					aicall.MetaKeyMcpToolMap:       map[string]aicall.McpToolRef{},
				},
			},
			expectVariables: map[string]string{
				"voipbin.aicall.ai_engine_model": string(ai.EngineModelOpenaiGPT5),
				"voipbin.aicall.ai_id":           "f10ecf94-b659-11f0-b8ef-13f90dff9ee8",
				"voipbin.aicall.confbridge_id":   uuid.Nil.String(),
				"voipbin.aicall.id":              "f3af613e-b659-11f0-9a72-e3e004fae386",
				"voipbin.aicall.stt_language":    "en-US",
				"voipbin.aicall.pipecatcall_id":  "f3af613e-b659-11f0-9a72-e3e004fae386",
			},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("f3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("f9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("f10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
				AIEngineModel:  ai.EngineModelOpenaiGPT5,
				ActiveflowID:   uuid.FromStringOrNil("f34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType:  aicall.ReferenceTypeConversation,
				ReferenceID:    uuid.FromStringOrNil("f3662e38-b659-11f0-820a-833195d45f7e"),
				PipecatcallID:  uuid.FromStringOrNil("f3af613e-b659-11f0-9a72-e3e004fae386"),
				Status:         aicall.StatusInitiating,
				STTLanguage:    "en-US",
				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID: uuid.FromStringOrNil("f10ecf94-b659-11f0-b8ef-13f90dff9ee8"),
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
					aicall.MetaKeyMcpToolMap:       map[string]aicall.McpToolRef{},
				},
			},
		},
		{
			name: "messaging path with task flag",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("e40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
					CustomerID: uuid.FromStringOrNil("e9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
				TTSType:     ai.TTSTypeCartesia,
				STTType:     ai.STTTypeDeepgram,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("e40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
			activeflowID:   uuid.FromStringOrNil("e34140c8-b659-11f0-be3a-5fc8a6759b80"),
			referenceType:  aicall.ReferenceTypeTask,
			referenceID:    uuid.Nil,

			isTask: true,

			responseUUIDPipecatcallID: uuid.FromStringOrNil("e3af613e-b659-11f0-9a72-e3e004fae386"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("e3af613e-b659-11f0-9a72-e3e004fae386"),

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("e3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("e9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("e40ecf94-b659-11f0-b8ef-13f90dff9ee8"),

				AIEngineModel: ai.EngineModelOpenaiGPT5,

				ActiveflowID:  uuid.FromStringOrNil("e34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeTask,
				PipecatcallID: uuid.FromStringOrNil("e3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID: uuid.FromStringOrNil("e40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
					aicall.MetaKeyMcpToolMap:       map[string]aicall.McpToolRef{},
				},
			},
			expectVariables: map[string]string{
				"voipbin.aicall.ai_engine_model": string(ai.EngineModelOpenaiGPT5),
				"voipbin.aicall.ai_id":           "e40ecf94-b659-11f0-b8ef-13f90dff9ee8",
				"voipbin.aicall.confbridge_id":   uuid.Nil.String(),

				"voipbin.aicall.id":             "e3af613e-b659-11f0-9a72-e3e004fae386",
				"voipbin.aicall.stt_language":   "",
				"voipbin.aicall.pipecatcall_id": "e3af613e-b659-11f0-9a72-e3e004fae386",
			},
			expectMessageTexts: []string{
				defaultCommonAItaskSystemPrompt,
			},
			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("e3af613e-b659-11f0-9a72-e3e004fae386"),
					CustomerID: uuid.FromStringOrNil("e9be93b6-b659-11f0-b961-b32ce4769d7c"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("e40ecf94-b659-11f0-b8ef-13f90dff9ee8"),

				AIEngineModel: ai.EngineModelOpenaiGPT5,

				ActiveflowID:  uuid.FromStringOrNil("e34140c8-b659-11f0-be3a-5fc8a6759b80"),
				ReferenceType: aicall.ReferenceTypeTask,
				PipecatcallID: uuid.FromStringOrNil("e3af613e-b659-11f0-9a72-e3e004fae386"),

				Status: aicall.StatusInitiating,

				Metadata: map[string]any{
					aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
						{
							AIID: uuid.FromStringOrNil("e40ecf94-b659-11f0-b8ef-13f90dff9ee8"),
						},
					},
					aicall.MetaKeyAutoAuditEnabled: false,
					aicall.MetaKeyMcpToolMap:       map[string]aicall.McpToolRef{},
				},
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDPipecatcallID)

			// create
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDAIcallID)
			mockDB.EXPECT().AIcallCreate(ctx, tt.expectAIcall).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, tt.responseUUIDAIcallID).Return(tt.expectAIcall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.expectAIcall.CustomerID, aicall.EventTypeStatusInitializing, tt.expectAIcall)

			// setActiveflowVariables
			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.expectAIcall.ActiveflowID, tt.expectVariables).Return(nil)

			// startInitMessages + buildPromptSnapshots both substitute the init prompt
			if tt.ai.InitPrompt != "" {
				mockReq.EXPECT().FlowV1VariableSubstitute(ctx, tt.activeflowID, tt.ai.InitPrompt).Return(tt.ai.InitPrompt, nil).Times(2)
			}
			for _, m := range tt.expectMessageTexts {
				mockMessage.EXPECT().Create(ctx, uuid.Nil, tt.expectAIcall.CustomerID, tt.expectAIcall.ID, tt.expectAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, m, nil, "", gomock.Any()).Return(&message.Message{}, nil)
			}

			if tt.name == "with participant handler" {
				mockParticipant := participanthandler.NewMockParticipantHandler(mc)
				mockParticipant.EXPECT().Create(gomock.Any(), gomock.Any(), tt.ai.ID).Return(nil).Times(1)
				h.participantHandler = mockParticipant
			}

			res, err := h.startAIcallByMessaging(ctx, uuid.Nil, tt.ai, tt.assistanceType, tt.assistanceID, tt.activeflowID, tt.referenceType, tt.referenceID, tt.isTask, tt.teamParameter, tt.currentMemberID)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_getInitPrompt(t *testing.T) {
	tests := []struct {
		name string

		ai           *ai.AI
		activeflowID uuid.UUID

		responseSubstitute string
		expectRes          string
	}{
		{
			name: "normal",

			ai: &ai.AI{
				InitPrompt: "You are a helpful assistant.",
			},
			activeflowID: uuid.FromStringOrNil("f9e382ac-b659-11f0-97d2-7b9de23cd371"),

			responseSubstitute: "You are a super helpful assistant.",
			expectRes:          "You are a super helpful assistant.",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			mockReq.EXPECT().FlowV1VariableSubstitute(ctx, tt.activeflowID, tt.ai.InitPrompt).Return(tt.responseSubstitute, nil)

			res := h.getInitPrompt(ctx, tt.ai, tt.activeflowID)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_startInitMessages(t *testing.T) {
	tests := []struct {
		name string

		ai     *ai.AI
		aicall *aicall.AIcall
		isTask bool

		responseSubstitutes []string

		expectMessageTexts []string

		// expectActiveAIID, when non-Nil, pins the variadic
		// messagehandler.WithActiveAIID option on every created row instead of
		// waving it through with gomock.Any().
		expectActiveAIID uuid.UUID
	}{
		{
			name: "has all",

			ai: &ai.AI{
				InitPrompt: "You are a helpful assistant.",
			},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("79e1da30-c055-11f0-9ca3-6ff0383cb80c"),
				},
				ActiveflowID: uuid.FromStringOrNil("7a0651d0-c055-11f0-a70e-8fe16492a013"),
				Parameter: map[string]any{
					"initial_system_prompt": "Bruce Wayne is Batman.",
				},
			},
			isTask: false,

			responseSubstitutes: []string{
				"You are a super helpful assistant.",
				"Bruce Wayne is Batman.",
			},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
				"You are a super helpful assistant.",
				`{"initial_system_prompt":"Bruce Wayne is Batman."}`,
			},
		},
		{
			name: "has all and isTask true ",

			ai: &ai.AI{
				InitPrompt: "You are a helpful assistant.",
			},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("79c5557e-d49e-11f0-813f-fb8e8df71bb6"),
				},
				ActiveflowID: uuid.FromStringOrNil("79f79174-d49e-11f0-96e7-430b2e8fc74c"),
				Parameter: map[string]any{
					"initial_system_prompt": "Bruce Wayne is Batman.",
				},
			},
			isTask: true,

			responseSubstitutes: []string{
				"You are a super helpful assistant.",
				"Bruce Wayne is Batman.",
			},
			expectMessageTexts: []string{
				defaultCommonAItaskSystemPrompt,
				"You are a super helpful assistant.",
				`{"initial_system_prompt":"Bruce Wayne is Batman."}`,
			},
		},
		{
			name: "has nothing",

			ai: &ai.AI{},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("60afea76-c054-11f0-a76a-272fe6ab293c"),
				},
				ActiveflowID: uuid.FromStringOrNil("60e6ed6e-c054-11f0-9d64-573dab8aa82d"),
			},
			isTask: false,

			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
			},
		},
		{
			name: "has initial prompt",

			ai: &ai.AI{
				InitPrompt: "You are a helpful assistant.",
			},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("fa0c92d2-b659-11f0-8e59-836f218753a9"),
				},
				ActiveflowID: uuid.FromStringOrNil("fa31d6a0-b659-11f0-8ec0-4f223b1fe9db"),
			},
			isTask: false,

			responseSubstitutes: []string{"You are a super helpful assistant."},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
				"You are a super helpful assistant.",
			},
		},
		{
			name: "has parameter",

			ai: &ai.AI{},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a1b2c3d4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),
				},
				ActiveflowID: uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
				Parameter:    map[string]any{"greeting": "hello"},
			},
			isTask: false,

			responseSubstitutes: []string{"hello"},
			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
				`{"greeting":"hello"}`,
			},
		},
		{
			// VOIP-1484: the insight branch, pinned alongside the normal and
			// task branches so the writeSystemRows extraction is proved to emit
			// byte-identical rows for ALL THREE. This branch matters most: the
			// session refresh writes the same three rows through the same
			// helper, so a divergence here would give a refreshed session a
			// different system block from a freshly created one.
			name: "insight ai writes the insight system prompt, the init prompt and the parameter",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a7b8c9d0-e1f2-11f0-a7b8-c9d0e1f2a3b4"),
				},
				Type:       ai.TypeInsight,
				InitPrompt: "You are the case assistant.",
			},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("e5f6a7b8-c9d0-11f0-e5f6-a7b8c9d0e1f2"),
				},
				ActiveflowID: uuid.FromStringOrNil("f6a7b8c9-d0e1-11f0-f6a7-b8c9d0e1f2a3"),
				Parameter: map[string]any{
					"case_id": "c-1",
				},
			},
			isTask: false,

			responseSubstitutes: []string{
				"You are the case assistant.",
				"c-1",
			},
			expectMessageTexts: []string{
				InsightSystemPrompt,
				"You are the case assistant.",
				`{"case_id":"c-1"}`,
			},
			expectActiveAIID: uuid.FromStringOrNil("a7b8c9d0-e1f2-11f0-a7b8-c9d0e1f2a3b4"),
		},
		{
			name: "empty map parameter is excluded from messages",

			ai: &ai.AI{},
			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c3d4e5f6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
				},
				ActiveflowID: uuid.FromStringOrNil("d4e5f6a7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),
				Parameter:    map[string]any{},
			},
			isTask: false,

			expectMessageTexts: []string{
				defaultCommonAIcallSystemPrompt,
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			// getInitPrompt
			for _, m := range tt.responseSubstitutes {
				mockReq.EXPECT().FlowV1VariableSubstitute(ctx, gomock.Any(), gomock.Any()).Return(m, nil)
			}

			for _, m := range tt.expectMessageTexts {
				optMatcher := gomock.Any()
				if tt.expectActiveAIID != uuid.Nil {
					optMatcher = withActiveAIID(tt.expectActiveAIID)
				}
				mockMessage.EXPECT().Create(ctx, uuid.Nil, tt.aicall.CustomerID, tt.aicall.ID, tt.aicall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, m, nil, "", optMatcher).Return(&message.Message{}, nil)
			}

			if err := h.startInitMessages(ctx, tt.ai, tt.aicall, tt.isTask); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func Test_StartTask(t *testing.T) {
	tests := []struct {
		name string

		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		activeflowID   uuid.UUID

		responseAI                *ai.AI
		responseUUIDPipecatcallID uuid.UUID
		responseUUIDAIcallID      uuid.UUID
		responseMessages          []*message.Message
		responsePipecatcall       *pmpipecatcall.Pipecatcall

		expectAIcall          *aicall.AIcall
		expectMessageContents []string
		expectLLMLessages     []map[string]any
	}{
		{
			name: "normal",

			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("c1d5f4e2-30de-11f0-8bbf-d773a2d31d73"),
			activeflowID:   uuid.FromStringOrNil("c1f4b4e4-30de-11f0-8bbf-d773a2d31d73"),

			responseAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c1d5f4e2-30de-11f0-8bbf-d773a2d31d73"),
					CustomerID: uuid.FromStringOrNil("da5752be-d798-11f0-9181-d3db413a82d0"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
				Parameter:   map[string]any{},

				InitPrompt: "",
			},
			responseUUIDPipecatcallID: uuid.FromStringOrNil("d9f74cd4-d798-11f0-9e0e-c3713b24ebdc"),
			responseUUIDAIcallID:      uuid.FromStringOrNil("da2a0df4-d798-11f0-a8c3-6348c9284ca2"),
			responseMessages: []*message.Message{
				{
					Role:    message.RoleSystem,
					Content: defaultCommonAItaskSystemPrompt,
				},
			},
			responsePipecatcall: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d9f74cd4-d798-11f0-9e0e-c3713b24ebdc"),
				},
			},

			expectAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("da2a0df4-d798-11f0-a8c3-6348c9284ca2"),
					CustomerID: uuid.FromStringOrNil("da5752be-d798-11f0-9181-d3db413a82d0"),
				},
				AssistanceType: aicall.AssistanceTypeAI,
				AssistanceID:   uuid.FromStringOrNil("c1d5f4e2-30de-11f0-8bbf-d773a2d31d73"),
				ActiveflowID:   uuid.FromStringOrNil("c1f4b4e4-30de-11f0-8bbf-d773a2d31d73"),
				ReferenceType:  aicall.ReferenceTypeTask,
				ReferenceID:    uuid.Nil,
				PipecatcallID:  uuid.FromStringOrNil("d9f74cd4-d798-11f0-9e0e-c3713b24ebdc"),
				Status:         aicall.StatusInitiating,
			},
			expectMessageContents: []string{
				defaultCommonAItaskSystemPrompt,
			},
			expectLLMLessages: []map[string]any{
				{
					"role":    "system",
					"content": defaultCommonAItaskSystemPrompt,
				},
			},
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &aicallHandler{
				utilHandler:    mockUtil,
				reqHandler:     mockReq,
				notifyHandler:  mockNotify,
				db:             mockDB,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}
			ctx := context.Background()

			mockAI.EXPECT().Get(ctx, tt.assistanceID).Return(tt.responseAI, nil)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDPipecatcallID)

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDAIcallID)
			mockDB.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, tt.responseUUIDAIcallID).Return(tt.expectAIcall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), aicall.EventTypeStatusInitializing, gomock.Any())

			mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.activeflowID, gomock.Any()).Return(nil)

			for _, m := range tt.expectMessageContents {
				mockMessage.EXPECT().Create(ctx, uuid.Nil, tt.expectAIcall.CustomerID, tt.expectAIcall.ID, tt.expectAIcall.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, m, nil, "", gomock.Any()).Return(&message.Message{}, nil)
			}

			mockMessage.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(tt.expectAIcall.ID)).Return([]*message.Message{}, nil)
			mockMessage.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(tt.expectAIcall.ID)).Return(tt.responseMessages, nil)
			mockReq.EXPECT().PipecatV1PipecatcallStart(
				ctx,
				tt.expectAIcall.PipecatcallID,
				tt.expectAIcall.CustomerID,
				tt.expectAIcall.ActiveflowID,
				pmpipecatcall.ReferenceTypeAICall,
				tt.expectAIcall.ID,
				pmpipecatcall.LLMType(tt.expectAIcall.AIEngineModel),
				tt.expectLLMLessages,
				pmpipecatcall.STTTypeNone,
				"",
				pmpipecatcall.TTSTypeNone,
				"",
				"",
			).Return(tt.responsePipecatcall, nil)

			mockReq.EXPECT().AIV1AIcallTerminateWithDelay(ctx, tt.expectAIcall.ID, defaultAITaskTimeout).Return(nil)

			res, err := h.StartTask(ctx, tt.assistanceType, tt.assistanceID, tt.activeflowID)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectAIcall) {
				t.Errorf("expected: %v, got: %v", tt.expectAIcall, res)
			}
		})
	}
}

func Test_resolveAI(t *testing.T) {
	tests := []struct {
		name string

		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID

		responseAI   *ai.AI
		responseTeam *team.Team
		errAI        error
		errTeam      error

		expectAI              *ai.AI
		expectTeamParameter   map[string]any
		expectCurrentMemberID uuid.UUID
		expectErr             bool
	}{
		{
			name: "AssistanceTypeAI returns ai and nil team parameter",

			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("d1a2b3c4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),

			responseAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1a2b3c4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
				Parameter:   map[string]any{"key": "value"},
			},

			expectAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1a2b3c4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
				Parameter:   map[string]any{"key": "value"},
			},
			expectTeamParameter:   nil,
			expectCurrentMemberID: uuid.Nil,
			expectErr:             false,
		},
		{
			name: "AssistanceTypeTeam with parameter returns ai and team parameter",

			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("e2b3c4d5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),

			responseTeam: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("e2b3c4d5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
				},
				StartMemberID: uuid.FromStringOrNil("f3c4d5e6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
				Members: []team.Member{
					{
						ID:   uuid.FromStringOrNil("f3c4d5e6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
						AIID: uuid.FromStringOrNil("a4d5e6f7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),
					},
				},
				Parameter: map[string]any{"team_key": "team_value"},
			},
			responseAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a4d5e6f7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
			},

			expectAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a4d5e6f7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
			},
			expectTeamParameter:   map[string]any{"team_key": "team_value"},
			expectCurrentMemberID: uuid.FromStringOrNil("f3c4d5e6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
			expectErr:             false,
		},
		{
			name: "AssistanceTypeTeam start member not found returns error",

			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("b5e6f7a8-c9d0-11f0-e5f6-a7b8c9d0e1f2"),

			responseTeam: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b5e6f7a8-c9d0-11f0-e5f6-a7b8c9d0e1f2"),
				},
				StartMemberID: uuid.FromStringOrNil("c6f7a8b9-d0e1-11f0-f6a7-b8c9d0e1f2a3"),
				Members: []team.Member{
					{
						ID:   uuid.FromStringOrNil("d7a8b9c0-e1f2-11f0-a7b8-c9d0e1f2a3b4"),
						AIID: uuid.FromStringOrNil("e8b9c0d1-f2a3-11f0-b8c9-d0e1f2a3b4c5"),
					},
				},
			},

			expectErr: true,
		},
		{
			name: "AssistanceTypeTeam team fetch fails returns error",

			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("f9c0d1e2-a3b4-11f0-c9d0-e1f2a3b4c5d6"),

			errTeam: fmt.Errorf("team not found"),

			expectErr: true,
		},
		{
			name: "AssistanceTypeAI ai fetch fails returns error",

			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("a0d1e2f3-b4c5-11f0-d0e1-f2a3b4c5d6e7"),

			errAI: fmt.Errorf("ai not found"),

			expectErr: true,
		},
		{
			name: "AssistanceTypeTeam empty members returns error",

			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("d1e2f3a4-b5c6-11f0-e1f2-a3b4c5d6e7f8"),

			responseTeam: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("d1e2f3a4-b5c6-11f0-e1f2-a3b4c5d6e7f8"),
				},
				StartMemberID: uuid.FromStringOrNil("e2f3a4b5-c6d7-11f0-f2a3-b4c5d6e7f8a9"),
				Members:       []team.Member{},
			},

			expectErr: true,
		},
		{
			name: "AssistanceTypeTeam with nil parameter returns ai and nil team parameter",

			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   uuid.FromStringOrNil("f3a4b5c6-d7e8-11f0-a3b4-c5d6e7f8a9b0"),

			responseTeam: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f3a4b5c6-d7e8-11f0-a3b4-c5d6e7f8a9b0"),
				},
				StartMemberID: uuid.FromStringOrNil("a4b5c6d7-e8f9-11f0-b4c5-d6e7f8a9b0c1"),
				Members: []team.Member{
					{
						ID:   uuid.FromStringOrNil("a4b5c6d7-e8f9-11f0-b4c5-d6e7f8a9b0c1"),
						AIID: uuid.FromStringOrNil("b5c6d7e8-f9a0-11f0-c5d6-e7f8a9b0c1d2"),
					},
				},
				Parameter: nil,
			},
			responseAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b5c6d7e8-f9a0-11f0-c5d6-e7f8a9b0c1d2"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},

			expectAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b5c6d7e8-f9a0-11f0-c5d6-e7f8a9b0c1d2"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			expectTeamParameter:   nil,
			expectCurrentMemberID: uuid.FromStringOrNil("a4b5c6d7-e8f9-11f0-b4c5-d6e7f8a9b0c1"),
			expectErr:             false,
		},
		{
			name: "unsupported assistance type returns error",

			assistanceType: aicall.AssistanceType("unknown"),
			assistanceID:   uuid.FromStringOrNil("c6d7e8f9-a0b1-11f0-d6e7-f8a9b0c1d2e3"),

			expectErr: true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockAI := aihandler.NewMockAIHandler(mc)
			mockTeam := teamhandler.NewMockTeamHandler(mc)

			h := &aicallHandler{
				aiHandler:   mockAI,
				teamHandler: mockTeam,
			}
			ctx := context.Background()

			switch tt.assistanceType {
			case aicall.AssistanceTypeAI:
				mockAI.EXPECT().Get(ctx, tt.assistanceID).Return(tt.responseAI, tt.errAI)

			case aicall.AssistanceTypeTeam:
				mockTeam.EXPECT().Get(ctx, tt.assistanceID).Return(tt.responseTeam, tt.errTeam)
				if tt.errTeam == nil && tt.responseTeam != nil {
					// check if start member exists to decide if AI Get will be called
					for _, m := range tt.responseTeam.Members {
						if m.ID == tt.responseTeam.StartMemberID {
							mockAI.EXPECT().Get(ctx, m.AIID).Return(tt.responseAI, tt.errAI)
							break
						}
					}
				}
			}

			resAI, resTeamParam, resCurrentMemberID, err := h.resolveAI(ctx, tt.assistanceType, tt.assistanceID)
			if tt.expectErr {
				if err == nil {
					t.Errorf("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}

			if !reflect.DeepEqual(resAI, tt.expectAI) {
				t.Errorf("expected AI: %v, got: %v", tt.expectAI, resAI)
			}

			if !reflect.DeepEqual(resTeamParam, tt.expectTeamParameter) {
				t.Errorf("expected team parameter: %v, got: %v", tt.expectTeamParameter, resTeamParam)
			}

			if resCurrentMemberID != tt.expectCurrentMemberID {
				t.Errorf("expected current member ID: %v, got: %v", tt.expectCurrentMemberID, resCurrentMemberID)
			}
		})
	}
}

func Test_resolveTeamMemberAI(t *testing.T) {
	tests := []struct {
		name string

		team     *team.Team
		memberID uuid.UUID

		responseAI *ai.AI
		errAI      error

		expectAI       *ai.AI
		expectMemberID uuid.UUID
		expectErr      bool
	}{
		{
			name: "member_found",

			team: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a1b2c3d4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),
				},
				StartMemberID: uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
				Members: []team.Member{
					{
						ID:   uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
						AIID: uuid.FromStringOrNil("c3d4e5f6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
					},
					{
						ID:   uuid.FromStringOrNil("d4e5f6a7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),
						AIID: uuid.FromStringOrNil("e5f6a7b8-c9d0-11f0-e5f6-a7b8c9d0e1f2"),
					},
				},
			},
			memberID: uuid.FromStringOrNil("d4e5f6a7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),

			responseAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("e5f6a7b8-c9d0-11f0-e5f6-a7b8c9d0e1f2"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
			},

			expectAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("e5f6a7b8-c9d0-11f0-e5f6-a7b8c9d0e1f2"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5Dot1,
			},
			expectMemberID: uuid.FromStringOrNil("d4e5f6a7-b8c9-11f0-d4e5-f6a7b8c9d0e1"),
			expectErr:      false,
		},
		{
			name: "member_not_found_fallback_to_start_member",

			team: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a1b2c3d4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),
				},
				StartMemberID: uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
				Members: []team.Member{
					{
						ID:   uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
						AIID: uuid.FromStringOrNil("c3d4e5f6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
					},
				},
			},
			memberID: uuid.FromStringOrNil("ffffffff-ffff-ffff-ffff-ffffffffffff"),

			responseAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c3d4e5f6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},

			expectAI: &ai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c3d4e5f6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			expectMemberID: uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
			expectErr:      false,
		},
		{
			name: "neither_found",

			team: &team.Team{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a1b2c3d4-e5f6-11f0-a1b2-c3d4e5f6a7b8"),
				},
				StartMemberID: uuid.FromStringOrNil("eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee"),
				Members: []team.Member{
					{
						ID:   uuid.FromStringOrNil("b2c3d4e5-f6a7-11f0-b2c3-d4e5f6a7b8c9"),
						AIID: uuid.FromStringOrNil("c3d4e5f6-a7b8-11f0-c3d4-e5f6a7b8c9d0"),
					},
				},
			},
			memberID: uuid.FromStringOrNil("ffffffff-ffff-ffff-ffff-ffffffffffff"),

			expectErr: true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockAI := aihandler.NewMockAIHandler(mc)

			h := &aicallHandler{
				aiHandler: mockAI,
			}
			ctx := context.Background()

			if !tt.expectErr || tt.errAI != nil {
				// determine which member will be looked up
				for _, m := range tt.team.Members {
					if m.ID == tt.memberID {
						mockAI.EXPECT().Get(ctx, m.AIID).Return(tt.responseAI, tt.errAI)
						break
					}
				}
				// if memberID was not found, the fallback to start member will call Get
				found := false
				for _, m := range tt.team.Members {
					if m.ID == tt.memberID {
						found = true
						break
					}
				}
				if !found {
					for _, m := range tt.team.Members {
						if m.ID == tt.team.StartMemberID {
							mockAI.EXPECT().Get(ctx, m.AIID).Return(tt.responseAI, tt.errAI)
							break
						}
					}
				}
			}

			resAI, resMemberID, err := h.resolveTeamMemberAI(ctx, tt.team, tt.memberID)
			if tt.expectErr {
				if err == nil {
					t.Errorf("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}

			if !reflect.DeepEqual(resAI, tt.expectAI) {
				t.Errorf("expected AI: %v, got: %v", tt.expectAI, resAI)
			}

			if resMemberID != tt.expectMemberID {
				t.Errorf("expected member ID: %v, got: %v", tt.expectMemberID, resMemberID)
			}
		})
	}
}

func Test_mergeParameters(t *testing.T) {
	tests := []struct {
		name string

		aiParam   map[string]any
		teamParam map[string]any

		expectRes map[string]any
	}{
		{
			name:      "both_nil",
			aiParam:   nil,
			teamParam: nil,
			expectRes: nil,
		},
		{
			name:      "ai_only",
			aiParam:   map[string]any{"key1": "val1"},
			teamParam: nil,
			expectRes: map[string]any{"key1": "val1"},
		},
		{
			name:      "team_only",
			aiParam:   nil,
			teamParam: map[string]any{"key2": "val2"},
			expectRes: map[string]any{"key2": "val2"},
		},
		{
			name:      "both_no_overlap",
			aiParam:   map[string]any{"key1": "val1"},
			teamParam: map[string]any{"key2": "val2"},
			expectRes: map[string]any{"key1": "val1", "key2": "val2"},
		},
		{
			name:      "team_overrides_ai_on_collision",
			aiParam:   map[string]any{"key1": "ai_val"},
			teamParam: map[string]any{"key1": "team_val"},
			expectRes: map[string]any{"key1": "team_val"},
		},
		{
			name:      "both_empty_maps",
			aiParam:   map[string]any{},
			teamParam: map[string]any{},
			expectRes: nil,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			res := mergeParameters(tt.aiParam, tt.teamParam)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_resolveAIForTeam(t *testing.T) {
	teamID := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")
	member1ID := uuid.FromStringOrNil("22222222-0000-0000-0000-000000000002")
	member2ID := uuid.FromStringOrNil("33333333-0000-0000-0000-000000000003")
	ai1ID := uuid.FromStringOrNil("44444444-0000-0000-0000-000000000004")
	ai2ID := uuid.FromStringOrNil("55555555-0000-0000-0000-000000000005")

	tests := []struct {
		name string

		teamID uuid.UUID

		mockSetup func(th *teamhandler.MockTeamHandler, ah *aihandler.MockAIHandler)

		expectCount int
		expectKeys  []uuid.UUID
		expectErr   bool
	}{
		{
			name:   "both_members_succeed_returns_full_map",
			teamID: teamID,
			mockSetup: func(th *teamhandler.MockTeamHandler, ah *aihandler.MockAIHandler) {
				th.EXPECT().Get(gomock.Any(), teamID).Return(&team.Team{
					Members: []team.Member{
						{ID: member1ID, AIID: ai1ID},
						{ID: member2ID, AIID: ai2ID},
					},
				}, nil)
				ah.EXPECT().Get(gomock.Any(), ai1ID).Return(&ai.AI{
					Identity: commonidentity.Identity{ID: ai1ID},
				}, nil)
				ah.EXPECT().Get(gomock.Any(), ai2ID).Return(&ai.AI{
					Identity: commonidentity.Identity{ID: ai2ID},
				}, nil)
			},
			expectCount: 2,
			expectKeys:  []uuid.UUID{member1ID, member2ID},
			expectErr:   false,
		},
		{
			name:   "one_member_ai_fetch_fails_returns_partial_map",
			teamID: teamID,
			mockSetup: func(th *teamhandler.MockTeamHandler, ah *aihandler.MockAIHandler) {
				th.EXPECT().Get(gomock.Any(), teamID).Return(&team.Team{
					Members: []team.Member{
						{ID: member1ID, AIID: ai1ID},
						{ID: member2ID, AIID: ai2ID},
					},
				}, nil)
				ah.EXPECT().Get(gomock.Any(), ai1ID).Return(&ai.AI{
					Identity: commonidentity.Identity{ID: ai1ID},
				}, nil)
				ah.EXPECT().Get(gomock.Any(), ai2ID).Return(nil, errors.New("ai fetch failed"))
			},
			expectCount: 1,
			expectKeys:  []uuid.UUID{member1ID},
			expectErr:   false,
		},
		{
			name:   "teamhandler_get_fails_returns_error",
			teamID: teamID,
			mockSetup: func(th *teamhandler.MockTeamHandler, ah *aihandler.MockAIHandler) {
				th.EXPECT().Get(gomock.Any(), teamID).Return(nil, errors.New("team fetch failed"))
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockTeam := teamhandler.NewMockTeamHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			tt.mockSetup(mockTeam, mockAI)

			h := &aicallHandler{
				teamHandler: mockTeam,
				aiHandler:   mockAI,
			}
			ctx := context.Background()

			res, err := h.resolveAIForTeam(ctx, tt.teamID)
			if tt.expectErr {
				if err == nil {
					t.Errorf("Wrong match. expect: error, got: nil")
				}
				return
			}

			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if len(res) != tt.expectCount {
				t.Errorf("Wrong match. expect count: %d, got: %d", tt.expectCount, len(res))
			}
			for _, k := range tt.expectKeys {
				if _, ok := res[k]; !ok {
					t.Errorf("Wrong match. expected key %s not found in result map", k)
				}
			}
		})
	}
}

func Test_buildPromptSnapshots_autoAudit(t *testing.T) {
	teamID := uuid.FromStringOrNil("aaaa0000-0000-0000-0000-000000000001")
	member1ID := uuid.FromStringOrNil("aaaa1111-0000-0000-0000-000000000001")
	member2ID := uuid.FromStringOrNil("aaaa2222-0000-0000-0000-000000000001")
	memberAI1ID := uuid.FromStringOrNil("aaaa3333-0000-0000-0000-000000000001")
	memberAI2ID := uuid.FromStringOrNil("aaaa4444-0000-0000-0000-000000000001")

	tests := []struct {
		name           string
		a              *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		mockSetup      func(mockTeam *teamhandler.MockTeamHandler, mockAI *aihandler.MockAIHandler, mockReq *requesthandler.MockRequestHandler)
		expectAudit    bool
	}{
		{
			name: "single AI with auto audit enabled",
			a: &ai.AI{
				Identity:               commonidentity.Identity{ID: uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")},
				AutoAICallAuditEnabled: true,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001"),
			mockSetup: func(_ *teamhandler.MockTeamHandler, _ *aihandler.MockAIHandler, _ *requesthandler.MockRequestHandler) {
			},
			expectAudit: true,
		},
		{
			name: "single AI with auto audit disabled",
			a: &ai.AI{
				Identity:               commonidentity.Identity{ID: uuid.FromStringOrNil("11111111-0000-0000-0000-000000000002")},
				AutoAICallAuditEnabled: false,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("11111111-0000-0000-0000-000000000002"),
			mockSetup: func(_ *teamhandler.MockTeamHandler, _ *aihandler.MockAIHandler, _ *requesthandler.MockRequestHandler) {
			},
			expectAudit: false,
		},
		{
			name: "team with any member having auto audit enabled returns true",
			a: &ai.AI{
				Identity: commonidentity.Identity{ID: memberAI1ID},
			},
			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   teamID,
			mockSetup: func(mockTeam *teamhandler.MockTeamHandler, mockAI *aihandler.MockAIHandler, _ *requesthandler.MockRequestHandler) {
				mockTeam.EXPECT().Get(gomock.Any(), teamID).Return(&team.Team{
					Members: []team.Member{
						{ID: member1ID, AIID: memberAI1ID},
						{ID: member2ID, AIID: memberAI2ID},
					},
				}, nil)
				mockAI.EXPECT().Get(gomock.Any(), memberAI1ID).Return(&ai.AI{
					Identity:               commonidentity.Identity{ID: memberAI1ID},
					AutoAICallAuditEnabled: false,
				}, nil)
				mockAI.EXPECT().Get(gomock.Any(), memberAI2ID).Return(&ai.AI{
					Identity:               commonidentity.Identity{ID: memberAI2ID},
					AutoAICallAuditEnabled: true,
				}, nil)
			},
			expectAudit: true,
		},
		{
			name: "team with all members having auto audit disabled returns false",
			a: &ai.AI{
				Identity: commonidentity.Identity{ID: memberAI1ID},
			},
			assistanceType: aicall.AssistanceTypeTeam,
			assistanceID:   teamID,
			mockSetup: func(mockTeam *teamhandler.MockTeamHandler, mockAI *aihandler.MockAIHandler, _ *requesthandler.MockRequestHandler) {
				mockTeam.EXPECT().Get(gomock.Any(), teamID).Return(&team.Team{
					Members: []team.Member{
						{ID: member1ID, AIID: memberAI1ID},
						{ID: member2ID, AIID: memberAI2ID},
					},
				}, nil)
				mockAI.EXPECT().Get(gomock.Any(), memberAI1ID).Return(&ai.AI{
					Identity:               commonidentity.Identity{ID: memberAI1ID},
					AutoAICallAuditEnabled: false,
				}, nil)
				mockAI.EXPECT().Get(gomock.Any(), memberAI2ID).Return(&ai.AI{
					Identity:               commonidentity.Identity{ID: memberAI2ID},
					AutoAICallAuditEnabled: false,
				}, nil)
			},
			expectAudit: false,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockTeam := teamhandler.NewMockTeamHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)

			tt.mockSetup(mockTeam, mockAI, mockReq)

			h := &aicallHandler{
				reqHandler:  mockReq,
				teamHandler: mockTeam,
				aiHandler:   mockAI,
			}
			ctx := context.Background()

			_, gotAudit := h.buildPromptSnapshots(ctx, tt.a, tt.assistanceType, tt.assistanceID, uuid.Nil)
			if gotAudit != tt.expectAudit {
				t.Errorf("wrong auto audit flag. expect: %v, got: %v", tt.expectAudit, gotAudit)
			}
		})
	}
}

func Test_startReferenceTypeContactCase(t *testing.T) {
	// ensure the recreate rate-limit window is set deterministically for cases
	// that depend on it (VOIP-1234)
	config.SetAIcallContactCaseRecreateRateLimitMinutesForTest(5)
	// ensure the idle timeout is set deterministically for cases that depend
	// on it (Case Insight Assistant Task 2)
	config.SetAIcallConversationIdleTimeoutHoursForTest(24)

	recentTerminatedTM := time.Now().Add(-1 * time.Minute) // inside the 5-minute rate-limit window
	staleTerminatedTM := time.Now().Add(-10 * time.Minute) // outside the 5-minute rate-limit window

	type mocks struct {
		util    *utilhandler.MockUtilHandler
		req     *requesthandler.MockRequestHandler
		notify  *notifyhandler.MockNotifyHandler
		db      *dbhandler.MockDBHandler
		message *messagehandler.MockMessageHandler
		cache   *cachehandler.MockCacheHandler
		ai      *aihandler.MockAIHandler
	}

	// VOIP-1484 Insight session refresh fixtures, shared by the reuse-branch
	// rows below. A refresh is forced with OLD TIMESTAMPS, never with a zero
	// threshold: zero means "disabled" and exercises a different gate.
	insightSessionDisabled := 0
	insightIdleTM := time.Now().Add(-2 * time.Hour)     // older than the 30-minute session window
	insightRecentTM := time.Now().Add(-1 * time.Minute) // inside it
	insightBoundaryTM := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	insightBoundaryLaterTM := insightBoundaryTM.Add(time.Second) // the 2nd/3rd system rows: never the boundary
	insightAIID := uuid.FromStringOrNil("b1000000-0001-11f0-9999-000000000001")
	insightHistoryID := uuid.FromStringOrNil("b1000000-0002-11f0-9999-000000000001")
	insightCustomerID := uuid.FromStringOrNil("b1000000-0003-11f0-9999-000000000001")
	insightAIcallID := uuid.FromStringOrNil("b1000000-0004-11f0-9999-000000000001")
	insightActiveflowID := uuid.FromStringOrNil("b1000000-0005-11f0-9999-000000000001")
	insightReferenceID := uuid.FromStringOrNil("b1000000-0006-11f0-9999-000000000001")
	insightRowID := uuid.FromStringOrNil("b1000000-0007-11f0-9999-000000000001")
	insightListenConversationID := "b1000000-0008-11f0-9999-000000000001"

	// insightExistingWith builds the reused, idle Insight AIcall the refresh
	// rows share. Both the mock setup and expectRes call it, so a "kept" or
	// "failed" row asserts the AIcall came back UNCHANGED.
	insightExistingWith := func(mutate func(c *aicall.AIcall)) *aicall.AIcall {
		tmCreate := insightIdleTM
		res := &aicall.AIcall{
			Identity: commonidentity.Identity{
				ID:         insightAIcallID,
				CustomerID: insightCustomerID,
			},
			AssistanceType: aicall.AssistanceTypeAI,
			AssistanceID:   insightAIID,
			ActiveflowID:   insightActiveflowID,
			ReferenceType:  aicall.ReferenceTypeContactCase,
			ReferenceID:    insightReferenceID,
			Status:         aicall.StatusProgressing,
			TMCreate:       &tmCreate,
		}
		if mutate != nil {
			mutate(res)
		}
		return res
	}

	// insightReuseArrival replays the duplicate-key arrival that lands on the
	// reuse branch, and is where every refresh row starts.
	insightReuseArrival := func(ctx context.Context, m *mocks, existing *aicall.AIcall) {
		m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil("b1000000-0009-11f0-9999-000000000001"))
		m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil("b1000000-000a-11f0-9999-000000000001"))
		m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
		m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), insightReferenceID).Return(existing, nil)
	}

	// insightAI is what aiHandler.Get returns to the REFRESH. The caller's own
	// AI (the `ai:` field of each row) is deliberately prompt-free: the create
	// attempt that precedes the duplicate-key conflict runs
	// buildPromptSnapshots on it, and an init prompt there would fire an
	// unrelated substitution RPC.
	insightAI := &ai.AI{
		Identity: commonidentity.Identity{
			ID:         insightAIID,
			CustomerID: insightCustomerID,
		},
		Type:                   ai.TypeInsight,
		InitPrompt:             "You are the case assistant.",
		CurrentPromptHistoryID: insightHistoryID,
	}
	insightCallerAI := &ai.AI{
		Identity: commonidentity.Identity{
			ID:         insightAIID,
			CustomerID: insightCustomerID,
		},
		EngineModel: ai.EngineModelOpenaiGPT5,
	}

	tests := []struct {
		name string

		ai             *ai.AI
		assistanceType aicall.AssistanceType
		assistanceID   uuid.UUID
		activeflowID   uuid.UUID
		referenceID    uuid.UUID

		mockSetup func(ctx context.Context, m *mocks)

		expectRes *aicall.AIcall
		expectErr bool
		checkErr  func(t *testing.T, err error)

		// expectRateLimitedInc — when true, the rate-limited counter
		// (promAIcallContactCaseRecreateRateLimitedTotal) MUST increment by
		// exactly 1 across the call. When false, it is not asserted.
		expectRateLimitedInc bool

		// expectIdleExpiredInc — when true, the idle-expired counter
		// (promAIcallIdleExpiredTotal, shared with the conversation reuse
		// path) MUST increment by at least 1 across the call. When false,
		// it is not asserted.
		expectIdleExpiredInc bool

		// insightIdleMinutes overrides config.AIcallInsightSessionIdleMinutes
		// for this row (VOIP-1484). nil keeps the shipped 30-minute default;
		// a row that wants a refresh forces it with old timestamps, NOT with a
		// zero threshold, because zero means "disabled".
		insightIdleMinutes *int

		// expectRefreshResult, when non-empty: the Insight session refresh
		// counter (promAIcallInsightSessionRefreshTotal) MUST increment by at
		// least 1 on exactly this label (kept|refreshed|failed). Empty means
		// "not asserted", which is the right setting for every row that never
		// reaches the reuse branch.
		expectRefreshResult string
	}{
		{
			name: "create succeeds on first attempt",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("10000000-0001-11f0-aaaa-000000000001"),
					CustomerID: uuid.FromStringOrNil("10000000-0002-11f0-aaaa-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("10000000-0001-11f0-aaaa-000000000001"),
			activeflowID:   uuid.FromStringOrNil("10000000-0003-11f0-aaaa-000000000001"),
			referenceID:    uuid.FromStringOrNil("10000000-0004-11f0-aaaa-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("10000000-0005-11f0-aaaa-000000000001")
				aicallID := uuid.FromStringOrNil("10000000-0006-11f0-aaaa-000000000001")
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID,
						CustomerID: uuid.FromStringOrNil("10000000-0002-11f0-aaaa-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("10000000-0003-11f0-aaaa-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("10000000-0004-11f0-aaaa-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("10000000-0007-11f0-aaaa-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, created.ID, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: created.Identity, ActiveflowID: created.ActiveflowID, ReferenceType: created.ReferenceType, ReferenceID: created.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, created.ID).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("10000000-0006-11f0-aaaa-000000000001"),
					CustomerID: uuid.FromStringOrNil("10000000-0002-11f0-aaaa-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("10000000-0003-11f0-aaaa-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("10000000-0004-11f0-aaaa-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "duplicate key — reuses existing active aicall",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("20000000-0001-11f0-bbbb-000000000001"),
					CustomerID: uuid.FromStringOrNil("20000000-0002-11f0-bbbb-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("20000000-0001-11f0-bbbb-000000000001"),
			activeflowID:   uuid.FromStringOrNil("20000000-0003-11f0-bbbb-000000000001"),
			referenceID:    uuid.FromStringOrNil("20000000-0004-11f0-bbbb-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("20000000-0005-11f0-bbbb-000000000001")
				aicallID := uuid.FromStringOrNil("20000000-0006-11f0-bbbb-000000000001")
				existingActive := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("20000000-0007-11f0-bbbb-000000000001"),
						CustomerID: uuid.FromStringOrNil("20000000-0002-11f0-bbbb-000000000001"),
					},
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("20000000-0004-11f0-bbbb-000000000001"),
					Status:        aicall.StatusProgressing,
				}

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, uuid.FromStringOrNil("20000000-0002-11f0-bbbb-000000000001"), uuid.FromStringOrNil("20000000-0004-11f0-bbbb-000000000001")).Return(existingActive, nil)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("20000000-0007-11f0-bbbb-000000000001"),
					CustomerID: uuid.FromStringOrNil("20000000-0002-11f0-bbbb-000000000001"),
				},
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("20000000-0004-11f0-bbbb-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "duplicate key — existing terminated, retry create succeeds",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("30000000-0001-11f0-cccc-000000000001"),
					CustomerID: uuid.FromStringOrNil("30000000-0002-11f0-cccc-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("30000000-0001-11f0-cccc-000000000001"),
			activeflowID:   uuid.FromStringOrNil("30000000-0003-11f0-cccc-000000000001"),
			referenceID:    uuid.FromStringOrNil("30000000-0004-11f0-cccc-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID1 := uuid.FromStringOrNil("30000000-0005-11f0-cccc-000000000001")
				aicallID1 := uuid.FromStringOrNil("30000000-0006-11f0-cccc-000000000001")
				pipecatcallID2 := uuid.FromStringOrNil("30000000-0007-11f0-cccc-000000000001")
				aicallID2 := uuid.FromStringOrNil("30000000-0008-11f0-cccc-000000000001")

				existingTerminated := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("30000000-0009-11f0-cccc-000000000001"),
						CustomerID: uuid.FromStringOrNil("30000000-0002-11f0-cccc-000000000001"),
					},
					Status: aicall.StatusTerminated,
				}
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID2,
						CustomerID: uuid.FromStringOrNil("30000000-0002-11f0-cccc-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("30000000-0003-11f0-cccc-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("30000000-0004-11f0-cccc-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				// attempt 0: duplicate key, existing is terminated -> retry
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID1)
				m.util.EXPECT().UUIDCreate().Return(aicallID1)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("30000000-0004-11f0-cccc-000000000001")).Return(existingTerminated, nil)

				// attempt 1: create succeeds
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID2)
				m.util.EXPECT().UUIDCreate().Return(aicallID2)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("30000000-0010-11f0-cccc-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID2, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: created.Identity, ActiveflowID: created.ActiveflowID, ReferenceType: created.ReferenceType, ReferenceID: created.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("30000000-0008-11f0-cccc-000000000001"),
					CustomerID: uuid.FromStringOrNil("30000000-0002-11f0-cccc-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("30000000-0003-11f0-cccc-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("30000000-0004-11f0-cccc-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "duplicate key on every attempt — retries exhausted, returns error",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("40000000-0001-11f0-dddd-000000000001"),
					CustomerID: uuid.FromStringOrNil("40000000-0002-11f0-dddd-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("40000000-0001-11f0-dddd-000000000001"),
			activeflowID:   uuid.FromStringOrNil("40000000-0003-11f0-dddd-000000000001"),
			referenceID:    uuid.FromStringOrNil("40000000-0004-11f0-dddd-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				existingTerminated := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("40000000-0009-11f0-dddd-000000000001"),
						CustomerID: uuid.FromStringOrNil("40000000-0002-11f0-dddd-000000000001"),
					},
					Status: aicall.StatusTerminated,
				}

				for i := 0; i < maxContactCaseCreateRetries; i++ {
					pcc := uuid.Must(uuid.NewV4())
					acID := uuid.Must(uuid.NewV4())
					m.util.EXPECT().UUIDCreate().Return(pcc)
					m.util.EXPECT().UUIDCreate().Return(acID)
					m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
					m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("40000000-0004-11f0-dddd-000000000001")).Return(existingTerminated, nil)
				}
			},

			expectErr: true,
			checkErr: func(t *testing.T, err error) {
				if !strings.Contains(err.Error(), fmt.Sprintf("%d retries", maxContactCaseCreateRetries)) {
					t.Errorf("expected error to mention retry count %d, got: %v", maxContactCaseCreateRetries, err)
				}
				if !strings.Contains(err.Error(), "1062") {
					t.Errorf("expected error to wrap the last 1062 duplicate-key error, got: %v", err)
				}
			},
		},
		{
			name: "non-1062 db error — returns immediately without retrying",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("50000000-0001-11f0-eeee-000000000001"),
					CustomerID: uuid.FromStringOrNil("50000000-0002-11f0-eeee-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("50000000-0001-11f0-eeee-000000000001"),
			activeflowID:   uuid.FromStringOrNil("50000000-0003-11f0-eeee-000000000001"),
			referenceID:    uuid.FromStringOrNil("50000000-0004-11f0-eeee-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("50000000-0005-11f0-eeee-000000000001")
				aicallID := uuid.FromStringOrNil("50000000-0006-11f0-eeee-000000000001")

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("connection refused")).Times(1)
			},

			expectErr: true,
			checkErr: func(t *testing.T, err error) {
				if strings.Contains(err.Error(), "1062") {
					t.Errorf("did not expect 1062 duplicate-key wrapping for a non-duplicate db error, got: %v", err)
				}
				if !strings.Contains(err.Error(), "connection refused") {
					t.Errorf("expected the original db error to be wrapped, got: %v", err)
				}
			},
		},
		{
			name: "duplicate key — existing terminated recently, blocked by recreate rate limit",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("60000000-0001-11f0-ffff-000000000001"),
					CustomerID: uuid.FromStringOrNil("60000000-0002-11f0-ffff-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("60000000-0001-11f0-ffff-000000000001"),
			activeflowID:   uuid.FromStringOrNil("60000000-0003-11f0-ffff-000000000001"),
			referenceID:    uuid.FromStringOrNil("60000000-0004-11f0-ffff-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("60000000-0005-11f0-ffff-000000000001")
				aicallID := uuid.FromStringOrNil("60000000-0006-11f0-ffff-000000000001")

				existingTerminated := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("60000000-0009-11f0-ffff-000000000001"),
						CustomerID: uuid.FromStringOrNil("60000000-0002-11f0-ffff-000000000001"),
					},
					Status: aicall.StatusTerminated,
					TMEnd:  &recentTerminatedTM,
				}

				// only the first-attempt create; NO retry create call must happen
				// because the rate-limit guard must block before attempt 2.
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("60000000-0004-11f0-ffff-000000000001")).Return(existingTerminated, nil)
			},

			expectErr: true,
			checkErr: func(t *testing.T, err error) {
				if !strings.Contains(err.Error(), "rate limit exceeded") {
					t.Errorf("expected rate limit error, got: %v", err)
				}
				if !strings.Contains(err.Error(), "60000000-0004-11f0-ffff-000000000001") {
					t.Errorf("expected error to mention the reference_id, got: %v", err)
				}
			},
			expectRateLimitedInc: true,
		},
		{
			name: "duplicate key — existing terminated outside rate limit window, retries successfully",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("70000000-0001-11f0-1111-000000000001"),
					CustomerID: uuid.FromStringOrNil("70000000-0002-11f0-1111-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("70000000-0001-11f0-1111-000000000001"),
			activeflowID:   uuid.FromStringOrNil("70000000-0003-11f0-1111-000000000001"),
			referenceID:    uuid.FromStringOrNil("70000000-0004-11f0-1111-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID1 := uuid.FromStringOrNil("70000000-0005-11f0-1111-000000000001")
				aicallID1 := uuid.FromStringOrNil("70000000-0006-11f0-1111-000000000001")
				pipecatcallID2 := uuid.FromStringOrNil("70000000-0007-11f0-1111-000000000001")
				aicallID2 := uuid.FromStringOrNil("70000000-0008-11f0-1111-000000000001")

				existingTerminated := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("70000000-0009-11f0-1111-000000000001"),
						CustomerID: uuid.FromStringOrNil("70000000-0002-11f0-1111-000000000001"),
					},
					Status: aicall.StatusTerminated,
					TMEnd:  &staleTerminatedTM,
				}
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID2,
						CustomerID: uuid.FromStringOrNil("70000000-0002-11f0-1111-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("70000000-0003-11f0-1111-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("70000000-0004-11f0-1111-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				// attempt 0: duplicate key, existing terminated outside the
				// rate-limit window -> retry
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID1)
				m.util.EXPECT().UUIDCreate().Return(aicallID1)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("70000000-0004-11f0-1111-000000000001")).Return(existingTerminated, nil)

				// attempt 1: create succeeds
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID2)
				m.util.EXPECT().UUIDCreate().Return(aicallID2)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("70000000-0010-11f0-1111-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID2, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: created.Identity, ActiveflowID: created.ActiveflowID, ReferenceType: created.ReferenceType, ReferenceID: created.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("70000000-0008-11f0-1111-000000000001"),
					CustomerID: uuid.FromStringOrNil("70000000-0002-11f0-1111-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("70000000-0003-11f0-1111-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("70000000-0004-11f0-1111-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "duplicate key — existing terminated with no TMEnd/TMUpdate, fail-open retries successfully",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("80000000-0001-11f0-2222-000000000001"),
					CustomerID: uuid.FromStringOrNil("80000000-0002-11f0-2222-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("80000000-0001-11f0-2222-000000000001"),
			activeflowID:   uuid.FromStringOrNil("80000000-0003-11f0-2222-000000000001"),
			referenceID:    uuid.FromStringOrNil("80000000-0004-11f0-2222-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID1 := uuid.FromStringOrNil("80000000-0005-11f0-2222-000000000001")
				aicallID1 := uuid.FromStringOrNil("80000000-0006-11f0-2222-000000000001")
				pipecatcallID2 := uuid.FromStringOrNil("80000000-0007-11f0-2222-000000000001")
				aicallID2 := uuid.FromStringOrNil("80000000-0008-11f0-2222-000000000001")

				// no TMEnd and no TMUpdate — fail-open expected
				existingTerminated := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("80000000-0009-11f0-2222-000000000001"),
						CustomerID: uuid.FromStringOrNil("80000000-0002-11f0-2222-000000000001"),
					},
					Status: aicall.StatusTerminated,
				}
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID2,
						CustomerID: uuid.FromStringOrNil("80000000-0002-11f0-2222-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("80000000-0003-11f0-2222-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("80000000-0004-11f0-2222-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID1)
				m.util.EXPECT().UUIDCreate().Return(aicallID1)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("80000000-0004-11f0-2222-000000000001")).Return(existingTerminated, nil)

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID2)
				m.util.EXPECT().UUIDCreate().Return(aicallID2)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("80000000-0010-11f0-2222-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID2, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: created.Identity, ActiveflowID: created.ActiveflowID, ReferenceType: created.ReferenceType, ReferenceID: created.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("80000000-0008-11f0-2222-000000000001"),
					CustomerID: uuid.FromStringOrNil("80000000-0002-11f0-2222-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("80000000-0003-11f0-2222-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("80000000-0004-11f0-2222-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "create succeeds but startPipecatcall fails — returns error",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("90000000-0001-11f0-3333-000000000001"),
					CustomerID: uuid.FromStringOrNil("90000000-0002-11f0-3333-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("90000000-0001-11f0-3333-000000000001"),
			activeflowID:   uuid.FromStringOrNil("90000000-0003-11f0-3333-000000000001"),
			referenceID:    uuid.FromStringOrNil("90000000-0004-11f0-3333-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("90000000-0005-11f0-3333-000000000001")
				aicallID := uuid.FromStringOrNil("90000000-0006-11f0-3333-000000000001")
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID,
						CustomerID: uuid.FromStringOrNil("90000000-0002-11f0-3333-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("90000000-0003-11f0-3333-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("90000000-0004-11f0-3333-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("pipecat host unavailable"))
			},

			expectErr: true,
			checkErr: func(t *testing.T, err error) {
				if !strings.Contains(err.Error(), "pipecat host unavailable") {
					t.Errorf("expected the underlying pipecatcall start error to be wrapped, got: %v", err)
				}
			},
		},
		{
			name: "create succeeds, pipecatcall starts, but terminate-with-delay fails — still returns success (log-and-continue)",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("91000000-0001-11f0-4444-000000000001"),
					CustomerID: uuid.FromStringOrNil("91000000-0002-11f0-4444-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("91000000-0001-11f0-4444-000000000001"),
			activeflowID:   uuid.FromStringOrNil("91000000-0003-11f0-4444-000000000001"),
			referenceID:    uuid.FromStringOrNil("91000000-0004-11f0-4444-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("91000000-0005-11f0-4444-000000000001")
				aicallID := uuid.FromStringOrNil("91000000-0006-11f0-4444-000000000001")
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID,
						CustomerID: uuid.FromStringOrNil("91000000-0002-11f0-4444-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("91000000-0003-11f0-4444-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("91000000-0004-11f0-4444-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("91000000-0007-11f0-4444-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(fmt.Errorf("could not schedule termination"))
				m.db.EXPECT().AIcallUpdate(ctx, aicallID, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: created.Identity, ActiveflowID: created.ActiveflowID, ReferenceType: created.ReferenceType, ReferenceID: created.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("91000000-0006-11f0-4444-000000000001"),
					CustomerID: uuid.FromStringOrNil("91000000-0002-11f0-4444-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("91000000-0003-11f0-4444-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("91000000-0004-11f0-4444-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "create succeeds, pipecatcall starts, but listen-turn registration fails — still returns success (log-and-continue, VOIP-1510)",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("94000000-0001-11f0-7777-000000000001"),
					CustomerID: uuid.FromStringOrNil("94000000-0002-11f0-7777-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("94000000-0001-11f0-7777-000000000001"),
			activeflowID:   uuid.FromStringOrNil("94000000-0003-11f0-7777-000000000001"),
			referenceID:    uuid.FromStringOrNil("94000000-0004-11f0-7777-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("94000000-0005-11f0-7777-000000000001")
				aicallID := uuid.FromStringOrNil("94000000-0006-11f0-7777-000000000001")
				created := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         aicallID,
						CustomerID: uuid.FromStringOrNil("94000000-0002-11f0-7777-000000000001"),
					},
					ActiveflowID:  uuid.FromStringOrNil("94000000-0003-11f0-7777-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("94000000-0004-11f0-7777-000000000001"),
					Status:        aicall.StatusInitiating,
				}

				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("94000000-0007-11f0-7777-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				// Registration fails, but the initial turn is already running: log-and-continue,
				// do NOT strand the aicall. It must still advance to Progressing.
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(fmt.Errorf("redis unavailable"))
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: created.Identity, ActiveflowID: created.ActiveflowID, ReferenceType: created.ReferenceType, ReferenceID: created.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("94000000-0006-11f0-7777-000000000001"),
					CustomerID: uuid.FromStringOrNil("94000000-0002-11f0-7777-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("94000000-0003-11f0-7777-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("94000000-0004-11f0-7777-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "duplicate key — existing stuck at Initiating, retries pipecatcall start and advances to Progressing",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("92000000-0001-11f0-5555-000000000001"),
					CustomerID: uuid.FromStringOrNil("92000000-0002-11f0-5555-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("92000000-0001-11f0-5555-000000000001"),
			activeflowID:   uuid.FromStringOrNil("92000000-0003-11f0-5555-000000000001"),
			referenceID:    uuid.FromStringOrNil("92000000-0004-11f0-5555-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				pipecatcallID := uuid.FromStringOrNil("92000000-0005-11f0-5555-000000000001")
				aicallID := uuid.FromStringOrNil("92000000-0006-11f0-5555-000000000001")

				// existing row from a prior genuine create whose startPipecatcall
				// never succeeded — it is still sitting at StatusInitiating.
				existingInitiating := &aicall.AIcall{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("92000000-0007-11f0-5555-000000000001"),
						CustomerID: uuid.FromStringOrNil("92000000-0002-11f0-5555-000000000001"),
					},
					AssistanceType: aicall.AssistanceTypeAI,
					AssistanceID:   uuid.FromStringOrNil("92000000-0001-11f0-5555-000000000001"),
					ActiveflowID:   uuid.FromStringOrNil("92000000-0003-11f0-5555-000000000001"),
					ReferenceType:  aicall.ReferenceTypeContactCase,
					ReferenceID:    uuid.FromStringOrNil("92000000-0004-11f0-5555-000000000001"),
					Status:         aicall.StatusInitiating,
				}

				// VOIP-1484: the Initiating path RESUMES the stuck turn, it does
				// not reuse the row, so the session refresh must never run here
				// even though this fixture would otherwise qualify for one
				// (AssistanceTypeAI, no user rows). A misplaced refresh would
				// show up as the newest-user-row probe (List with size 1) or an
				// aiHandler.Get, so both are pinned to zero calls.
				m.message.EXPECT().List(gomock.Any(), uint64(1), gomock.Any(), gomock.Any()).Times(0)
				m.ai.EXPECT().Get(gomock.Any(), gomock.Any()).Times(0)

				// attempt 0: duplicate key, existing is stuck at Initiating -> retry
				// the pipecatcall-start sequence on the existing row instead of
				// retrying the create.
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID)
				m.util.EXPECT().UUIDCreate().Return(aicallID)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("92000000-0004-11f0-5555-000000000001")).Return(existingInitiating, nil)

				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(existingInitiating.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(existingInitiating.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("92000000-0008-11f0-5555-000000000001")}, HostID: "host-x"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, existingInitiating.PipecatcallID, existingInitiating.CustomerID, existingInitiating.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, existingInitiating.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, existingInitiating.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, existingInitiating.ID, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressingResult := &aicall.AIcall{Identity: existingInitiating.Identity, ActiveflowID: existingInitiating.ActiveflowID, ReferenceType: existingInitiating.ReferenceType, ReferenceID: existingInitiating.ReferenceID, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, existingInitiating.ID).Return(progressingResult, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressingResult.CustomerID, aicall.EventTypeStatusProgressing, progressingResult)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("92000000-0007-11f0-5555-000000000001"),
					CustomerID: uuid.FromStringOrNil("92000000-0002-11f0-5555-000000000001"),
				},
				ActiveflowID:  uuid.FromStringOrNil("92000000-0003-11f0-5555-000000000001"),
				ReferenceType: aicall.ReferenceTypeContactCase,
				ReferenceID:   uuid.FromStringOrNil("92000000-0004-11f0-5555-000000000001"),
				Status:        aicall.StatusProgressing,
			},
		},
		{
			name: "duplicate key — existing idle-expired (not yet terminated) — terminates and retries without rate limit",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("55000000-0001-11f0-eeee-000000000001"),
					CustomerID: uuid.FromStringOrNil("55000000-0002-11f0-eeee-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("55000000-0001-11f0-eeee-000000000001"),
			activeflowID:   uuid.FromStringOrNil("55000000-0003-11f0-eeee-000000000001"),
			referenceID:    uuid.FromStringOrNil("55000000-0004-11f0-eeee-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				staleTM := time.Now().Add(-25 * time.Hour) // outside the 24h idle timeout
				existingIdleID := uuid.FromStringOrNil("55000000-0009-11f0-eeee-000000000001")
				existingIdle := &aicall.AIcall{
					Identity: commonidentity.Identity{ID: existingIdleID, CustomerID: uuid.FromStringOrNil("55000000-0002-11f0-eeee-000000000001")},
					Status:   aicall.StatusProgressing, // NOT Terminated/Terminating -- this is the bug case
					TMUpdate: &staleTM,
					// the expired session's own activeflow, not the new request's one
					ActiveflowID: uuid.FromStringOrNil("55000000-000b-11f0-eeee-000000000001"),
				}

				pipecatcallID1 := uuid.FromStringOrNil("55000000-0005-11f0-eeee-000000000001")
				aicallID1 := uuid.FromStringOrNil("55000000-0006-11f0-eeee-000000000001")
				pipecatcallID2 := uuid.FromStringOrNil("55000000-0007-11f0-eeee-000000000001")
				aicallID2 := uuid.FromStringOrNil("55000000-0008-11f0-eeee-000000000001")

				// attempt 0: duplicate key, existing is idle-expired (Progressing, stale TMUpdate)
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID1)
				m.util.EXPECT().UUIDCreate().Return(aicallID1)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("55000000-0004-11f0-eeee-000000000001")).Return(existingIdle, nil)

				// terminate the idle row -- NO recreate-rate-limit check on this path.
				// UpdateStatus(StatusTerminated) also sets FieldTMEnd via utilHandler.TimeNow()
				// and publishes EventTypeStatusTerminated -- see db.go's UpdateStatus.
				terminatedTM := time.Now()
				m.util.EXPECT().TimeNow().Return(&terminatedTM)
				m.db.EXPECT().AIcallUpdate(ctx, existingIdleID, map[aicall.Field]any{
					aicall.FieldStatus: aicall.StatusTerminated,
					aicall.FieldTMEnd:  &terminatedTM,
				}).Return(nil)
				terminatedAIcall := &aicall.AIcall{Identity: existingIdle.Identity, Status: aicall.StatusTerminated}
				m.db.EXPECT().AIcallGet(ctx, existingIdleID).Return(terminatedAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, terminatedAIcall.CustomerID, aicall.EventTypeStatusTerminated, terminatedAIcall)
				m.req.EXPECT().FlowV1ActiveflowGet(ctx, existingIdle.ActiveflowID).Return(&fmactiveflow.Activeflow{ReferenceType: fmactiveflow.ReferenceTypeAPI}, nil)
				m.req.EXPECT().FlowV1ActiveflowStop(ctx, existingIdle.ActiveflowID).Return(&fmactiveflow.Activeflow{}, nil)

				// attempt 1: create succeeds (and starts pipecatcall per Task 1)
				created := &aicall.AIcall{
					Identity:      commonidentity.Identity{ID: aicallID2, CustomerID: uuid.FromStringOrNil("55000000-0002-11f0-eeee-000000000001")},
					ActiveflowID:  uuid.FromStringOrNil("55000000-0003-11f0-eeee-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("55000000-0004-11f0-eeee-000000000001"),
					Status:        aicall.StatusInitiating,
				}
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID2)
				m.util.EXPECT().UUIDCreate().Return(aicallID2)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("55000000-000a-11f0-eeee-000000000001")}, HostID: "host2"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID2, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressing2 := &aicall.AIcall{Identity: created.Identity, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(progressing2, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressing2.CustomerID, aicall.EventTypeStatusProgressing, progressing2)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("55000000-0008-11f0-eeee-000000000001"),
					CustomerID: uuid.FromStringOrNil("55000000-0002-11f0-eeee-000000000001"),
				},
				Status: aicall.StatusProgressing,
			},
			expectRateLimitedInc: false, // the whole point of this test: NOT rate-limited
			expectIdleExpiredInc: true,
		},
		{
			name: "duplicate key — existing idle-expired conversation listener — terminates, clears listen state, retries",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("56000000-0001-11f0-eeee-000000000001"),
					CustomerID: uuid.FromStringOrNil("56000000-0002-11f0-eeee-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("56000000-0001-11f0-eeee-000000000001"),
			activeflowID:   uuid.FromStringOrNil("56000000-0003-11f0-eeee-000000000001"),
			referenceID:    uuid.FromStringOrNil("56000000-0004-11f0-eeee-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				staleTM := time.Now().Add(-25 * time.Hour) // outside the 24h idle timeout
				existingIdleID := uuid.FromStringOrNil("56000000-0009-11f0-eeee-000000000001")
				existingIdle := &aicall.AIcall{
					Identity:      commonidentity.Identity{ID: existingIdleID, CustomerID: uuid.FromStringOrNil("56000000-0002-11f0-eeee-000000000001")},
					Status:        aicall.StatusProgressing, // NOT Terminated/Terminating -- this is the bug case
					ReferenceType: aicall.ReferenceTypeContactCase,
					TMUpdate:      &staleTM,
					Metadata:      map[string]any{aicall.MetaKeyListenConversationID: lcConversationID.String()},
				}

				pipecatcallID1 := uuid.FromStringOrNil("56000000-0005-11f0-eeee-000000000001")
				aicallID1 := uuid.FromStringOrNil("56000000-0006-11f0-eeee-000000000001")
				pipecatcallID2 := uuid.FromStringOrNil("56000000-0007-11f0-eeee-000000000001")
				aicallID2 := uuid.FromStringOrNil("56000000-0008-11f0-eeee-000000000001")

				// attempt 0: duplicate key, existing is idle-expired (Progressing, stale TMUpdate)
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID1)
				m.util.EXPECT().UUIDCreate().Return(aicallID1)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("56000000-0004-11f0-eeee-000000000001")).Return(existingIdle, nil)

				// terminate the idle row -- NO recreate-rate-limit check on this path.
				// UpdateStatus(StatusTerminated) also sets FieldTMEnd via utilHandler.TimeNow()
				// and publishes EventTypeStatusTerminated -- see db.go's UpdateStatus.
				terminatedTM := time.Now()
				m.util.EXPECT().TimeNow().Return(&terminatedTM)
				m.db.EXPECT().AIcallUpdate(ctx, existingIdleID, map[aicall.Field]any{
					aicall.FieldStatus: aicall.StatusTerminated,
					aicall.FieldTMEnd:  &terminatedTM,
				}).Return(nil)
				terminatedAIcall := &aicall.AIcall{Identity: existingIdle.Identity, Status: aicall.StatusTerminated}
				m.db.EXPECT().AIcallGet(ctx, existingIdleID).Return(terminatedAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, terminatedAIcall.CustomerID, aicall.EventTypeStatusTerminated, terminatedAIcall)

				// VOIP-1470: idle-expiry must also release the listener's state
				// (design 2026-09-05 §5.7). stopListening -> clearListenState.
				m.cache.EXPECT().ListenConversationAIcallIDRemove(ctx, lcConversationID, existingIdleID).Return(nil)
				m.cache.EXPECT().ListenStateClear(ctx, existingIdleID).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, existingIdleID).Return(terminatedAIcall, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existingIdleID, gomock.Any()).Return(nil)

				// attempt 1: create succeeds (and starts pipecatcall per Task 1)
				created := &aicall.AIcall{
					Identity:      commonidentity.Identity{ID: aicallID2, CustomerID: uuid.FromStringOrNil("56000000-0002-11f0-eeee-000000000001")},
					ActiveflowID:  uuid.FromStringOrNil("56000000-0003-11f0-eeee-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("56000000-0004-11f0-eeee-000000000001"),
					Status:        aicall.StatusInitiating,
				}
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID2)
				m.util.EXPECT().UUIDCreate().Return(aicallID2)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("56000000-000a-11f0-eeee-000000000001")}, HostID: "host2"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID2, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressing2 := &aicall.AIcall{Identity: created.Identity, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(progressing2, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressing2.CustomerID, aicall.EventTypeStatusProgressing, progressing2)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("56000000-0008-11f0-eeee-000000000001"),
					CustomerID: uuid.FromStringOrNil("56000000-0002-11f0-eeee-000000000001"),
				},
				Status: aicall.StatusProgressing,
			},
			expectRateLimitedInc: false, // the whole point of this test: NOT rate-limited
			expectIdleExpiredInc: true,
		},
		{
			name: "duplicate key — existing stuck at Initiating AND idle-expired — idle-expiry takes precedence, terminates and retries instead of resuming",

			ai: &ai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("93000000-0001-11f0-6666-000000000001"),
					CustomerID: uuid.FromStringOrNil("93000000-0002-11f0-6666-000000000001"),
				},
				EngineModel: ai.EngineModelOpenaiGPT5,
			},
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   uuid.FromStringOrNil("93000000-0001-11f0-6666-000000000001"),
			activeflowID:   uuid.FromStringOrNil("93000000-0003-11f0-6666-000000000001"),
			referenceID:    uuid.FromStringOrNil("93000000-0004-11f0-6666-000000000001"),

			mockSetup: func(ctx context.Context, m *mocks) {
				// existing row is BOTH stuck at StatusInitiating (as in the
				// stuck-Initiating retry test above) AND idle-expired (stale
				// TMUpdate, as in the idle-expiry test above). Since the
				// idle-expiry check in startReferenceTypeContactCase runs
				// strictly before the StatusInitiating check, this row must be
				// terminated-and-recreated, NOT resumed via startContactCaseTurn
				// against the original row.
				staleTM := time.Now().Add(-25 * time.Hour) // outside the 24h idle timeout
				existingStuckAndIdleID := uuid.FromStringOrNil("93000000-0009-11f0-6666-000000000001")
				existingStuckAndIdle := &aicall.AIcall{
					Identity: commonidentity.Identity{ID: existingStuckAndIdleID, CustomerID: uuid.FromStringOrNil("93000000-0002-11f0-6666-000000000001")},
					Status:   aicall.StatusInitiating, // stuck-Initiating AND (below) idle-expired
					TMUpdate: &staleTM,
				}

				pipecatcallID1 := uuid.FromStringOrNil("93000000-0005-11f0-6666-000000000001")
				aicallID1 := uuid.FromStringOrNil("93000000-0006-11f0-6666-000000000001")
				pipecatcallID2 := uuid.FromStringOrNil("93000000-0007-11f0-6666-000000000001")
				aicallID2 := uuid.FromStringOrNil("93000000-0008-11f0-6666-000000000001")

				// attempt 0: duplicate key, existing is stuck-Initiating AND idle-expired
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID1)
				m.util.EXPECT().UUIDCreate().Return(aicallID1)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(fmt.Errorf("Error 1062: Duplicate entry 'x' for key 'uq_aicall_active_reference_key'"))
				m.db.EXPECT().AIcallGetByCustomerIDAndReferenceID(ctx, gomock.Any(), uuid.FromStringOrNil("93000000-0004-11f0-6666-000000000001")).Return(existingStuckAndIdle, nil)

				// idle-expiry wins: terminate the existing row -- NO
				// startPipecatcall / PipecatV1PipecatcallStart call is ever made
				// against existingStuckAndIdle.ID (that would only happen on the
				// stuck-Initiating resume path, which must NOT be taken here).
				terminatedTM := time.Now()
				m.util.EXPECT().TimeNow().Return(&terminatedTM)
				m.db.EXPECT().AIcallUpdate(ctx, existingStuckAndIdleID, map[aicall.Field]any{
					aicall.FieldStatus: aicall.StatusTerminated,
					aicall.FieldTMEnd:  &terminatedTM,
				}).Return(nil)
				terminatedAIcall := &aicall.AIcall{Identity: existingStuckAndIdle.Identity, Status: aicall.StatusTerminated}
				m.db.EXPECT().AIcallGet(ctx, existingStuckAndIdleID).Return(terminatedAIcall, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, terminatedAIcall.CustomerID, aicall.EventTypeStatusTerminated, terminatedAIcall)

				// attempt 1: create succeeds against a fresh row, and pipecatcall
				// start happens only against this fresh row's ID.
				created := &aicall.AIcall{
					Identity:      commonidentity.Identity{ID: aicallID2, CustomerID: uuid.FromStringOrNil("93000000-0002-11f0-6666-000000000001")},
					ActiveflowID:  uuid.FromStringOrNil("93000000-0003-11f0-6666-000000000001"),
					ReferenceType: aicall.ReferenceTypeContactCase,
					ReferenceID:   uuid.FromStringOrNil("93000000-0004-11f0-6666-000000000001"),
					Status:        aicall.StatusInitiating,
				}
				m.util.EXPECT().UUIDCreate().Return(pipecatcallID2)
				m.util.EXPECT().UUIDCreate().Return(aicallID2)
				m.db.EXPECT().AIcallCreate(ctx, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(created, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, created.CustomerID, aicall.EventTypeStatusInitializing, created)
				m.req.EXPECT().FlowV1VariableSetVariable(ctx, gomock.Any(), gomock.Any()).Return(nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, created.CustomerID, created.ID, created.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, gomock.Any(), nil, "", gomock.Any()).Return(&message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(20), "", pipecatSystemMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				m.message.EXPECT().List(ctx, uint64(100), "", pipecatRestMessageFilters(created.ID)).Return([]*message.Message{}, nil)
				responsePC := &pmpipecatcall.Pipecatcall{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("93000000-000a-11f0-6666-000000000001")}, HostID: "host3"}
				m.req.EXPECT().PipecatV1PipecatcallStart(ctx, created.PipecatcallID, created.CustomerID, created.ActiveflowID, pmpipecatcall.ReferenceTypeAICall, created.ID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(responsePC, nil)
				m.cache.EXPECT().ListenTurnPipecatcallIDAdd(ctx, created.ID, responsePC.ID, gomock.Any()).Return(nil)
				m.req.EXPECT().PipecatV1PipecatcallTerminateWithDelay(ctx, responsePC.HostID, responsePC.ID, defaultAITaskTimeout).Return(nil)
				m.db.EXPECT().AIcallUpdate(ctx, aicallID2, map[aicall.Field]any{aicall.FieldStatus: aicall.StatusProgressing}).Return(nil)
				progressing2 := &aicall.AIcall{Identity: created.Identity, Status: aicall.StatusProgressing}
				m.db.EXPECT().AIcallGet(ctx, aicallID2).Return(progressing2, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, progressing2.CustomerID, aicall.EventTypeStatusProgressing, progressing2)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("93000000-0008-11f0-6666-000000000001"),
					CustomerID: uuid.FromStringOrNil("93000000-0002-11f0-6666-000000000001"),
				},
				Status: aicall.StatusProgressing,
			},
			expectRateLimitedInc: false, // idle-expiry path deliberately skips the recreate rate limit
			expectIdleExpiredInc: true,
		},

		// ------------------------------------------------------------------
		// VOIP-1484: the Insight session refresh on the reuse branch.
		// ------------------------------------------------------------------
		{
			name: "reuse: a recent agent question keeps the current insight session",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				// The newest agent question is inside the window, so the thread
				// is still live and no AI lookup may happen.
				userTM := insightRecentTM
				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{
					{TMCreate: &userTM},
				}, nil)
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: an idle insight thread starts a new session",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(func(c *aicall.AIcall) {
					c.Parameter = map[string]any{"case_id": "c-1"}
					// A stale snapshot from the PREVIOUS session. It must not
					// survive: the metadata write copies the RE-READ row, not
					// this one.
					c.Metadata = map[string]any{aicall.MetaKeyPromptSnapshots: []any{map[string]any{"prompt": "OLD PROMPT"}}}
				})
				insightReuseArrival(ctx, m, existing)

				userTM := insightIdleTM
				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{
					{TMCreate: &userTM},
				}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				// No "${" anywhere, so the refresh must not call the flow
				// substitution RPC at all (an unexpected call fails the test).
				boundary := insightBoundaryTM
				later := insightBoundaryLaterTM
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{Identity: commonidentity.Identity{ID: insightRowID}, TMCreate: &boundary}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, "You are the case assistant.", nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, `{"case_id":"c-1"}`, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)

				// The re-read row carries a listen pointer that `existing` does
				// NOT have: it must survive the metadata write, which is the
				// whole point of re-reading rather than copying `existing`.
				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(&aicall.AIcall{
					Identity: commonidentity.Identity{ID: existing.ID},
					Metadata: map[string]any{aicall.MetaKeyListenConversationID: insightListenConversationID},
				}, nil)

				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existing.ID, map[aicall.Field]any{
					aicall.FieldMetadata: map[string]any{
						aicall.MetaKeyListenConversationID: insightListenConversationID,
						// The boundary is the FIRST created row's TMCreate,
						// never the later ones.
						aicall.MetaKeyInsightSessionStart: insightBoundaryTM.UTC().Format(time.RFC3339Nano),
						aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
							{
								AIID:            insightAIID,
								PromptHistoryID: insightHistoryID,
								Prompt:          "You are the case assistant.",
							},
						},
						aicall.MetaKeyMcpToolMap: map[string]aicall.McpToolRef{},
					},
				}).Return(nil)
				// TMUpdate must NOT be bumped: a status-touching write here
				// would make the next idle evaluation read this bookkeeping as
				// agent activity.
				m.db.EXPECT().AIcallUpdate(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(&aicall.AIcall{
					Identity: commonidentity.Identity{ID: existing.ID},
					Status:   aicall.StatusProgressing,
					Metadata: map[string]any{aicall.MetaKeyInsightSessionStart: insightBoundaryTM.UTC().Format(time.RFC3339Nano)},
				}, nil)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{ID: insightAIcallID},
				Status:   aicall.StatusProgressing,
				Metadata: map[string]any{aicall.MetaKeyInsightSessionStart: insightBoundaryTM.UTC().Format(time.RFC3339Nano)},
			},
			expectRefreshResult: "refreshed",
		},
		{
			name: "reuse: nil metadata on the re-read row is handled",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				boundary := insightBoundaryTM
				later := insightBoundaryLaterTM
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &boundary}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, "You are the case assistant.", nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)

				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(&aicall.AIcall{
					Identity: commonidentity.Identity{ID: existing.ID},
				}, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existing.ID, map[aicall.Field]any{
					aicall.FieldMetadata: map[string]any{
						aicall.MetaKeyInsightSessionStart: insightBoundaryTM.UTC().Format(time.RFC3339Nano),
						aicall.MetaKeyPromptSnapshots: []aicall.PromptSnapshot{
							{
								AIID:            insightAIID,
								PromptHistoryID: insightHistoryID,
								Prompt:          "You are the case assistant.",
							},
						},
						aicall.MetaKeyMcpToolMap: map[string]aicall.McpToolRef{},
					},
				}).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(&aicall.AIcall{
					Identity: commonidentity.Identity{ID: existing.ID},
					Status:   aicall.StatusProgressing,
				}, nil)
			},

			expectRes: &aicall.AIcall{
				Identity: commonidentity.Identity{ID: insightAIcallID},
				Status:   aicall.StatusProgressing,
			},
			expectRefreshResult: "refreshed",
		},
		{
			name: "reuse: no user rows and a fresh aicall tm_create keeps the session",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(func(c *aicall.AIcall) {
					tm := insightRecentTM
					c.TMCreate = &tm
				})
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
			},

			expectRes: insightExistingWith(func(c *aicall.AIcall) {
				tm := insightRecentTM
				c.TMCreate = &tm
			}),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: no timestamp at all keeps the session",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(func(c *aicall.AIcall) {
					c.TMCreate = nil
				})
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
			},

			expectRes: insightExistingWith(func(c *aicall.AIcall) {
				c.TMCreate = nil
			}),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: a zero idle window disables the refresh entirely",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			insightIdleMinutes: &insightSessionDisabled,

			mockSetup: func(ctx context.Context, m *mocks) {
				// Idle by every measure, but disabled: not even the newest-user-row
				// read may happen.
				insightReuseArrival(ctx, m, insightExistingWith(nil))
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: team assistance is never refreshed",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				// Idle, but a team thread's prompt is one snapshot per member;
				// the refresh must stop at the very first gate.
				insightReuseArrival(ctx, m, insightExistingWith(func(c *aicall.AIcall) {
					c.AssistanceType = aicall.AssistanceTypeTeam
				}))
			},

			expectRes: insightExistingWith(func(c *aicall.AIcall) {
				c.AssistanceType = aicall.AssistanceTypeTeam
			}),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: a nil assistance id keeps the session",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(func(c *aicall.AIcall) {
					c.AssistanceID = uuid.Nil
				})
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
			},

			expectRes: insightExistingWith(func(c *aicall.AIcall) {
				c.AssistanceID = uuid.Nil
			}),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: a non-insight ai keeps the session",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(&ai.AI{
					Identity: commonidentity.Identity{ID: insightAIID},
					Type:     ai.TypeNormal,
				}, nil)
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "kept",
		},
		{
			name: "reuse: an ai lookup failure fails the refresh without touching anything",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(nil, fmt.Errorf("no ai"))
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a newest-user-row read failure fails the refresh",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return(nil, fmt.Errorf("db down"))
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a substitution failure fails the refresh with no rows and no metadata write",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(&ai.AI{
					Identity:   commonidentity.Identity{ID: insightAIID},
					Type:       ai.TypeInsight,
					InitPrompt: "Case ${voipbin.case.id}.",
				}, nil)
				m.req.EXPECT().FlowV1VariableSubstitute(ctx, insightActiveflowID, "Case ${voipbin.case.id}.").Return("", fmt.Errorf("activeflow ended"))
				// Fail closed: no system row may be written and no metadata
				// touched, or the session would carry a raw ${...} prompt.
				m.message.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: variables with no activeflow fail the refresh before any rpc",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(func(c *aicall.AIcall) {
					c.ActiveflowID = uuid.Nil
				})
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(&ai.AI{
					Identity:   commonidentity.Identity{ID: insightAIID},
					Type:       ai.TypeInsight,
					InitPrompt: "Case ${voipbin.case.id}.",
				}, nil)
			},

			expectRes: insightExistingWith(func(c *aicall.AIcall) {
				c.ActiveflowID = uuid.Nil
			}),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a system row create failure fails the refresh with no metadata write",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(nil, fmt.Errorf("create failed"))
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a boundary row with no tm_create fails the refresh",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				later := insightBoundaryLaterTM
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, "You are the case assistant.", nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a metadata write failure fails the refresh",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				boundary := insightBoundaryTM
				later := insightBoundaryLaterTM
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{Identity: commonidentity.Identity{ID: insightRowID}, TMCreate: &boundary}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, "You are the case assistant.", nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)

				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(&aicall.AIcall{
					Identity: commonidentity.Identity{ID: existing.ID},
				}, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existing.ID, gomock.Any()).Return(fmt.Errorf("write failed"))
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a re-read failure before the metadata write fails the refresh",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				boundary := insightBoundaryTM
				later := insightBoundaryLaterTM
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &boundary}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, "You are the case assistant.", nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)

				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(nil, fmt.Errorf("db down"))
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
		{
			name: "reuse: a final re-read failure fails the refresh but still returns the aicall",

			ai:             insightCallerAI,
			assistanceType: aicall.AssistanceTypeAI,
			assistanceID:   insightAIID,
			activeflowID:   insightActiveflowID,
			referenceID:    insightReferenceID,

			mockSetup: func(ctx context.Context, m *mocks) {
				existing := insightExistingWith(nil)
				insightReuseArrival(ctx, m, existing)

				m.message.EXPECT().List(ctx, uint64(1), "", insightSessionUserRowFilters(existing.ID)).Return([]*message.Message{}, nil)
				m.ai.EXPECT().Get(ctx, insightAIID).Return(insightAI, nil)

				boundary := insightBoundaryTM
				later := insightBoundaryLaterTM
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, InsightSystemPrompt, nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &boundary}, nil)
				m.message.EXPECT().Create(ctx, uuid.Nil, existing.CustomerID, existing.ID, existing.ActiveflowID, message.DirectionOutgoing, message.RoleSystem, "You are the case assistant.", nil, "", withActiveAIID(insightAIID)).
					Return(&message.Message{TMCreate: &later}, nil)

				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(&aicall.AIcall{
					Identity: commonidentity.Identity{ID: existing.ID},
				}, nil)
				m.db.EXPECT().AIcallUpdateNoTouchTMUpdate(ctx, existing.ID, gomock.Any()).Return(nil)
				m.db.EXPECT().AIcallGet(ctx, existing.ID).Return(nil, fmt.Errorf("db down"))
			},

			expectRes:           insightExistingWith(nil),
			expectRefreshResult: "failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			m := &mocks{
				util:    utilhandler.NewMockUtilHandler(mc),
				req:     requesthandler.NewMockRequestHandler(mc),
				notify:  notifyhandler.NewMockNotifyHandler(mc),
				db:      dbhandler.NewMockDBHandler(mc),
				message: messagehandler.NewMockMessageHandler(mc),
				cache:   cachehandler.NewMockCacheHandler(mc),
				ai:      aihandler.NewMockAIHandler(mc),
			}

			h := &aicallHandler{
				utilHandler:    m.util,
				reqHandler:     m.req,
				notifyHandler:  m.notify,
				db:             m.db,
				messageHandler: m.message,
				cache:          m.cache,
				aiHandler:      m.ai,
			}
			ctx := context.Background()

			// VOIP-1484: the Insight session idle window. Rows that do not care
			// run with the shipped 30-minute default and force their outcome
			// with timestamps, never with a zero threshold (zero means
			// DISABLED, which is a different code path).
			insightIdleMinutes := 30
			if tt.insightIdleMinutes != nil {
				insightIdleMinutes = *tt.insightIdleMinutes
			}
			config.SetAIcallInsightSessionIdleMinutesForTest(insightIdleMinutes)

			tt.mockSetup(ctx, m)

			// VOIP-1484: snapshot ALL THREE labels, not just the expected one.
			// Exactly one of them must move, by exactly one: a refresh that
			// reported two outcomes, or that metered a different label than it
			// returned, is a real defect the "expected label went up" shape
			// cannot see.
			refreshLabels := []string{insightSessionRefreshKept, insightSessionRefreshRefreshed, insightSessionRefreshFailed}
			beforeRefresh := map[string]float64{}
			if tt.expectRefreshResult != "" {
				for _, label := range refreshLabels {
					beforeRefresh[label] = testutil.ToFloat64(promAIcallInsightSessionRefreshTotal.WithLabelValues(label))
				}
			}

			var beforeRateLimited float64
			if tt.expectRateLimitedInc {
				beforeRateLimited = testutil.ToFloat64(promAIcallContactCaseRecreateRateLimitedTotal)
			}
			var beforeIdleExpired float64
			if tt.expectIdleExpiredInc {
				beforeIdleExpired = testutil.ToFloat64(promAIcallIdleExpiredTotal)
			}

			res, err := h.startReferenceTypeContactCase(ctx, uuid.Nil, tt.ai, tt.assistanceType, tt.assistanceID, tt.activeflowID, tt.referenceID, nil, uuid.Nil)
			if tt.expectRateLimitedInc {
				afterRateLimited := testutil.ToFloat64(promAIcallContactCaseRecreateRateLimitedTotal)
				if afterRateLimited-beforeRateLimited < 1 {
					t.Errorf("expected rate-limited counter to increment by at least 1, got delta=%f", afterRateLimited-beforeRateLimited)
				}
			}
			if tt.expectIdleExpiredInc {
				afterIdleExpired := testutil.ToFloat64(promAIcallIdleExpiredTotal)
				if afterIdleExpired-beforeIdleExpired < 1 {
					t.Errorf("expected idle-expired counter to increment by at least 1, got delta=%f", afterIdleExpired-beforeIdleExpired)
				}
			}
			if tt.expectRefreshResult != "" {
				for _, label := range refreshLabels {
					delta := testutil.ToFloat64(promAIcallInsightSessionRefreshTotal.WithLabelValues(label)) - beforeRefresh[label]

					expectDelta := float64(0)
					if label == tt.expectRefreshResult {
						expectDelta = 1
					}
					if delta != expectDelta {
						t.Errorf("wrong insight session refresh counter delta on label %q. expect: %v, got: %v", label, expectDelta, delta)
					}
				}
			}
			if tt.expectErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if res != nil {
					t.Errorf("expected nil res on error, got: %v", res)
				}
				if tt.checkErr != nil {
					tt.checkErr(t, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

// Test_getPipecatcallMessages_TwoFetch pins the two properties the restructure
// exists for.
//
// (a) The system prompt survives unbounded conversation volume. It is written
// once at AIcall creation and never again, so under the old single capped fetch
// it was simply row number N-100 eventually, and the AI silently lost its own
// instructions. The system rows now come from their own fetch, independent of
// the capped window, so no amount of subsequent traffic can evict them.
//
// (b) Listen-internal rows are excluded at the SQL layer, not filtered in Go
// after the fact. Filtering in Go would not help: the rows would still have
// consumed the 100-row budget before being discarded, which is the whole
// problem.
//
// Both fetches return newest-first (MessageList orders tm_create DESC) and both
// must be reversed before use -- reversing only one silently emits the system
// prompt in reverse order relative to the conversation.
func Test_getPipecatcallMessages_TwoFetch(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockMessage := messagehandler.NewMockMessageHandler(mc)
	h := &aicallHandler{messageHandler: mockMessage}
	ctx := context.Background()

	c := &aicall.AIcall{
		Identity: commonidentity.Identity{
			ID: uuid.FromStringOrNil("7e2c9a10-4b3d-4f8e-9c1a-2b3c4d5e6f70"),
		},
	}

	// Fetch 1: the system rows, newest-first. There are up to three per session
	// (the type-specific system prompt, the substituted init prompt, and an
	// optional parameter-JSON block), and one such block accumulates per Insight
	// session refresh (VOIP-1484), hence the cap of 20 rather than 5.
	mockMessage.EXPECT().List(ctx, uint64(20), "", map[message.Field]any{
		message.FieldAIcallID: c.ID,
		message.FieldRole:     message.RoleSystem,
	}).Return([]*message.Message{
		{Role: message.RoleSystem, Content: "init prompt"},
		{Role: message.RoleSystem, Content: "system prompt"},
	}, nil)

	// Fetch 2: the newest 100 non-system, non-listen-internal rows.
	mockMessage.EXPECT().List(ctx, uint64(100), "", map[message.Field]any{
		message.FieldAIcallID: c.ID,
		message.FieldRole:     commondatabasehandler.NotEq{Value: message.RoleSystem},
		message.FieldOrigin:   commondatabasehandler.NotEq{Value: message.OriginListenInternal},
		message.FieldDeleted:  false,
	}).Return([]*message.Message{
		{Role: message.RoleAssistant, Content: "answer"},
		{Role: message.RoleUser, Content: "question"},
	}, nil)

	res, err := h.getPipecatcallMessages(ctx, c)
	if err != nil {
		t.Fatalf("getPipecatcallMessages returned an unexpected error. err: %v", err)
	}

	expect := []map[string]any{
		{"role": "system", "content": "system prompt"},
		{"role": "system", "content": "init prompt"},
		{"role": "user", "content": "question"},
		{"role": "assistant", "content": "answer"},
	}

	if !reflect.DeepEqual(res, expect) {
		t.Errorf("message assembly mismatch.\nexpected: %v\ngot:      %v", expect, res)
	}
}

// pipecatSystemMessageFilters and pipecatRestMessageFilters mirror
// getPipecatcallMessages' two fetch filter maps exactly.
//
// Every mock expectation for that function's List calls pins its filters
// through these helpers rather than waving them through with gomock.Any(): the
// listen_internal / system-role exclusions ARE the thing the two-fetch
// restructure introduced, so a silent regression there is exactly what these
// expectations exist to catch.
func pipecatSystemMessageFilters(aicallID uuid.UUID) map[message.Field]any {
	return map[message.Field]any{
		message.FieldAIcallID: aicallID,
		message.FieldRole:     message.RoleSystem,
	}
}

// activeAIIDOptionMatcher matches messagehandler.Create's VARIADIC option
// argument and asserts the row is stamped with the expected active AI id.
//
// gomock.Any() in that position waves away a real contract: every system row a
// session writes must name the AI whose prompt it carries, and that is what the
// panel and the audit path read back. The matcher applies the option to a probe
// (messagehandler.ApplyCreateOptions) rather than comparing function values,
// which are not comparable in Go.
//
// gomock offers the trailing matcher the single option first and, failing that,
// the remaining args as a slice, so both shapes are handled.
type activeAIIDOptionMatcher struct {
	expect uuid.UUID
}

func withActiveAIID(id uuid.UUID) gomock.Matcher {
	return activeAIIDOptionMatcher{expect: id}
}

func (m activeAIIDOptionMatcher) Matches(x any) bool {
	switch v := x.(type) {
	case messagehandler.CreateOption:
		return messagehandler.ApplyCreateOptions(v).ActiveAIID == m.expect

	case []messagehandler.CreateOption:
		return messagehandler.ApplyCreateOptions(v...).ActiveAIID == m.expect

	case []any:
		opts := make([]messagehandler.CreateOption, 0, len(v))
		for _, item := range v {
			opt, ok := item.(messagehandler.CreateOption)
			if !ok {
				return false
			}
			opts = append(opts, opt)
		}
		return messagehandler.ApplyCreateOptions(opts...).ActiveAIID == m.expect

	default:
		return false
	}
}

func (m activeAIIDOptionMatcher) String() string {
	return fmt.Sprintf("is a create option stamping active_ai_id %s", m.expect)
}

// insightSessionUserRowFilters mirrors insightSessionLastActivity's
// newest-agent-question fetch exactly (VOIP-1484).
//
// Pinned through a helper rather than gomock.Any() because the filter map IS
// the idle rule: dropping FieldRole would age the thread off ANY row (including
// the assistant's own proactive notes), and filtering on FieldDeleted would age
// a live thread because one question was deleted.
func insightSessionUserRowFilters(aicallID uuid.UUID) map[message.Field]any {
	return map[message.Field]any{
		message.FieldAIcallID: aicallID,
		message.FieldRole:     message.RoleUser,
	}
}

func pipecatRestMessageFilters(aicallID uuid.UUID) map[message.Field]any {
	return map[message.Field]any{
		message.FieldAIcallID: aicallID,
		message.FieldRole:     commondatabasehandler.NotEq{Value: message.RoleSystem},
		message.FieldOrigin:   commondatabasehandler.NotEq{Value: message.OriginListenInternal},
		message.FieldDeleted:  false,
	}
}
