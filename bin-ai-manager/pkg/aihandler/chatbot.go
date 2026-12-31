package aihandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/aiprompthistory"
	"monorepo/bin-ai-manager/models/tool"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// errInvalidEngineModel returns the typed INVALID_ENGINE_MODEL error (HTTP 400).
// The message is customer-facing: it must stay free of internal routing terms.
func errInvalidEngineModel(engineModel ai.EngineModel) error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_ENGINE_MODEL",
		fmt.Sprintf("invalid engine_model: %q is not in the supported model list and does not use an allowed provider prefix. See GET /ai_models for the valid values.", engineModel),
	)
}

// errInvalidVADConfig returns the typed INVALID_VAD_CONFIG error (HTTP 400).
func errInvalidVADConfig(err error) error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_VAD_CONFIG",
		"invalid vad_config: "+err.Error(),
	).Wrap(err)
}

// errInvalidAIType returns the typed INVALID_AI_TYPE error (HTTP 400).
func errInvalidAIType(aiType ai.Type) error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_AI_TYPE",
		fmt.Sprintf("invalid type: %s. valid values: %s", aiType, strings.Join(aiType.ValidValues(), ", ")),
	)
}

// errInvalidTTSType returns the typed INVALID_TTS_TYPE error (HTTP 400).
func errInvalidTTSType(ttsType ai.TTSType) error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_TTS_TYPE",
		fmt.Sprintf("invalid tts_type: %s. valid values: %s", ttsType, strings.Join(ttsType.ValidValues(), ", ")),
	)
}

// errInvalidSTTType returns the typed INVALID_STT_TYPE error (HTTP 400).
func errInvalidSTTType(sttType ai.STTType) error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_STT_TYPE",
		fmt.Sprintf("invalid stt_type: %s. valid values: %s", sttType, strings.Join(sttType.ValidValues(), ", ")),
	)
}

// errEngineKeyRequired returns the typed ENGINE_KEY_REQUIRED error (HTTP 400).
func errEngineKeyRequired() error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"ENGINE_KEY_REQUIRED",
		"An API key is required for custom OpenRouter models.",
	)
}

// errInvalidCustomModelID returns INVALID_ENGINE_MODEL for a malformed custom model ID.
// The input is deliberately not echoed: a pasted key must never be reflected back.
func errInvalidCustomModelID() error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_ENGINE_MODEL",
		"invalid engine_model: the OpenRouter model ID is not valid. Use the vendor/model-name form with letters, digits, '.', '_' and '-' only. Variant suffixes such as ':free' and router IDs such as 'openrouter/auto' are not supported.",
	)
}

// errInvalidCustomEndpointModelID returns INVALID_ENGINE_MODEL for a malformed customendpoint model ID.
// The input is deliberately not echoed.
func errInvalidCustomEndpointModelID() error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameAIManager,
		"INVALID_ENGINE_MODEL",
		"invalid engine_model: the customendpoint model ID is not valid. Start with a letter or digit and use letters, digits, '.', '_', ':', '/' and '-' only.",
	)
}

// endpointValidationError converts the endpoint validators' errors to the typed customer-facing
// errors. No message echoes the URL or the key (either may carry a credential the customer pasted).
func endpointValidationError(err error) error {
	switch {
	case errors.Is(err, ai.ErrInvalidEngineBaseURL):
		return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "INVALID_ENGINE_BASE_URL",
			"engine_base_url must be an https URL of at most 512 ASCII characters with a host name that has at least one dot (or a public IP address), no user info, no query and no fragment, and a port from 1 to 65535. Do not put credentials in the URL.")
	case errors.Is(err, ai.ErrEngineBaseURLRejected):
		return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "ENGINE_BASE_URL_REJECTED",
			"The host could not be resolved to a public address.")
	case errors.Is(err, ai.ErrEngineBaseURLRequired):
		return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "ENGINE_BASE_URL_REQUIRED",
			"engine_base_url is required for customendpoint models.")
	case errors.Is(err, ai.ErrEngineBaseURLNotAllowed):
		return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "ENGINE_BASE_URL_NOT_ALLOWED",
			"engine_base_url is allowed only for customendpoint models.")
	case errors.Is(err, ai.ErrInvalidEngineBaseKey):
		return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "INVALID_ENGINE_BASE_KEY",
			"engine_base_key must be 1 to 512 printable ASCII characters without spaces.")
	case errors.Is(err, ai.ErrEngineBaseKeyNotAllowed):
		return cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "ENGINE_BASE_KEY_NOT_ALLOWED",
			"engine_base_key is allowed only for customendpoint models.")
	}

	return err
}

// validateEndpointPure runs the pure endpoint checks of section 3.4: the model/URL tie and the key rules.
func validateEndpointPure(engineModel ai.EngineModel, engineBaseURL string, engineBaseKey *string) error {
	if err := ai.ValidateEngineEndpoint(engineModel, engineBaseURL); err != nil {
		return endpointValidationError(err)
	}
	if err := ai.ValidateEngineBaseKey(engineModel, engineBaseKey); err != nil {
		return endpointValidationError(err)
	}

	return nil
}

