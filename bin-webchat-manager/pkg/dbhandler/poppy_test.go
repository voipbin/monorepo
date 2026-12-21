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
