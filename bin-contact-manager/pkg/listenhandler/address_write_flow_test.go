package listenhandler

// Flow tests of the contact and address write routes against the real
// contacthandler and dbhandler (SQLite). Only the cache and the event publisher
// are mocks.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	sqlite3 "github.com/mattn/go-sqlite3"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-contact-manager/models/contact"
	"monorepo/bin-contact-manager/pkg/addresshandler"
	"monorepo/bin-contact-manager/pkg/cachehandler"
	"monorepo/bin-contact-manager/pkg/contacthandler"
	"monorepo/bin-contact-manager/pkg/dbhandler"
)

func init() {
	sql.Register("sqlite3_flow", &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			// the schema has generated columns that use json_extract
			return conn.RegisterFunc("json_extract", func(string, string) string { return "" }, true)
		},
	})
}

type flowEnv struct {
	t          *testing.T
	db         *sql.DB
	h          *listenHandler
	events     []string
	customerID uuid.UUID

	// afterAddressGet runs once, after the next address read. It stands for a
	// request that commits between the read and the write of another one.
	afterAddressGet func()
}

type hookedDB struct {
	dbhandler.DBHandler
	env *flowEnv
}

func (h hookedDB) AddressGet(ctx context.Context, customerID, id uuid.UUID) (*contact.Address, error) {
	res, err := h.DBHandler.AddressGet(ctx, customerID, id)
	if hook := h.env.afterAddressGet; hook != nil {
		h.env.afterAddressGet = nil
		hook()
	}
	return res, err
}

func newFlowEnv(t *testing.T) *flowEnv {
	t.Helper()

	db, err := sql.Open("sqlite3_flow", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	schema, err := os.ReadFile("../../scripts/database_scripts_test/contacts.sql")
	if err != nil {
		t.Fatalf("could not read the schema. err: %v", err)
	}
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatalf("could not create the schema. err: %v", err)
	}

	mc := gomock.NewController(t)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().ContactGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("no cache")).AnyTimes()
	mockCache.EXPECT().ContactSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockCache.EXPECT().ContactDelete(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	env := &flowEnv{t: t, db: db, customerID: uuid.Must(uuid.NewV4())}

	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, eventType string, _ any) { env.events = append(env.events, eventType) }).AnyTimes()
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, _ uuid.UUID, eventType string, _ any) {
			env.events = append(env.events, eventType)
		}).AnyTimes()

	dbh := dbhandler.NewHandler(db, mockCache)
	contactH := contacthandler.NewContactHandler(nil, hookedDB{DBHandler: dbh, env: env}, mockNotify, nil)
	env.h = &listenHandler{
		contactHandler: contactH,
		addressHandler: addresshandler.NewAddressHandler(dbh),
	}
	return env
}

func (e *flowEnv) request(method sock.RequestMethod, uri string, body any) *sock.Response {
	e.t.Helper()

	m := &sock.Request{URI: uri, Method: method}
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("could not marshal the body. err: %v", err)
		}
		m.Data = data
		m.DataType = "application/json"
	}
	res, err := e.h.processRequest(m)
	if err != nil {
		e.t.Fatalf("processRequest error: %v", err)
	}
	return res
}

func (e *flowEnv) count(table string) int {
	e.t.Helper()
	res := 0
	if err := e.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&res); err != nil {
		e.t.Fatalf("could not count %s. err: %v", table, err)
	}
	return res
}

type flowAddress map[string]any

