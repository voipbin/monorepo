package dbhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/cachehandler"
)

func Test_AccountGetFromDB(t *testing.T) {
	mc := gomock.NewController(t)

	mockCache := cachehandler.NewMockCacheHandler(mc)
	h := handler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          dbTest,
		cache:       mockCache,
	}
	ctx := context.Background()

	ac := &account.Account{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("b1000000-0000-0000-0000-0000000d0001")},
		Type:     account.TypeWhatsApp,
		Name:     "from db",
	}
	mockCache.EXPECT().AccountSet(ctx, gomock.Any())
	if err := h.AccountCreate(ctx, ac); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the cache has no expectation from here on: it must be neither read nor written
	res, err := h.AccountGetFromDB(ctx, ac.ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Name != ac.Name {
		t.Errorf("Wrong match. expect: %s, got: %s", ac.Name, res.Name)
	}

	_, err = h.AccountGetFromDB(ctx, uuid.FromStringOrNil("b1000000-0000-0000-0000-0000000d0002"))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong error. expect: %v, got: %v", ErrNotFound, err)
	}
}
