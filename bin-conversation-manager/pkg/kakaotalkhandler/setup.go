package kakaotalkhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"unicode/utf8"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/account"
)

var secretRegex = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func fieldInvalid(field string) error {
	return cerrors.InvalidArgument(
		commonoutline.ServiceNameConversationManager,
		ReasonAccountFieldInvalid,
		fmt.Sprintf("The account field is invalid. field: %s", field),
	)
}

// secretValid returns true when the secret has the shape of a webhook path secret:
// 16 to 128 characters of A-Z a-z 0-9 _ - with at least 8 distinct characters.
func secretValid(secret string) bool {
	if len(secret) < minSecretLength || len(secret) > maxSecretLength || !secretRegex.MatchString(secret) {
		return false
	}

	distinct := map[rune]struct{}{}
	for _, r := range secret {
		distinct[r] = struct{}{}
	}

	return len(distinct) >= minSecretDistinct
}

// senderKeyOf returns the sender key of the account provider data.
func senderKeyOf(ac *account.Account) (string, error) {
	var pd account.KakaoTalkProviderData
	if len(ac.ProviderData) == 0 {
		return "", nil
	}
	if err := json.Unmarshal(ac.ProviderData, &pd); err != nil {
		return "", err
	}

	return pd.SenderKey, nil
}

// Setup validates the account values. No dealer call is made.
func (h *kakaotalkHandler) Setup(_ context.Context, ac *account.Account) error {
	if ac.Token == "" {
		return fieldInvalid("token")
	}

	senderKey, err := senderKeyOf(ac)
	if err != nil {
		return fieldInvalid("provider_data")
	}
	if senderKey == "" || utf8.RuneCountInString(senderKey) > maxSenderKeyLength {
		return fieldInvalid("provider_data.sender_key")
	}

	if !secretValid(ac.Secret) {
		return fieldInvalid("secret")
	}

	return nil
}
