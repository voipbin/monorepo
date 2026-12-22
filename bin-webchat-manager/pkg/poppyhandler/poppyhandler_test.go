package poppyhandler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/domaincheckhandler"
)

var (
	testCustomerID = uuid.FromStringOrNil("c1000000-0000-4000-8000-000000000001")
	testOtherID    = uuid.FromStringOrNil("c2000000-0000-4000-8000-000000000002")
	testPoppyID    = uuid.FromStringOrNil("a1000000-0000-4000-8000-000000000001")
	testFlowID     = uuid.FromStringOrNil("f1000000-0000-4000-8000-000000000001")
)

func newTestHandler(mc *gomock.Controller) (*poppyHandler, *dbhandler.MockDBHandler, *utilhandler.MockUtilHandler) {
	mockDB := dbhandler.NewMockDBHandler(mc)
	mockUtil := utilhandler.NewMockUtilHandler(mc)

	return &poppyHandler{
		utilHandler: mockUtil,
		db:          mockDB,
		domainCheck: domaincheckhandler.NewMockDomainCheckHandler(mc),
		issuerBase:  "https://api.example.net",
		checkSlots:  make(chan struct{}, domainCheckOnDemandSlots),
	}, mockDB, mockUtil
}

func testPoppy() *poppy.Poppy {
	return &poppy.Poppy{
		Identity:         commonidentity.Identity{ID: testPoppyID, CustomerID: testCustomerID},
		Name:             "Acme",
		Slug:             "acme-support",
		Status:           poppy.StatusActive,
		Domains:          []string{"example.com"},
		DomainStatus:     poppy.DomainStatusVerified,
		BlockedClientIDs: []string{},
	}
}

func assertReason(t *testing.T, err error, expectReason string, expectStatus int) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("Wrong match. expect: typed error %s, got: %v", expectReason, err)
	}
	if ve.Reason != expectReason {
		t.Errorf("Wrong match. expect reason: %s, got: %s", expectReason, ve.Reason)
	}
	if status := cerrors.HTTPStatusFor(ve.Status); status != expectStatus {
		t.Errorf("Wrong match. expect status: %d, got: %d", expectStatus, status)
	}
}

func Test_NewPoppyHandler(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockCheck := domaincheckhandler.NewMockDomainCheckHandler(mc)
	res := NewPoppyHandler(mockDB, mockCheck, nil, "https://api.example.net:443/")

	h, ok := res.(*poppyHandler)
	if !ok {
		t.Fatalf("Wrong type. got: %T", res)
	}
	if h.db != mockDB || h.utilHandler == nil || h.domainCheck != mockCheck || cap(h.checkSlots) != domainCheckOnDemandSlots {
		t.Errorf("handlers are not wired")
	}
	if h.issuerBase != "https://api.example.net" {
		t.Errorf("Wrong match. expect: the normalized base, got: %q", h.issuerBase)
	}
}

