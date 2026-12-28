package billinghandler

// The events of one call, recording or speaking are processed by several workers and replicas.
// These tests run the real dbhandler and cache, and run a second event at a chosen point of the
// first one, so that each interleaving is exercised deterministically.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"
	sqlite3 "github.com/mattn/go-sqlite3"
	"go.uber.org/mock/gomock"

	cmcall "monorepo/bin-call-manager/models/call"
	cmrecording "monorepo/bin-call-manager/models/recording"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cmcustomer "monorepo/bin-customer-manager/models/customer"
	mmmessage "monorepo/bin-message-manager/models/message"
	mmtarget "monorepo/bin-message-manager/models/target"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"

	"monorepo/bin-billing-manager/models/account"
	"monorepo/bin-billing-manager/models/billing"
	"monorepo/bin-billing-manager/pkg/accounthandler"
	"monorepo/bin-billing-manager/pkg/cachehandler"
	"monorepo/bin-billing-manager/pkg/dbhandler"
)

// SQLite has no "FOR UPDATE". The test driver drops it so that the real dbhandler runs.
type orderDriver struct{ sqlite3.SQLiteDriver }
type orderConn struct{ driver.Conn }

func (d *orderDriver) Open(name string) (driver.Conn, error) {
	c, err := d.SQLiteDriver.Open(name)
	if err != nil {
		return nil, err
	}
	return &orderConn{c}, nil
}

func (c *orderConn) Prepare(q string) (driver.Stmt, error) {
	return c.Conn.Prepare(strings.ReplaceAll(q, "FOR UPDATE", ""))
}

var orderDriverOnce sync.Once

// hookDB runs a function once at a fixed point of the event that is being processed.
type hookDB struct {
	dbhandler.DBHandler

	afterLookup   func() // after the lookup of an end event by reference id
	beforeCreate  func()
	beforeConsume func()
	beforeSetEnd  func()
}

func runOnce(f *func()) {
	if g := *f; g != nil {
		*f = nil
		g()
	}
}

func (h *hookDB) BillingGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*billing.Billing, error) {
	res, err := h.DBHandler.BillingGetByReferenceID(ctx, referenceID)
	runOnce(&h.afterLookup)
	return res, err
}

func (h *hookDB) BillingCreate(ctx context.Context, c *billing.Billing) error {
	runOnce(&h.beforeCreate)
	return h.DBHandler.BillingCreate(ctx, c)
}

func (h *hookDB) BillingConsumeAndRecord(ctx context.Context, b *billing.Billing, accountID uuid.UUID, units int, duration int, info billing.CostInfo, end *time.Time) (*billing.Billing, error) {
	runOnce(&h.beforeConsume)
	return h.DBHandler.BillingConsumeAndRecord(ctx, b, accountID, units, duration, info, end)
}

func (h *hookDB) BillingSetStatusEnd(ctx context.Context, id uuid.UUID, units int, duration int, amountToken int64, amountCredit int64, snapshotToken int64, snapshotCredit int64, end *time.Time) error {
	runOnce(&h.beforeSetEnd)
	return h.DBHandler.BillingSetStatusEnd(ctx, id, units, duration, amountToken, amountCredit, snapshotToken, snapshotCredit, end)
}

const orderStartBalance = int64(100_000_000)

type orderEnv struct {
	h         *billingHandler
	db        *hookDB
	cache     cachehandler.CacheHandler
	sqlDB     *sql.DB
	accountID uuid.UUID
	published map[string]int
}

