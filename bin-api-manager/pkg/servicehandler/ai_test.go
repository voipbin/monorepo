package servicehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	amai "monorepo/bin-ai-manager/models/ai"

	amagent "monorepo/bin-agent-manager/models/agent"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/dbhandler"
	"monorepo/bin-api-manager/pkg/serviceerrors"
)

func Test_AICreate(t *testing.T) {

	tests := []struct {
		name string

		agent       *auth.AuthIdentity
		aiName      string
		detail      string
		aiType      amai.Type
		engineModel amai.EngineModel
		engineData  map[string]any
		engineKey   string
		initPrompt  string
		ttsType     amai.TTSType
		ttsVoiceID  string
		sttType     amai.STTType
		sttLanguage string

		response  *amai.AI
		expectRes *amai.WebhookMessage
	}{
		{
			name: "normal",

			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			aiName:      "test name",
			detail:      "test detail",
			aiType:      amai.TypeNormal,
			engineModel: amai.EngineModelOpenaiGPT5,
			engineData: map[string]any{
				"key1": "val1",
			},
			engineKey:   "test-engine-key",
			initPrompt:  "test init prompt",
			ttsType:     amai.TTSTypeElevenLabs,
			ttsVoiceID:  "test-voice-id",
			sttType:     amai.STTTypeDeepgram,
			sttLanguage: "en-US",

			response: &amai.AI{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("ea4b81a9-ffab-4c20-8a77-c9e4d80df548"),
				},
			},
			expectRes: &amai.WebhookMessage{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("ea4b81a9-ffab-4c20-8a77-c9e4d80df548"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AIV1AICreate(
				ctx,
				tt.agent.CustomerID,
				tt.aiName,
				tt.detail,
				tt.aiType,
				tt.engineModel,
				tt.engineData,
				tt.engineKey,
				"",       // engineBaseURL
				nil,      // engineBaseKey
				uuid.Nil, // ragID
				tt.initPrompt,
				tt.ttsType,
				tt.ttsVoiceID,
				tt.sttType,
				tt.sttLanguage,
				nil,   // toolNames
				nil,   // mcpServerIDs
				false, // autoAICallAuditEnabled
				nil,   // vadConfig
				false, // smartTurnEnabled
			).Return(tt.response, nil)

			res, err := h.AICreate(
				ctx,
				tt.agent,
				tt.aiName,
				tt.detail,
				tt.aiType,
				tt.engineModel,
				tt.engineData,
				tt.engineKey,
				"",       // engineBaseURL
				nil,      // engineBaseKey
				uuid.Nil, // ragID
				tt.initPrompt,
				tt.ttsType,
				tt.ttsVoiceID,
				tt.sttType,
				tt.sttLanguage,
				nil,   // toolNames
				nil,   // mcpServerIDs
				false, // autoAICallAuditEnabled
				nil,   // vadConfig
				false, // smartTurnEnabled
			)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(*res, *tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", *tt.expectRes, *res)
			}
		})
	}
}

