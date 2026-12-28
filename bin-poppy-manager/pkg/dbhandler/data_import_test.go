package dbhandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
)

// regSourceNames finds the table and index names of the schema files, not the column poppy_id.
var regSourceNames = regexp.MustCompile(`(table |index |on |idx_)(poppy_)`)

// regColumnsAfterSplit finds the columns added after the split, which the source tables do not have.
var columnsAfterSplit = map[string]bool{"sign_in_email_enabled": true, "email": true}

var regColumnsAfterSplit = regexp.MustCompile(`(?m)^\s*(sign_in_email_enabled|email)\s[^\n]*\n`)

// newImportDatabase returns a database of its own with the tables of this service, the source tables of
// bin-webchat-manager and their version table. The package database is shared and holds rows of other tests.
func newImportDatabase(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.Must(uuid.NewV4())))
	if err != nil {
		t.Fatalf("could not open the database. err: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	files, err := filepath.Glob("../../scripts/database_scripts_test/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("could not find the schema files. err: %v", err)
	}
	for _, file := range files {
		raw, errRead := os.ReadFile(filepath.Clean(file))
		if errRead != nil {
			t.Fatalf("could not read the schema. err: %v", errRead)
		}
		execSQL(t, db, string(raw))
		if filepath.Base(file) == "poppy_data_imports.sql" {
			continue
		}
		// the source tables have the same columns under the old names
		source := regSourceNames.ReplaceAllString(regColumnsAfterSplit.ReplaceAllString(string(raw), ""), "${1}webchat_${2}")
		execSQL(t, db, strings.ReplaceAll(source, "webchat_poppy_poppies", "webchat_poppies"))
	}

	return db
}

func execSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()

	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("could not execute. query: %s, err: %v", query, err)
	}
}

// sourceReady records the migration state of bin-webchat-manager.
func sourceReady(t *testing.T, db *sql.DB, version int, dirty bool) {
	t.Helper()

	execSQL(t, db, "create table webchat_schema_migrations(version bigint, dirty boolean)")
	execSQL(t, db, "insert into webchat_schema_migrations(version, dirty) values(?, ?)", version, dirty)
}

// columns returns the column names of a table.
func columns(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()

	rows, err := db.Query("SELECT * FROM " + table + " LIMIT 0")
	if err != nil {
		t.Fatalf("could not query. err: %v", err)
	}
	defer func() { _ = rows.Close() }()

	res, err := rows.Columns()
	if err != nil {
		t.Fatalf("could not get the columns. err: %v", err)
	}

	return res
}

// fillSource writes one row with every column set into each source table and returns the values.
func fillSource(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()

	res := map[string][]string{}
	for _, table := range dataImportTables {
		cols := columns(t, db, table.source)
		values := make([]any, len(cols))
		marks := make([]string, len(cols))
		for i, c := range cols {
			values[i] = table.source + ":" + c
			marks[i] = "?"
			res[table.target] = append(res[table.target], table.source+":"+c)
		}
		execSQL(t, db, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table.source, strings.Join(cols, ", "), strings.Join(marks, ", ")), values...)
	}

	return res
}

// readRow returns the values of the one row of a table, in the order of the columns.
func readRow(t *testing.T, db *sql.DB, table string, cols []string) []string {
	t.Helper()

	values := make([]string, len(cols))
	targets := make([]any, len(cols))
	for i := range values {
		targets[i] = &values[i]
	}
	// CAST keeps the driver from reading a time column as a time
	selected := make([]string, len(cols))
	for i, c := range cols {
		selected[i] = "CAST(" + c + " AS TEXT)"
	}
	if err := db.QueryRow("SELECT " + strings.Join(selected, ", ") + " FROM " + table).Scan(targets...); err != nil {
		t.Fatalf("could not read. table: %s, err: %v", table, err)
	}

	return values
}

func newImportHandler(db *sql.DB) *handler {
	return &handler{utilHandler: utilhandler.NewUtilHandler(), db: db}
}