// engineValidationError converts an ai.ValidateEngine error to the typed customer-facing error.
func engineValidationError(engineModel ai.EngineModel, err error) error {
	switch {
	case errors.Is(err, ai.ErrEngineKeyRequired):
		return errEngineKeyRequired()
	case errors.Is(err, ai.ErrInvalidEngineModel):
		lower := strings.ToLower(strings.TrimSpace(string(engineModel)))
		if strings.HasPrefix(lower, ai.EngineModelPrefixCustomOpenRouter) {
			return errInvalidCustomModelID()
		}
		if strings.HasPrefix(lower, ai.CustomEndpointPrefix) {
			return errInvalidCustomEndpointModelID()
		}
		return errInvalidEngineModel(engineModel)
	}

	return err
}

func (h *aiHandler) Create(
	ctx context.Context,
	customerID uuid.UUID,
	name string,
	detail string,
	aiType ai.Type,
	engineModel ai.EngineModel,
	parameter map[string]any,
	engineKey string,
	engineBaseURL string,
	engineBaseKey *string,
	ragID uuid.UUID,
	initPrompt string,
	ttsType ai.TTSType,
	ttsVoiceID string,
	sttType ai.STTType,
	sttLanguage string,
	toolNames []tool.ToolName,
	vadConfig *ai.VADConfig,
	smartTurnEnabled bool,
	autoAICallAuditEnabled bool,
) (*ai.AI, error) {

	if err := ai.ValidateEngine(engineModel, engineKey, true); err != nil {
		return nil, engineValidationError(engineModel, err)
	}

	if err := validateEndpointPure(engineModel, engineBaseURL, engineBaseKey); err != nil {
		return nil, err
	}

	if aiType == ai.TypeNone {
		aiType = ai.TypeNormal
	}
	if !aiType.IsValid() {
		return nil, errInvalidAIType(aiType)
	}

	if err := ai.ValidateToolNames(aiType, toolNames); err != nil {
		return nil, cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "INVALID_TOOL_NAMES", err.Error()).Wrap(err)
	}

	if !ttsType.IsValid() {
		return nil, errInvalidTTSType(ttsType)
	}

	if !sttType.IsValid() {
		return nil, errInvalidSTTType(sttType)
	}

	if err := vadConfig.Validate(); err != nil {
		return nil, errInvalidVADConfig(err)
	}

	// The network check and the sealing run after the cheap checks and before anything is created
	// (the direct hash is made inside dbCreate), so a rejection leaves nothing behind.
	var engineBaseKeyEnc []byte
	if ai.IsCustomEndpointModel(engineModel) {
		if err := ai.ValidateEngineBaseURL(ctx, engineBaseURL); err != nil {
			return nil, endpointValidationError(err)
		}
		if engineBaseKey != nil && *engineBaseKey != "" {
			enc, err := h.sealEngineBaseKey(*engineBaseKey)
			if err != nil {
				logrus.WithField("func", "Create").Errorf("Could not seal the engine base key. err: %v", err)
				return nil, errors.New("could not store the engine base key")
			}
			engineBaseKeyEnc = enc
		}
	}

	// Pre-generate the history ID so we can write it into the AI row at creation time
	var currentPromptHistoryID uuid.UUID
	if initPrompt != "" {
		currentPromptHistoryID = h.utilHandler.UUIDCreate()
	}

	res, err := h.dbCreate(ctx, customerID, name, detail, aiType, engineModel, parameter, engineKey, engineBaseURL, engineBaseKeyEnc, ragID,
		initPrompt, ttsType, ttsVoiceID, sttType, sttLanguage, toolNames, vadConfig, smartTurnEnabled,
		autoAICallAuditEnabled, currentPromptHistoryID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create ai")
	}

	if initPrompt != "" {
		if errHistory := h.db.AIPromptHistoryCreate(ctx, &aiprompthistory.AIPromptHistory{
			Identity: identity.Identity{
				ID:         currentPromptHistoryID,
				CustomerID: res.CustomerID,
			},
			AIID:   res.ID,
			Prompt: initPrompt,
		}); errHistory != nil {
			logrus.WithField("func", "Create").Errorf("Could not create prompt history. err: %v", errHistory)
		}
	}

	return res, nil
}

