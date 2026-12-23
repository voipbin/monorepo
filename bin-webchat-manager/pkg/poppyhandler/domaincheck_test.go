package poppyhandler

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/domaincheckhandler"
)

const testIssuer = "https://api.example.net/poppies/a1000000-0000-4000-8000-000000000001"

func checkPoppy(domains ...string) *poppy.Poppy {
	updated := testNow().Add(-48 * time.Hour)

	p := testPoppy()
	p.Domains = domains
	p.OrganizationName = "Acme Inc"
	p.AgentDescription = "Order help"
	p.DomainStatus = poppy.DomainStatusUnverified
	p.TMUpdate = &updated

	return p
}

// mockCheck returns the mock of the domain checker of the test handler.
func mockCheck(h *poppyHandler) *domaincheckhandler.MockDomainCheckHandler {
	return h.domainCheck.(*domaincheckhandler.MockDomainCheckHandler)
}

// expectCheck expects one Check call for the domain: the expected documents have to be the generated ones.
func expectCheck(t *testing.T, h *poppyHandler, p *poppy.Poppy, domain string, verified bool) *gomock.Call {
	t.Helper()

	issuer := poppy.Issuer("https://api.example.net", p.ID)
	expectPoppyJSON, _ := poppy.BuildPoppyJSON(p, domain, issuer)
	expectResource, _ := poppy.BuildProtectedResource(domain, issuer)

	reason := poppy.CheckReasonOK
	if !verified {
		reason = poppy.CheckReasonMismatch
	}

	return mockCheck(h).EXPECT().Check(gomock.Any(), domain, expectPoppyJSON, expectResource).Return(&poppy.DomainCheck{
		Domain:                      domain,
		Verified:                    verified,
		PoppyJSONCheck:              poppy.DocumentCheck{Verified: verified, Reason: reason},
		OAuthProtectedResourceCheck: poppy.DocumentCheck{Verified: true, Reason: poppy.CheckReasonOK},
	})
}

func Test_DomainCheck(t *testing.T) {
	tests := []struct {
		name string

		domains   []string
		verified  map[string]bool
		lastCheck *time.Duration // age of the last check

		expectStatus poppy.DomainStatus
	}{
		{name: "all domains pass", domains: []string{"example.com", "shop.example.com"}, verified: map[string]bool{"example.com": true, "shop.example.com": true}, expectStatus: poppy.DomainStatusVerified},
		{name: "one domain fails", domains: []string{"example.com", "shop.example.com"}, verified: map[string]bool{"example.com": true, "shop.example.com": false}, expectStatus: poppy.DomainStatusFailed},
		{name: "every domain fails", domains: []string{"example.com"}, verified: map[string]bool{"example.com": false}, expectStatus: poppy.DomainStatusFailed},
		{name: "no domains is unverified and nothing is fetched", domains: []string{}, verified: map[string]bool{}, expectStatus: poppy.DomainStatusUnverified},
		{name: "a check that is old enough", domains: []string{"example.com"}, verified: map[string]bool{"example.com": true}, lastCheck: durationPtr(30 * time.Second), expectStatus: poppy.DomainStatusVerified},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, mockUtil := newTestHandler(mc)
			ctx := context.Background()

			now := testNow()
			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

			p := checkPoppy(tt.domains...)
			if tt.lastCheck != nil {
				v := now.Add(-*tt.lastCheck)
				p.TMDomainCheck = &v
			}
			stored := *p
			stored.DomainStatus = tt.expectStatus
			stored.TMDomainCheck = &now

			mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
			for _, d := range tt.domains {
				expectCheck(t, h, p, d, tt.verified[d])
			}
			mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, tt.expectStatus, &now).Return(true, nil)
			mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(&stored, nil)

			res, err := h.DomainCheck(ctx, testCustomerID, testPoppyID)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if res.Poppy != &stored || len(res.Domains) != len(tt.domains) {
				t.Fatalf("Wrong match. got: %+v", res)
			}
			// the results are in the stored order of the domains
			for i, d := range tt.domains {
				if res.Domains[i].Domain != d || res.Domains[i].Verified != tt.verified[d] {
					t.Errorf("Wrong match. index: %d, got: %+v", i, res.Domains[i])
				}
			}
		})
	}
}

func durationPtr(d time.Duration) *time.Duration { return &d }