func (e *flowEnv) createContact(addresses ...flowAddress) (*sock.Response, *contact.Contact) {
	e.t.Helper()
	res := e.request(sock.RequestMethodPost, "/v1/contacts", map[string]any{
		"customer_id": e.customerID,
		"first_name":  "a",
		"addresses":   addresses,
		"tag_ids":     []uuid.UUID{uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")},
	})
	c := &contact.Contact{}
	if res.StatusCode < 300 {
		if err := json.Unmarshal(res.Data, c); err != nil {
			e.t.Fatalf("could not unmarshal the contact. err: %v", err)
		}
	}
	return res, c
}

func (e *flowEnv) createUnresolved(target string) *contact.Address {
	e.t.Helper()
	res := e.request(sock.RequestMethodPost, "/v1/contact_addresses", map[string]any{
		"customer_id": e.customerID,
		"type":        "tel",
		"target":      target,
	})
	if res.StatusCode != 201 {
		e.t.Fatalf("unresolved create status: %d %s", res.StatusCode, res.Data)
	}
	a := &contact.Address{}
	if err := json.Unmarshal(res.Data, a); err != nil {
		e.t.Fatalf("could not unmarshal the address. err: %v", err)
	}
	return a
}

func (e *flowEnv) addressURI(id uuid.UUID, contactID uuid.UUID) string {
	return fmt.Sprintf("/v1/contact_addresses/%s?customer_id=%s&contact_id=%s", id, e.customerID, contactID)
}

// row returns the target, name, detail, primary flag and existence of an address row.
func (e *flowEnv) row(id uuid.UUID) (target, name, detail string, primary, found bool) {
	e.t.Helper()
	var n, d sql.NullString
	err := e.db.QueryRow("SELECT target, name, detail, is_primary FROM contact_addresses WHERE id = ?", id.Bytes()).Scan(&target, &n, &d, &primary)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", false, false
	}
	if err != nil {
		e.t.Fatalf("could not read the address. err: %v", err)
	}
	return target, n.String, d.String, primary, true
}

func wantStatus(t *testing.T, res *sock.Response, status int) {
	t.Helper()
	if res.StatusCode != status {
		t.Errorf("status: %d, want: %d, data: %s", res.StatusCode, status, res.Data)
	}
}

func wantReason(t *testing.T, res *sock.Response, status int, reason string) {
	t.Helper()
	wantStatus(t, res, status)
	ve := cerrors.FromResponse(res)
	if ve == nil {
		t.Errorf("no typed error in the response. status: %d, data: %s", res.StatusCode, res.Data)
		return
	}
	if ve.Reason != reason {
		t.Errorf("reason: %s, want: %s", ve.Reason, reason)
	}
}