func newOrderEnv(t *testing.T) *orderEnv {
	t.Helper()
	orderDriverOnce.Do(func() { sql.Register("sqlite3_order", &orderDriver{}) })

	sqlDB, err := sql.Open("sqlite3_order", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	for _, f := range []string{"table_billing_accounts.sql", "table_billing_billings.sql"} {
		b, err := os.ReadFile(filepath.Join("../../scripts/database_scripts_test", f))
		if err != nil {
			t.Fatalf("could not read the schema: %v", err)
		}
		// the wrapped connection runs one statement per call
		for _, stmt := range strings.Split(string(b), ";") {
			if strings.TrimSpace(stmt) == "" {
				continue
			}
			if _, err := sqlDB.Exec(stmt); err != nil {
				t.Fatalf("could not create the schema: %v", err)
			}
		}
	}
	var indexes int
	if err := sqlDB.QueryRow("select count(*) from sqlite_master where name = 'idx_billing_billings_ref_type_ref_id'").Scan(&indexes); err != nil || indexes != 1 {
		t.Fatalf("the unique reference index is missing. count: %d, err: %v", indexes, err)
	}

	mc := gomock.NewController(t)
	cache := cachehandler.NewHandler(miniredis.RunT(t).Addr(), "", 0)
	db := &hookDB{DBHandler: dbhandler.NewHandler(sqlDB, cache)}

	a := &account.Account{
		Identity:      commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: uuid.Must(uuid.NewV4())},
		BalanceCredit: orderStartBalance,
	}
	if err := db.AccountCreate(context.Background(), a); err != nil {
		t.Fatalf("could not create the account: %v", err)
	}
	accounts := accounthandler.NewMockAccountHandler(mc)
	accounts.EXPECT().GetByCustomerID(gomock.Any(), gomock.Any()).Return(a, nil).AnyTimes()

	e := &orderEnv{db: db, cache: cache, sqlDB: sqlDB, accountID: a.ID, published: map[string]int{}}
	notify := notifyhandler.NewMockNotifyHandler(mc)
	notify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).Do(func(_ context.Context, eventType string, _ any) {
		e.published[eventType]++
	}).AnyTimes()
	e.h = &billingHandler{utilHandler: utilhandler.NewUtilHandler(), db: db, notifyHandler: notify, accountHandler: accounts}

	return e
}

func (e *orderEnv) charged(t *testing.T) int64 {
	t.Helper()
	var balance int64
	if err := e.sqlDB.QueryRow("select balance_credit from billing_accounts where id = ?", e.accountID.Bytes()).Scan(&balance); err != nil {
		t.Fatalf("could not read the balance: %v", err)
	}
	return orderStartBalance - balance
}

func (e *orderEnv) records(t *testing.T) (count int, ended int) {
	t.Helper()
	if err := e.sqlDB.QueryRow("select count(*), count(case when status = 'end' then 1 end) from billing_billings").Scan(&count, &ended); err != nil {
		t.Fatalf("could not count: %v", err)
	}
	return count, ended
}

// checkEnded asserts one ended billing, the total charge and one event of each kind.
func (e *orderEnv) checkEnded(t *testing.T, charged int64) {
	t.Helper()
	count, ended := e.records(t)
	if got := e.charged(t); count != 1 || ended != 1 || got != charged {
		t.Errorf("records: %d, ended: %d, charged: %d. want 1, 1, %d", count, ended, got, charged)
	}
	if e.published[billing.EventTypeBillingCreated] != 1 || e.published[billing.EventTypeBillingUpdated] != 1 {
		t.Errorf("published: %v. want one created and one updated", e.published)
	}
}

func (e *orderEnv) checkNothing(t *testing.T) {
	t.Helper()
	if count, _ := e.records(t); count != 0 || e.charged(t) != 0 || len(e.published) != 0 {
		t.Errorf("records: %d, charged: %d, published: %v. want nothing", count, e.charged(t), e.published)
	}
}

func orderDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

var orderStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// orderAt returns the time the given seconds after the start.
func orderAt(sec int) *time.Time {
	res := orderStart.Add(time.Duration(sec) * time.Second)
	return &res
}

func orderCharge(costType billing.CostType, units int64) int64 {
	return units * billing.GetCostInfo(costType).CreditPerUnit
}

// orderCall returns the two events of an answered call of 90 seconds.
func orderCall(destination commonaddress.Type) (progressing *cmcall.Call, hangup *cmcall.Call) {
	c := cmcall.Call{
		Identity:      commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: uuid.Must(uuid.NewV4())},
		Direction:     cmcall.DirectionOutgoing,
		Source:        commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"},
		Destination:   commonaddress.Address{Type: destination, Target: "+15550000002"},
		TMProgressing: orderAt(0),
	}
	p, h := c, c
	h.TMHangup = orderAt(90)
	return &p, &h
}

