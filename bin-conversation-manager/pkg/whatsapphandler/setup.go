package whatsapphandler

import (
	"context"
	"encoding/json"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/account"
)

// Setup validates that the account's provider_data contains a non-empty phone_number_id.
func (h *whatsappHandler) Setup(_ context.Context, ac *account.Account) error {
	var pd account.WhatsAppProviderData
	if err := json.Unmarshal(ac.ProviderData, &pd); err != nil {
		// the parse error is not wrapped: it can quote a value
		return errProviderData("provider_data is not a valid WhatsApp configuration object.")
	}
	if pd.PhoneNumberID == "" {
		return errProviderData("provider_data.phone_number_id is required.")
	}
	return nil
}

// errProviderData returns the 400 error of a rejected provider_data. The message
// must not contain any of its values.
func errProviderData(message string) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameConversationManager, "INVALID_PROVIDER_DATA", message)
}