func Test_Create(t *testing.T) {
	tests := []struct {
		name string

		customerID uuid.UUID
		poppyName  string
		slug       string
		org        string
		desc       string
		domains    []string

		expectReason string
		expectStatus int
	}{
		{name: "normal", customerID: testCustomerID, poppyName: "Acme", slug: "acme-support", org: "Acme Inc", desc: "Support", domains: []string{"Example.com"}},
		{name: "no customer", customerID: uuid.Nil, poppyName: "Acme", slug: "acme-support", expectReason: reasonCustomerRequired, expectStatus: 400},
		{name: "slug too short", customerID: testCustomerID, poppyName: "Acme", slug: "ab", expectReason: reasonSlugInvalid, expectStatus: 400},
		{name: "slug uppercase", customerID: testCustomerID, poppyName: "Acme", slug: "Acme", expectReason: reasonSlugInvalid, expectStatus: 400},
		{name: "slug leading hyphen", customerID: testCustomerID, poppyName: "Acme", slug: "-acme", expectReason: reasonSlugInvalid, expectStatus: 400},
		{name: "slug reserved", customerID: testCustomerID, poppyName: "Acme", slug: "api", expectReason: reasonSlugReserved, expectStatus: 400},
		{name: "name empty", customerID: testCustomerID, poppyName: "  ", slug: "acme-support", expectReason: reasonNameInvalid, expectStatus: 400},
		{name: "name 256 runes", customerID: testCustomerID, poppyName: strings.Repeat("가", 256), slug: "acme-support", expectReason: reasonNameInvalid, expectStatus: 400},
		{name: "name 4-byte rune", customerID: testCustomerID, poppyName: "Acme \U0001F600", slug: "acme-support", expectReason: reasonNameInvalid, expectStatus: 400},
		{name: "organization too long", customerID: testCustomerID, poppyName: "Acme", slug: "acme-support", org: strings.Repeat("a", 256), expectReason: reasonOrganizationNameInvalid, expectStatus: 400},
		{name: "description 1025 runes", customerID: testCustomerID, poppyName: "Acme", slug: "acme-support", desc: strings.Repeat("가", 1025), expectReason: reasonAgentDescriptionInvalid, expectStatus: 400},
		{name: "description 1024 runes", customerID: testCustomerID, poppyName: "Acme", slug: "acme-support", desc: strings.Repeat("가", 1024)},
		{name: "domain with port", customerID: testCustomerID, poppyName: "Acme", slug: "acme-support", domains: []string{"example.com:443"}, expectReason: reasonDomainsInvalid, expectStatus: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, mockDB, mockUtil := newTestHandler(mc)
			ctx := context.Background()

			if tt.expectReason == "" {
				mockUtil.EXPECT().UUIDCreate().Return(testPoppyID)
				mockDB.EXPECT().PoppyCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, p *poppy.Poppy) error {
					if p.ID != testPoppyID || p.CustomerID != tt.customerID || p.Slug != tt.slug {
						t.Errorf("Wrong match. got: %+v", p)
					}
					if p.Status != poppy.StatusActive || p.DomainStatus != poppy.DomainStatusUnverified || p.TMDomainCheck != nil {
						t.Errorf("Wrong match. initial values: %+v", p)
					}
					if p.BlockedClientIDs == nil || len(p.BlockedClientIDs) != 0 || p.Domains == nil {
						t.Errorf("Wrong match. lists must be non-nil: %+v", p)
					}
					return nil
				})
				mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)
			}

			res, err := h.Create(ctx, tt.customerID, tt.poppyName, tt.slug, tt.org, tt.desc, tt.domains, testFlowID, uuid.Nil)
			if tt.expectReason != "" {
				assertReason(t, err, tt.expectReason, tt.expectStatus)
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res == nil {
				t.Errorf("Wrong match. expect: a poppy, got: nil")
			}
		})
	}
}

func Test_Create_lowercasesDomains(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	mockUtil.EXPECT().UUIDCreate().Return(testPoppyID)
	mockDB.EXPECT().PoppyCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, p *poppy.Poppy) error {
		if len(p.Domains) != 1 || p.Domains[0] != "example.com" {
			t.Errorf("Wrong match. expect: [example.com], got: %v", p.Domains)
		}
		return nil
	})
	mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)

	if _, err := h.Create(ctx, testCustomerID, "Acme", "acme-support", "", "", []string{"EXAMPLE.com"}, uuid.Nil, uuid.Nil); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_Create_duplicateSlug(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	mockUtil.EXPECT().UUIDCreate().Return(testPoppyID)
	mockDB.EXPECT().PoppyCreate(ctx, gomock.Any()).Return(errors.New("could not execute query. err: Error 1062 (23000): Duplicate entry 'acme-support' for key 'idx_webchat_poppies_slug'"))

	_, err := h.Create(ctx, testCustomerID, "Acme", "acme-support", "", "", nil, uuid.Nil, uuid.Nil)
	assertReason(t, err, reasonSlugAlreadyExists, 409)

	// the typed error must not carry the driver text, or IsErrDuplicate would match it downstream
	if dbhandler.IsErrDuplicate(err) {
		t.Errorf("Wrong match. the duplicate error must not wrap the driver error: %v", err)
	}
}

