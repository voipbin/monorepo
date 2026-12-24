package account

import (
	"encoding/json"
	"time"

	"github.com/gofrs/uuid"

	commonidentity "monorepo/bin-common-handler/models/identity"
)

// WebhookMessage defines
type WebhookMessage struct {
	commonidentity.Identity

	Type Type `json:"type,omitempty"`

	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`

	ProviderData json.RawMessage `json:"provider_data,omitempty"`

	MessageFlowID uuid.UUID `json:"message_flow_id,omitempty"`

	TMCreate *time.Time `json:"tm_create"`
	TMUpdate *time.Time `json:"tm_update"`
	TMDelete *time.Time `json:"tm_delete"`
}

// ConvertWebhookMessage converts to the event
func (h *Account) ConvertWebhookMessage() *WebhookMessage {
	return &WebhookMessage{
		Identity: h.Identity,

		Type: h.Type,

		Name:   h.Name,
		Detail: h.Detail,

		ProviderData: h.webhookProviderData(),

		MessageFlowID: h.MessageFlowID,

		TMCreate: h.TMCreate,
		TMUpdate: h.TMUpdate,
		TMDelete: h.TMDelete,
	}
}

// CreateWebhookEvent generates the WebhookEvent
func (h *Account) CreateWebhookEvent() ([]byte, error) {
	e := h.ConvertWebhookMessage()

	m, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}

	return m, nil
}

// CreateWebhookEvent generates the WebhookEvent of the already converted message.
// It only marshals the receiver, so the internal event carries the same fields as the customer webhook.
func (h *WebhookMessage) CreateWebhookEvent() ([]byte, error) {
	m, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}

	return m, nil
}

// webhookProviderDataKeys lists, per account type, the provider_data keys that are returned.
// Every other key is a write-only value, so a new key stays hidden until it is added here.
var webhookProviderDataKeys = map[Type][]string{
	TypeWhatsApp: {"phone_number_id"},
}

// webhookProviderData returns the provider_data for the customer-facing message.
// The KakaoTalk provider_data is dropped as a whole, because it holds only the dealer sender profile key.
func (h *Account) webhookProviderData() json.RawMessage {
	if h.Type == TypeKakaoTalk || len(h.ProviderData) == 0 {
		return nil
	}

	var data map[string]json.RawMessage
	if err := json.Unmarshal(h.ProviderData, &data); err != nil {
		// not an object. it can not be filtered by key.
		return nil
	}
	if data == nil {
		// stored JSON null
		return h.ProviderData
	}

	filtered := map[string]json.RawMessage{}
	for _, key := range webhookProviderDataKeys[h.Type] {
		if v, ok := data[key]; ok {
			filtered[key] = v
		}
	}

	res, err := json.Marshal(filtered)
	if err != nil {
		return nil
	}

	return res
}