// Test_dataImportTables_everyColumn: a column that is not listed would be lost by the copy.
func Test_dataImportTables_everyColumn(t *testing.T) {
	db := newImportDatabase(t)
	split := regexp.MustCompile(`\s*,\s*`)

	if len(dataImportTables) != 6 {
		t.Fatalf("Wrong count of tables. got: %d", len(dataImportTables))
	}
	for _, table := range dataImportTables {
		listed := split.Split(table.columns, -1)
		slices.Sort(listed)
		for _, name := range []string{table.source, table.target} {
			// the columns added after the split are not copied: they take their default
			expect := slices.DeleteFunc(columns(t, db, name), func(c string) bool { return columnsAfterSplit[c] })
			slices.Sort(expect)
			if !slices.Equal(expect, listed) {
				t.Errorf("Wrong columns. table: %s, expect: %v, got: %v", name, expect, listed)
			}
		}
	}
}

func Test_DataImport(t *testing.T) {
	db := newImportDatabase(t)
	sourceReady(t, db, 11, false)
	expect := fillSource(t, db)
	h := newImportHandler(db)
	ctx := context.Background()

	if done, err := h.DataImportDone(ctx); err != nil || done {
		t.Fatalf("Wrong state before the copy. done: %t, err: %v", done, err)
	}

	res, err := h.DataImport(ctx)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !res.Copied || len(res.Rows) != len(dataImportTables) {
		t.Errorf("Wrong result. got: %+v", res)
	}
	for _, table := range dataImportTables {
		if res.Rows[table.target] != 1 {
			t.Errorf("Wrong row count. table: %s, got: %d", table.target, res.Rows[table.target])
		}
		if got := readRow(t, db, table.target, columns(t, db, table.source)); !slices.Equal(got, expect[table.target]) {
			t.Errorf("Wrong row. table: %s, expect: %v, got: %v", table.target, expect[table.target], got)
		}
		// the source is only read
		if n := countRows(t, db, "SELECT COUNT(*) FROM "+table.source); n != 1 {
			t.Errorf("Wrong source. table: %s, rows: %d", table.source, n)
		}
	}
	if done, errDone := h.DataImportDone(ctx); errDone != nil || !done {
		t.Errorf("Wrong state after the copy. done: %t, err: %v", done, errDone)
	}

	// a key that is deleted after the copy does not come back, and the old tables are not read any more
	execSQL(t, db, "DELETE FROM "+poppyKeysTable)
	res, err = h.DataImport(ctx)
	if err != nil || res.Copied {
		t.Errorf("Wrong second call. got: %+v, err: %v", res, err)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM "+poppyKeysTable); n != 0 {
		t.Errorf("The deleted key came back. rows: %d", n)
	}

	for _, table := range dataImportTables {
		execSQL(t, db, "DROP TABLE "+table.source)
	}
	execSQL(t, db, "DROP TABLE webchat_schema_migrations")
	if res, err = h.DataImport(ctx); err != nil || res.Copied {
		t.Errorf("Wrong call without the old tables. got: %+v, err: %v", res, err)
	}
}

func Test_DataImport_sourceNotReady(t *testing.T) {
	tests := []struct {
		name string

		prepare func(t *testing.T, db *sql.DB)
	}{
		{"no version table", func(*testing.T, *sql.DB) {}},
		{"no version row", func(t *testing.T, db *sql.DB) {
			execSQL(t, db, "create table webchat_schema_migrations(version bigint, dirty boolean)")
		}},
		{"version 3", func(t *testing.T, db *sql.DB) { sourceReady(t, db, 3, false) }},
		{"version 10", func(t *testing.T, db *sql.DB) { sourceReady(t, db, 10, false) }},
		{"dirty", func(t *testing.T, db *sql.DB) { sourceReady(t, db, 11, true) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newImportDatabase(t)
			tt.prepare(t, db)
			fillSource(t, db)

			_, err := newImportHandler(db).DataImport(context.Background())
			if !errors.Is(err, ErrDataImportSourceNotReady) {
				t.Errorf("Wrong match. expect: not ready, got: %v", err)
			}
			if n := countRows(t, db, "SELECT COUNT(*) FROM "+dataImportsTable) + countRows(t, db, "SELECT COUNT(*) FROM "+poppiesTable); n != 0 {
				t.Errorf("Something was written. rows: %d", n)
			}
		})
	}
}

