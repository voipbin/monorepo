package poppyhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

func Test_DocumentsGenerate(t *testing.T) {
	const issuer = "https://api.example.net/poppies/a1000000-0000-4000-8000-000000000001"

	tests := []struct {
		name string

		customerID uuid.UUID
		domain     string
		poppy      func(p *poppy.Poppy)
		noIssuer   bool

		expectReason string
		expectStatus int
		expectNotFnd bool
	}{
		{name: "listed domain", customerID: testCustomerID, domain: "example.com"},
		{name: "domain in upper case is normalized", customerID: testCustomerID, domain: "EXAMPLE.com"},
		{name: "inactive poppy is allowed", customerID: testCustomerID, domain: "example.com", poppy: func(p *poppy.Poppy) { p.Status = poppy.StatusInactive }},
		{name: "domain that is not listed", customerID: testCustomerID, domain: "other.example.com", expectReason: reasonDomainNotFound, expectStatus: 400},
		{name: "domain with a port", customerID: testCustomerID, domain: "example.com:443", expectReason: reasonDomainNotFound, expectStatus: 400},
		{name: "empty domain", customerID: testCustomerID, domain: "", expectReason: reasonDomainNotFound, expectStatus: 400},
		{name: "issuer unavailable", customerID: testCustomerID, domain: "example.com", noIssuer: true, expectReason: reasonIssuerUnavailable, expectStatus: 409},
		{name: "another customer is not found", customerID: testOtherID, domain: "example.com", expectNotFnd: true},
		{name: "deleted poppy is not found", customerID: testCustomerID, domain: "example.com", poppy: func(p *poppy.Poppy) { now := testNow(); p.TMDelete = &now }, expectNotFnd: true},
		{name: "customer id is required", customerID: uuid.Nil, domain: "example.com", expectReason: reasonCustomerRequired, expectStatus: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			if tt.noIssuer {
				h.issuerBase = ""
			}

			p := testPoppy()
			p.OrganizationName = "Acme Inc"
			p.AgentDescription = "Order help"
			if tt.poppy != nil {
				tt.poppy(p)
			}
			if tt.customerID != uuid.Nil {
				mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
			}

			res, err := h.DocumentsGenerate(ctx, tt.customerID, testPoppyID, tt.domain)
			switch {
			case tt.expectNotFnd:
				if !errors.Is(err, dbhandler.ErrNotFound) {
					t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
				}
			case tt.expectReason != "":
				assertReason(t, err, tt.expectReason, tt.expectStatus)
			default:
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}

				expectPoppyJSON, _ := poppy.BuildPoppyJSON(p, "example.com", issuer)
				expectResource, _ := poppy.BuildProtectedResource("example.com", issuer)
				if res.Domain != "example.com" || res.PoppyJSON != string(expectPoppyJSON) || res.OAuthProtectedResource != string(expectResource) {
					t.Errorf("Wrong match. got: %+v", res)
				}
			}
		})
	}
}

func Test_PublicDocuments(t *testing.T) {
	tests := []struct {
		name string

		domain   string
		poppy    func(p *poppy.Poppy)
		noIssuer bool

		expectNotFnd bool
	}{
		{name: "unverified is served", domain: "example.com", poppy: func(p *poppy.Poppy) { p.DomainStatus = poppy.DomainStatusUnverified; p.TMDomainCheck = nil }},
		{name: "failed is served", domain: "example.com", poppy: func(p *poppy.Poppy) { p.DomainStatus = poppy.DomainStatusFailed }},
		{name: "stale verification is served", domain: "example.com", poppy: func(p *poppy.Poppy) {
			old := testNow().Add(-48 * time.Hour)
			p.DomainStatus, p.TMDomainCheck = poppy.DomainStatusVerified, &old
		}},
		{name: "domain in upper case is normalized", domain: "EXAMPLE.com"},
		{name: "domain that is not listed", domain: "other.example.com", expectNotFnd: true},
		{name: "domain with a trailing dot", domain: "example.com.", expectNotFnd: true},
		{name: "domain with a port", domain: "example.com:443", expectNotFnd: true},
		{name: "empty domain", domain: "", expectNotFnd: true},
		{name: "issuer unavailable", domain: "example.com", noIssuer: true, expectNotFnd: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			if tt.noIssuer {
				h.issuerBase = ""
			}

			p := testPoppy()
			p.OrganizationName = "Acme Inc"
			p.AgentDescription = "Order help"
			if tt.poppy != nil {
				tt.poppy(p)
			}
			mockDB.EXPECT().PoppyGetActiveByID(ctx, testPoppyID).Return(p, nil)

			res, err := h.PublicDocuments(ctx, testPoppyID, tt.domain)
			if tt.expectNotFnd {
				if res != nil || !errors.Is(err, dbhandler.ErrNotFound) {
					t.Errorf("Wrong match. expect: %v, got: %+v, %v", dbhandler.ErrNotFound, res, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			// the bytes are the ones the customer downloads
			mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
			owned, err := h.DocumentsGenerate(ctx, testCustomerID, testPoppyID, tt.domain)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if *res != *owned || res.PoppyJSON == "" || res.OAuthProtectedResource == "" {
				t.Errorf("Wrong match. expect: %+v, got: %+v", owned, res)
			}
		})
	}
}

func Test_PublicDocuments_lookupError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, _ := newTestHandler(mc)
	ctx := context.Background()

	// no row, inactive or deleted
	mockDB.EXPECT().PoppyGetActiveByID(ctx, testPoppyID).Return(nil, dbhandler.ErrNotFound)
	if _, err := h.PublicDocuments(ctx, testPoppyID, "example.com"); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
	}

	// a database error is not turned into not found
	expectErr := errors.New("connection refused")
	mockDB.EXPECT().PoppyGetActiveByID(ctx, testPoppyID).Return(nil, expectErr)
	if _, err := h.PublicDocuments(ctx, testPoppyID, "example.com"); !errors.Is(err, expectErr) || errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
	}
}