func Test_DomainCheck_rejected(t *testing.T) {
	tests := []struct {
		name string

		customerID uuid.UUID
		poppy      func(p *poppy.Poppy)
		noIssuer   bool
		busy       bool

		expectReason string
		expectStatus int
		expectNotFnd bool
	}{
		{name: "issuer unavailable", customerID: testCustomerID, noIssuer: true, expectReason: reasonIssuerUnavailable, expectStatus: 409},
		{name: "checked a moment ago", customerID: testCustomerID, poppy: func(p *poppy.Poppy) { v := testNow().Add(-29 * time.Second); p.TMDomainCheck = &v }, expectReason: reasonDomainCheckTooFrequent, expectStatus: 429},
		{name: "all on-demand slots are taken", customerID: testCustomerID, busy: true, expectReason: reasonDomainCheckBusy, expectStatus: 429},
		{name: "another customer is not found", customerID: testOtherID, expectNotFnd: true},
		{name: "deleted poppy is not found", customerID: testCustomerID, poppy: func(p *poppy.Poppy) { v := testNow(); p.TMDelete = &v }, expectNotFnd: true},
		{name: "customer id is required", customerID: uuid.Nil, expectReason: reasonCustomerRequired, expectStatus: 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			h, mockDB, mockUtil := newTestHandler(mc)
			ctx := context.Background()

			now := testNow()
			mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

			if tt.noIssuer {
				h.issuerBase = ""
			}
			if tt.busy {
				for i := 0; i < cap(h.checkSlots); i++ {
					h.checkSlots <- struct{}{}
				}
			}

			p := checkPoppy("example.com")
			if tt.poppy != nil {
				tt.poppy(p)
			}
			if tt.customerID != uuid.Nil {
				mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
			}

			// nothing is fetched and nothing is written
			res, err := h.DomainCheck(ctx, tt.customerID, testPoppyID)
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %+v", res)
			}
			if tt.expectNotFnd {
				if !errors.Is(err, dbhandler.ErrNotFound) {
					t.Errorf("Wrong match. expect: %v, got: %v", dbhandler.ErrNotFound, err)
				}
				return
			}
			assertReason(t, err, tt.expectReason, tt.expectStatus)
		})
	}
}

func Test_DomainCheck_superseded(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	now := testNow()
	mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

	p := checkPoppy("example.com")
	mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
	expectCheck(t, h, p, "example.com", true)

	// the poppy was edited while it was checked: the result is not written and the caller is told
	mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, poppy.DomainStatusVerified, &now).Return(false, nil)

	res, err := h.DomainCheck(ctx, testCustomerID, testPoppyID)
	if res != nil {
		t.Errorf("Wrong match. a discarded check must not return a result: %+v", res)
	}
	assertReason(t, err, reasonDomainCheckSuperseded, 409)

	// the slot is free again
	if len(h.checkSlots) != 0 {
		t.Errorf("Wrong match. the slot was not released")
	}
}

func Test_DomainCheck_dbErrors(t *testing.T) {
	expectErr := errors.New("connection refused")

	t.Run("read fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, _ := newTestHandler(mc)
		ctx := context.Background()

		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(nil, expectErr)
		if _, err := h.DomainCheck(ctx, testCustomerID, testPoppyID); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
	})

	t.Run("write fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, mockUtil := newTestHandler(mc)
		ctx := context.Background()

		now := testNow()
		mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

		p := checkPoppy("example.com")
		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
		expectCheck(t, h, p, "example.com", true)
		mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, poppy.DomainStatusVerified, &now).Return(false, expectErr)

		if _, err := h.DomainCheck(ctx, testCustomerID, testPoppyID); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
	})

	t.Run("re-read after the write fails", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, mockUtil := newTestHandler(mc)
		ctx := context.Background()

		now := testNow()
		mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

		p := checkPoppy("example.com")
		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil)
		expectCheck(t, h, p, "example.com", true)
		mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, poppy.DomainStatusVerified, &now).Return(true, nil)
		mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(nil, expectErr)

		if _, err := h.DomainCheck(ctx, testCustomerID, testPoppyID); !errors.Is(err, expectErr) {
			t.Errorf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
	})
}

// Test_DomainCheck_parallel runs the checks of the domains at the same time and keeps the stored order.
func Test_DomainCheck_parallel(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	now := testNow()
	mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

	domains := []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}
	p := checkPoppy(domains...)

	// every call waits for the other three: it only returns when the checks run in parallel
	var wg sync.WaitGroup
	wg.Add(len(domains))
	mockCheck(h).EXPECT().Check(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, domain string, _ []byte, _ []byte) *poppy.DomainCheck {
			wg.Done()
			wg.Wait()
			return &poppy.DomainCheck{Domain: domain, Verified: true}
		}).Times(len(domains))

	mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil).Times(2)
	mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, poppy.DomainStatusVerified, &now).Return(true, nil)

	res, err := h.DomainCheck(ctx, testCustomerID, testPoppyID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for i, d := range domains {
		if res.Domains[i].Domain != d {
			t.Errorf("Wrong match. index: %d, expect: %s, got: %s", i, d, res.Domains[i].Domain)
		}
	}
}