func Test_EventOrder_call(t *testing.T) {
	ctx := context.Background()
	paid := orderCharge(billing.CostTypeCallPSTNOutgoing, 2)

	tests := []struct {
		name        string
		destination commonaddress.Type
		charged     int64
		run         func(t *testing.T, e *orderEnv, p, h *cmcall.Call)
	}{
		{"normal order", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
		}},
		{"hangup first", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
		}},
		{"hangup runs between the lookup and the insert of the answer", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			e.db.beforeCreate = func() { orderDo(t, e.h.EventCMCallHangup(ctx, h)) }
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
		}},
		{"answer is stored after the hangup found nothing", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			e.db.afterLookup = func() { orderDo(t, e.h.EventCMCallProgressing(ctx, p)) }
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
		}},
		{"hangup redelivered", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
		}},
		{"two hangups overlap", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
			e.db.beforeConsume = func() { orderDo(t, e.h.EventCMCallHangup(ctx, h)) }
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
		}},
		{"answer body says the call was hung up", commonaddress.TypeTel, paid, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallProgressing(ctx, h))
		}},
		{"free call, hangup first", commonaddress.TypeExtension, 0, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
		}},
		{"free call, two hangups overlap", commonaddress.TypeExtension, 0, func(t *testing.T, e *orderEnv, p, h *cmcall.Call) {
			orderDo(t, e.h.EventCMCallProgressing(ctx, p))
			e.db.beforeSetEnd = func() { orderDo(t, e.h.EventCMCallHangup(ctx, h)) }
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOrderEnv(t)
			p, h := orderCall(tt.destination)
			tt.run(t, e, p, h)
			e.checkEnded(t, tt.charged)
		})
	}
}

func Test_EventOrder_callNotBilled(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name   string
		change func(c *cmcall.Call)
	}{
		{"never answered", func(c *cmcall.Call) { c.TMProgressing = nil }},
		{"provider diagnosis", func(c *cmcall.Call) { c.Metadata = map[string]any{cmcall.MetadataKeyProviderDiagnosis: true} }},
		{"system customer", func(c *cmcall.Call) { c.CustomerID = cmcustomer.IDSystem }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOrderEnv(t)
			p, h := orderCall(commonaddress.TypeTel)
			tt.change(p)
			tt.change(h)
			orderDo(t, e.h.EventCMCallHangup(ctx, h))
			if p.TMProgressing != nil {
				orderDo(t, e.h.EventCMCallProgressing(ctx, h))
			}
			e.checkNothing(t)
		})
	}
}

func orderRecording() (started *cmrecording.Recording, finished *cmrecording.Recording) {
	r := cmrecording.Recording{
		Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: uuid.Must(uuid.NewV4())},
		TMStart:  orderAt(0),
	}
	s, f := r, r
	f.TMEnd = orderAt(90)
	return &s, &f
}

