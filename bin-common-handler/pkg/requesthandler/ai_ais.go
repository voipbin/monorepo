package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	amai "monorepo/bin-ai-manager/models/ai"
	amtool "monorepo/bin-ai-manager/models/tool"
	amrequest "monorepo/bin-ai-manager/pkg/listenhandler/models/request"
	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

// AIV1AIList sends a request to ai-manager
// to getting a list of ais info.
// it returns detail list of ais info if it succeed.
func (r *requestHandler) AIV1AIList(ctx context.Context, pageToken string, pageSize uint64, filters map[amai.Field]any) ([]amai.AI, error) {
	uri := fmt.Sprintf("/v1/ais?page_token=%s&page_size=%d", url.QueryEscape(pageToken), pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal filters")
	}

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodGet, "ai/ais", 30000, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// AIV1AIModelList sends a request to ai-manager
// to getting the customer-facing engine model catalog.
func (r *requestHandler) AIV1AIModelList(ctx context.Context) ([]amai.ModelInfo, error) {
	tmp, err := r.sendRequestAI(ctx, "/v1/ai_models", sock.RequestMethodGet, "ai/ai_models", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res []amai.ModelInfo
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// AIV1AIGet returns the ai.
func (r *requestHandler) AIV1AIGet(ctx context.Context, aiID uuid.UUID) (*amai.AI, error) {

	uri := fmt.Sprintf("/v1/ais/%s", aiID.String())

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodGet, "ai/ais/<ai-id>", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// AIV1AICreate sends a request to ai-manager
// to creating a ai.
// it returns created ai if it succeed.
func (r *requestHandler) AIV1AICreate(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	detail string,
	aiType amai.Type,
	engineModel amai.EngineModel,
	parameter map[string]any,
	engineKey string,
	engineBaseURL string,
	engineBaseKey *string,
	ragID uuid.UUID,
	initPrompt string,
	ttsType amai.TTSType,
	ttsVoiceID string,
	sttType amai.STTType,
	sttLanguage string,
	toolNames []amtool.ToolName,
	mcpServerIDs *[]uuid.UUID,
	autoAICallAuditEnabled bool,
	vadConfig *amai.VADConfig,
	smartTurnEnabled bool,
) (*amai.AI, error) {
	uri := "/v1/ais"

	data := &amrequest.V1DataAIsPost{
		CustomerID: customerID,
		Name:       name,
		Detail:     detail,
		Type:       aiType,

		EngineModel: engineModel,
		Parameter:   parameter,
		EngineKey:   engineKey,
		RagID:       ragID,

		EngineBaseURL: engineBaseURL,
		EngineBaseKey: engineBaseKey,

		InitPrompt: initPrompt,

		TTSType:    ttsType,
		TTSVoiceID: ttsVoiceID,

		STTType:     sttType,
		STTLanguage: sttLanguage,

		ToolNames: toolNames,

		McpServerIDs: mcpServerIDs,

		AutoAICallAuditEnabled: autoAICallAuditEnabled,

		VADConfig:        vadConfig,
		SmartTurnEnabled: smartTurnEnabled,
	}

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodPost, "ai/ais", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// AIV1AIDelete sends a request to ai-manager
// to deleting a ai.
// it returns deleted ai if it succeed.
func (r *requestHandler) AIV1AIDelete(ctx context.Context, aiID uuid.UUID) (*amai.AI, error) {
	uri := fmt.Sprintf("/v1/ais/%s", aiID)

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodDelete, "ai/ais/<ai-id>", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// AIV1AIDirectHashRegenerate sends a request to ai-manager
// to regenerate (or create) the direct hash for the given AI.
func (r *requestHandler) AIV1AIDirectHashRegenerate(ctx context.Context, aiID uuid.UUID) (*amai.AI, error) {
	uri := fmt.Sprintf("/v1/ais/%s/direct-hash-regenerate", aiID)

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodPost, "ai/ais", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// AIV1AIActivateInsight sends a request to ai-manager to make the given
// Insight AI the customer's active one, deactivating whichever Insight AI was
// active before. Returns the updated AI.
func (r *requestHandler) AIV1AIActivateInsight(ctx context.Context, aiID uuid.UUID) (*amai.AI, error) {
	uri := fmt.Sprintf("/v1/ais/%s/activate_insight", aiID)

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodPost, "ai/ais/<ai-id>/activate_insight", requestTimeoutDefault, 0, ContentTypeNone, nil)
	if err != nil {
		return nil, err
	}

	var res amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// AIV1AIUpdate sends a request to ai-manager
// to updating an AI.
// it returns updated AI if it succeed.
func (r *requestHandler) AIV1AIUpdate(
	ctx context.Context,
	aiID uuid.UUID,
	name string,
	detail string,
	aiType amai.Type,
	engineModel amai.EngineModel,
	parameter map[string]any,
	engineKey *string,
	engineBaseURL string,
	engineBaseKey *string,
	ragID uuid.UUID,
	initPrompt string,
	ttsType amai.TTSType,
	ttsVoiceID string,
	sttType amai.STTType,
	sttLanguage string,
	toolNames []amtool.ToolName,
	mcpServerIDs *[]uuid.UUID,
	autoAICallAuditEnabled bool,
	vadConfig *amai.VADConfig,
	smartTurnEnabled bool,
) (*amai.AI, error) {
	uri := fmt.Sprintf("/v1/ais/%s", aiID)

	data := &amrequest.V1DataAIsIDPut{
		Name:   name,
		Detail: detail,
		Type:   aiType,

		EngineModel: engineModel,
		Parameter:   parameter,
		EngineKey:   engineKey,
		RagID:       ragID,

		EngineBaseURL: engineBaseURL,
		EngineBaseKey: engineBaseKey,

		InitPrompt: initPrompt,

		TTSType:    ttsType,
		TTSVoiceID: ttsVoiceID,

		STTType:     sttType,
		STTLanguage: sttLanguage,

		ToolNames: toolNames,

		McpServerIDs: mcpServerIDs,

		AutoAICallAuditEnabled: autoAICallAuditEnabled,

		VADConfig:        vadConfig,
		SmartTurnEnabled: smartTurnEnabled,
	}

	m, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestAI(ctx, uri, sock.RequestMethodPut, "ai/ais/<ai-id>", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res amai.AI
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
