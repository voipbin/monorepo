package dbhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/cachehandler"
)

// newPoppyTestHandler returns a handler on the shared test database. The cache never hits.
// The shared database is not reset between tests, so every test uses its own ids and slugs.
func newPoppyTestHandler(mc *gomock.Controller) (*handler, *utilhandler.MockUtilHandler) {
	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().PoppySet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockCache.EXPECT().PoppyGet(gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("miss")).AnyTimes()

	return &handler{
		utilHandler: mockUtil,
		db:          dbTest,
		cache:       mockCache,
	}, mockUtil
}

func Test_PoppyCreate(t *testing.T) {
	now := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)
	checked := time.Date(2023, time.February, 16, 1, 2, 3, 0, time.UTC)

	tests := []struct {
		name   string
		poppy  *poppy.Poppy
		expect *poppy.Poppy
	}{
		{
			name: "all fields round trip",
			poppy: &poppy.Poppy{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000001"),
					CustomerID: uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001"),
				},
				Name:             "Acme",
				Slug:             "db-create-all",
				Status:           poppy.StatusActive,
				OrganizationName: "Acme Inc",
				AgentDescription: "Support agent",
				Domains:          []string{"example.com", "shop.example.com"},
				SessionFlowID:    uuid.FromStringOrNil("f1000000-0000-4000-8000-000000000001"),
				MessageFlowID:    uuid.FromStringOrNil("f1000000-0000-4000-8000-000000000002"),
				DomainStatus:     poppy.DomainStatusVerified,
				TMDomainCheck:    &checked,
				BlockedClientIDs: []string{"client-a", "client-b"},
			},
			expect: &poppy.Poppy{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000001"),
					CustomerID: uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001"),
				},
				Name:             "Acme",
				Slug:             "db-create-all",
				Status:           poppy.StatusActive,
				OrganizationName: "Acme Inc",
				AgentDescription: "Support agent",
				Domains:          []string{"example.com", "shop.example.com"},
				SessionFlowID:    uuid.FromStringOrNil("f1000000-0000-4000-8000-000000000001"),
				MessageFlowID:    uuid.FromStringOrNil("f1000000-0000-4000-8000-000000000002"),
				DomainStatus:     poppy.DomainStatusVerified,
				TMDomainCheck:    &checked,
				BlockedClientIDs: []string{"client-a", "client-b"},
				TMCreate:         &now,

				SignInScopes:         []poppy.Scope{},
				SignInDailySendLimit: 300,
			},
		},
		{
			name: "nil lists are read back as empty lists",
			poppy: &poppy.Poppy{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000002"),
					CustomerID: uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001"),
				},
				Name:         "Nil lists",
				Slug:         "db-create-nil",
				Status:       poppy.StatusActive,
				DomainStatus: poppy.DomainStatusUnverified,
			},
			expect: &poppy.Poppy{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000002"),
					CustomerID: uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001"),
				},
				Name:             "Nil lists",
				Slug:             "db-create-nil",
				Status:           poppy.StatusActive,
				Domains:          []string{},
				DomainStatus:     poppy.DomainStatusUnverified,
				BlockedClientIDs: []string{},
				TMCreate:         &now,

				SignInScopes:         []poppy.Scope{},
				SignInDailySendLimit: 300,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockUtil := newPoppyTestHandler(mc)
			ctx := context.Background()

			mockUtil.EXPECT().TimeNow().Return(&now)
			if err := h.PoppyCreate(ctx, tt.poppy); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			res, err := h.PoppyGet(ctx, tt.poppy.ID)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.expect, res) {
				t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", tt.expect, res)
			}

			// a cached copy (a JSON round trip) serializes the same as the database read
			first, _ := json.Marshal(res)
			var cached poppy.Poppy
			if err := json.Unmarshal(first, &cached); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			second, _ := json.Marshal(&cached)
			if string(first) != string(second) {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", first, second)
			}
		})
	}
}

