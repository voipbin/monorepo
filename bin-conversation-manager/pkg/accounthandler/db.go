package accounthandler

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"sort"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

const (
	// accountSetupTimeout is the receiver-side local deadline imposed on the
	// account setup step (VOIP-1516). It must stay shorter than the sender's
	// RPC wait budget (bin-common-handler/pkg/requesthandler
	// ConversationV1AccountCreate uses 30s) so a slow external call (e.g.
	// LINE webhook registration) fails fast here instead of racing past the
	// sender's timeout and still completing AccountCreate below.
	accountSetupTimeout = 20 * time.Second
)

// Create is handy function for creating a confbridge.
// it increases corresponded counter
func (h *accountHandler) Create(ctx context.Context, customerID uuid.UUID, accountType account.Type, name string, detail string, secret string, token string, messageFlowID uuid.UUID, providerData json.RawMessage) (*account.Account, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
		"type":        accountType,
		"name":        name,
		"detail":      detail,
		"secret":      len(secret),
		"token":       len(token),
	})

	id := h.utilHandler.UUIDCreate()
	ac := &account.Account{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		Type: accountType,

		Name:   name,
		Detail: detail,

		Secret:        secret,
		Token:         token,
		MessageFlowID: messageFlowID,
		ProviderData:  providerData,
	}

	// setup the account
	//
	// setupCtx imposes an explicit, receiver-side local deadline
	// (VOIP-1516, accountSetupTimeout) shorter than the sender's RPC wait
	// budget (bin-common-handler/pkg/requesthandler ConversationV1AccountCreate
	// uses 30s). The account setup step (e.g. LINE webhook registration)
	// makes a synchronous external HTTP call; without this deadline, the
	// original ctx (context.Background(), no deadline -- see
	// pkg/listenhandler/main.go processRequest) never cancels, so a slow
	// external response can keep running past the sender's timeout and
	// still complete AccountCreate/Get/PublishWebhookEvent below, creating
	// a client-sees-failure/server-creates-anyway race. Failing fast here,
	// before AccountCreate, closes that race.
	setupCtx, cancel := context.WithTimeout(ctx, accountSetupTimeout)
	defer cancel()

	if errSetup := h.setup(setupCtx, ac); errSetup != nil {
		log.Errorf("Could not setup the account. err: %v", errSetup)
		return nil, errors.Wrap(errSetup, "could not setup the account")
	}

	// create a account
	if errCreate := h.db.AccountCreate(ctx, ac); errCreate != nil {
		return nil, fmt.Errorf("could not create a conference. err: %w", errCreate)
	}
	promAccountCreateTotal.WithLabelValues(string(accountType)).Inc()

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get created confbridge info. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, account.EventTypeAccountCreated, res.ConvertWebhookMessage())

	return res, nil
}

// Get returns an account info
func (h *accountHandler) Get(ctx context.Context, id uuid.UUID) (*account.Account, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "Get",
		"account_id": id,
	})

	res, err := h.db.AccountGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get account info. err: %v", err)
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameConversationManager,
				"CONVERSATION_ACCOUNT_NOT_FOUND",
				"The conversation account was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrap(err, "could not get account info")
	}
	log.Debugf("Retrieved account info. account_id: %s", id)

	return res, nil
}

// List returns list of accounts of the given filters
func (h *accountHandler) List(ctx context.Context, pageToken string, pageSize uint64, filters map[account.Field]any) ([]*account.Account, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "List",
		"filter_fields": fieldNames(filters),
	})

	res, err := h.db.AccountList(ctx, pageSize, pageToken, filters)
	if err != nil {
		log.Errorf("Could not get messages. err: %v", err)
		return nil, err
	}
	log.Debugf("Retrieved account list. count: %d", len(res))

	return res, nil
}

// Update updates account and return a updated account.
func (h *accountHandler) Update(ctx context.Context, id uuid.UUID, fields map[account.Field]any) (*account.Account, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Update",
		"id":            id,
		"update_fields": fieldNames(fields),
	})
	log.Debugf("Updating account. account_id: %s", id)

	// a WhatsApp provider_data is merged and validated before the write
	get := h.db.AccountGet
	if _, ok := fields[account.FieldProviderData]; ok {
		merged, errMerge := h.mergeWhatsAppProviderData(ctx, id, fields)
		if errMerge != nil {
			log.Errorf("Could not merge the provider data. err: %v", errMerge)
			return nil, errors.Wrap(errMerge, "could not merge the provider data")
		}
		if merged {
			// read what was written, not the cache
			get = h.db.AccountGetFromDB
		}
	}

	if errUpdate := h.db.AccountUpdate(ctx, id, fields); errUpdate != nil {
		return nil, errors.Wrapf(errUpdate, "Could not update account. err: %v", errUpdate)
	}

	res, err := get(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get updated account. err: %v", err)
	}

	if errSetup := h.setup(ctx, res); errSetup != nil {
		log.Errorf("Could not setup the account. err: %v", errSetup)
		return nil, errors.Wrap(errSetup, "could not setup the account")
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, account.EventTypeAccountUpdated, res.ConvertWebhookMessage())

	return res, nil
}

// Delete deletes the account and return the deleted account
func (h *accountHandler) Delete(ctx context.Context, id uuid.UUID) (*account.Account, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":       "Delete",
		"account_id": id,
	})

	// get the account first for teardown
	ac, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get account info for teardown. err: %v", err)
		return nil, errors.Wrap(err, "could not get account info")
	}

	// teardown external resources (best-effort)
	h.teardown(ctx, ac)

	if errDelete := h.db.AccountDelete(ctx, id); errDelete != nil {
		log.Errorf("Could not delete account info. err: %v", errDelete)
		return nil, errors.Wrap(errDelete, "could not delete account info")
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted account info")
		return nil, errors.Wrap(err, "could not get deleted account info")
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, account.EventTypeAccountDeleted, res.ConvertWebhookMessage())

	return res, nil
}

// fieldNames returns the names of the given fields. The values are not returned because they can carry credentials.
func fieldNames(fields map[account.Field]any) []string {
	res := make([]string, 0, len(fields))
	for k := range fields {
		res = append(res, string(k))
	}
	sort.Strings(res)

	return res
}