func Test_EventOrder_recording(t *testing.T) {
	ctx := context.Background()
	paid := orderCharge(billing.CostTypeRecording, 2)

	tests := []struct {
		name    string
		charged int64
		run     func(t *testing.T, e *orderEnv, s, f *cmrecording.Recording)
	}{
		{"normal order", paid, func(t *testing.T, e *orderEnv, s, f *cmrecording.Recording) {
			orderDo(t, e.h.EventCMRecordingStarted(ctx, s))
			orderDo(t, e.h.EventCMRecordingFinished(ctx, f))
		}},
		{"finished first", paid, func(t *testing.T, e *orderEnv, s, f *cmrecording.Recording) {
			orderDo(t, e.h.EventCMRecordingFinished(ctx, f))
			orderDo(t, e.h.EventCMRecordingStarted(ctx, s))
		}},
		{"started body says it finished", paid, func(t *testing.T, e *orderEnv, s, f *cmrecording.Recording) {
			orderDo(t, e.h.EventCMRecordingStarted(ctx, f))
		}},
		{"end before start is zero units", 0, func(t *testing.T, e *orderEnv, s, f *cmrecording.Recording) {
			f.TMEnd = orderAt(-90)
			orderDo(t, e.h.EventCMRecordingFinished(ctx, f))
			var duration int
			if err := e.sqlDB.QueryRow("select usage_duration from billing_billings").Scan(&duration); err != nil || duration != 0 {
				t.Errorf("usage duration: %d, err: %v. want 0", duration, err)
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOrderEnv(t)
			s, f := orderRecording()
			tt.run(t, e, s, f)
			e.checkEnded(t, tt.charged)
		})
	}

	t.Run("never started", func(t *testing.T) {
		e := newOrderEnv(t)
		_, f := orderRecording()
		f.TMStart = nil
		orderDo(t, e.h.EventCMRecordingFinished(ctx, f))
		orderDo(t, e.h.EventCMRecordingStarted(ctx, f))
		e.checkNothing(t)
	})
}

// orderSpeaking returns a speaking event. The session is created at 0 and updated at the given second.
func orderSpeaking(id uuid.UUID, customerID uuid.UUID, status tmspeaking.Status, updated int) *tmspeaking.Speaking {
	return &tmspeaking.Speaking{
		Identity: commonidentity.Identity{ID: id, CustomerID: customerID},
		Status:   status,
		TMCreate: orderAt(0),
		TMUpdate: orderAt(updated),
	}
}

func Test_EventOrder_speaking(t *testing.T) {
	ctx := context.Background()
	id := uuid.Must(uuid.NewV4())
	customerID := uuid.Must(uuid.NewV4())
	started := func(updated int) *tmspeaking.Speaking {
		return orderSpeaking(id, customerID, tmspeaking.StatusActive, updated)
	}
	stopped := func(updated int) *tmspeaking.Speaking {
		return orderSpeaking(id, customerID, tmspeaking.StatusStopped, updated)
	}
	// stoppedFails is a stop processed before the billing exists: it is returned for retry
	stoppedFails := func(t *testing.T, e *orderEnv, s *tmspeaking.Speaking) {
		t.Helper()
		if err := e.h.EventTTSSpeakingStopped(ctx, s); err == nil {
			t.Errorf("want an error for a stop without a billing")
		}
	}

	tests := []struct {
		name    string
		charged int64
		run     func(t *testing.T, e *orderEnv)
	}{
		{"normal order", orderCharge(billing.CostTypeTTS, 2), func(t *testing.T, e *orderEnv) {
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(1)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(90)))
		}},
		{"stop first, retried after the start", orderCharge(billing.CostTypeTTS, 2), func(t *testing.T, e *orderEnv) {
			stoppedFails(t, e, stopped(90))
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(1)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(90)))
		}},
		{"stop body still says active", orderCharge(billing.CostTypeTTS, 2), func(t *testing.T, e *orderEnv) {
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(1)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, started(90)))
		}},
		{"stop overwritten by the create request", orderCharge(billing.CostTypeTTS, 3), func(t *testing.T, e *orderEnv) {
			stoppedFails(t, e, stopped(1))
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(2)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(1))) // the retry is ignored
			if _, ended := e.records(t); ended != 0 {
				t.Errorf("the stop before the start must not end the billing")
			}
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(150)))
		}},
		{"stop with the time of the start ends", orderCharge(billing.CostTypeTTS, 1), func(t *testing.T, e *orderEnv) {
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(2)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(2)))
		}},
		{"start body says it stopped", orderCharge(billing.CostTypeTTS, 2), func(t *testing.T, e *orderEnv) {
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, stopped(90)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(90)))
		}},
		{"stop runs between the lookup and the insert of the start", orderCharge(billing.CostTypeTTS, 2), func(t *testing.T, e *orderEnv) {
			e.db.beforeCreate = func() { stoppedFails(t, e, stopped(90)) }
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(1)))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, stopped(90)))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOrderEnv(t)
			tt.run(t, e)
			e.checkEnded(t, tt.charged)
		})
	}

	t.Run("never started is not billed", func(t *testing.T) {
		e := newOrderEnv(t)
		stoppedFails(t, e, stopped(90))
		e.checkNothing(t)
	})

	t.Run("started only stays progressing", func(t *testing.T) {
		e := newOrderEnv(t)
		orderDo(t, e.h.EventTTSSpeakingStarted(ctx, started(1)))
		if count, ended := e.records(t); count != 1 || ended != 0 || e.charged(t) != 0 {
			t.Errorf("records: %d, ended: %d. want one progressing", count, ended)
		}
	})

	t.Run("system customer is not billed", func(t *testing.T) {
		e := newOrderEnv(t)
		for _, status := range []tmspeaking.Status{tmspeaking.StatusActive, tmspeaking.StatusStopped} {
			s := orderSpeaking(id, cmcustomer.IDSystem, status, 1)
			orderDo(t, e.h.EventTTSSpeakingStarted(ctx, s))
			orderDo(t, e.h.EventTTSSpeakingStopped(ctx, s))
		}
		e.checkNothing(t)
	})

	t.Run("only a speaking billing keeps the event time", func(t *testing.T) {
		e := newOrderEnv(t)
		p, _ := orderCall(commonaddress.TypeTel)
		p.TMUpdate = orderAt(1)
		orderDo(t, e.h.EventCMCallProgressing(ctx, p))
		b, err := e.h.GetByReferenceID(ctx, p.ID)
		if err != nil || b.TMUpdate != nil {
			t.Errorf("tm_update of a call billing must be empty. billing: %v, err: %v", b, err)
		}
	})
}

