package dbhandler

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"monorepo/bin-call-manager/models/call"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"github.com/Masterminds/squirrel"
)

// VOIP-1794: tests of call_manager_db_query_seconds. The tests read the delta of one series and do not run in parallel.

func dbSampleCount(t *testing.T, op, result string) uint64 {
	t.Helper()

	var out dto.Metric
	if err := promDBQuery.WithLabelValues(op, result).(prometheus.Metric).Write(&out); err != nil {
		t.Fatalf("Could not write the metric. err: %v", err)
	}

	return out.GetHistogram().GetSampleCount()
}

// dbOtherOpObserved tells whether any statement was observed with op=other.
func dbOtherOpObserved() bool {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return false
	}

	for _, family := range families {
		if family.GetName() != metricsNamespace+"_db_query_seconds" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "op" && label.GetValue() == opOther && metric.GetHistogram().GetSampleCount() > 0 {
					return true
				}
			}
		}
	}

	return false
}

func Test_opName(t *testing.T) {
	tests := []struct {
		name  string
		query string

		expect string
	}{
		{"select call", "SELECT id, name FROM call_calls WHERE id = ?", "select.call_calls"},
		{"select with for update suffix", "SELECT id FROM call_calls WHERE id = ? FOR UPDATE", "select.call_calls"},
		{"select lower case and newlines", "select id\nfrom call_channels\nwhere id = ?", "select.call_channels"},
		{"select with a quoted table", "SELECT id FROM `call_bridges` WHERE id = ?", "select.call_bridges"},
		{"select with a join keeps the first table", "SELECT a.id FROM call_calls a JOIN call_groupcalls b ON a.id = b.id", "select.call_calls"},
		{"insert", "INSERT INTO call_confbridges (id, name) VALUES (?, ?)", "insert.call_confbridges"},
		{"insert with the table before a parenthesis", "INSERT INTO call_recordings(id) VALUES (?)", "insert.call_recordings"},
		{"update", "UPDATE call_groupcalls SET name = ? WHERE id = ?", "update.call_groupcalls"},
		{"update lower case", "update call_outbound_configs set name = ?", "update.call_outbound_configs"},
		{"delete", "DELETE FROM call_recordings WHERE id = ?", "delete.call_recordings"},
		{"leading spaces", "   \n SELECT 1 FROM call_calls", "select.call_calls"},
		{"unknown table", "SELECT id FROM some_other_table", opOther},
		{"table that only starts like a known table", "SELECT id FROM call_calls_backup", opOther},
		{"unknown verb", "REPLACE INTO call_calls (id) VALUES (?)", opOther},
		{"set statement", "SET SESSION foo = 1", opOther},
		{"select without a table", "SELECT 1", opOther},
		{"empty", "", opOther},
		{"one word", "SELECT", opOther},
		{"update without a table", "UPDATE", opOther},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := opName(tt.query); got != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, got)
			}
		})
	}
}

// Test_opName_noAllocation pins that the parser does not allocate for the statement of a wide select.
func Test_opName_noAllocation(t *testing.T) {
	cols := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		cols = append(cols, "column_name_"+string(rune('a'+i%26)))
	}
	query := "SELECT " + strings.Join(cols, ", ") + " FROM call_calls WHERE id = ? FOR UPDATE"

	allocs := testing.AllocsPerRun(100, func() {
		if got := opName(query); got != "select.call_calls" {
			t.Fatalf("Wrong match. got: %s", got)
		}
	})
	if allocs != 0 {
		t.Errorf("Wrong match. allocations per run: %v, expect: 0", allocs)
	}
}

// Test_opName_everyStatementOfTheBuilders runs the opName on the statements that the builders of this package produce
// for each owned table, so that a builder that opName cannot read is found here by name.
func Test_opName_builders(t *testing.T) {
	fields := commondatabasehandler.GetDBFields(&call.Call{})

	selectSQL, _, err := squirrel.Select(fields...).From(callTable).Where(squirrel.Eq{string(call.FieldID): 1}).Suffix("FOR UPDATE").ToSql()
	if err != nil {
		t.Fatal(err)
	}
	if got := opName(selectSQL); got != "select.call_calls" {
		t.Errorf("Wrong match. select: %s", got)
	}

	updateSQL, _, err := squirrel.Update(callTable).Set("name", "x").Where(squirrel.Eq{"id": 1}).ToSql()
	if err != nil {
		t.Fatal(err)
	}
	if got := opName(updateSQL); got != "update.call_calls" {
		t.Errorf("Wrong match. update: %s", got)
	}
}