// Update updates the ai info
func (h *aiHandler) Update(
	ctx context.Context,
	id uuid.UUID,
	name string,
	detail string,
	aiType ai.Type,
	engineModel ai.EngineModel,
	parameter map[string]any,
	engineKey *string,
	engineBaseURL string,
	engineBaseKey *string,
	ragID uuid.UUID,
	initPrompt string,
	ttsType ai.TTSType,
	ttsVoiceID string,
	sttType ai.STTType,
	sttLanguage string,
	toolNames []tool.ToolName,
	vadConfig *ai.VADConfig,
	smartTurnEnabled bool,
	autoAICallAuditEnabled bool,
) (*ai.AI, error) {

	if !ttsType.IsValid() {
		return nil, errInvalidTTSType(ttsType)
	}

	if !sttType.IsValid() {
		return nil, errInvalidSTTType(sttType)
	}

	if err := vadConfig.Validate(); err != nil {
		return nil, errInvalidVADConfig(err)
	}

	// Pre-fetch unconditionally so all three branches can detect changes.
	preUpdateAI, errGet := h.db.AIGet(ctx, id)
	if errGet != nil {
		return nil, errors.Wrapf(errGet, "could not get current ai for update")
	}

	// engineKey is nil when the request omitted it (keep the stored key). keyWrite is the value to
	// store (nil: the column is not written) and finalKey is what the AI holds afterwards.
	// Only a changed engine model is validated for validity, so an unchanged legacy value keeps saving.
	// The final key state is always checked: a custom model with an empty key is rejected.
	keyWrite, finalKey := ai.MergeEngineKey(preUpdateAI, engineModel, engineKey)
	if err := ai.ValidateEngine(engineModel, finalKey, engineModel != preUpdateAI.EngineModel); err != nil {
		return nil, engineValidationError(engineModel, err)
	}

	if err := validateEndpointPure(engineModel, engineBaseURL, engineBaseKey); err != nil {
		return nil, err
	}

	// A caller omitting the type field (aiType == TypeNone) means "leave it
	// unchanged", not "reset to normal" -- unlike Create, Update must not
	// silently downgrade an existing Insight AI to Normal on a partial PUT
	// that doesn't touch the type field.
	if aiType == ai.TypeNone {
		aiType = preUpdateAI.Type
	}
	if aiType == ai.TypeNone {
		aiType = ai.TypeNormal
	}
	if !aiType.IsValid() {
		return nil, errInvalidAIType(aiType)
	}

	if err := ai.ValidateToolNames(aiType, toolNames); err != nil {
		return nil, cerrors.InvalidArgument(commonoutline.ServiceNameAIManager, "INVALID_TOOL_NAMES", err.Error()).Wrap(err)
	}

	// The key decision of section 3.2 is made once from the stored snapshot and passed on as a value;
	// buildUpdateFields is the single place that adds the two columns. The network check runs only
	// when the AI newly uses, or changes, its endpoint URL.
	if ai.IsCustomEndpointModel(engineModel) && endpointChanged(preUpdateAI, engineBaseURL) {
		if err := ai.ValidateEngineBaseURL(ctx, engineBaseURL); err != nil {
			return nil, endpointValidationError(err)
		}
	}
	ep, errEP := h.decideEndpointWrite(preUpdateAI, engineModel, engineBaseURL, engineBaseKey)
	if errEP != nil {
		logrus.WithField("func", "Update").Errorf("Could not seal the engine base key. err: %v", errEP)
		return nil, errors.New("could not store the engine base key")
	}

	promptChanged := initPrompt != "" && initPrompt != preUpdateAI.InitPrompt
	promptCleared := initPrompt == "" && preUpdateAI.InitPrompt != ""

	switch {
	case promptChanged:
		historyID := h.utilHandler.UUIDCreate()
		fields := h.buildUpdateFields(name, detail, aiType, engineModel, parameter, keyWrite, ragID, initPrompt,
			ttsType, ttsVoiceID, sttType, sttLanguage, toolNames, vadConfig, smartTurnEnabled, autoAICallAuditEnabled, ep)
		fields[ai.FieldCurrentPromptHistoryID] = historyID
		if err := h.db.AIUpdate(ctx, id, fields); err != nil {
			return nil, errors.Wrapf(err, "could not update ai")
		}
		res, err := h.db.AIGet(ctx, id)
		if err != nil {
			return nil, errors.Wrapf(err, "could not get updated ai")
		}
		h.publishAIEvent(ctx, ai.EventTypeUpdated, res)
		if errHistory := h.db.AIPromptHistoryCreate(ctx, &aiprompthistory.AIPromptHistory{
			Identity: identity.Identity{
				ID:         historyID,
				CustomerID: res.CustomerID,
			},
			AIID:   id,
			Prompt: initPrompt,
		}); errHistory != nil {
			logrus.WithField("func", "Update").Errorf("Could not create prompt history. err: %v", errHistory)
		}
		return res, nil

	case promptCleared:
		fields := h.buildUpdateFields(name, detail, aiType, engineModel, parameter, keyWrite, ragID, "",
			ttsType, ttsVoiceID, sttType, sttLanguage, toolNames, vadConfig, smartTurnEnabled, autoAICallAuditEnabled, ep)
		fields[ai.FieldCurrentPromptHistoryID] = uuid.Nil
		if err := h.db.AIUpdate(ctx, id, fields); err != nil {
			return nil, errors.Wrapf(err, "could not update ai (clear prompt)")
		}
		res, err := h.db.AIGet(ctx, id)
		if err != nil {
			return nil, errors.Wrapf(err, "could not get updated ai")
		}
		h.publishAIEvent(ctx, ai.EventTypeUpdated, res)
		return res, nil

	default: // prompt unchanged
		return h.dbUpdate(ctx, id, name, detail, aiType, engineModel, parameter, keyWrite, ragID, initPrompt,
			ttsType, ttsVoiceID, sttType, sttLanguage, toolNames, vadConfig, smartTurnEnabled, autoAICallAuditEnabled, ep)
	}
}
