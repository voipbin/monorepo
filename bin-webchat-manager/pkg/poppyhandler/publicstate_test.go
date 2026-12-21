package poppyhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

func testNow() time.Time {
	return time.Date(2023, time.March, 1, 12, 0, 0, 0, time.UTC)
}

func Test_PublicState(t *testing.T) {
	ago := func(d time.Duration) *time.Time {
		v := testNow().Add(-d)
		return &v
	}
	future := testNow().Add(time.Second)

	tests := []struct {
		name string

		poppy    func(p *poppy.Poppy)
		noIssuer bool

		expectServing bool
		expectReason  poppy.PublicStateReason
	}{
		{name: "verified and fresh", poppy: func(p *poppy.Poppy) { p.TMDomainCheck = ago(10 * time.Minute) }, expectServing: true},
		{name: "verified at the edge of the validity", poppy: func(p *poppy.Poppy) { p.TMDomainCheck = ago(3 * time.Hour) }, expectServing: true},
		{name: "verified just after the validity", poppy: func(p *poppy.Poppy) { p.TMDomainCheck = ago(3*time.Hour + time.Second) }, expectReason: poppy.PublicStateReasonVerificationStale},
		{name: "verified without a check time", poppy: func(p *poppy.Poppy) { p.TMDomainCheck = nil }, expectReason: poppy.PublicStateReasonVerificationStale},
		{name: "verified with a check time in the future", poppy: func(p *poppy.Poppy) { p.TMDomainCheck = &future }, expectReason: poppy.PublicStateReasonVerificationStale},
		{name: "unverified", poppy: func(p *poppy.Poppy) {
			p.DomainStatus = poppy.DomainStatusUnverified
			p.TMDomainCheck = ago(time.Minute)
		}, expectReason: poppy.PublicStateReasonNotVerified},
		{name: "failed", poppy: func(p *poppy.Poppy) { p.DomainStatus = poppy.DomainStatusFailed; p.TMDomainCheck = ago(time.Minute) }, expectReason: poppy.PublicStateReasonVerificationFailed},
		{name: "unknown status is not verified", poppy: func(p *poppy.Poppy) { p.DomainStatus = "other"; p.TMDomainCheck = ago(time.Minute) }, expectReason: poppy.PublicStateReasonNotVerified},
		{name: "no domains", poppy: func(p *poppy.Poppy) { p.Domains = []string{}; p.TMDomainCheck = ago(time.Minute) }, expectReason: poppy.PublicStateReasonNoDomains},
		{name: "issuer unavailable wins over the others", noIssuer: true, poppy: func(p *poppy.Poppy) { p.Domains = []string{}; p.TMDomainCheck = ago(time.Minute) }, expectReason: poppy.PublicStateReasonIssuerUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, mockUtil := newTestHandler(mc)
			ctx := context.Background()

			if tt.noIssuer {
				h.issuerBase = ""
			}

			now := testNow()
			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

			p := testPoppy()
			tt.poppy(p)
			mockDB.EXPECT().PoppyGetActiveBySlug(ctx, "acme-support").Return(p, nil)

			res, err := h.PublicState(ctx, "acme-support")
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if res.Serving != tt.expectServing || res.Reason != tt.expectReason {
				t.Errorf("Wrong match. expect: %v %q, got: %v %q", tt.expectServing, tt.expectReason, res.Serving, res.Reason)
			}

			if tt.expectServing {
				if res.Poppy != p || res.Issuer != "https://api.example.net/poppies/acme-support" || res.ConversationEndpoint != "https://api.example.net/poppies/acme-support/conversations" {
					t.Errorf("Wrong match. got: %+v", res)
				}
				return
			}
			if res.Poppy != nil || res.Issuer != "" || res.ConversationEndpoint != "" {
				t.Errorf("Wrong match. a poppy that is not served exposes nothing. got: %+v", res)
			}
		})
	}
}

func Test_PublicState_notFound(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, _ := newTestHandler(mc)
	ctx := context.Background()

	// an unknown, inactive or deleted slug
	mockDB.EXPECT().PoppyGetActiveBySlug(ctx, "unknown-slug").Return(nil, dbhandler.ErrNotFound)
	if _, err := h.PublicState(ctx, "unknown-slug"); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
	}

	// a malformed slug never reaches the database
	for _, slug := range []string{"", "Acme", "ab", "-abc", "abc-", "a b c", "acme/support"} {
		if _, err := h.PublicState(ctx, slug); !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("Wrong match. slug: %q, expect: %v, got: %v", slug, dbhandler.ErrNotFound, err)
		}
	}

	// a database error is returned as it is
	expectErr := errors.New("connection refused")
	mockDB.EXPECT().PoppyGetActiveBySlug(ctx, "acme-support").Return(nil, expectErr)
	if _, err := h.PublicState(ctx, "acme-support"); !errors.Is(err, expectErr) {
		t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
	}
}
