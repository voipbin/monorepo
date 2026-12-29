package dbhandler

import (
	"context"
	"testing"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/alicebob/miniredis/v2"

	_ "github.com/mattn/go-sqlite3"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-registrar-manager/pkg/cachehandler"
)

func insertTestContact(t *testing.T, id string, endpoint string) {
	t.Helper()

	if _, err := dbTest.Exec(
		"insert into ps_contacts(id, uri, expiration_time, qualify_frequency, outbound_proxy, path, user_agent, qualify_timeout, reg_server, authenticate_qualify, via_addr, via_port, call_id, endpoint, prune_on_boot) values(?, 'sip:test@1.2.3.4:5060', 1613498199, 0, '', '', 'test-ua', 3.0, 'reg-server', 'no', '1.2.3.4', 5060, 'call-id', ?, 'no')",
		id, endpoint,
	); err != nil {
		t.Fatalf("could not insert the test contact. err: %v", err)
	}
}

func countContactsByEndpoint(t *testing.T, endpoint string) int {
	t.Helper()

	var count int
	if err := dbTest.QueryRow("select count(*) from ps_contacts where endpoint = ?", endpoint).Scan(&count); err != nil {
		t.Fatalf("could not count the contacts. err: %v", err)
	}
	return count
}

func Test_AstContactDeleteByEndpoint(t *testing.T) {
	resetTestTables(t)

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockCache := cachehandler.NewMockCacheHandler(mc)

	h := handler{
		utilHandler: mockUtil,
		db:          dbTest,
		cache:       mockCache,
	}

	ctx := context.Background()

	targetEndpoint := "1001@old-realm-uuid.registrar.voipbin.net"
	otherEndpoint := "1002@keep-realm.registrar.voipbin.net"

	insertTestContact(t, "contact-1", targetEndpoint)
	insertTestContact(t, "contact-2", targetEndpoint)
	insertTestContact(t, "contact-3", otherEndpoint)

	// deletes ALL rows of the endpoint. The cache mock has no expectation: the
	// contacts are not cached, so any cache call fails the test.
	if err := h.AstContactDeleteByEndpoint(ctx, targetEndpoint); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if count := countContactsByEndpoint(t, targetEndpoint); count != 0 {
		t.Errorf("Wrong match. expect: 0, got: %d", count)
	}

	// other endpoints are untouched
	if count := countContactsByEndpoint(t, otherEndpoint); count != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d", count)
	}

	// deleting a non-existent endpoint is a no-op (idempotent re-run)
	if err := h.AstContactDeleteByEndpoint(ctx, "nobody@nowhere.registrar.voipbin.net"); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// newFreshnessHandler returns a handler on the test database and a working cache,
// so that a cached read would be served stale.
func newFreshnessHandler(t *testing.T) *handler {
	t.Helper()
	resetTestTables(t)
	mr := miniredis.RunT(t)
	cache := cachehandler.NewHandler(mr.Addr(), "", 0)
	if err := cache.Connect(); err != nil {
		t.Fatalf("could not connect the cache. err: %v", err)
	}
	return &handler{db: dbTest, cache: cache}
}

// A contact replaced in ps_contacts is returned by the next read, with no refresh call in between.
func Test_AstContactGetsByEndpoint_replacedContact(t *testing.T) {
	h := newFreshnessHandler(t)
	ctx := context.Background()
	endpoint := "1001@replaced.example.test"

	insertTestContact(t, "old-contact", endpoint)
	insertTestContact(t, "other-contact", "1002@replaced.example.test")
	res, err := h.AstContactGetsByEndpoint(ctx, endpoint)
	if err != nil || len(res) != 1 || res[0].ID != "old-contact" {
		t.Fatalf("Wrong match. expect: old-contact, got: %v, err: %v", res, err)
	}

	if _, err := dbTest.Exec("delete from ps_contacts where id = ?", "old-contact"); err != nil {
		t.Fatalf("could not delete the contact. err: %v", err)
	}
	insertTestContact(t, "new-contact", endpoint)

	res, err = h.AstContactGetsByEndpoint(ctx, endpoint)
	if err != nil || len(res) != 1 || res[0].ID != "new-contact" || res[0].Endpoint != endpoint {
		t.Errorf("Wrong match. expect: new-contact, got: %v, err: %v", res, err)
	}
}

// A registration made right after an empty read is returned by the next read.
func Test_AstContactGetsByEndpoint_registerAfterEmpty(t *testing.T) {
	h := newFreshnessHandler(t)
	ctx := context.Background()
	endpoint := "1001@empty.example.test"

	res, err := h.AstContactGetsByEndpoint(ctx, endpoint)
	if err != nil || len(res) != 0 {
		t.Fatalf("Wrong match. expect: no contact, got: %v, err: %v", res, err)
	}

	insertTestContact(t, "first-contact", endpoint)

	res, err = h.AstContactGetsByEndpoint(ctx, endpoint)
	if err != nil || len(res) != 1 || res[0].ID != "first-contact" {
		t.Errorf("Wrong match. expect: first-contact, got: %v, err: %v", res, err)
	}
}
