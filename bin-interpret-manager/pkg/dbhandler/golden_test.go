package dbhandler

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-interpret-manager/models/interpret"
)

// goldenSelect is the select list of the session table: every column of the struct, in order.
var goldenSelect = "SELECT " + strings.Join(commondatabasehandler.GetDBFields(&interpret.Interpret{}), ", ")

// The statements below use syntax that the sqlite test database cannot prove for MySQL, so
// their text is pinned. Keys of SetMap and Eq are sorted by squirrel, so the text is stable.

func Test_buildStatusCAS_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a01")
	now := time.Date(2023, time.February, 15, 3, 22, 17, 0, time.UTC)

	tests := []struct {
		name      string
		from      []interpret.Status
		to        interpret.Status
		endReason interpret.EndReason
		fields    map[interpret.Field]any

		expectSQL   string
		expectCount int
	}{
		{
			name:        "ending with a reason",
			from:        []interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing},
			to:          interpret.StatusEnding,
			endReason:   interpret.EndReasonAPIStop,
			expectSQL:   "UPDATE interpret_interprets SET end_reason = ?, status = ?, tm_update = ? WHERE id = ? AND status IN (?,?,?)",
			expectCount: 7,
		},
		{
			name:        "progressing sets tm_start",
			from:        []interpret.Status{interpret.StatusStarting},
			to:          interpret.StatusProgressing,
			expectSQL:   "UPDATE interpret_interprets SET status = ?, tm_start = ?, tm_update = ? WHERE id = ? AND status IN (?)",
			expectCount: 5,
		},
		{
			name:        "ended sets tm_end",
			from:        []interpret.Status{interpret.StatusEnding},
			to:          interpret.StatusEnded,
			expectSQL:   "UPDATE interpret_interprets SET status = ?, tm_end = ?, tm_update = ? WHERE id = ? AND status IN (?)",
			expectCount: 5,
		},
		{
			name:        "extra fields",
			from:        []interpret.Status{interpret.StatusEnding},
			to:          interpret.StatusFailed,
			endReason:   interpret.EndReasonFailure,
			fields:      map[interpret.Field]any{interpret.FieldErrorMessage: "x"},
			expectSQL:   "UPDATE interpret_interprets SET end_reason = ?, error_message = ?, status = ?, tm_end = ?, tm_update = ? WHERE id = ? AND status IN (?)",
			expectCount: 7,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ub, err := buildStatusCAS(id, tt.from, tt.to, tt.endReason, tt.fields, &now)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			sql, args, err := ub.ToSql()
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if sql != tt.expectSQL {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expectSQL, sql)
			}
			if len(args) != tt.expectCount {
				t.Errorf("Wrong match. expect args: %d, got: %d", tt.expectCount, len(args))
			}
		})
	}
}

func Test_buildStatusCAS_extraFieldsWin(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a02")
	now := time.Date(2023, time.February, 15, 3, 22, 17, 0, time.UTC)
	custom := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)

	ub, err := buildStatusCAS(id, []interpret.Status{interpret.StatusEnding}, interpret.StatusEnded, interpret.EndReasonNone,
		map[interpret.Field]any{interpret.FieldTMEnd: &custom, interpret.FieldStatus: "ignored"}, &now)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	_, args, err := ub.ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// SET order: status, tm_end, tm_update. The status argument is the target, not the caller's value
	if args[0] != "ended" {
		t.Errorf("Wrong match. the target status must win. got: %v", args[0])
	}
	if got, ok := args[1].(*time.Time); !ok || !got.Equal(custom) {
		t.Errorf("Wrong match. the extra tm_end must win. got: %v", args[1])
	}
}

func Test_buildRotateLease_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a03")
	now := time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)

	sql, args, err := buildRotateLease(id, interpret.FlowOut, now, now.Add(15*time.Second)).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "UPDATE interpret_interprets SET tm_rotate = ? WHERE id = ? AND status = ? AND tm_rotate <= ?"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 4 || args[2] != "progressing" {
		t.Errorf("Wrong match. args: %v", args)
	}
}

func Test_buildRotateCommit_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a04")
	newID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a05")
	prevID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a06")
	next := time.Date(2023, time.February, 15, 4, 4, 0, 0, time.UTC)

	sql, args, err := buildRotateCommit(id, interpret.FlowOut, 2, newID, prevID, next).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "UPDATE interpret_interprets SET transcribe_generation = ?, transcribe_id = ?, prev_transcribe_id = ?, tm_rotate = ? WHERE id = ? AND status = ? AND transcribe_generation = ?"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}

	// generation+1 is stored, the expected generation is compared
	if len(args) != 7 || args[0] != 3 || args[6] != 2 || args[5] != "progressing" {
		t.Errorf("Wrong match. args: %v", args)
	}
}