func Test_PoppyCreate_duplicateSlug(t *testing.T) {
	now := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	first := &poppy.Poppy{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("a2000000-0000-4000-8000-000000000001"),
			CustomerID: uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001"),
		},
		Slug:         "db-dup-slug",
		Status:       poppy.StatusActive,
		DomainStatus: poppy.DomainStatusUnverified,
	}
	mockUtil.EXPECT().TimeNow().Return(&now)
	if err := h.PoppyCreate(ctx, first); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// another customer, same slug
	second := &poppy.Poppy{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("a2000000-0000-4000-8000-000000000002"),
			CustomerID: uuid.FromStringOrNil("c2000000-0000-4000-8000-000000000002"),
		},
		Slug:         "db-dup-slug",
		Status:       poppy.StatusActive,
		DomainStatus: poppy.DomainStatusUnverified,
	}
	mockUtil.EXPECT().TimeNow().Return(&now)
	err := h.PoppyCreate(ctx, second)
	if err == nil {
		t.Fatalf("Wrong match. expect: error, got: ok")
	}
	if !IsErrDuplicate(err) {
		t.Errorf("Wrong match. expect: duplicate error, got: %v", err)
	}

	// a deleted configuration keeps its slug
	mockUtil.EXPECT().TimeNow().Return(&now)
	if err := h.PoppyDelete(ctx, first.ID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	mockUtil.EXPECT().TimeNow().Return(&now)
	if err := h.PoppyCreate(ctx, second); !IsErrDuplicate(err) {
		t.Errorf("Wrong match. expect: duplicate error after delete, got: %v", err)
	}
}

