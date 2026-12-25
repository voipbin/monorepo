package dbhandler

// These tests run the real available query (and the real insert) on the sqlite
// test database. The JSON functions are test-only ones, see main_test.go.

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-outdial-manager/models/outdialtarget"
	"monorepo/bin-outdial-manager/pkg/cachehandler"
)

func newDBHandlerNoCache(t *testing.T) DBHandler {
	mc := gomock.NewController(t)

	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().OutdialTargetGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("cache miss")).AnyTimes()
	mockCache.EXPECT().OutdialTargetSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	return NewHandler(dbTest, mockCache)
}

func testAddress(target string) *commonaddress.Address {
	return &commonaddress.Address{Type: commonaddress.TypeTel, Target: target}
}

func createTarget(t *testing.T, h DBHandler, outdialID uuid.UUID, name string, destinations ...*commonaddress.Address) uuid.UUID {
	t.Helper()

	ensureOutdial(t, outdialID)

	d := make([]*commonaddress.Address, 5)
	copy(d, destinations)
	now := time.Now().UTC()

	id := uuid.Must(uuid.NewV4())
	if err := h.OutdialTargetCreate(context.Background(), &outdialtarget.OutdialTarget{
		ID:           id,
		OutdialID:    outdialID,
		Name:         name,
		Status:       outdialtarget.StatusIdle,
		Destination0: d[0],
		Destination1: d[1],
		Destination2: d[2],
		Destination3: d[3],
		Destination4: d[4],
		TMCreate:     &now,
		TMUpdate:     &now,
	}); err != nil {
		t.Fatalf("could not create the target: %v", err)
	}

	return id
}

// ensureOutdial inserts the live parent outdial of the targets, unless it exists.
func ensureOutdial(t *testing.T, id uuid.UUID) {
	t.Helper()

	if _, err := dbTest.Exec("insert or ignore into outdial_outdials(id) values(?)", id.Bytes()); err != nil {
		t.Fatalf("could not create the outdial: %v", err)
	}
}

// A deleted outdial, or a missing one, has no candidates. The target rows are not changed.
func Test_OutdialTargetGetAvailable_parentOutdial(t *testing.T) {
	h := newDBHandlerNoCache(t)

	tests := []struct {
		name   string
		query  string
		expect []string
	}{
		{"live", "", []string{"target"}},
		{"deleted", "update outdial_outdials set tm_delete = '2026-01-01 00:00:00.000000' where id = ?", []string{}},
		{"missing", "delete from outdial_outdials where id = ?", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outdialID := uuid.Must(uuid.NewV4())
			id := createTarget(t, h, outdialID, "target", testAddress("tel-a"))
			if tt.query != "" {
				if _, err := dbTest.Exec(tt.query, outdialID.Bytes()); err != nil {
					t.Fatalf("could not change the outdial: %v", err)
				}
			}

			if names := availableNames(t, h, outdialID, 1, 10); !reflect.DeepEqual(names, tt.expect) {
				t.Errorf("wrong candidates. expect: %v, got: %v", tt.expect, names)
			}

			target, err := h.OutdialTargetGet(context.Background(), id)
			if err != nil {
				t.Fatalf("could not get the target: %v", err)
			}
			if target.Status != outdialtarget.StatusIdle || target.TMDelete != nil {
				t.Errorf("the target must not change. got: %+v", target)
			}
		})
	}
}

func setColumn(t *testing.T, id uuid.UUID, column string, value any) {
	t.Helper()

	if _, err := dbTest.Exec("update outdial_outdialtargets set "+column+" = ? where id = ?", value, id.Bytes()); err != nil {
		t.Fatalf("could not update the column %s: %v", column, err)
	}
}

func availableNames(t *testing.T, h DBHandler, outdialID uuid.UUID, maxTry int, limit uint64) []string {
	t.Helper()

	res, err := h.OutdialTargetGetAvailable(context.Background(), outdialID, maxTry, maxTry, maxTry, maxTry, maxTry, limit)
	if err != nil {
		t.Fatalf("could not get available targets: %v", err)
	}

	names := []string{}
	for _, r := range res {
		names = append(names, r.Name)
	}
	return names
}

func Test_OutdialTargetGetAvailable_deleted(t *testing.T) {
	h := newDBHandlerNoCache(t)
	outdialID := uuid.Must(uuid.NewV4())

	deleted := createTarget(t, h, outdialID, "deleted", testAddress("tel-a"))
	createTarget(t, h, outdialID, "kept", testAddress("tel-b"))
	if err := h.OutdialTargetDelete(context.Background(), deleted); err != nil {
		t.Fatalf("could not delete: %v", err)
	}

	if names := availableNames(t, h, outdialID, 1, 10); !reflect.DeepEqual(names, []string{"kept"}) {
		t.Errorf("expected only the kept target, got: %v", names)
	}
}