// Test_EventOrder_immediate covers the billings that end at once: the same event processed twice,
// one after the other or overlapping, charges once.
func Test_EventOrder_immediate(t *testing.T) {
	ctx := context.Background()
	message := &mmmessage.Message{
		Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: uuid.Must(uuid.NewV4())},
		Type:     mmmessage.TypeSMS,
		Source:   &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000001"},
		Targets:  []mmtarget.Target{{Destination: commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550000002"}}},
		TMCreate: orderAt(0),
	}

	tests := []struct {
		name string
		run  func(t *testing.T, e *orderEnv)
	}{
		{"redelivered", func(t *testing.T, e *orderEnv) {
			orderDo(t, e.h.EventMMMessageCreated(ctx, message))
			orderDo(t, e.h.EventMMMessageCreated(ctx, message))
		}},
		{"overlaps before the insert", func(t *testing.T, e *orderEnv) {
			e.db.beforeCreate = func() { orderDo(t, e.h.EventMMMessageCreated(ctx, message)) }
			orderDo(t, e.h.EventMMMessageCreated(ctx, message))
		}},
		{"overlaps before the charge", func(t *testing.T, e *orderEnv) {
			e.db.beforeConsume = func() { orderDo(t, e.h.EventMMMessageCreated(ctx, message)) }
			orderDo(t, e.h.EventMMMessageCreated(ctx, message))
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOrderEnv(t)
			tt.run(t, e)
			e.checkEnded(t, orderCharge(billing.CostTypeSMS, 1))
		})
	}
}

// Test_EventOrder_cache covers a progressing record left in the cache by a late write.
func Test_EventOrder_cache(t *testing.T) {
	ctx := context.Background()
	e := newOrderEnv(t)
	p, h := orderCall(commonaddress.TypeTel)

	orderDo(t, e.h.EventCMCallProgressing(ctx, p))
	progressing, err := e.h.GetByReferenceID(ctx, p.ID)
	if err != nil {
		t.Fatalf("could not get: %v", err)
	}
	orderDo(t, e.h.EventCMCallHangup(ctx, h))
	orderDo(t, e.cache.BillingSet(ctx, progressing))

	for name, get := range map[string]func() (*billing.Billing, error){
		"by id":           func() (*billing.Billing, error) { return e.h.Get(ctx, progressing.ID) },
		"by reference id": func() (*billing.Billing, error) { return e.h.GetByReferenceID(ctx, p.ID) },
	} {
		res, err := get()
		if err != nil || res.Status != billing.StatusEnd {
			t.Errorf("%s: want the ended billing. billing: %v, err: %v", name, res, err)
		}
	}

	orderDo(t, e.cache.BillingSet(ctx, progressing))
	orderDo(t, e.h.EventCMCallHangup(ctx, h))
	e.checkEnded(t, orderCharge(billing.CostTypeCallPSTNOutgoing, 2))
}