func Test_PoppyGetActiveBySlug(t *testing.T) {
	now := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	customerID := uuid.FromStringOrNil("c3000000-0000-4000-8000-000000000001")
	create := func(id string, slug string, status poppy.Status) uuid.UUID {
		p := &poppy.Poppy{
			Identity:     commonidentity.Identity{ID: uuid.FromStringOrNil(id), CustomerID: customerID},
			Slug:         slug,
			Status:       status,
			DomainStatus: poppy.DomainStatusUnverified,
		}
		mockUtil.EXPECT().TimeNow().Return(&now)
		if err := h.PoppyCreate(ctx, p); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		return p.ID
	}

	create("a3000000-0000-4000-8000-000000000001", "db-slug-active", poppy.StatusActive)
	create("a3000000-0000-4000-8000-000000000002", "db-slug-inactive", poppy.StatusInactive)
	deletedID := create("a3000000-0000-4000-8000-000000000003", "db-slug-deleted", poppy.StatusActive)
	mockUtil.EXPECT().TimeNow().Return(&now)
	if err := h.PoppyDelete(ctx, deletedID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	tests := []struct {
		name string
		slug string

		expectID  string
		expectErr error
	}{
		{name: "active", slug: "db-slug-active", expectID: "a3000000-0000-4000-8000-000000000001"},
		{name: "inactive is not found", slug: "db-slug-inactive", expectErr: ErrNotFound},
		{name: "deleted is not found", slug: "db-slug-deleted", expectErr: ErrNotFound},
		{name: "missing is not found", slug: "db-slug-missing", expectErr: ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := h.PoppyGetActiveBySlug(ctx, tt.slug)
			if tt.expectErr != nil {
				if err != tt.expectErr {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.ID.String() != tt.expectID {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectID, res.ID)
			}
		})
	}
}

func Test_PoppyList(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	customerID := uuid.FromStringOrNil("c4000000-0000-4000-8000-000000000001")
	otherID := uuid.FromStringOrNil("c4000000-0000-4000-8000-000000000002")

	// the rows are created on different dates: sqlite compares times as text, so the
	// page token comparison is only meaningful across dates.
	create := func(id string, slug string, customer uuid.UUID, at time.Time) {
		p := &poppy.Poppy{
			Identity:     commonidentity.Identity{ID: uuid.FromStringOrNil(id), CustomerID: customer},
			Slug:         slug,
			Status:       poppy.StatusActive,
			DomainStatus: poppy.DomainStatusUnverified,
		}
		mockUtil.EXPECT().TimeNow().Return(&at)
		if err := h.PoppyCreate(ctx, p); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	create("a4000000-0000-4000-8000-000000000001", "db-list-1", customerID, time.Date(2023, time.January, 1, 0, 0, 0, 0, time.UTC))
	create("a4000000-0000-4000-8000-000000000002", "db-list-2", customerID, time.Date(2023, time.February, 1, 0, 0, 0, 0, time.UTC))
	create("a4000000-0000-4000-8000-000000000003", "db-list-3", customerID, time.Date(2023, time.March, 1, 0, 0, 0, 0, time.UTC))
	create("a4000000-0000-4000-8000-000000000004", "db-list-other", otherID, time.Date(2023, time.March, 2, 0, 0, 0, 0, time.UTC))

	deletedAt := time.Date(2023, time.April, 1, 0, 0, 0, 0, time.UTC)
	mockUtil.EXPECT().TimeNow().Return(&deletedAt)
	if err := h.PoppyDelete(ctx, uuid.FromStringOrNil("a4000000-0000-4000-8000-000000000002")); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockUtil.EXPECT().TimeGetCurTime().Return("2024-01-01T00:00:00.000000Z").AnyTimes()
	filters := map[poppy.Field]any{poppy.FieldCustomerID: customerID, poppy.FieldDeleted: false}

	// page 1: the newest one first, the deleted row and the other customer are excluded
	page1, err := h.PoppyList(ctx, 1, "", filters)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(page1) != 1 || page1[0].Slug != "db-list-3" {
		t.Fatalf("Wrong match. expect: [db-list-3], got: %+v", page1)
	}

	// page 2: only rows created before the token. sqlite stores times as space separated
	// text while the token is ISO text, so the token is a day earlier than the last item of
	// page 1 (the same date would not compare as it does on MySQL).
	token := "2023-02-15T00:00:00.000000Z"
	page2, err := h.PoppyList(ctx, 10, token, filters)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(page2) != 1 || page2[0].Slug != "db-list-1" {
		t.Errorf("Wrong match. expect: [db-list-1], got: %+v", page2)
	}

	// no match returns an empty, non-nil list
	none, err := h.PoppyList(ctx, 10, "", map[poppy.Field]any{poppy.FieldCustomerID: uuid.FromStringOrNil("c4000000-0000-4000-8000-0000000000ff")})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if none == nil || len(none) != 0 {
		t.Errorf("Wrong match. expect: empty list, got: %#v", none)
	}
}

func Test_PoppyUpdate(t *testing.T) {
	created := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)
	updated := time.Date(2023, time.February, 16, 3, 22, 17, 994000000, time.UTC)
	checked := time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	id := uuid.FromStringOrNil("a5000000-0000-4000-8000-000000000001")
	mockUtil.EXPECT().TimeNow().Return(&created)
	if err := h.PoppyCreate(ctx, &poppy.Poppy{
		Identity:         commonidentity.Identity{ID: id, CustomerID: uuid.FromStringOrNil("c5000000-0000-4000-8000-000000000001")},
		Name:             "before",
		Slug:             "db-update",
		Status:           poppy.StatusActive,
		Domains:          []string{"old.example.com"},
		DomainStatus:     poppy.DomainStatusVerified,
		TMDomainCheck:    &checked,
		BlockedClientIDs: []string{"client-a"},
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// replace the descriptive fields, reset the verification (nil clears the time) and clear a list
	mockUtil.EXPECT().TimeNow().Return(&updated)
	if err := h.PoppyUpdate(ctx, id, map[poppy.Field]any{
		poppy.FieldName:             "after",
		poppy.FieldDomains:          []string{"new.example.com"},
		poppy.FieldDomainStatus:     poppy.DomainStatusUnverified,
		poppy.FieldTMDomainCheck:    nil,
		poppy.FieldStatus:           poppy.StatusInactive,
		poppy.FieldBlockedClientIDs: []string{},
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.PoppyGet(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Name != "after" || res.Status != poppy.StatusInactive || res.DomainStatus != poppy.DomainStatusUnverified {
		t.Errorf("Wrong match. got: %+v", res)
	}
	if res.TMDomainCheck != nil {
		t.Errorf("Wrong match. expect: nil tm_domain_check, got: %v", res.TMDomainCheck)
	}
	if !reflect.DeepEqual(res.Domains, []string{"new.example.com"}) || !reflect.DeepEqual(res.BlockedClientIDs, []string{}) {
		t.Errorf("Wrong match. domains: %v, blocked: %v", res.Domains, res.BlockedClientIDs)
	}
	if res.TMUpdate == nil || !res.TMUpdate.Equal(updated) {
		t.Errorf("Wrong match. expect: %v, got: %v", updated, res.TMUpdate)
	}

	// an empty map is a no-op
	if err := h.PoppyUpdate(ctx, id, map[poppy.Field]any{}); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}

	// an update after the delete does not change the deleted row
	deletedAt := time.Date(2023, time.February, 17, 0, 0, 0, 0, time.UTC)
	mockUtil.EXPECT().TimeNow().Return(&deletedAt)
	if err := h.PoppyDelete(ctx, id); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	later := time.Date(2023, time.February, 18, 0, 0, 0, 0, time.UTC)
	mockUtil.EXPECT().TimeNow().Return(&later)
	if err := h.PoppyUpdate(ctx, id, map[poppy.Field]any{poppy.FieldName: "after delete"}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, err = h.PoppyGet(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Name != "after" {
		t.Errorf("Wrong match. expect: the deleted row is unchanged, got name: %s", res.Name)
	}
}

func Test_PoppyDelete(t *testing.T) {
	created := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)
	first := time.Date(2023, time.February, 16, 0, 0, 0, 0, time.UTC)
	second := time.Date(2023, time.February, 17, 0, 0, 0, 0, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	id := uuid.FromStringOrNil("a6000000-0000-4000-8000-000000000001")
	mockUtil.EXPECT().TimeNow().Return(&created)
	if err := h.PoppyCreate(ctx, &poppy.Poppy{
		Identity:     commonidentity.Identity{ID: id, CustomerID: uuid.FromStringOrNil("c6000000-0000-4000-8000-000000000001")},
		Slug:         "db-delete",
		Status:       poppy.StatusActive,
		DomainStatus: poppy.DomainStatusUnverified,
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockUtil.EXPECT().TimeNow().Return(&first)
	if err := h.PoppyDelete(ctx, id); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// a second delete keeps the first deletion time
	mockUtil.EXPECT().TimeNow().Return(&second)
	if err := h.PoppyDelete(ctx, id); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.PoppyGet(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.TMDelete == nil || !res.TMDelete.Equal(first) {
		t.Errorf("Wrong match. expect: %v, got: %v", first, res.TMDelete)
	}
}

func Test_PoppyGet_notFound(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, _ := newPoppyTestHandler(mc)

	if _, err := h.PoppyGet(context.Background(), uuid.FromStringOrNil("a7000000-0000-4000-8000-0000000000ff")); err != ErrNotFound {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}
}

func Test_PoppyGetFresh(t *testing.T) {
	created := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	h := &handler{utilHandler: mockUtil, db: dbTest, cache: mockCache}
	ctx := context.Background()

	id := uuid.FromStringOrNil("a9100000-0000-4000-8000-000000000001")
	mockCache.EXPECT().PoppySet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockCache.EXPECT().PoppyGet(gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("miss")).AnyTimes()
	mockUtil.EXPECT().TimeNow().Return(&created)
	if err := h.PoppyCreate(ctx, &poppy.Poppy{
		Identity: commonidentity.Identity{ID: id, CustomerID: uuid.FromStringOrNil("c6000000-0000-4000-8000-000000000001")},
		Name:     "fresh",
		Slug:     "db-get-fresh",
		Status:   poppy.StatusActive,
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the cache holds an old value: the read ignores it and writes the database value to the cache
	mockCache2 := cachehandler.NewMockCacheHandler(mc)
	h.cache = mockCache2
	var cached *poppy.Poppy
	mockCache2.EXPECT().PoppySet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p *poppy.Poppy) error {
		cached = p
		return nil
	})

	res, err := h.PoppyGetFresh(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Name != "fresh" || cached == nil || cached.ID != id {
		t.Errorf("Wrong match. got: %+v, cached: %+v", res, cached)
	}

	// not found
	if _, err := h.PoppyGetFresh(ctx, uuid.FromStringOrNil("a9100000-0000-4000-8000-0000000000ff")); err != ErrNotFound {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}
}

func Test_PoppyUpdateDomainCheck(t *testing.T) {
	created := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)
	edited := time.Date(2023, time.February, 15, 4, 0, 0, 123456000, time.UTC)
	checkedAt := time.Date(2023, time.February, 15, 5, 0, 0, 0, time.UTC)
	written := time.Date(2023, time.February, 15, 5, 0, 1, 500000000, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	id := uuid.FromStringOrNil("a7000000-0000-4000-8000-000000000001")
	mockUtil.EXPECT().TimeNow().Return(&created)
	if err := h.PoppyCreate(ctx, &poppy.Poppy{
		Identity: commonidentity.Identity{ID: id, CustomerID: uuid.FromStringOrNil("c7000000-0000-4000-8000-000000000001")},
		Name:     "check",
		Slug:     "db-update-check",
		Status:   poppy.StatusActive,
		Domains:  []string{"example.com"},
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// never updated: tm_update is NULL, and the base is nil
	read, err := h.PoppyGetFresh(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if read.TMUpdate != nil {
		t.Fatalf("Wrong match. expect: nil tm_update, got: %v", read.TMUpdate)
	}

	// a base that does not match the NULL is not written
	wrongBase := created
	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err := h.PoppyUpdateDomainCheck(ctx, id, &wrongBase, poppy.DomainStatusVerified, &checkedAt)
	if err != nil || ok {
		t.Errorf("Wrong match. expect: not written, got: %v, %v", ok, err)
	}

	// the NULL base matches
	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err = h.PoppyUpdateDomainCheck(ctx, id, nil, poppy.DomainStatusVerified, &checkedAt)
	if err != nil || !ok {
		t.Fatalf("Wrong match. expect: written, got: %v, %v", ok, err)
	}
	res, err := h.PoppyGetFresh(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.DomainStatus != poppy.DomainStatusVerified || res.TMDomainCheck == nil || !res.TMDomainCheck.Equal(checkedAt) || res.TMUpdate == nil || !res.TMUpdate.Equal(written) {
		t.Errorf("Wrong match. got: %+v", res)
	}

	// the value read from the database is the base: it matches once, and a second use of the same base does not
	base := res.TMUpdate
	mockUtil.EXPECT().TimeNow().Return(&edited)
	ok, err = h.PoppyUpdateDomainCheck(ctx, id, base, poppy.DomainStatusFailed, &checkedAt)
	if err != nil || !ok {
		t.Fatalf("Wrong match. expect: written with the value read from the database, got: %v, %v", ok, err)
	}
	res, _ = h.PoppyGetFresh(ctx, id)
	if res.DomainStatus != poppy.DomainStatusFailed || res.TMUpdate == nil || !res.TMUpdate.Equal(edited) {
		t.Errorf("Wrong match. got: %+v", res)
	}

	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err = h.PoppyUpdateDomainCheck(ctx, id, base, poppy.DomainStatusVerified, &checkedAt)
	if err != nil || ok {
		t.Errorf("Wrong match. expect: a stale base is not written, got: %v, %v", ok, err)
	}
	res, _ = h.PoppyGetFresh(ctx, id)
	if res.DomainStatus != poppy.DomainStatusFailed {
		t.Errorf("Wrong match. expect: unchanged status, got: %s", res.DomainStatus)
	}

	// a nil base matches only a row that was never updated: this row has a tm_update now
	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err = h.PoppyUpdateDomainCheck(ctx, id, nil, poppy.DomainStatusVerified, &checkedAt)
	if err != nil || ok {
		t.Errorf("Wrong match. expect: a nil base does not match a row with tm_update, got: %v, %v", ok, err)
	}
	res, _ = h.PoppyGetFresh(ctx, id)
	if res.DomainStatus != poppy.DomainStatusFailed {
		t.Errorf("Wrong match. expect: unchanged status, got: %s", res.DomainStatus)
	}

	// a nil checked time clears tm_domain_check
	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err = h.PoppyUpdateDomainCheck(ctx, id, res.TMUpdate, poppy.DomainStatusUnverified, nil)
	if err != nil || !ok {
		t.Fatalf("Wrong match. expect: written, got: %v, %v", ok, err)
	}
	res, _ = h.PoppyGetFresh(ctx, id)
	if res.TMDomainCheck != nil || res.DomainStatus != poppy.DomainStatusUnverified {
		t.Errorf("Wrong match. got: %+v", res)
	}

	// a deleted poppy is not written
	deletedAt := time.Date(2023, time.February, 16, 0, 0, 0, 0, time.UTC)
	mockUtil.EXPECT().TimeNow().Return(&deletedAt)
	if err := h.PoppyDelete(ctx, id); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, _ = h.PoppyGetFresh(ctx, id)
	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err = h.PoppyUpdateDomainCheck(ctx, id, res.TMUpdate, poppy.DomainStatusVerified, &checkedAt)
	if err != nil || ok {
		t.Errorf("Wrong match. expect: a deleted poppy is not written, got: %v, %v", ok, err)
	}

	// an unknown id is not written
	mockUtil.EXPECT().TimeNow().Return(&written)
	ok, err = h.PoppyUpdateDomainCheck(ctx, uuid.FromStringOrNil("a7000000-0000-4000-8000-0000000000ff"), nil, poppy.DomainStatusVerified, &checkedAt)
	if err != nil || ok {
		t.Errorf("Wrong match. expect: not written, got: %v, %v", ok, err)
	}
}

func Test_PoppyListDomainCheckDue(t *testing.T) {
	now := time.Date(2023, time.March, 1, 12, 0, 0, 0, time.UTC)
	before := now.Add(-time.Hour)
	older := now.Add(-5 * time.Hour)
	recent := now.Add(-10 * time.Minute)
	boundary := before

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	customer := uuid.FromStringOrNil("c8000000-0000-4000-8000-000000000001")
	create := func(n int, slug string, status poppy.Status, checked *time.Time, createdAt time.Time) uuid.UUID {
		id := uuid.FromStringOrNil(fmt.Sprintf("a8000000-0000-4000-8000-%012d", n))
		mockUtil.EXPECT().TimeNow().Return(&createdAt)
		if err := h.PoppyCreate(ctx, &poppy.Poppy{
			Identity:      commonidentity.Identity{ID: id, CustomerID: customer},
			Name:          slug,
			Slug:          slug,
			Status:        status,
			DomainStatus:  poppy.DomainStatusVerified,
			TMDomainCheck: checked,
		}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		return id
	}

	tmCreate := time.Date(2023, time.February, 1, 0, 0, 0, 0, time.UTC)
	idNever := create(1, "due-never", poppy.StatusActive, nil, tmCreate.Add(2*time.Second))
	idNever2 := create(2, "due-never-2", poppy.StatusActive, nil, tmCreate.Add(1*time.Second))
	idOlder := create(3, "due-older", poppy.StatusActive, &older, tmCreate)
	idRecent := create(4, "due-recent", poppy.StatusActive, &recent, tmCreate)
	idBoundary := create(5, "due-boundary", poppy.StatusActive, &boundary, tmCreate)
	idInactive := create(6, "due-inactive", poppy.StatusInactive, nil, tmCreate)
	idDeleted := create(7, "due-deleted", poppy.StatusActive, nil, tmCreate)
	deletedAt := tmCreate.Add(time.Hour)
	mockUtil.EXPECT().TimeNow().Return(&deletedAt)
	if err := h.PoppyDelete(ctx, idDeleted); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.PoppyListDomainCheckDue(ctx, &before, 100)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// only the rows of this test, in the order: never checked (oldest created first), then the oldest check
	mine := map[uuid.UUID]bool{idNever: true, idNever2: true, idOlder: true, idRecent: true, idBoundary: true, idInactive: true, idDeleted: true}
	got := []uuid.UUID{}
	for _, p := range res {
		if mine[p.ID] {
			got = append(got, p.ID)
		}
	}
	expect := []uuid.UUID{idNever2, idNever, idOlder}
	if !reflect.DeepEqual(got, expect) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, got)
	}

	// the limit
	res, err = h.PoppyListDomainCheckDue(ctx, &before, 1)
	if err != nil || len(res) != 1 {
		t.Errorf("Wrong match. expect: 1 row, got: %d, %v", len(res), err)
	}
}

func Test_PoppyGetActiveByID(t *testing.T) {
	now := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)

	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockUtil := newPoppyTestHandler(mc)
	ctx := context.Background()

	customerID := uuid.FromStringOrNil("c9100000-0000-4000-8000-000000000001")
	create := func(id string, slug string, status poppy.Status) uuid.UUID {
		p := &poppy.Poppy{
			Identity:     commonidentity.Identity{ID: uuid.FromStringOrNil(id), CustomerID: customerID},
			Slug:         slug,
			Status:       status,
			DomainStatus: poppy.DomainStatusUnverified,
		}
		mockUtil.EXPECT().TimeNow().Return(&now)
		if err := h.PoppyCreate(ctx, p); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		return p.ID
	}

	activeID := create("e9100000-0000-4000-8000-000000000001", "db-id-active", poppy.StatusActive)
	inactiveID := create("e9100000-0000-4000-8000-000000000002", "db-id-inactive", poppy.StatusInactive)
	deletedID := create("e9100000-0000-4000-8000-000000000003", "db-id-deleted", poppy.StatusActive)
	mockUtil.EXPECT().TimeNow().Return(&now)
	if err := h.PoppyDelete(ctx, deletedID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	// a slug shaped like a uuid is a slug, not an id
	uuidSlug := "e9100000-0000-4000-8000-0000000000ff"
	create("e9100000-0000-4000-8000-000000000004", uuidSlug, poppy.StatusActive)

	// the lookup neither reads nor writes the cache
	noCache := &handler{utilHandler: mockUtil, db: dbTest, cache: cachehandler.NewMockCacheHandler(mc)}

	res, err := noCache.PoppyGetActiveByID(ctx, activeID)
	if err != nil || res.ID != activeID || res.Slug != "db-id-active" {
		t.Errorf("Wrong match. expect: the active poppy, got: %+v, err: %v", res, err)
	}

	for name, id := range map[string]uuid.UUID{
		"inactive":       inactiveID,
		"deleted":        deletedID,
		"unknown":        uuid.FromStringOrNil("e9100000-0000-4000-8000-0000000000aa"),
		"slug of a uuid": uuid.FromStringOrNil(uuidSlug),
	} {
		if _, err := noCache.PoppyGetActiveByID(ctx, id); err != ErrNotFound {
			t.Errorf("Wrong match. case: %s, expect: %v, got: %v", name, ErrNotFound, err)
		}
	}
}