func Test_buildListActiveByConfbridge_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a07")

	sql, args, err := buildListActiveByConfbridge(id).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := goldenSelect + " FROM interpret_interprets WHERE confbridge_id = ? AND status IN (?,?,?,?) ORDER BY tm_create ASC"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 5 || args[1] != "initiating" || args[2] != "starting" || args[3] != "progressing" || args[4] != "ending" {
		t.Errorf("Wrong match. args: %v", args)
	}
}

// The unbound peer row condition is the one of the design (section 5): the hangup query and the
// bind retry use the same text, so a row of the old pair model (no call_id and no peer call) is
// never matched.
func Test_buildListUnbound_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a08")

	tests := []struct {
		name       string
		build      func() (string, []any, error)
		expectSQL  string
		expectArgs []any
	}{
		{
			name:       "by peer call",
			build:      func() (string, []any, error) { return buildListUnboundByPeerCall(id).ToSql() },
			expectSQL:  goldenSelect + " FROM interpret_interprets WHERE status = ? AND call_id IS NULL AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL AND peer_call_id = ? ORDER BY tm_create ASC",
			expectArgs: []any{"initiating", id.Bytes()},
		},
		{
			name:       "all, limited",
			build:      func() (string, []any, error) { return buildListUnbound(20).ToSql() },
			expectSQL:  goldenSelect + " FROM interpret_interprets WHERE status = ? AND call_id IS NULL AND peer_call_id IS NOT NULL AND language IS NOT NULL AND tm_delete IS NULL ORDER BY tm_create ASC LIMIT 20",
			expectArgs: []any{"initiating"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sql, args, err := tt.build()
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if sql != tt.expectSQL {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expectSQL, sql)
			}
			if !reflect.DeepEqual(args, tt.expectArgs) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectArgs, args)
			}
		})
	}
}

func Test_buildBindCall_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a09")
	call := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a0a")
	now := time.Date(2023, time.February, 15, 4, 4, 0, 0, time.UTC)

	sql, args, err := buildBindCall(id, call, &now).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "UPDATE interpret_interprets SET call_id = ?, tm_update = ? WHERE id = ? AND status = ? AND call_id IS NULL AND tm_delete IS NULL"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 4 || !reflect.DeepEqual(args[2], id.Bytes()) || args[3] != "initiating" {
		t.Errorf("Wrong match. args: %v", args)
	}
}

func Test_buildRotateLease_inFlow_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a13")
	now := time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)

	sql, args, err := buildRotateLease(id, interpret.FlowIn, now, now.Add(15*time.Second)).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "UPDATE interpret_interprets SET in_tm_rotate = ? WHERE id = ? AND status = ? AND in_tm_rotate <= ?"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 4 || args[2] != "progressing" {
		t.Errorf("Wrong match. args: %v", args)
	}
}

func Test_buildRotateCommit_inFlow_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a14")
	newID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a15")
	prevID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a16")
	next := time.Date(2023, time.February, 15, 4, 4, 0, 0, time.UTC)

	sql, args, err := buildRotateCommit(id, interpret.FlowIn, 2, newID, prevID, next).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "UPDATE interpret_interprets SET in_transcribe_generation = ?, in_transcribe_id = ?, in_prev_transcribe_id = ?, in_tm_rotate = ? WHERE id = ? AND in_transcribe_generation = ? AND status = ?"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 7 || args[0] != 3 || args[5] != 2 || args[6] != "progressing" {
		t.Errorf("Wrong match. args: %v", args)
	}
}

// Test_buildRotateDue_golden pins the MySQL text of the rotate due scan: either due column, a COALESCE for each
// operand of LEAST (a NULL operand makes LEAST NULL in MySQL), the earlier due column first.
func Test_buildRotateDue_golden(t *testing.T) {
	due := time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)

	sql, args, err := buildRotateDue([]string{"id", "tm_rotate"}, due).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "SELECT id, tm_rotate FROM interpret_interprets WHERE status = ? AND (tm_rotate <= ? OR in_tm_rotate <= ?) " +
		"ORDER BY LEAST(COALESCE(tm_rotate, in_tm_rotate), COALESCE(in_tm_rotate, tm_rotate)) ASC LIMIT 100"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 3 || args[0] != "progressing" || args[1] != due || args[2] != due {
		t.Errorf("Wrong match. args: %v", args)
	}
}

// Test_buildCountActiveByCustomer_golden pins the weighted count: a both session is two slots and the sum of no
// row is 0.
func Test_buildCountActiveByCustomer_golden(t *testing.T) {
	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000a17")

	sql, args, err := buildCountActiveByCustomer(id).ToSql()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := "SELECT COALESCE(SUM(CASE WHEN direction = 'both' THEN 2 ELSE 1 END), 0) FROM interpret_interprets " +
		"WHERE customer_id = ? AND status IN (?,?,?,?) AND tm_delete IS NULL"
	if sql != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, sql)
	}
	if len(args) != 5 {
		t.Errorf("Wrong match. args: %v", args)
	}
}