func Test_execContext_queryContext_observe(t *testing.T) {
	resetTestDB(t)
	ctx := context.Background()

	t.Run("exec ok is observed once", func(t *testing.T) {
		before := dbSampleCount(t, "delete.call_calls", resultOK)
		beforeErr := dbSampleCount(t, "delete.call_calls", resultError)

		if _, err := execContext(ctx, dbTest, "DELETE FROM call_calls WHERE id = ?", []byte("x")); err != nil {
			t.Fatal(err)
		}

		if got := dbSampleCount(t, "delete.call_calls", resultOK) - before; got != 1 {
			t.Errorf("Wrong match. ok delta: %d, expect: 1", got)
		}
		if got := dbSampleCount(t, "delete.call_calls", resultError) - beforeErr; got != 0 {
			t.Errorf("Wrong match. error delta: %d, expect: 0", got)
		}
	})

	t.Run("exec error is observed once with the error result", func(t *testing.T) {
		before := dbSampleCount(t, "update.call_calls", resultError)
		beforeOK := dbSampleCount(t, "update.call_calls", resultOK)

		if _, err := execContext(ctx, dbTest, "UPDATE call_calls SET no_such_column = 1"); err == nil {
			t.Fatal("Wrong match. expect an error, got none")
		}

		if got := dbSampleCount(t, "update.call_calls", resultError) - before; got != 1 {
			t.Errorf("Wrong match. error delta: %d, expect: 1", got)
		}
		if got := dbSampleCount(t, "update.call_calls", resultOK) - beforeOK; got != 0 {
			t.Errorf("Wrong match. ok delta: %d, expect: 0", got)
		}
	})

	t.Run("query ok and error", func(t *testing.T) {
		beforeOK := dbSampleCount(t, "select.call_channels", resultOK)
		beforeErr := dbSampleCount(t, "select.call_channels", resultError)

		rows, err := queryContext(ctx, dbTest, "SELECT id FROM call_channels WHERE id = ?", "x")
		if err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()

		if _, err := queryContext(ctx, dbTest, "SELECT no_such_column FROM call_channels"); err == nil {
			t.Fatal("Wrong match. expect an error, got none")
		}

		if got := dbSampleCount(t, "select.call_channels", resultOK) - beforeOK; got != 1 {
			t.Errorf("Wrong match. ok delta: %d, expect: 1", got)
		}
		if got := dbSampleCount(t, "select.call_channels", resultError) - beforeErr; got != 1 {
			t.Errorf("Wrong match. error delta: %d, expect: 1", got)
		}
	})
}

func Test_transaction_observe(t *testing.T) {
	resetTestDB(t)
	ctx := context.Background()

	h := &handler{db: dbTest}

	beginBefore := dbSampleCount(t, opTxBegin, resultOK)
	commitBefore := dbSampleCount(t, opTxCommit, resultOK)
	rollbackBefore := dbSampleCount(t, opTxRollback, resultOK)

	// no such call: CallTXStart begins and rolls back on its own.
	if _, _, err := h.CallTXStart(ctx, [16]byte{1}); err == nil {
		t.Fatal("Wrong match. expect ErrNotFound, got none")
	}
	if got := dbSampleCount(t, opTxBegin, resultOK) - beginBefore; got != 1 {
		t.Errorf("Wrong match. tx_begin delta: %d, expect: 1", got)
	}
	if got := dbSampleCount(t, opTxRollback, resultOK) - rollbackBefore; got != 1 {
		t.Errorf("Wrong match. tx_rollback delta: %d, expect: 1", got)
	}

	// finish with commit and with rollback.
	tx, err := dbTest.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.CallTXFinish(tx, true)
	if got := dbSampleCount(t, opTxCommit, resultOK) - commitBefore; got != 1 {
		t.Errorf("Wrong match. tx_commit delta: %d, expect: 1", got)
	}

	tx, err = dbTest.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.CallTXFinish(tx, false)
	if got := dbSampleCount(t, opTxRollback, resultOK) - rollbackBefore; got != 2 {
		t.Errorf("Wrong match. tx_rollback delta: %d, expect: 2", got)
	}
}

func Test_txCommit_error(t *testing.T) {
	ctx := context.Background()

	tx, err := dbTest.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	before := dbSampleCount(t, opTxCommit, resultError)
	if err := txCommit(tx); err == nil {
		t.Fatal("Wrong match. expect an error of a commit after the rollback, got none")
	}
	if got := dbSampleCount(t, opTxCommit, resultError) - before; got != 1 {
		t.Errorf("Wrong match. tx_commit error delta: %d, expect: 1", got)
	}
}

// the interface check: both *sql.DB and *sql.Tx satisfy sqlRunner.
var (
	_ sqlRunner = (*sql.DB)(nil)
	_ sqlRunner = (*sql.Tx)(nil)
)

func Benchmark_opName(b *testing.B) {
	cols := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		cols = append(cols, "column_name_"+string(rune('a'+i%26)))
	}
	query := "SELECT " + strings.Join(cols, ", ") + " FROM call_calls WHERE id = ? FOR UPDATE"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = opName(query)
	}
}

func Benchmark_observeDB(b *testing.B) {
	start := time.Now()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		observeDB("select.call_calls", start, nil)
	}
}