func Test_DomainCheckRun(t *testing.T) {
	t.Run("checks every due poppy and continues after a failure", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, mockUtil := newTestHandler(mc)
		ctx := context.Background()

		now := testNow()
		mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

		withDomain := checkPoppy("example.com")
		withDomain.ID = uuid.FromStringOrNil("a1000000-0000-4000-8000-0000000000a1")
		noDomain := checkPoppy()
		noDomain.ID = uuid.FromStringOrNil("a1000000-0000-4000-8000-0000000000a2")
		discarded := checkPoppy("example.org")
		discarded.ID = uuid.FromStringOrNil("a1000000-0000-4000-8000-0000000000a3")
		failing := checkPoppy("example.net")
		failing.ID = uuid.FromStringOrNil("a1000000-0000-4000-8000-0000000000a4")

		before := now.Add(-time.Hour)
		mockDB.EXPECT().PoppyListDomainCheckDue(ctx, &before, domainCheckBatchSize).Return([]*poppy.Poppy{failing, noDomain, discarded, withDomain}, nil)

		// the poppy that fails to be written does not stop the others
		expectCheck(t, h, failing, "example.net", true)
		mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), failing.ID, failing.TMUpdate, poppy.DomainStatusVerified, &now).Return(false, errors.New("connection refused"))

		// a poppy without domains is written as unverified with the check time, and is not fetched
		mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), noDomain.ID, noDomain.TMUpdate, poppy.DomainStatusUnverified, &now).Return(true, nil)

		// a result that is discarded is not an error
		expectCheck(t, h, discarded, "example.org", false)
		mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), discarded.ID, discarded.TMUpdate, poppy.DomainStatusFailed, &now).Return(false, nil)

		expectCheck(t, h, withDomain, "example.com", true)
		mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), withDomain.ID, withDomain.TMUpdate, poppy.DomainStatusVerified, &now).Return(true, nil)

		h.DomainCheckRun(ctx)
	})

	t.Run("does nothing when the issuer is unavailable", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, _, _ := newTestHandler(mc)
		h.issuerBase = ""

		h.DomainCheckRun(context.Background())
	})

	t.Run("a list error ends the pass", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, mockUtil := newTestHandler(mc)
		ctx := context.Background()

		now := testNow()
		mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()
		mockDB.EXPECT().PoppyListDomainCheckDue(ctx, gomock.Any(), domainCheckBatchSize).Return(nil, errors.New("connection refused"))

		h.DomainCheckRun(ctx)
	})

	t.Run("a canceled context ends the pass", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		h, mockDB, mockUtil := newTestHandler(mc)

		now := testNow()
		mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		mockDB.EXPECT().PoppyListDomainCheckDue(gomock.Any(), gomock.Any(), domainCheckBatchSize).Return([]*poppy.Poppy{checkPoppy("example.com")}, nil)

		// no check and no write after the cancel
		h.DomainCheckRun(ctx)
	})
}

// Test_DomainCheck_futureCheckTime: a last check time in the future is not an age, so it does not limit the rate.
func Test_DomainCheck_futureCheckTime(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	now := testNow()
	mockUtil.EXPECT().TimeNow().Return(&now).AnyTimes()

	p := checkPoppy("example.com")
	future := now.Add(time.Hour)
	p.TMDomainCheck = &future

	mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil).Times(2)
	expectCheck(t, h, p, "example.com", true)
	mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, poppy.DomainStatusVerified, &now).Return(true, nil)

	if _, err := h.DomainCheck(ctx, testCustomerID, testPoppyID); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// Test_DomainCheck_checkTimeIsTheStart: the stored check time is the time the check started.
func Test_DomainCheck_checkTimeIsTheStart(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	h, mockDB, mockUtil := newTestHandler(mc)
	ctx := context.Background()

	start := testNow()
	end := start.Add(20 * time.Second)

	p := checkPoppy("example.com")
	mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(p, nil).Times(2)

	gomock.InOrder(
		mockUtil.EXPECT().TimeNow().Return(&start),
		expectCheck(t, h, p, "example.com", true).Do(func(_ context.Context, _ string, _ []byte, _ []byte) {}),
		mockUtil.EXPECT().TimeNow().Return(&end).AnyTimes(),
	)
	mockDB.EXPECT().PoppyUpdateDomainCheck(gomock.Any(), testPoppyID, p.TMUpdate, poppy.DomainStatusVerified, &start).Return(true, nil)

	if _, err := h.DomainCheck(ctx, testCustomerID, testPoppyID); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}