// The first number is used up. The target stays a candidate only if the second
// slot really has a number.
func Test_OutdialTargetGetAvailable_blankSlot(t *testing.T) {
	h := newDBHandlerNoCache(t)

	tests := []struct {
		name      string
		second    any // the stored destination_1
		available bool
	}{
		{"sql null", nil, false},
		{"json null", "null", false},
		{"empty object", "{}", false},
		{"type only", `{"type":"tel"}`, false},
		{"empty target", `{"type":"tel","target":""}`, false},
		{"null target", `{"type":"tel","target":null}`, false},
		{"spaces are a value", `{"type":"tel","target":" "}`, true},
		{"the text null is a value", `{"type":"tel","target":"null"}`, true},
		{"number", `{"type":"tel","target":"tel-b"}`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outdialID := uuid.Must(uuid.NewV4())
			id := createTarget(t, h, outdialID, "used", testAddress("tel-a"))
			setColumn(t, id, "destination_1", tt.second)
			setColumn(t, id, "try_count_0", 1)

			// the next contact must be reached once the used one has nothing left.
			next := createTarget(t, h, outdialID, "next", testAddress("tel-c"))
			setColumn(t, next, "tm_update", time.Now().UTC().Add(time.Hour))

			expect := []string{"next"}
			if tt.available {
				expect = []string{"used", "next"}
			}
			if names := availableNames(t, h, outdialID, 1, 10); !reflect.DeepEqual(names, expect) {
				t.Errorf("wrong candidates. expect: %v, got: %v", expect, names)
			}
		})
	}
}

// The candidate stays until every number of every existing slot is used up.
func Test_OutdialTargetGetAvailable_numbers(t *testing.T) {
	h := newDBHandlerNoCache(t)

	tests := []struct {
		name  string
		slots []int
	}{
		{"one number", []int{0}},
		{"two numbers", []int{0, 1}},
		{"five numbers", []int{0, 1, 2, 3, 4}},
		{"empty middle slot", []int{0, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outdialID := uuid.Must(uuid.NewV4())
			destinations := make([]*commonaddress.Address, 5)
			for _, i := range tt.slots {
				destinations[i] = testAddress("tel-" + string(rune('a'+i)))
			}
			id := createTarget(t, h, outdialID, "target", destinations...)

			for n, i := range tt.slots {
				if names := availableNames(t, h, outdialID, 2, 10); len(names) != 1 {
					t.Fatalf("expected the target before using slot %d (%d used), got: %v", i, n, names)
				}
				setColumn(t, id, "try_count_"+string(rune('0'+i)), 2)
			}

			if names := availableNames(t, h, outdialID, 2, 10); len(names) != 0 {
				t.Errorf("expected no candidate after every number is used up, got: %v", names)
			}
		})
	}
}

func Test_OutdialTargetGetAvailable_orderStatusAndLimit(t *testing.T) {
	h := newDBHandlerNoCache(t)
	outdialID := uuid.Must(uuid.NewV4())
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	for name, offset := range map[string]int{"second": 2, "first": 1, "third": 3} {
		id := createTarget(t, h, outdialID, name, testAddress("tel-a"))
		setColumn(t, id, "tm_update", base.Add(time.Duration(offset)*time.Hour))
	}
	busy := createTarget(t, h, outdialID, "busy", testAddress("tel-a"))
	setColumn(t, busy, "status", outdialtarget.StatusProgressing)
	createTarget(t, h, uuid.Must(uuid.NewV4()), "other outdial", testAddress("tel-a"))

	if names := availableNames(t, h, outdialID, 1, 2); !reflect.DeepEqual(names, []string{"first", "second"}) {
		t.Errorf("wrong order or limit. got: %v", names)
	}
}

func Test_OutdialTargetCreate_blankDestination(t *testing.T) {
	h := newDBHandlerNoCache(t)

	target := testAddress("tel-a")
	blank := &commonaddress.Address{}
	typeOnly := &commonaddress.Address{Type: commonaddress.TypeTel}
	id := createTarget(t, h, uuid.Must(uuid.NewV4()), "blank", target, blank, typeOnly, nil, target)

	var d1, d2, d3 sql.NullString
	if err := dbTest.QueryRow("select destination_1, destination_2, destination_3 from outdial_outdialtargets where id = ?", id.Bytes()).Scan(&d1, &d2, &d3); err != nil {
		t.Fatalf("could not read the row: %v", err)
	}
	if d1.Valid || d2.Valid || d3.Valid {
		t.Errorf("expected SQL NULL. got: %q %q %q", d1.String, d2.String, d3.String)
	}

	res, err := h.OutdialTargetGet(context.Background(), id)
	if err != nil {
		t.Fatalf("could not get the target: %v", err)
	}
	if res.Destination1 != nil || res.Destination2 != nil || res.Destination3 != nil {
		t.Errorf("expected nil destinations. got: %v %v %v", res.Destination1, res.Destination2, res.Destination3)
	}
	if !reflect.DeepEqual(res.Destination0, target) || !reflect.DeepEqual(res.Destination4, target) {
		t.Errorf("wrong destinations. got: %v %v", res.Destination0, res.Destination4)
	}
}

// The query lists its columns by hand; they are scanned in the model's order.
func Test_outdialTargetSelectAvailable_columns(t *testing.T) {
	outer := strings.Split(outdialTargetSelectAvailable, "from (")[0]
	outer = strings.TrimPrefix(strings.TrimSpace(outer), "select")

	got := []string{}
	for _, c := range strings.Split(outer, ",") {
		got = append(got, strings.TrimSpace(c))
	}

	if expect := commondatabasehandler.GetDBFields(&outdialtarget.OutdialTarget{}); !reflect.DeepEqual(got, expect) {
		t.Errorf("wrong columns. expect: %v, got: %v", expect, got)
	}
}