func Test_Create_dbError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	expectErr := errors.New("connection refused")
	mockUtil.EXPECT().UUIDCreate().Return(testPoppyID)
	mockDB.EXPECT().PoppyCreate(ctx, gomock.Any()).Return(expectErr)

	if _, err := h.Create(ctx, testCustomerID, "Acme", "acme-support", "", "", nil, uuid.Nil, uuid.Nil); !errors.Is(err, expectErr) {
		t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
	}
}

func Test_Create_getFails(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	mockUtil.EXPECT().UUIDCreate().Return(testPoppyID)
	mockDB.EXPECT().PoppyCreate(ctx, gomock.Any()).Return(nil)
	mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(nil, dbhandler.ErrNotFound)

	if _, err := h.Create(ctx, testCustomerID, "Acme", "acme-support", "", "", nil, uuid.Nil, uuid.Nil); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
	}
}

func Test_Get(t *testing.T) {
	deleted := time.Date(2023, time.February, 15, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name string

		customerID uuid.UUID
		stored     *poppy.Poppy
		dbErr      error

		expectErr    error
		expectReason string
	}{
		{name: "own poppy", customerID: testCustomerID, stored: testPoppy()},
		{name: "another customer is not found", customerID: testOtherID, stored: testPoppy(), expectErr: dbhandler.ErrNotFound},
		{
			name:       "deleted is not found",
			customerID: testCustomerID,
			stored: func() *poppy.Poppy {
				p := testPoppy()
				p.TMDelete = &deleted
				return p
			}(),
			expectErr: dbhandler.ErrNotFound,
		},
		{name: "missing id", customerID: testCustomerID, dbErr: dbhandler.ErrNotFound, expectErr: dbhandler.ErrNotFound},
		{name: "no customer", customerID: uuid.Nil, expectReason: reasonCustomerRequired},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			if tt.expectReason == "" {
				mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(tt.stored, tt.dbErr)
			}

			res, err := h.Get(ctx, tt.customerID, testPoppyID)
			if tt.expectReason != "" {
				assertReason(t, err, tt.expectReason, 400)
				return
			}
			if tt.expectErr != nil {
				if !errors.Is(err, tt.expectErr) || res != nil {
					t.Errorf("Wrong match. expect: %v, got: %v, res: %v", tt.expectErr, err, res)
				}
				return
			}
			if err != nil || res != tt.stored {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_GetBySlug(t *testing.T) {
	tests := []struct {
		name string
		slug string

		callDB   bool
		dbRes    *poppy.Poppy
		dbErr    error
		expectOK bool
	}{
		{name: "active", slug: "acme-support", callDB: true, dbRes: testPoppy(), expectOK: true},
		{name: "not found in db", slug: "acme-support", callDB: true, dbErr: dbhandler.ErrNotFound},
		{name: "uppercase never reaches the db", slug: "Acme-Support"},
		{name: "trailing space never reaches the db", slug: "acme-support "},
		{name: "empty never reaches the db", slug: ""},
		{name: "too long never reaches the db", slug: strings.Repeat("a", 64)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			if tt.callDB {
				mockDB.EXPECT().PoppyGetActiveBySlug(ctx, tt.slug).Return(tt.dbRes, tt.dbErr)
			}

			res, err := h.GetBySlug(ctx, tt.slug)
			if tt.expectOK {
				if err != nil || res != tt.dbRes {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}
			if !errors.Is(err, dbhandler.ErrNotFound) {
				t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
			}
		})
	}
}

func Test_GetBySlug_reservedSlugIsStillFound(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, _ := newTestHandler(mc)
	ctx := context.Background()

	// a later extension of the reserved list must not hide an existing slug
	p := testPoppy()
	p.Slug = "api"
	mockDB.EXPECT().PoppyGetActiveBySlug(ctx, "api").Return(p, nil)

	res, err := h.GetBySlug(ctx, "api")
	if err != nil || res != p {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_List(t *testing.T) {
	tests := []struct {
		name string

		size    uint64
		token   string
		filters map[poppy.Field]any

		expectSize   uint64
		expectToken  string
		expectReason string
	}{
		{
			name:        "normal",
			size:        10,
			filters:     map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID},
			expectSize:  10,
			expectToken: "",
		},
		{
			name:        "size zero uses the default",
			size:        0,
			filters:     map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID},
			expectSize:  100,
			expectToken: "",
		},
		{
			name:        "size above the maximum is clamped",
			size:        1000,
			filters:     map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID},
			expectSize:  100,
			expectToken: "",
		},
		{
			name:        "token is re-formatted",
			size:        10,
			token:       "2023-02-15T03:22:17.994000Z",
			filters:     map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID},
			expectSize:  10,
			expectToken: "2023-02-15T03:22:17.994000Z",
		},
		{
			name:        "deleted true from the caller is overridden",
			size:        10,
			filters:     map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID, poppy.FieldDeleted: true},
			expectSize:  10,
			expectToken: "",
		},
		{name: "no customer filter", size: 10, filters: map[poppy.Field]any{}, expectReason: reasonCustomerRequired},
		{name: "nil customer filter", size: 10, filters: map[poppy.Field]any{poppy.FieldCustomerID: uuid.Nil}, expectReason: reasonCustomerRequired},
		{name: "customer filter of the wrong type", size: 10, filters: map[poppy.Field]any{poppy.FieldCustomerID: 7.0}, expectReason: reasonCustomerRequired},
		{name: "nil filters", size: 10, filters: nil, expectReason: reasonCustomerRequired},
		{name: "malformed token", size: 10, token: "yesterday", filters: map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID}, expectReason: reasonPageTokenInvalid},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			var passed map[poppy.Field]any
			if tt.expectReason == "" {
				mockDB.EXPECT().PoppyList(ctx, tt.expectSize, tt.expectToken, gomock.Any()).DoAndReturn(
					func(_ context.Context, _ uint64, _ string, f map[poppy.Field]any) ([]*poppy.Poppy, error) {
						passed = f
						return []*poppy.Poppy{testPoppy()}, nil
					})
			}

			res, err := h.List(ctx, tt.size, tt.token, tt.filters)
			if tt.expectReason != "" {
				assertReason(t, err, tt.expectReason, 400)
				return
			}
			if err != nil || len(res) != 1 {
				t.Fatalf("Wrong match. expect: ok with 1 item, got: %v, %v", res, err)
			}
			if passed[poppy.FieldDeleted] != false || passed[poppy.FieldCustomerID] != testCustomerID {
				t.Errorf("Wrong match. filters passed to the db: %v", passed)
			}
			// the caller's map is not modified
			if tt.name == "deleted true from the caller is overridden" && tt.filters[poppy.FieldDeleted] != true {
				t.Errorf("Wrong match. the caller's filters were modified: %v", tt.filters)
			}
		})
	}
}

