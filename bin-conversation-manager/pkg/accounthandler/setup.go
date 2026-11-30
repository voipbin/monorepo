package accounthandler

import (
	"context"
	"fmt"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/account"
)

// setup sets up the account
func (h *accountHandler) setup(ctx context.Context, ac *account.Account) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "setup",
		"account_id": ac.ID,
	})

	var err error
	switch ac.Type {
	case account.TypeLine:
		err = h.lineHandler.Setup(ctx, ac)

	case account.TypeSMS:
		// nothing to do
		err = nil

	case account.TypeWhatsApp:
		err = h.whatsappHandler.Setup(ctx, ac)

	case account.TypeKakaoTalk:
		err = h.kakaotalkHandler.Setup(ctx, ac)

	default:
		log.Errorf("Unsupported account type. account_type: %s", ac.Type)
		err = fmt.Errorf("unsupported account type. account_type: %s", ac.Type)
	}
	if err != nil {
		log.Errorf("Could not setup the account. err: %v", err)
		return errors.Wrap(err, "could not setup the account")
	}

	return nil
}

// teardown tears down the account (best-effort, logs warning on failure)
func (h *accountHandler) teardown(ctx context.Context, ac *account.Account) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "teardown",
		"account_id": ac.ID,
	})

	var err error
	switch ac.Type {
	case account.TypeLine:
		err = h.lineHandler.Teardown(ctx, ac)

	case account.TypeSMS:
		// nothing to do

	case account.TypeWhatsApp:
		// no-op: Meta has no programmatic webhook deregistration

	case account.TypeKakaoTalk:
		// no-op: the customer removes the webhook at the dealer

	default:
		// unknown type, nothing to tear down
	}
	if err != nil {
		log.Warnf("Could not teardown the account. err: %v", err)
	}
}