// Test_DataImport_fails: a failed copy records nothing, also when the failure is a duplicate key: only a
// duplicate of the marker means that the data was copied.
func Test_DataImport_fails(t *testing.T) {
	tests := []struct {
		name string

		prepare func(t *testing.T, db *sql.DB)
	}{
		{"a target holds rows", func(t *testing.T, db *sql.DB) {
			execSQL(t, db, "INSERT INTO "+poppyRefreshTokensTable+" (token_hash) VALUES ('other')")
		}},
		{"a duplicate key while copying", func(t *testing.T, db *sql.DB) {
			// the second row of the last source table collides with the first one in the target
			execSQL(t, db, "DROP TABLE webchat_poppy_refresh_tokens")
			execSQL(t, db, "create table webchat_poppy_refresh_tokens(token_hash, grant_id, tm_create, tm_expire, tm_used, successor_seed)")
			execSQL(t, db, "INSERT INTO webchat_poppy_refresh_tokens (token_hash) VALUES ('a'), ('a')")
		}},
		{"a source table is missing", func(t *testing.T, db *sql.DB) {
			execSQL(t, db, "DROP TABLE webchat_poppy_refresh_tokens")
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newImportDatabase(t)
			sourceReady(t, db, 11, false)
			execSQL(t, db, "INSERT INTO webchat_poppies (id) VALUES ('p')")
			tt.prepare(t, db)

			res, err := newImportHandler(db).DataImport(context.Background())
			if err == nil {
				t.Fatalf("Wrong match. expect: error, got: %+v", res)
			}
			if errors.Is(err, ErrDataImportSourceNotReady) {
				t.Errorf("Wrong error. got: %v", err)
			}
			// the marker and the rows copied before the failure are rolled back
			if n := countRows(t, db, "SELECT COUNT(*) FROM "+dataImportsTable) + countRows(t, db, "SELECT COUNT(*) FROM "+poppiesTable); n != 0 {
				t.Errorf("Something was kept. rows: %d", n)
			}
		})
	}
}

// Test_DataImport_markerTaken: another instance committed between the look at the marker and the insert.
func Test_DataImport_markerTaken(t *testing.T) {
	db := newImportDatabase(t)
	sourceReady(t, db, 11, false)
	fillSource(t, db)
	// the look does not find the row, the insert collides with it
	execSQL(t, db, "DROP TABLE "+dataImportsTable)
	execSQL(t, db, "create table "+dataImportsTable+"(name varchar(32), tm_complete datetime(6))")
	execSQL(t, db, "create trigger taken before insert on "+dataImportsTable+
		" begin select raise(abort, 'UNIQUE constraint failed: poppy_data_imports.name'); end")

	res, err := newImportHandler(db).DataImport(context.Background())
	if err != nil || res.Copied {
		t.Errorf("Wrong match. expect: done by another, got: %+v, err: %v", res, err)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM "+poppiesTable); n != 0 {
		t.Errorf("Rows were copied. rows: %d", n)
	}
}

// Test_PoppyListDomainCheckAfterImport: a fresh verified result is left alone, every other active poppy is
// checked, the ones that are not verified first.
func Test_PoppyListDomainCheckAfterImport(t *testing.T) {
	db := newImportDatabase(t)
	h := newImportHandler(db)

	add := func(name string, status string, domainStatus string, checked any, deleted any) {
		execSQL(t, db, "INSERT INTO poppy_poppies (id, name, status, domain_status, tm_domain_check, tm_delete) VALUES (?, ?, ?, ?, ?, ?)",
			uuid.Must(uuid.NewV4()).Bytes(), name, status, domainStatus, checked, deleted)
	}
	now := h.utilHandler.TimeNow()
	old := now.Add(-2 * time.Hour)
	before := now.Add(-time.Hour)

	add("fresh verified", "active", "verified", now, nil)
	add("old verified", "active", "verified", old, nil)
	add("fresh failed", "active", "failed", now, nil)
	add("never checked", "active", "unverified", nil, nil)
	add("inactive", "inactive", "failed", old, nil)
	add("deleted", "active", "failed", old, now)

	names := func(limit uint64) []string {
		got, err := h.PoppyListDomainCheckAfterImport(context.Background(), &before, limit)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		res := []string{}
		for _, p := range got {
			res = append(res, p.Name)
		}
		return res
	}

	if got := names(10); !slices.Equal(got, []string{"never checked", "fresh failed", "old verified"}) {
		t.Errorf("Wrong poppies. got: %v", got)
	}
	// the limit cuts off verified ones
	if got := names(2); !slices.Equal(got, []string{"never checked", "fresh failed"}) {
		t.Errorf("Wrong poppies with the limit. got: %v", got)
	}
}