func Test_List_dbError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, _ := newTestHandler(mc)
	ctx := context.Background()

	expectErr := errors.New("connection refused")
	mockDB.EXPECT().PoppyList(ctx, uint64(10), "", gomock.Any()).Return(nil, expectErr)

	if _, err := h.List(ctx, 10, "", map[poppy.Field]any{poppy.FieldCustomerID: testCustomerID}); !errors.Is(err, expectErr) {
		t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
	}
}

func Test_Update(t *testing.T) {
	inactive := poppy.Status("inactive")
	unknown := poppy.Status("paused")
	blocked := []string{" client-a "}
	dupBlocked := []string{"a", "a"}
	empty := []string{}

	tests := []struct {
		name string

		old        func(p *poppy.Poppy)
		customerID uuid.UUID
		domains    []string
		status     *poppy.Status
		blocked    *[]string
		updName    string
		updOrg     string
		updDesc    string

		expectFields func(t *testing.T, f map[poppy.Field]any)
		expectReason string
		expectNoCall bool
	}{
		{
			name: "unchanged inputs write no input field and keep the verification", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				for _, k := range []poppy.Field{poppy.FieldName, poppy.FieldOrganizationName, poppy.FieldAgentDescription, poppy.FieldDomains, poppy.FieldDomainStatus, poppy.FieldTMDomainCheck, poppy.FieldStatus, poppy.FieldBlockedClientIDs} {
					if _, ok := f[k]; ok {
						t.Errorf("Wrong match. %s must not be written: %v", k, f)
					}
				}
				if _, ok := f[poppy.FieldSessionFlowID]; !ok {
					t.Errorf("Wrong match. the flow ids are always written: %v", f)
				}
				if _, ok := f[poppy.FieldMessageFlowID]; !ok {
					t.Errorf("Wrong match. the flow ids are always written: %v", f)
				}
			},
		},
		{
			name: "name change without an organization name resets the verification", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme 2",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldName] != "Acme 2" || f[poppy.FieldDomainStatus] != poppy.DomainStatusUnverified {
					t.Errorf("Wrong match. got: %v", f)
				}
				if _, ok := f[poppy.FieldStatus]; ok {
					t.Errorf("Wrong match. an omitted status must be kept: %v", f)
				}
				if _, ok := f[poppy.FieldBlockedClientIDs]; ok {
					t.Errorf("Wrong match. omitted blocked ids must be kept: %v", f)
				}
			},
		},
		{
			name: "name change with an organization name keeps the verification", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme 2", updOrg: "Acme Inc",
			old: func(p *poppy.Poppy) { p.OrganizationName = "Acme Inc" },
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldName] != "Acme 2" {
					t.Errorf("Wrong match. name: %v", f[poppy.FieldName])
				}
				if _, ok := f[poppy.FieldDomainStatus]; ok {
					t.Errorf("Wrong match. the document does not carry the name: %v", f)
				}
			},
		},
		{
			name: "organization name from empty to the name keeps the verification but is written", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", updOrg: "Acme",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldOrganizationName] != "Acme" {
					t.Errorf("Wrong match. organization name: %v", f[poppy.FieldOrganizationName])
				}
				if _, ok := f[poppy.FieldDomainStatus]; ok {
					t.Errorf("Wrong match. the effective value is the same: %v", f)
				}
			},
		},
		{
			name: "organization name change resets the verification", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", updOrg: "Acme Inc",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldOrganizationName] != "Acme Inc" || f[poppy.FieldDomainStatus] != poppy.DomainStatusUnverified {
					t.Errorf("Wrong match. got: %v", f)
				}
				if v, ok := f[poppy.FieldTMDomainCheck]; !ok || v != nil {
					t.Errorf("Wrong match. tm_domain_check: %v", v)
				}
			},
		},
		{
			name: "description change resets the verification", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", updDesc: "Order help",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldAgentDescription] != "Order help" || f[poppy.FieldDomainStatus] != poppy.DomainStatusUnverified {
					t.Errorf("Wrong match. got: %v", f)
				}
			},
		},
		{
			name: "description from empty to the fixed fallback text is written but keeps the verification", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", updDesc: poppy.FallbackAgentDescription,
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldAgentDescription] != poppy.FallbackAgentDescription {
					t.Errorf("Wrong match. description: %v", f[poppy.FieldAgentDescription])
				}
				if _, ok := f[poppy.FieldDomainStatus]; ok {
					t.Errorf("Wrong match. the effective value is the same: %v", f)
				}
			},
		},
		{
			name: "uppercase same domains are equal", customerID: testCustomerID, domains: []string{"EXAMPLE.com"}, updName: "Acme",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if _, ok := f[poppy.FieldDomainStatus]; ok {
					t.Errorf("Wrong match. the domain status must not be written: %v", f)
				}
				if _, ok := f[poppy.FieldDomains]; ok {
					t.Errorf("Wrong match. the domains must not be written: %v", f)
				}
			},
		},
		{
			name: "domains in another order are not written and keep the verification", customerID: testCustomerID, domains: []string{"shop.example.com", "example.com"}, updName: "Acme",
			old: func(p *poppy.Poppy) { p.Domains = []string{"example.com", "shop.example.com"} },
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if _, ok := f[poppy.FieldDomains]; ok {
					t.Errorf("Wrong match. the stored order stays: %v", f)
				}
				if _, ok := f[poppy.FieldDomainStatus]; ok {
					t.Errorf("Wrong match. the domain status must not be written: %v", f)
				}
			},
		},
		{
			name: "changed domains reset the verification", customerID: testCustomerID, domains: []string{"example.com", "shop.example.com"}, updName: "Acme",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldDomainStatus] != poppy.DomainStatusUnverified {
					t.Errorf("Wrong match. domain status: %v", f[poppy.FieldDomainStatus])
				}
				v, ok := f[poppy.FieldTMDomainCheck]
				if !ok || v != nil {
					t.Errorf("Wrong match. expect: tm_domain_check set to untyped nil, got: %v, present: %v", v, ok)
				}
			},
		},
		{
			name: "domains cleared reset the verification", customerID: testCustomerID, domains: nil, updName: "Acme",
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldDomainStatus] != poppy.DomainStatusUnverified {
					t.Errorf("Wrong match. domain status: %v", f[poppy.FieldDomainStatus])
				}
				d, ok := f[poppy.FieldDomains].([]string)
				if !ok || d == nil || len(d) != 0 {
					t.Errorf("Wrong match. expect: empty non-nil list, got: %#v", f[poppy.FieldDomains])
				}
			},
		},
		{
			name: "status and blocked ids are written when given", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", status: &inactive, blocked: &blocked,
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				if f[poppy.FieldStatus] != poppy.StatusInactive {
					t.Errorf("Wrong match. status: %v", f[poppy.FieldStatus])
				}
				ids, _ := f[poppy.FieldBlockedClientIDs].([]string)
				if len(ids) != 1 || ids[0] != "client-a" {
					t.Errorf("Wrong match. blocked ids: %#v", f[poppy.FieldBlockedClientIDs])
				}
			},
		},
		{
			name: "empty blocked list clears", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", blocked: &empty,
			expectFields: func(t *testing.T, f map[poppy.Field]any) {
				ids, ok := f[poppy.FieldBlockedClientIDs].([]string)
				if !ok || ids == nil || len(ids) != 0 {
					t.Errorf("Wrong match. blocked ids: %#v", f[poppy.FieldBlockedClientIDs])
				}
			},
		},
		{name: "another customer is not found", customerID: testOtherID, domains: []string{"example.com"}, updName: "Acme", expectNoCall: true},
		{name: "name empty", customerID: testCustomerID, domains: []string{"example.com"}, updName: " ", expectReason: reasonNameInvalid},
		{name: "invalid domain", customerID: testCustomerID, domains: []string{"https://example.com"}, updName: "Acme", expectReason: reasonDomainsInvalid},
		{name: "unknown status", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", status: &unknown, expectReason: reasonStatusInvalid},
		{name: "duplicate blocked ids", customerID: testCustomerID, domains: []string{"example.com"}, updName: "Acme", blocked: &dupBlocked, expectReason: reasonBlockedClientIDsInvalid},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			oldPoppy := testPoppy()
			if tt.old != nil {
				tt.old(oldPoppy)
			}
			mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(oldPoppy, nil)
			if tt.expectReason == "" && !tt.expectNoCall {
				mockDB.EXPECT().PoppyUpdate(ctx, testPoppyID, gomock.Any()).DoAndReturn(
					func(_ context.Context, _ uuid.UUID, f map[poppy.Field]any) error {
						tt.expectFields(t, f)
						if _, ok := f[poppy.FieldSlug]; ok {
							t.Errorf("Wrong match. the slug must never be written: %v", f)
						}
						if _, ok := f[poppy.FieldCustomerID]; ok {
							t.Errorf("Wrong match. the customer id must never be written: %v", f)
						}
						return nil
					})
				mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)
			}

			res, err := h.Update(ctx, tt.customerID, testPoppyID, tt.updName, tt.updOrg, tt.updDesc, tt.domains, uuid.Nil, uuid.Nil, tt.status, tt.blocked, poppy.SignInChange{})
			if tt.expectReason != "" {
				assertReason(t, err, tt.expectReason, 400)
				return
			}
			if tt.expectNoCall {
				if !errors.Is(err, dbhandler.ErrNotFound) {
					t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
				}
				return
			}
			if err != nil || res == nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_Update_lostRaceToDelete(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, _ := newTestHandler(mc)
	ctx := context.Background()

	deleted := time.Date(2023, time.February, 15, 0, 0, 0, 0, time.UTC)
	after := testPoppy()
	after.TMDelete = &deleted

	mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(testPoppy(), nil)
	mockDB.EXPECT().PoppyUpdate(ctx, testPoppyID, gomock.Any()).Return(nil)
	mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(after, nil)

	if _, err := h.Update(ctx, testCustomerID, testPoppyID, "Acme", "", "", []string{"example.com"}, uuid.Nil, uuid.Nil, nil, nil, poppy.SignInChange{}); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
	}
}

