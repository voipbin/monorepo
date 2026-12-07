//go:build dbengine

package dbhandler

import (
	"context"
	"database/sql"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	uuid "github.com/gofrs/uuid"

	_ "github.com/go-sql-driver/mysql"

	"monorepo/bin-call-manager/models/dialroutestat"
)

// Test_CallDialrouteStats_engine runs the real query on a MariaDB or MySQL 8.0 server (the two supported engines).
//
//	CALL_ENGINE_DSN='user:pass@tcp(127.0.0.1:PORT)/dbname?parseTime=true' go test -tags dbengine ./pkg/dbhandler/ -run Test_CallDialrouteStats_engine
//
// Use a throwaway database with the utf8 character set (as the production schema does; with the utf8mb4 default of MySQL 8.0 the
// baseline index on the 1024 character target columns is too long). The test creates call_calls from the baseline migration and drops it at the end.
func Test_CallDialrouteStats_engine(t *testing.T) {
	dsn := os.Getenv("CALL_ENGINE_DSN")
	if dsn == "" {
		t.Skip("CALL_ENGINE_DSN is not set")
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	defer func() { _ = db.Close() }()

	baseline, err := os.ReadFile("../../migrations/000001_baseline.up.sql")
	if err != nil {
		t.Fatalf("could not read the baseline. err: %v", err)
	}
	var createStmt string
	for _, stmt := range strings.Split(string(baseline), ";\n") {
		if strings.Contains(stmt, "CREATE TABLE IF NOT EXISTS call_calls ") {
			createStmt = stmt
			break
		}
	}
	if createStmt == "" {
		t.Fatalf("call_calls is not in the baseline")
	}
	if _, err = db.Exec("DROP TABLE IF EXISTS call_calls"); err != nil {
		t.Fatalf("could not drop the table. err: %v", err)
	}
	if _, err = db.Exec(createStmt); err != nil {
		t.Fatalf("could not create the table. err: %v", err)
	}
	defer func() { _, _ = db.Exec("DROP TABLE IF EXISTS call_calls") }()

	routeA := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	routeB := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000b2")
	other := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000c3")

	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	inside := "2026-12-07 12:00:00.000000"
	progressed := "2026-12-07 12:00:05.000000"

	type row struct {
		route     uuid.UUID
		direction string
		status    string
		reason    any
		metadata  any
		progress  any
		tmCreate  string
	}
	rows := []row{
		{routeA, "outgoing", "hangup", "normal", nil, progressed, inside},                             // counted, answered
		{routeA, "outgoing", "hangup", "failed", "{}", nil, inside},                                   // counted, failed
		{routeA, "outgoing", "hangup", "failed", `{"x":1}`, nil, inside},                              // counted, failed
		{routeB, "outgoing", "hangup", nil, `{"provider_diagnosis":false}`, nil, inside},              // counted, reason none
		{routeA, "outgoing", "hangup", "busy", "null", nil, inside},                                   // counted
		{routeA, "outgoing", "hangup", "cancel", nil, nil, inside},                                    // cancel: not counted
		{routeA, "outgoing", "hangup", "normal", `{"provider_diagnosis":true}`, progressed, inside},   // diagnosis: not counted
		{routeA, "outgoing", "hangup", "normal", `{"provider_diagnosis":"true"}`, progressed, inside}, // a string is not the mark: counted
		{routeA, "incoming", "hangup", "normal", nil, progressed, inside},                             // other direction
		{routeA, "outgoing", "progressing", nil, nil, progressed, inside},                             // not hung up
		{other, "outgoing", "hangup", "failed", nil, nil, inside},                                     // other route
		{routeA, "outgoing", "hangup", "failed", nil, nil, "2026-12-06 23:59:59.000000"},              // before the window
		{routeA, "outgoing", "hangup", "failed", nil, nil, "2026-12-08 00:00:00.000000"},              // the end is exclusive
	}
	for i, r := range rows {
		id := uuid.Must(uuid.NewV4())
		if _, err = db.Exec(
			"INSERT INTO call_calls(id, direction, status, hangup_reason, dialroute_id, metadata, tm_progressing, tm_create) VALUES(?,?,?,?,?,?,?,?)",
			id.Bytes(), r.direction, r.status, r.reason, r.route.Bytes(), r.metadata, r.progress, r.tmCreate,
		); err != nil {
			t.Fatalf("could not insert row %d. err: %v", i, err)
		}
	}

	h := &handler{db: db}
	res, err := h.CallDialrouteStats(context.Background(), []uuid.UUID{routeA, routeB}, start, end)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := &dialroutestat.Stats{
		Total:    6,
		Answered: 2,
		HangupReasons: map[string]int{
			"normal":                       2,
			"failed":                       2,
			"busy":                         1,
			dialroutestat.HangupReasonNone: 1,
		},
	}
	if !reflect.DeepEqual(res, expect) {
		t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", expect, res)
	}
}