func Test_flow_createContactWithRegisteredAddress(t *testing.T) {
	const number = "+15550001000"

	tests := []struct {
		name  string
		setup func(e *flowEnv)
		body  []flowAddress
	}{
		{
			name:  "owned by a live contact",
			setup: func(e *flowEnv) { e.createContact(flowAddress{"type": "tel", "target": number}) },
			body:  []flowAddress{{"type": "email", "target": "new@example.com"}, {"type": "tel", "target": number}},
		},
		{
			name:  "registered as an unresolved address",
			setup: func(e *flowEnv) { e.createUnresolved(number) },
			body:  []flowAddress{{"type": "tel", "target": number}},
		},
		{
			name:  "twice in one request",
			setup: func(e *flowEnv) {},
			body:  []flowAddress{{"type": "tel", "target": number}, {"type": "tel", "target": "+1 555-000-1000"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFlowEnv(t)
			tt.setup(e)

			tables := []string{"contact_contacts", "contact_addresses", "contact_tag_assignments", "contact_address_ownership_periods"}
			before := map[string]int{}
			for _, table := range tables {
				before[table] = e.count(table)
			}
			eventsBefore := len(e.events)

			res, _ := e.createContact(tt.body...)

			wantReason(t, res, 409, "ADDRESS_ALREADY_EXISTS")
			for _, table := range tables {
				if got := e.count(table); got != before[table] {
					t.Errorf("%s rows: %d, want: %d", table, got, before[table])
				}
			}
			if len(e.events) != eventsBefore {
				t.Errorf("events were published: %v", e.events[eventsBefore:])
			}
		})
	}
}

func Test_flow_createContact_succeeds(t *testing.T) {
	t.Run("numbers of a deleted contact", func(t *testing.T) {
		e := newFlowEnv(t)
		addresses := []flowAddress{{"type": "tel", "target": "+15550002001"}, {"type": "tel", "target": "+15550002002"}}
		_, old := e.createContact(addresses...)
		wantStatus(t, e.request(sock.RequestMethodDelete, "/v1/contacts/"+old.ID.String(), nil), 200)

		res, c := e.createContact(addresses...)
		wantStatus(t, res, 200)
		if len(c.Addresses) != 2 {
			t.Errorf("addresses: %d, want: 2", len(c.Addresses))
		}
	})

	t.Run("two primary addresses, the last wins", func(t *testing.T) {
		e := newFlowEnv(t)
		res, c := e.createContact(
			flowAddress{"type": "tel", "target": "+15550002003", "is_primary": true},
			flowAddress{"type": "email", "target": "p@example.com", "is_primary": true},
		)
		wantStatus(t, res, 200)
		if len(c.Addresses) != 2 {
			t.Fatalf("addresses: %d, want: 2", len(c.Addresses))
		}
		for _, a := range c.Addresses {
			if a.IsPrimary != (a.Type == "email") {
				t.Errorf("primary of %s: %v", a.Type, a.IsPrimary)
			}
		}
	})

	t.Run("empty targets are skipped", func(t *testing.T) {
		e := newFlowEnv(t)
		for range 2 {
			res, c := e.createContact(flowAddress{"type": "tel", "target": ""})
			wantStatus(t, res, 200)
			if len(c.Addresses) != 0 {
				t.Errorf("addresses: %d, want: 0", len(c.Addresses))
			}
		}
	})
}

// addressRoutes returns the two URI forms of one address of a contact.
func (e *flowEnv) addressRoutes(contactID, addressID uuid.UUID) map[string]string {
	return map[string]string{
		"independent": e.addressURI(addressID, contactID),
		"nested":      fmt.Sprintf("/v1/contacts/%s/addresses/%s", contactID, addressID),
	}
}

func Test_flow_linkedAddressUpdate(t *testing.T) {
	for _, route := range []string{"independent", "nested"} {
		t.Run(route, func(t *testing.T) {
			e := newFlowEnv(t)
			e.createContact(flowAddress{"type": "tel", "target": "+15550003001"})
			_, c := e.createContact(
				flowAddress{"type": "tel", "target": "+15550003002", "is_primary": true},
				flowAddress{"type": "tel", "target": "+15550003003"},
			)
			var primary, other uuid.UUID
			for _, a := range c.Addresses {
				if a.IsPrimary {
					primary = a.ID
				} else {
					other = a.ID
				}
			}
			uri := e.addressRoutes(c.ID, other)[route]

			// name and detail are stored; empty clears
			wantStatus(t, e.request(sock.RequestMethodPut, uri, map[string]any{"name": "n", "detail": "d"}), 200)
			if _, name, detail, _, _ := e.row(other); name != "n" || detail != "d" {
				t.Errorf("name: %q, detail: %q", name, detail)
			}
			wantStatus(t, e.request(sock.RequestMethodPut, uri, map[string]any{"name": ""}), 200)
			if _, name, detail, _, _ := e.row(other); name != "" || detail != "d" {
				t.Errorf("name: %q, detail: %q", name, detail)
			}

			// duplicate target: 409, and the previous primary stays
			res := e.request(sock.RequestMethodPut, uri, map[string]any{"target": "+15550003001", "is_primary": true})
			wantReason(t, res, 409, "ADDRESS_ALREADY_EXISTS")
			if _, _, _, isPrimary, _ := e.row(primary); !isPrimary {
				t.Errorf("the previous primary was lost")
			}

			// value errors: 400
			wantReason(t, e.request(sock.RequestMethodPut, uri, map[string]any{"name": strings.Repeat("a", 256)}), 400, "ADDRESS_FIELD_TOO_LONG")
			wantReason(t, e.request(sock.RequestMethodPut, uri, map[string]any{"target": " "}), 400, "ADDRESS_TARGET_INVALID")

			// missing: 404
			missing := e.addressRoutes(c.ID, uuid.Must(uuid.NewV4()))[route]
			wantStatus(t, e.request(sock.RequestMethodPut, missing, map[string]any{"name": "n"}), 404)
			wantStatus(t, e.request(sock.RequestMethodDelete, missing, nil), 404)

			// delete answers the parent contact, as before
			res = e.request(sock.RequestMethodDelete, uri, nil)
			wantStatus(t, res, 200)
			parent := &contact.Contact{}
			if err := json.Unmarshal(res.Data, parent); err != nil || parent.ID != c.ID {
				t.Errorf("delete response is not the contact: %s", res.Data)
			}
		})
	}
}

func Test_flow_nestedRouteOfAnotherContactsAddress(t *testing.T) {
	e := newFlowEnv(t)
	_, a := e.createContact(flowAddress{"type": "tel", "target": "+15550004001"})
	_, b := e.createContact(flowAddress{"type": "tel", "target": "+15550004002"})
	unresolved := e.createUnresolved("+15550004003")

	for _, addressID := range []uuid.UUID{b.Addresses[0].ID, unresolved.ID} {
		uri := fmt.Sprintf("/v1/contacts/%s/addresses/%s", a.ID, addressID)
		wantStatus(t, e.request(sock.RequestMethodPut, uri, map[string]any{"name": "x"}), 404)
		wantStatus(t, e.request(sock.RequestMethodDelete, uri, nil), 404)
		if _, name, _, _, found := e.row(addressID); !found || name != "" {
			t.Errorf("the address was changed. found: %v, name: %q", found, name)
		}
	}
}

func Test_flow_addAddress_failureKeepsPrimary(t *testing.T) {
	e := newFlowEnv(t)
	e.createContact(flowAddress{"type": "tel", "target": "+15550005001"})
	_, c := e.createContact(flowAddress{"type": "tel", "target": "+15550005002", "is_primary": true})

	for _, target := range []string{"+15550005001", "+15550005002"} {
		res := e.request(sock.RequestMethodPost, fmt.Sprintf("/v1/contacts/%s/addresses", c.ID), map[string]any{
			"type": "tel", "target": target, "is_primary": true,
		})
		wantReason(t, res, 409, "ADDRESS_ALREADY_EXISTS")
		if _, _, _, isPrimary, _ := e.row(c.Addresses[0].ID); !isPrimary {
			t.Errorf("the previous primary was lost. target: %s", target)
		}
	}
}

func Test_flow_unresolvedAddress(t *testing.T) {
	const number = "+15550006001"

	t.Run("update and delete a number with ownership history", func(t *testing.T) {
		e := newFlowEnv(t)

		// the number had an owner before: an ownership period exists
		_, old := e.createContact(flowAddress{"type": "tel", "target": number})
		wantStatus(t, e.request(sock.RequestMethodDelete, e.addressURI(old.Addresses[0].ID, old.ID), nil), 200)
		a := e.createUnresolved("+1 555-000-6001")
		if a.Target != number {
			t.Errorf("target is not normalized: %s", a.Target)
		}
		periods := e.count("contact_address_ownership_periods")
		events := len(e.events)

		uri := e.addressURI(a.ID, uuid.Nil)
		wantStatus(t, e.request(sock.RequestMethodPut, uri, map[string]any{"name": "n", "detail": "d"}), 200)
		if _, name, detail, _, _ := e.row(a.ID); name != "n" || detail != "d" {
			t.Errorf("name: %q, detail: %q", name, detail)
		}
		wantStatus(t, e.request(sock.RequestMethodPut, uri, map[string]any{"target": "+1 555 000 6002"}), 200)
		if target, _, _, _, _ := e.row(a.ID); target != "+15550006002" {
			t.Errorf("target: %s", target)
		}
		res := e.request(sock.RequestMethodDelete, uri, nil)
		wantStatus(t, res, 200)
		deleted := &contact.Address{}
		if err := json.Unmarshal(res.Data, deleted); err != nil || deleted.ID != a.ID {
			t.Errorf("delete response is not the address: %s", res.Data)
		}

		if _, _, _, _, found := e.row(a.ID); found {
			t.Errorf("the address was not deleted")
		}
		if got := e.count("contact_address_ownership_periods"); got != periods {
			t.Errorf("periods: %d, want: %d", got, periods)
		}
		if len(e.events) != events {
			t.Errorf("events were published: %v", e.events[events:])
		}
	})

	t.Run("errors", func(t *testing.T) {
		e := newFlowEnv(t)
		e.createContact(flowAddress{"type": "tel", "target": number})
		a := e.createUnresolved("+15550006003")
		uri := e.addressURI(a.ID, uuid.Nil)

		wantReason(t, e.request(sock.RequestMethodPut, uri, map[string]any{"target": number}), 409, "ADDRESS_ALREADY_EXISTS")
		wantReason(t, e.request(sock.RequestMethodPut, uri, map[string]any{"is_primary": true}), 400, "ADDRESS_PRIMARY_INVALID")
		wantReason(t, e.request(sock.RequestMethodPut, uri, map[string]any{"detail": strings.Repeat("a", 256)}), 400, "ADDRESS_FIELD_TOO_LONG")

		otherCustomer := fmt.Sprintf("/v1/contact_addresses/%s?customer_id=%s", a.ID, uuid.Must(uuid.NewV4()))
		wantStatus(t, e.request(sock.RequestMethodPut, otherCustomer, map[string]any{"name": "n"}), 404)
		wantStatus(t, e.request(sock.RequestMethodDelete, otherCustomer, nil), 404)
		wantStatus(t, e.request(sock.RequestMethodDelete, "/v1/contact_addresses/"+a.ID.String(), nil), 400)
	})

	t.Run("update to the number of a deleted contact", func(t *testing.T) {
		e := newFlowEnv(t)
		_, old := e.createContact(flowAddress{"type": "tel", "target": number})
		wantStatus(t, e.request(sock.RequestMethodDelete, "/v1/contacts/"+old.ID.String(), nil), 200)
		a := e.createUnresolved("+15550006004")

		wantStatus(t, e.request(sock.RequestMethodPut, e.addressURI(a.ID, uuid.Nil), map[string]any{"target": number}), 200)
		if target, _, _, _, _ := e.row(a.ID); target != number {
			t.Errorf("target: %s", target)
		}
	})

	t.Run("too long values on create", func(t *testing.T) {
		e := newFlowEnv(t)
		long := strings.Repeat("a", 256)
		res := e.request(sock.RequestMethodPost, "/v1/contact_addresses", map[string]any{
			"customer_id": e.customerID, "type": "tel", "target": number, "name": long,
		})
		wantReason(t, res, 400, "ADDRESS_FIELD_TOO_LONG")

		res, _ = e.createContact(flowAddress{"type": "tel", "target": number, "detail": long})
		wantReason(t, res, 400, "ADDRESS_FIELD_TOO_LONG")
		if got := e.count("contact_contacts"); got != 0 {
			t.Errorf("contacts: %d, want: 0", got)
		}
	})
}

func (e *flowEnv) claim(addressID, contactID uuid.UUID) *sock.Response {
	e.t.Helper()
	return e.request(sock.RequestMethodPost, fmt.Sprintf("/v1/contact_addresses/%s/claim?customer_id=%s", addressID, e.customerID), map[string]any{
		"contact_id": contactID,
	})
}

func (e *flowEnv) openPeriods(target string) int {
	e.t.Helper()
	res := 0
	if err := e.db.QueryRow("SELECT COUNT(*) FROM contact_address_ownership_periods WHERE target = ? AND valid_to IS NULL", target).Scan(&res); err != nil {
		e.t.Fatalf("could not count the periods. err: %v", err)
	}
	return res
}

// A claim that commits between the read and the write of an update or a delete
// of an unresolved address: the request continues on the linked address.
func Test_flow_claimBeforeUnresolvedWrite(t *testing.T) {
	const number = "+15550007001"

	t.Run("update", func(t *testing.T) {
		e := newFlowEnv(t)
		_, c := e.createContact()
		a := e.createUnresolved(number)
		e.afterAddressGet = func() { wantStatus(t, e.claim(a.ID, c.ID), 200) }

		wantStatus(t, e.request(sock.RequestMethodPut, e.addressURI(a.ID, uuid.Nil), map[string]any{"target": "+15550007002"}), 200)

		if target, _, _, _, _ := e.row(a.ID); target != "+15550007002" {
			t.Errorf("target: %s", target)
		}
		if got := e.openPeriods(number); got != 0 {
			t.Errorf("open periods of the old target: %d", got)
		}
		if got := e.openPeriods("+15550007002"); got != 1 {
			t.Errorf("open periods of the new target: %d", got)
		}
	})

	t.Run("delete", func(t *testing.T) {
		e := newFlowEnv(t)
		_, c := e.createContact()
		a := e.createUnresolved(number)
		e.afterAddressGet = func() { wantStatus(t, e.claim(a.ID, c.ID), 200) }

		wantStatus(t, e.request(sock.RequestMethodDelete, e.addressURI(a.ID, uuid.Nil), nil), 200)

		if _, _, _, _, found := e.row(a.ID); found {
			t.Errorf("the address was not deleted")
		}
		if got := e.openPeriods(number); got != 0 {
			t.Errorf("open periods: %d", got)
		}
	})
}

// The other order: an update or a delete that commits first.
func Test_flow_unresolvedWriteBeforeClaim(t *testing.T) {
	const number = "+15550007003"

	t.Run("update then claim", func(t *testing.T) {
		e := newFlowEnv(t)
		_, c := e.createContact()
		a := e.createUnresolved(number)

		wantStatus(t, e.request(sock.RequestMethodPut, e.addressURI(a.ID, uuid.Nil), map[string]any{"target": "+15550007004"}), 200)
		wantStatus(t, e.claim(a.ID, c.ID), 200)

		if got := e.openPeriods("+15550007004"); got != 1 {
			t.Errorf("open periods of the new target: %d", got)
		}
		if got := e.openPeriods(number); got != 0 {
			t.Errorf("open periods of the old target: %d", got)
		}
	})

	t.Run("delete then claim", func(t *testing.T) {
		e := newFlowEnv(t)
		_, c := e.createContact()
		a := e.createUnresolved(number)

		wantStatus(t, e.request(sock.RequestMethodDelete, e.addressURI(a.ID, uuid.Nil), nil), 200)
		wantStatus(t, e.claim(a.ID, c.ID), 404)

		if got := e.openPeriods(number); got != 0 {
			t.Errorf("open periods: %d", got)
		}
	})

	// The row changes after the claim read it, inside the claim: the trigger
	// stands for that concurrent update. The claim must write nothing.
	t.Run("the target changes during the claim", func(t *testing.T) {
		e := newFlowEnv(t)
		_, c := e.createContact()
		a := e.createUnresolved(number)
		if _, err := e.db.Exec(`CREATE TRIGGER move_target AFTER INSERT ON contact_address_ownership_periods
			BEGIN UPDATE contact_addresses SET target = '+15550007999'; END`); err != nil {
			t.Fatalf("could not create the trigger. err: %v", err)
		}

		res := e.claim(a.ID, c.ID)

		wantStatus(t, res, 500)
		if got := e.count("contact_address_ownership_periods"); got != 0 {
			t.Errorf("periods: %d, want: 0", got)
		}
		linked := 0
		if err := e.db.QueryRow("SELECT COUNT(*) FROM contact_addresses WHERE contact_id IS NOT NULL").Scan(&linked); err != nil || linked != 0 {
			t.Errorf("linked rows: %d, err: %v", linked, err)
		}
	})

	t.Run("claim of a deleted contact's address", func(t *testing.T) {
		e := newFlowEnv(t)
		_, old := e.createContact(flowAddress{"type": "tel", "target": number})
		wantStatus(t, e.request(sock.RequestMethodDelete, "/v1/contacts/"+old.ID.String(), nil), 200)
		_, c := e.createContact()

		wantStatus(t, e.claim(old.Addresses[0].ID, c.ID), 200)
		if got := e.openPeriods(number); got != 1 {
			t.Errorf("open periods: %d, want: 1", got)
		}
	})
}

// A target that is empty after normalization is a 400 and writes nothing.
func Test_flow_emptyTargetIsRejected(t *testing.T) {
	e := newFlowEnv(t)
	_, c := e.createContact()

	for _, target := range []string{"", "   "} {
		wantStatus(t, e.request(sock.RequestMethodPost, "/v1/contact_addresses", map[string]any{
			"customer_id": e.customerID, "type": "tel", "target": target,
		}), 400)
		wantStatus(t, e.request(sock.RequestMethodPost, "/v1/contacts/"+c.ID.String()+"/addresses", map[string]any{
			"type": "tel", "target": target,
		}), 400)
	}
	if got := e.count("contact_addresses"); got != 0 {
		t.Errorf("addresses: %d", got)
	}
}
