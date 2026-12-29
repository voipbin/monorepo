package aicallhandler

import (
	"context"
	"fmt"
	"monorepo/bin-ai-manager/internal/config"
	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/pkg/aihandler"
	"monorepo/bin-ai-manager/pkg/cachehandler"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	"monorepo/bin-ai-manager/pkg/mcpserverhandler"
	"monorepo/bin-ai-manager/pkg/mcptoolhandler"
	"monorepo/bin-ai-manager/pkg/messagehandler"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	ememail "monorepo/bin-email-manager/models/email"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmvariable "monorepo/bin-flow-manager/models/variable"
	mmmessage "monorepo/bin-message-manager/models/message"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"
	reflect "reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

func Test_toolHandleConnect(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		mockSetup func(mockReq *requesthandler.MockRequestHandler, a *aicall.AIcall)

		expectRes *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("092306ea-bba3-11f0-838f-3713971974df"),
					CustomerID: uuid.FromStringOrNil("09678068-bba3-11f0-9e0d-87fbfeb3be46"),
				},
				ReferenceType: aicall.ReferenceTypeCall,
				ActiveflowID:  uuid.FromStringOrNil("0990a6f0-bba3-11f0-9abf-a3303095e6e6"),
			},
			tool: &message.ToolCall{
				ID:   "1a6f5f40-f06f-11ef-8f5e-3f3b1d2e8e2f",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name: message.FunctionCallNameConnectCall,
					Arguments: `{
						"source": {
							"type":   "tel",
							"target": "+123456789"
						},
						"destinations": [
							{
								"type":   "tel",
								"target": "+11111111"
							},
							{
								"type":   "tel",
								"target": "+22222222"
							}
						],
						"early_media":  true,
						"relay_reason": true
					}`,
				},
			},

			mockSetup: func(mockReq *requesthandler.MockRequestHandler, a *aicall.AIcall) {
				expectActions := []fmaction.Action{
					{
						Type: fmaction.TypeConnect,
						Option: map[string]any{
							"source": map[string]any{
								"type":   "tel",
								"target": "+123456789",
							},
							"destinations": []any{
								map[string]any{
									"type":   "tel",
									"target": "+11111111",
								},
								map[string]any{
									"type":   "tel",
									"target": "+22222222",
								},
							},
							"early_media":  true,
							"relay_reason": true,
						},
					},
				}
				responseActiveflow := &fmactiveflow.Activeflow{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("0990a6f0-bba3-11f0-9abf-a3303095e6e6"),
					},
				}
				mockReq.EXPECT().FlowV1ActiveflowAddActions(gomock.Any(), a.ActiveflowID, expectActions).Return(responseActiveflow, nil)
				mockReq.EXPECT().AIV1AIcallTerminate(gomock.Any(), a.ID).Return(&aicall.AIcall{}, nil)
			},

			expectRes: &messageContent{
				Result:       "success",
				Message:      "Added connect action successfully.",
				ToolCallID:   "1a6f5f40-f06f-11ef-8f5e-3f3b1d2e8e2f",
				ResourceType: "activeflow",
				ResourceID:   "0990a6f0-bba3-11f0-9abf-a3303095e6e6",
			},
		},
		{
			name: "rejects non-call reference type (conversation)",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1b2c3d4-1111-4222-8333-444444444444"),
					CustomerID: uuid.FromStringOrNil("a1b2c3d4-5555-4666-8777-888888888888"),
				},
				ReferenceType: aicall.ReferenceTypeConversation,
				ActiveflowID:  uuid.FromStringOrNil("a1b2c3d4-9999-4aaa-8bbb-cccccccccccc"),
			},
			tool: &message.ToolCall{
				ID:   "a1b2c3d4-dddd-4eee-8fff-000000000000",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name:      message.FunctionCallNameConnectCall,
					Arguments: `{}`,
				},
			},

			mockSetup: func(mockReq *requesthandler.MockRequestHandler, a *aicall.AIcall) {
				// no mock calls expected; guard short-circuits before any RPC
			},

			expectRes: &messageContent{
				Result:     "failed",
				Message:    "connect_call is only supported for call reference type",
				ToolCallID: "a1b2c3d4-dddd-4eee-8fff-000000000000",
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

			if tt.mockSetup != nil {
				tt.mockSetup(mockReq, tt.aicall)
			}

			res := h.toolHandleConnect(ctx, tt.aicall, tt.tool)

			time.Sleep(100 * time.Millisecond)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleMessageSend(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		responseUUIDMessageID uuid.UUID
		responseMMMessage     *mmmessage.Message

		expectSource       *commonaddress.Address
		expectDestinations []commonaddress.Address
		expectText         string
		expectRes          *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("4bc61c34-bbb3-11f0-9fe7-73c103bcd202"),
					CustomerID: uuid.FromStringOrNil("4c0ab9fc-bbb3-11f0-99a8-8f2a21cdfa73"),
				},
				ActiveflowID: uuid.FromStringOrNil("4c38c02c-bbb3-11f0-a8fb-337d7e8e91f6"),
			},
			tool: &message.ToolCall{
				ID:   "4c620144-bbb3-11f0-823e-77b11be82ade",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name: message.FunctionCallNameSendMessage,
					Arguments: `{
						"source": {
							"type":   "tel",
							"target": "+123456789"
						},
						"destinations": [
							{
								"type":   "tel",
								"target": "+11111111"
							},
							{
								"type":   "tel",
								"target": "+22222222"
							}
						],
						"text": "test message"
					}`,
				},
			},

			responseUUIDMessageID: uuid.FromStringOrNil("4c8ad7cc-bbb3-11f0-a7ed-4f8dd1e691ca"),
			responseMMMessage: &mmmessage.Message{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("4c8ad7cc-bbb3-11f0-a7ed-4f8dd1e691ca"),
				},
			},

			expectSource: &commonaddress.Address{
				Type:   "tel",
				Target: "+123456789",
			},
			expectDestinations: []commonaddress.Address{
				{
					Type:   "tel",
					Target: "+11111111",
				},
				{
					Type:   "tel",
					Target: "+22222222",
				},
			},
			expectText: "test message",
			expectRes: &messageContent{
				ToolCallID:   "4c620144-bbb3-11f0-823e-77b11be82ade",
				Result:       "success",
				Message:      "Message sent successfully.",
				ResourceType: "message",
				ResourceID:   "4c8ad7cc-bbb3-11f0-a7ed-4f8dd1e691ca",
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

			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUIDMessageID)
			mockReq.EXPECT().MessageV1MessageSend(ctx, tt.responseUUIDMessageID, tt.aicall.CustomerID, tt.expectSource, tt.expectDestinations, tt.expectText).Return(tt.responseMMMessage, nil)

			res := h.toolHandleMessageSend(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleEmailSend(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		responseEmail   *ememail.Email
		responseMessage *message.Message

		expectDestinations []commonaddress.Address
		expectSubject      string
		expectContent      string
		expectAttachments  []ememail.Attachment
		expectRes          *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("6e42f08c-c23b-11f0-9a55-6bf59ab4c73a"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.FromStringOrNil("6ea2a126-c23b-11f0-9c83-af0130ca8099"),
			},
			tool: &message.ToolCall{
				ID:   "6ed073c6-c23b-11f0-9ada-035c2e737106",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name: message.FunctionCallNameSendEmail,
					Arguments: `{
						"destinations": [
							{
								"type":   "email",
								"target": "test1@voipbin.net"
							},
							{
								"type":   "email",
								"target": "test2@voipbin.net"
							}
						],
						"subject": "test subject",
						"content":  "test content",
						"attachments": []
					}`,
				},
			},

			responseEmail: &ememail.Email{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("45e4d190-c23c-11f0-b814-43aec86b987f"),
				},
			},

			expectDestinations: []commonaddress.Address{
				{
					Type:   "email",
					Target: "test1@voipbin.net",
				},
				{
					Type:   "email",
					Target: "test2@voipbin.net",
				},
			},
			expectSubject:     "test subject",
			expectContent:     `test content`,
			expectAttachments: []ememail.Attachment{},
			expectRes: &messageContent{
				ToolCallID:   "6ed073c6-c23b-11f0-9ada-035c2e737106",
				Result:       "success",
				Message:      "Email sent successfully.",
				ResourceType: "email",
				ResourceID:   "45e4d190-c23c-11f0-b814-43aec86b987f",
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

			mockReq.EXPECT().EmailV1EmailSend(
				ctx,
				tt.aicall.CustomerID,
				tt.aicall.ActiveflowID,
				tt.expectDestinations,
				tt.expectSubject,
				tt.expectContent,
				tt.expectAttachments,
			).Return(tt.responseEmail, nil)

			res := h.toolHandleEmailSend(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleServiceStop(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		responsePipecatcall *pmpipecatcall.Pipecatcall

		expectRes *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("9e110dbc-d07d-11f0-9496-ab3dacff7ae1"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.FromStringOrNil("9e4caf8e-d07d-11f0-ba2d-5799bd8fb0b5"),
				ConfbridgeID: uuid.FromStringOrNil("eaf9f682-d0bb-11f0-adb3-33c1048e74d8"),
				ReferenceID:  uuid.FromStringOrNil("eb270d66-d0bb-11f0-87e0-279f3253f2c7"),
			},
			tool: &message.ToolCall{
				ID:   "9e70cf90-d07d-11f0-83f0-fb4840f79cfa",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name:      message.FunctionCallNameStopService,
					Arguments: `{}`,
				},
			},

			responsePipecatcall: &pmpipecatcall.Pipecatcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("afccf4a0-d706-11f0-80c0-13fda659f870"),
				},
				HostID: "1.2.3.4",
			},

			expectRes: &messageContent{
				ToolCallID:   "9e70cf90-d07d-11f0-83f0-fb4840f79cfa",
				Result:       "success",
				Message:      "Service stopped successfully.",
				ResourceType: "service",
				ResourceID:   "9e110dbc-d07d-11f0-9496-ab3dacff7ae1",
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

			mockDB.EXPECT().AIcallGet(ctx, tt.aicall.ID).Return(tt.aicall, nil)
			mockReq.EXPECT().FlowV1ActiveflowGet(ctx, tt.aicall.ActiveflowID).Return(callFlowAF, nil)
			mockReq.EXPECT().FlowV1ActiveflowServiceStop(ctx, tt.aicall.ActiveflowID, tt.aicall.ID, 0).Return(nil)
			if tt.aicall.ReferenceType != aicall.ReferenceTypeCall {
				mockReq.EXPECT().FlowV1ActiveflowContinue(ctx, tt.aicall.ActiveflowID, tt.aicall.ID).Return(nil)
			}

			if tt.aicall.PipecatcallID != uuid.Nil {
				mockReq.EXPECT().PipecatV1PipecatcallGet(ctx, tt.aicall.PipecatcallID).Return(tt.responsePipecatcall, nil)
				mockReq.EXPECT().PipecatV1PipecatcallTerminate(ctx, tt.responsePipecatcall.HostID, tt.responsePipecatcall.ID).Return(tt.responsePipecatcall, nil)
			}

			if tt.aicall.ConfbridgeID != uuid.Nil {
				mockReq.EXPECT().CallV1ConfbridgeTerminate(ctx, tt.aicall.ConfbridgeID).Return(&cmconfbridge.Confbridge{}, nil)
			}

			mockUtil.EXPECT().TimeNow().DoAndReturn(func() *time.Time { now := time.Now(); return &now })
			mockDB.EXPECT().AIcallUpdate(ctx, tt.aicall.ID, gomock.Any()).Return(nil)
			mockDB.EXPECT().AIcallGet(ctx, tt.aicall.ID).Return(tt.aicall, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.aicall.CustomerID, aicall.EventTypeStatusTerminated, tt.aicall)

			res := h.toolHandleServiceStop(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleStop(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		responseActiveflow *fmactiveflow.Activeflow

		expectRes *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("c41debb8-d07f-11f0-b990-7b50d26bd157"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.FromStringOrNil("c454ff5e-d07f-11f0-91a8-1350b22b1220"),
			},
			tool: &message.ToolCall{
				ID:   "c482d2c6-d07f-11f0-9feb-c38f67824563",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name:      message.FunctionCallNameStopFlow,
					Arguments: `{}`,
				},
			},

			responseActiveflow: &fmactiveflow.Activeflow{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("c454ff5e-d07f-11f0-91a8-1350b22b1220"),
				},
			},

			expectRes: &messageContent{
				Result:       "success",
				Message:      "Activeflow stopped successfully.",
				ToolCallID:   "c482d2c6-d07f-11f0-9feb-c38f67824563",
				ResourceType: "activeflow",
				ResourceID:   "c454ff5e-d07f-11f0-91a8-1350b22b1220",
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

			mockReq.EXPECT().FlowV1ActiveflowStop(ctx, tt.aicall.ActiveflowID).Return(tt.responseActiveflow, nil)

			res := h.toolHandleStop(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleMediaStop(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		expectRes *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("6d3c498c-d1f3-11f0-bf4d-17a05c30f202"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ReferenceType: aicall.ReferenceTypeCall,
				ReferenceID:   uuid.FromStringOrNil("6d9b17fa-d1f3-11f0-bfb9-db362a8ff4da"),
			},
			tool: &message.ToolCall{
				ID:   "6dc4c2f8-d1f3-11f0-8aed-5b0028fe1d06",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name:      message.FunctionCallNameStopMedia,
					Arguments: `{}`,
				},
			},

			expectRes: &messageContent{
				Result:       "success",
				Message:      "Call media stopped successfully.",
				ToolCallID:   "6dc4c2f8-d1f3-11f0-8aed-5b0028fe1d06",
				ResourceType: "call",
				ResourceID:   "6d9b17fa-d1f3-11f0-bfb9-db362a8ff4da",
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

			mockReq.EXPECT().CallV1CallMediaStop(ctx, tt.aicall.ReferenceID).Return(nil)

			res := h.toolHandleMediaStop(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleSetVariables(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		expectedVariables map[string]string
		expectRes         *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("df982c0a-d2b9-11f0-ae66-3b3a174682e4"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.FromStringOrNil("dfd7b384-d2b9-11f0-a6cf-576bb7892c7c"),
			},
			tool: &message.ToolCall{
				ID:   "e005d49e-d2b9-11f0-bb53-2f0f52e36b88",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name: message.FunctionCallNameSetVariables,
					Arguments: `{
						"variables": {
							"key1": "value1",
							"key2": "value2"
						}
					}`,
				},
			},

			expectedVariables: map[string]string{
				"key1": "value1",
				"key2": "value2",
			},
			expectRes: &messageContent{
				Result:       "success",
				Message:      "Variables set successfully.",
				ToolCallID:   "e005d49e-d2b9-11f0-bb53-2f0f52e36b88",
				ResourceType: "activeflow",
				ResourceID:   "dfd7b384-d2b9-11f0-a6cf-576bb7892c7c",
			},
		},
		{
			name: "nil activeflow id",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("df982c0a-d2b9-11f0-ae66-3b3a174682e4"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.Nil,
			},
			tool: &message.ToolCall{
				ID:   "e005d49e-d2b9-11f0-bb53-2f0f52e36b88",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name: message.FunctionCallNameSetVariables,
					Arguments: `{
						"variables": {
							"key1": "value1"
						}
					}`,
				},
			},

			expectRes: &messageContent{
				Result:     "failed",
				Message:    "no activeflow associated with this aicall",
				ToolCallID: "e005d49e-d2b9-11f0-bb53-2f0f52e36b88",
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

			if tt.aicall.ActiveflowID != uuid.Nil {
				mockReq.EXPECT().FlowV1VariableSetVariable(ctx, tt.aicall.ActiveflowID, tt.expectedVariables).Return(nil)
			}

			res := h.toolHandleSetVariables(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleGetVariables(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		responseVariable *fmvariable.Variable

		expectRes *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d21ceb22-d2c0-11f0-a553-8f1245a47cf1"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.FromStringOrNil("d281281c-d2c0-11f0-b5b7-6744b7d2eeac"),
			},
			tool: &message.ToolCall{
				ID:   "d2581cba-d2c0-11f0-97f8-efbee72f536d",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name:      message.FunctionCallNameGetVariables,
					Arguments: `{}`,
				},
			},

			responseVariable: &fmvariable.Variable{
				Variables: map[string]string{
					"key1": "value1",
					"key2": "value2",
				},
			},

			expectRes: &messageContent{
				Result:       "success",
				Message:      `{"key1":"value1","key2":"value2"}`,
				ToolCallID:   "d2581cba-d2c0-11f0-97f8-efbee72f536d",
				ResourceType: "activeflow",
				ResourceID:   "d281281c-d2c0-11f0-b5b7-6744b7d2eeac",
			},
		},
		{
			name: "nil activeflow id",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d21ceb22-d2c0-11f0-a553-8f1245a47cf1"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
				ActiveflowID: uuid.Nil,
			},
			tool: &message.ToolCall{
				ID:   "d2581cba-d2c0-11f0-97f8-efbee72f536d",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name:      message.FunctionCallNameGetVariables,
					Arguments: `{}`,
				},
			},

			expectRes: &messageContent{
				Result:     "failed",
				Message:    "no activeflow associated with this aicall",
				ToolCallID: "d2581cba-d2c0-11f0-97f8-efbee72f536d",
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

			if tt.aicall.ActiveflowID != uuid.Nil {
				mockReq.EXPECT().FlowV1VariableGet(ctx, tt.aicall.ActiveflowID).Return(tt.responseVariable, nil)
			}

			res := h.toolHandleGetVariables(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_toolHandleGetAIcallMessages(t *testing.T) {
	tests := []struct {
		name string

		aicall *aicall.AIcall
		tool   *message.ToolCall

		responseAIcall   *aicall.AIcall
		responseMessages []*message.Message

		expectAIcallID uuid.UUID
		expectRes      *messageContent
	}{
		{
			name: "normal",

			aicall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("cf5c98b2-d3ea-11f0-9500-f3a3c5333dd6"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
			},
			tool: &message.ToolCall{
				ID:   "cfb2f874-d3ea-11f0-957d-939b29f6bdf8",
				Type: message.ToolTypeFunction,
				Function: message.FunctionCall{
					Name: message.FunctionCallNameGetAIcallMessages,
					Arguments: `{
					"aicall_id": "cfe9753e-d3ea-11f0-a686-3b5c56d58abf"
					}`,
				},
			},

			responseAIcall: &aicall.AIcall{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("cfe9753e-d3ea-11f0-a686-3b5c56d58abf"),
					CustomerID: uuid.FromStringOrNil("6e74dfac-c23b-11f0-965a-53b4e7e7c614"),
				},
			},
			responseMessages: []*message.Message{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("05a8c208-d46b-11f0-b4ce-3f2afb9cba1b"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("05e43a7c-d46b-11f0-ad07-e7fb818d821b"),
					},
				},
			},

			expectAIcallID: uuid.FromStringOrNil("cfe9753e-d3ea-11f0-a686-3b5c56d58abf"),
			expectRes: &messageContent{
				Result:       "success",
				Message:      `[{"id":"05a8c208-d46b-11f0-b4ce-3f2afb9cba1b","customer_id":"00000000-0000-0000-0000-000000000000","aicall_id":"00000000-0000-0000-0000-000000000000","activeflow_id":"00000000-0000-0000-0000-000000000000","active_ai_id":"00000000-0000-0000-0000-000000000000","in_reply_to_message_id":"00000000-0000-0000-0000-000000000000","tm_create":null,"tm_delete":null},{"id":"05e43a7c-d46b-11f0-ad07-e7fb818d821b","customer_id":"00000000-0000-0000-0000-000000000000","aicall_id":"00000000-0000-0000-0000-000000000000","activeflow_id":"00000000-0000-0000-0000-000000000000","active_ai_id":"00000000-0000-0000-0000-000000000000","in_reply_to_message_id":"00000000-0000-0000-0000-000000000000","tm_create":null,"tm_delete":null}]`,
				ToolCallID:   "cfb2f874-d3ea-11f0-957d-939b29f6bdf8",
				ResourceType: "messages",
				ResourceID:   "cfe9753e-d3ea-11f0-a686-3b5c56d58abf",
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

			mockDB.EXPECT().AIcallGet(ctx, tt.expectAIcallID).Return(tt.responseAIcall, nil)
			mockMessage.EXPECT().List(ctx, uint64(1000), gomock.Any(), gomock.Any()).Return(tt.responseMessages, nil)

			res := h.toolHandleGetAIcallMessages(ctx, tt.aicall, tt.tool)

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("expected: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

// Test_ToolHandle_listenTurnResolution pins every branch of the listen-turn
// decision. It is worth this much coverage because a wrong answer here is
// permanent: a mistagged row is excluded from LLM replay forever, silently.
func Test_ToolHandle_listenTurnResolution(t *testing.T) {
	aicallID := uuid.FromStringOrNil("0a1b2c3d-4e5f-4a6b-8c9d-0e1f2a3b4c5d")
	turnPCID := uuid.FromStringOrNil("1b2c3d4e-5f6a-4b7c-8d9e-1f2a3b4c5d6e")
	boundPCID := uuid.FromStringOrNil("2c3d4e5f-6a7b-4c8d-9e0f-2a3b4c5d6e7f")

	tests := []struct {
		name string

		referenceType aicall.ReferenceType
		pipecatcallID uuid.UUID

		expectRedisCall  bool
		responseIsMember bool
		responseErr      error

		expectOrigin message.Origin
	}{
		{
			name: "non contact_case never touches redis",
			// Pins the cost gate: without it, every tool call on every AIcall
			// type pays a Redis round trip for a decision that only ever
			// matters for contact_case.
			referenceType:   aicall.ReferenceTypeCall,
			pipecatcallID:   turnPCID,
			expectRedisCall: false,
			expectOrigin:    message.OriginNone,
		},
		{
			name:             "registered turn id is a listen turn",
			referenceType:    aicall.ReferenceTypeContactCase,
			pipecatcallID:    turnPCID,
			expectRedisCall:  true,
			responseIsMember: true,
			expectOrigin:     message.OriginListenInternal,
		},
		{
			name: "unregistered id is a real Q&A turn even when it is not the bound one",
			// The race this design exists to close: a Q&A tool call delayed
			// behind a best-effort pipecatcall rotation arrives with an id that
			// is no longer bound, but was never registered as a listen turn.
			referenceType:    aicall.ReferenceTypeContactCase,
			pipecatcallID:    boundPCID,
			expectRedisCall:  true,
			responseIsMember: false,
			expectOrigin:     message.OriginNone,
		},
		{
			name: "uuid.Nil is treated as a real Q&A turn",
			// Rolling-deploy window: an old pipecat-manager sends no
			// pipecatcall_id. Fail toward doing nothing new, never toward
			// mistagging real content.
			referenceType:    aicall.ReferenceTypeContactCase,
			pipecatcallID:    uuid.Nil,
			expectRedisCall:  true,
			responseIsMember: false,
			expectOrigin:     message.OriginNone,
		},
		{
			name: "a redis error degrades to a real Q&A turn, it does not fail the tool call",
			// During a Redis outage the listen-turn registration and the
			// debounce lock are failing too, so no genuine listen turn can
			// exist -- listenTurn=false is not a guess, it is provably correct.
			// Failing closed here would take ordinary Insight Q&A tool use down
			// with Redis.
			referenceType:   aicall.ReferenceTypeContactCase,
			pipecatcallID:   turnPCID,
			expectRedisCall: true,
			responseErr:     fmt.Errorf("redis unavailable"),
			expectOrigin:    message.OriginNone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)

			h := &aicallHandler{db: mockDB, cache: mockCache, messageHandler: mockMessage, reqHandler: mockReq}
			ctx := context.Background()

			// get_case_notes is only the vehicle here; this test is about the
			// listen-turn decision, not about the tool's own result. Letting the
			// lookup fail keeps the tool handler on its short path while still
			// producing both message rows, which are what the assertions read.
			mockReq.EXPECT().ContactV1CaseGet(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil, fmt.Errorf("not needed for this test")).AnyTimes()

			c := &aicall.AIcall{
				Identity:       commonidentity.Identity{ID: aicallID},
				AssistanceType: aicall.AssistanceTypeAI,
				ReferenceType:  tt.referenceType,
				PipecatcallID:  boundPCID,
			}
			mockDB.EXPECT().AIcallGet(ctx, aicallID).Return(c, nil)

			if tt.expectRedisCall {
				mockCache.EXPECT().
					ListenTurnPipecatcallIDIsMember(ctx, aicallID, tt.pipecatcallID).
					Return(tt.responseIsMember, tt.responseErr)
			}

			// Both the tool-call row and the tool-result row carry the tag.
			mockMessage.EXPECT().
				Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
					message.DirectionIncoming, message.RoleAssistant, "", gomock.Any(), "",
					gomock.Any(), gomock.Any()).
				DoAndReturn(assertOriginOption(t, tt.expectOrigin))
			mockMessage.EXPECT().
				Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
					message.DirectionOutgoing, message.RoleTool, gomock.Any(), nil, gomock.Any(),
					gomock.Any(), gomock.Any()).
				DoAndReturn(assertOriginOption(t, tt.expectOrigin))

			_, _ = h.ToolHandle(ctx, aicallID, "tool-1", message.ToolTypeFunction,
				message.FunctionCall{Name: message.FunctionCallNameGetCaseNotes, Arguments: "{}"},
				tt.pipecatcallID)
		})
	}
}

// assertOriginOption returns a MessageHandler.Create stub that applies the
// supplied CreateOptions to a fresh createParams and asserts the resulting
// Origin. Asserting on the applied result rather than on the opaque option
// closure is the only way to see what WithOrigin actually set.
func assertOriginOption(t *testing.T, expect message.Origin) func(
	ctx context.Context, id, customerID, aicallID, activeflowID uuid.UUID,
	direction message.Direction, role message.Role, content string,
	toolCalls []message.ToolCall, toolCallID string, opts ...messagehandler.CreateOption,
) (*message.Message, error) {
	t.Helper()

	return func(_ context.Context, _, _, _, _ uuid.UUID,
		_ message.Direction, _ message.Role, _ string,
		_ []message.ToolCall, _ string, opts ...messagehandler.CreateOption,
	) (*message.Message, error) {
		got := messagehandler.ResolveOriginForTest(opts...)
		if got != expect {
			t.Errorf("Origin mismatch. expected: %q, got: %q", expect, got)
		}
		return &message.Message{Content: "{}"}, nil
	}
}

// Test_ToolHandle_mcpToolOnListenTurn pins that an mcp_ tool call made by an
// Insight AI on a listen turn is dispatched to the MCP server, like on any
// other turn: the listen-turn decision only tags the stored rows.
func Test_ToolHandle_mcpToolOnListenTurn(t *testing.T) {
	prevTimeout := config.Get().McpToolCallTimeoutSeconds
	config.Get().McpToolCallTimeoutSeconds = 10
	defer func() { config.Get().McpToolCallTimeoutSeconds = prevTimeout }()

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockMessage := messagehandler.NewMockMessageHandler(mc)
	mockAI := aihandler.NewMockAIHandler(mc)
	mockSrv := mcpserverhandler.NewMockMcpServerHandler(mc)
	mockTool := mcptoolhandler.NewMockMcpToolHandler(mc)

	aicallID := uuid.FromStringOrNil("0a1b2c3d-4e5f-4a6b-8c9d-0e1f2a3b4c5d")
	turnPCID := uuid.FromStringOrNil("1b2c3d4e-5f6a-4b7c-8d9e-1f2a3b4c5d6e")
	aiID := uuid.FromStringOrNil("3d4e5f6a-7b8c-4d9e-8f0a-3b4c5d6e7f80")
	serverID := uuid.FromStringOrNil("aaaaaaaa-1111-4000-8000-000000000001")
	toolName := message.FunctionCallName("mcp_" + mcpServerIDShort(serverID) + "_search_tickets")

	c := &aicall.AIcall{
		Identity:       commonidentity.Identity{ID: aicallID, CustomerID: testCustomerID},
		AssistanceType: aicall.AssistanceTypeAI,
		AssistanceID:   aiID,
		ReferenceType:  aicall.ReferenceTypeContactCase,
		Metadata: map[string]any{
			aicall.MetaKeyMcpToolMap: map[string]aicall.McpToolRef{
				string(toolName): {ServerID: serverID, ToolName: "search_tickets"},
			},
		},
	}
	ctx := context.Background()
	mockDB.EXPECT().AIcallGet(ctx, aicallID).Return(c, nil)
	mockCache.EXPECT().ListenTurnPipecatcallIDIsMember(ctx, aicallID, turnPCID).Return(true, nil)
	mockAI.EXPECT().Get(gomock.Any(), aiID).Return(&ai.AI{
		Identity:     commonidentity.Identity{ID: aiID, CustomerID: testCustomerID},
		Type:         ai.TypeInsight,
		McpServerIDs: []uuid.UUID{serverID},
	}, nil)
	mockSrv.EXPECT().Get(gomock.Any(), serverID).Return(&mcpserver.McpServer{
		Identity: commonidentityFor(serverID),
		Status:   mcpserver.StatusActive,
	}, nil)
	mockTool.EXPECT().CallTool(gomock.Any(), serverID, "search_tickets", gomock.Any(), gomock.Any()).Return("3 tickets found", false, nil)

	mockMessage.EXPECT().
		Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
			message.DirectionIncoming, message.RoleAssistant, "", gomock.Any(), "",
			gomock.Any(), gomock.Any()).
		DoAndReturn(assertOriginOption(t, message.OriginListenInternal))
	mockMessage.EXPECT().
		Create(ctx, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
			message.DirectionOutgoing, message.RoleTool, gomock.Any(), nil, gomock.Any(),
			gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _, _, _ uuid.UUID,
			_ message.Direction, _ message.Role, content string,
			_ []message.ToolCall, _ string, _ ...messagehandler.CreateOption,
		) (*message.Message, error) {
			return &message.Message{Content: content}, nil
		})

	h := &aicallHandler{
		db: mockDB, cache: mockCache, messageHandler: mockMessage,
		aiHandler: mockAI, mcpServerHandler: mockSrv, mcptoolHandler: mockTool,
	}

	res, err := h.ToolHandle(ctx, aicallID, "tool-1", message.ToolTypeFunction,
		message.FunctionCall{Name: toolName, Arguments: "{}"}, turnPCID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res["result"] != "success" {
		t.Errorf("expected a successful mcp tool result, got: %v", res)
	}
}
