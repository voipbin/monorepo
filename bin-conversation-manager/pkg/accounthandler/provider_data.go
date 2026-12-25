package accounthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/account"
)

// mergeWhatsAppProviderData merges the requested provider_data of a WhatsApp account with the stored one
// and validates the result, so that a partial update keeps the other values and a rejected update writes nothing.
// An omitted key and a null value keep the stored value, an empty string removes the key.
//
// It returns false, and leaves the fields as they are, when the account is not a WhatsApp account.
func (h *accountHandler) mergeWhatsAppProviderData(ctx context.Context, id uuid.UUID, fields map[account.Field]any) (bool, error) {
	// the merge base is read from the database, not from the cache
	ac, err := h.db.AccountGetFromDB(ctx, id)
	if err != nil {
		return false, errors.Wrap(err, "could not get account")
	}

	if t, ok := fields[account.FieldType]; ok {
		// the type is a string or an account.Type, depending on the caller
		ac.Type = account.Type(fmt.Sprint(t))
	}
	if ac.Type != account.TypeWhatsApp {
		return false, nil
	}

	raw, ok := fields[account.FieldProviderData].(json.RawMessage)
	if !ok {
		return false, fmt.Errorf("invalid provider_data")
	}

	var request map[string]any
	if errUnmarshal := json.Unmarshal(raw, &request); errUnmarshal != nil {
		// the parse error is not wrapped: it can quote a value
		return false, cerrors.InvalidArgument(commonoutline.ServiceNameConversationManager, "INVALID_PROVIDER_DATA", "provider_data must be a JSON object.")
	}

	if request != nil {
		merged := map[string]any{}
		if errUnmarshal := json.Unmarshal(ac.ProviderData, &merged); errUnmarshal != nil || merged == nil {
			// nothing usable is stored
			merged = map[string]any{}
		}

		for k, v := range request {
			switch v {
			case nil:
			case "":
				delete(merged, k)
			default:
				merged[k] = v
			}
		}

		res, errMarshal := json.Marshal(merged)
		if errMarshal != nil {
			return false, errors.Wrap(errMarshal, "could not marshal provider_data")
		}
		ac.ProviderData = res
	}

	if errSetup := h.setup(ctx, ac); errSetup != nil {
		return false, errors.Wrap(errSetup, "could not setup the account")
	}

	if request == nil {
		delete(fields, account.FieldProviderData)
	} else {
		fields[account.FieldProviderData] = ac.ProviderData
	}

	return true, nil
}