func Test_AIListByCustomerID(t *testing.T) {

	tests := []struct {
		name string

		agent   *auth.AuthIdentity
		size    uint64
		token   string
		filters map[amai.Field]any

		response  []amai.AI
		expectRes []*amai.WebhookMessage
	}{
		{
			name: "normal",
			agent: auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			size:  10,
			token: "2020-09-20T03:23:20.995000Z",
			filters: map[amai.Field]any{
				amai.FieldDeleted:    false,
				amai.FieldCustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
			},

			response: []amai.AI{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("1dacd73f-5dca-46bd-b408-d703409ec557"),
					},
				},
			},
			expectRes: []*amai.WebhookMessage{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("1dacd73f-5dca-46bd-b408-d703409ec557"),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AIV1AIList(ctx, tt.token, tt.size, tt.filters).Return(tt.response, nil)

			res, err := h.AIGetsByCustomerID(ctx, tt.agent, tt.size, tt.token)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_AIModelList(t *testing.T) {

	agent := auth.NewAgentIdentity(&amagent.Agent{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
			CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
		},
		Permission: amagent.PermissionNone,
	})

	tests := []struct {
		name string

		agent    *auth.AuthIdentity
		response []amai.ModelInfo

		expectRes []*amai.ModelInfo
	}{
		{
			name:  "agent without any permission can read the catalog",
			agent: agent,
			response: []amai.ModelInfo{
				{ID: "openai.gpt-5", Label: "GPT-5", Vendor: "OpenAI", Tags: []string{}},
				{ID: "gemini.gemini-2.5-flash", Label: "Gemini 2.5 Flash", Vendor: "Google", Recommended: true, Tags: []string{"low-cost"}},
				{ID: "custom.openrouter", Label: "OpenRouter model (your OpenRouter key)", Vendor: "OpenRouter", Tags: []string{}, KeyMode: "own_required", ModelIDPrefix: "openrouter."},
			},
			expectRes: []*amai.ModelInfo{
				{ID: "openai.gpt-5", Label: "GPT-5", Vendor: "OpenAI", Tags: []string{}},
				{ID: "gemini.gemini-2.5-flash", Label: "Gemini 2.5 Flash", Vendor: "Google", Recommended: true, Tags: []string{"low-cost"}},
				{ID: "custom.openrouter", Label: "OpenRouter model (your OpenRouter key)", Vendor: "OpenRouter", Tags: []string{}, KeyMode: "own_required", ModelIDPrefix: "openrouter."},
			},
		},
		{
			name:      "empty catalog",
			agent:     agent,
			response:  []amai.ModelInfo{},
			expectRes: []*amai.ModelInfo{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
			}
			ctx := context.Background()

			mockReq.EXPECT().AIV1AIModelList(ctx).Return(tt.response, nil)

			res, err := h.AIModelList(ctx, tt.agent)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_AIModelList_error(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := serviceHandler{reqHandler: mockReq}
	ctx := context.Background()

	a := auth.NewAgentIdentity(&amagent.Agent{})
	mockReq.EXPECT().AIV1AIModelList(ctx).Return(nil, errors.New("boom"))

	if _, err := h.AIModelList(ctx, a); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_AIModelList_nilIdentity(t *testing.T) {
	h := serviceHandler{}
	if _, err := h.AIModelList(context.Background(), nil); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_AIModelList_directAccess(t *testing.T) {
	h := serviceHandler{}
	a := auth.NewDirectIdentity(&auth.DirectScope{CustomerID: uuid.FromStringOrNil("5f4a0d9c-1b2e-11ee-8b6a-6f1f0c9a1111")})
	_, err := h.AIModelList(context.Background(), a)
	if !errors.Is(err, serviceerrors.ErrDirectAccessNotSupported) {
		t.Errorf("Wrong match. expect: %v, got: %v", serviceerrors.ErrDirectAccessNotSupported, err)
	}
}

func Test_AIGet(t *testing.T) {

	tests := []struct {
		name string

		agent *auth.AuthIdentity
		aiID  uuid.UUID

		response  *amai.AI
		expectRes *amai.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("90c9bd58-0cb0-4e7a-b55a-cef9f1570b63"),

			&amai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("90c9bd58-0cb0-4e7a-b55a-cef9f1570b63"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
			},
			&amai.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("90c9bd58-0cb0-4e7a-b55a-cef9f1570b63"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}
			ctx := context.Background()

			mockReq.EXPECT().AIV1AIGet(ctx, tt.aiID).Return(tt.response, nil)

			res, err := h.AIGet(ctx, tt.agent, tt.aiID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_AIDelete(t *testing.T) {

	tests := []struct {
		name string

		agent *auth.AuthIdentity
		aiID  uuid.UUID

		responseChat *amai.AI
		expectRes    *amai.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("d152e69e-105b-11ee-b395-eb18426de979"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("f201d402-4596-47cf-87b9-bc6d234d286a"),

			&amai.AI{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("f201d402-4596-47cf-87b9-bc6d234d286a"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
			},
			&amai.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("f201d402-4596-47cf-87b9-bc6d234d286a"),
					CustomerID: uuid.FromStringOrNil("5f621078-8e5f-11ee-97b2-cfe7337b701c"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AIV1AIGet(ctx, tt.aiID).Return(tt.responseChat, nil)
			mockReq.EXPECT().AIV1AIDelete(ctx, tt.aiID).Return(tt.responseChat, nil)

			res, err := h.AIDelete(ctx, tt.agent, tt.aiID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_loggableEngineModel(t *testing.T) {
	tests := []struct {
		name  string
		model amai.EngineModel

		expectRes string
	}{
		{"custom", "openrouter.a/b", "openrouter.<redacted>"},
		{"upper case prefix", "OpenRouter.x", "openrouter.<redacted>"},
		{"pasted key shaped value", "OPENROUTER.dummy-key-not-real", "openrouter.<redacted>"},
		{"leading space", " openrouter.x", "openrouter.<redacted>"},
		{"prefix only", "openrouter.", "openrouter.<redacted>"},
		{"direct model", "openai.gpt-5", "openai.gpt-5"},
		{"empty", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := loggableEngineModel(tt.model)
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}