func Test_Update_dbErrors(t *testing.T) {
	expectErr := errors.New("connection refused")

	t.Run("update fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(testPoppy(), nil)
		mockDB.EXPECT().PoppyUpdate(ctx, testPoppyID, gomock.Any()).Return(expectErr)

		if _, err := h.Update(ctx, testCustomerID, testPoppyID, "Acme", "", "", []string{"example.com"}, uuid.Nil, uuid.Nil, nil, nil, poppy.SignInChange{}); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
	})

	t.Run("re-read fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(testPoppy(), nil)
		mockDB.EXPECT().PoppyUpdate(ctx, testPoppyID, gomock.Any()).Return(nil)
		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(nil, expectErr)

		if _, err := h.Update(ctx, testCustomerID, testPoppyID, "Acme", "", "", []string{"example.com"}, uuid.Nil, uuid.Nil, nil, nil, poppy.SignInChange{}); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
	})
}

func Test_Delete(t *testing.T) {
	deleted := time.Date(2023, time.February, 15, 0, 0, 0, 0, time.UTC)
	deletedPoppy := testPoppy()
	deletedPoppy.TMDelete = &deleted

	t.Run("own poppy returns the deleted record", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)
		mockDB.EXPECT().PoppyDelete(ctx, testPoppyID).Return(nil)
		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(deletedPoppy, nil)

		res, err := h.Delete(ctx, testCustomerID, testPoppyID)
		if err != nil || res == nil || res.TMDelete == nil {
			t.Errorf("Wrong match. expect: the deleted record, got: %v, %v", res, err)
		}
	})

	t.Run("another customer is not found and nothing is deleted", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)

		if _, err := h.Delete(ctx, testOtherID, testPoppyID); !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
		}
	})

	t.Run("a deleted poppy is not found: get, update and delete after delete", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(deletedPoppy, nil).Times(2)
		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(deletedPoppy, nil)

		if _, err := h.Get(ctx, testCustomerID, testPoppyID); !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("Wrong match. get after delete. expect: %v, got: %v", dbhandler.ErrNotFound, err)
		}
		if _, err := h.Update(ctx, testCustomerID, testPoppyID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, poppy.SignInChange{}); !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("Wrong match. update after delete. expect: %v, got: %v", dbhandler.ErrNotFound, err)
		}
		if _, err := h.Delete(ctx, testCustomerID, testPoppyID); !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("Wrong match. delete after delete. expect: %v, got: %v", dbhandler.ErrNotFound, err)
		}
	})

	t.Run("db errors", func(t *testing.T) {
		expectErr := errors.New("connection refused")

		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)
		mockDB.EXPECT().PoppyDelete(ctx, testPoppyID).Return(expectErr)
		if _, err := h.Delete(ctx, testCustomerID, testPoppyID); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}

		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)
		mockDB.EXPECT().PoppyDelete(ctx, testPoppyID).Return(nil)
		mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(nil, expectErr)
		if _, err := h.Delete(ctx, testCustomerID, testPoppyID); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
	})

	t.Run("no customer", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _, _ := newTestHandler(mc)

		_, err := h.Delete(context.Background(), uuid.Nil, testPoppyID)
		assertReason(t, err, reasonCustomerRequired, 400)
	})
}
