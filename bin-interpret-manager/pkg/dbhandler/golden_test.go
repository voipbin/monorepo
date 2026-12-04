package dbhandler

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-interpret-manager/models/interpret"
)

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

	sql, args, err := buildRotateLease(id, now, now.Add(15*time.Second)).ToSql()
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

	tests := []struct {
		side      interpret.Side
		expectSQL string
	}{
		{
			interpret.SideOrigin,
			"UPDATE interpret_interprets SET transcribe_generation = ?, origin_transcribe_id = ?, origin_prev_transcribe_id = ?, tm_rotate = ? WHERE id = ? AND status = ? AND transcribe_generation = ?",
		},
		{
			interpret.SidePeer,
			"UPDATE interpret_interprets SET transcribe_generation = ?, peer_transcribe_id = ?, peer_prev_transcribe_id = ?, tm_rotate = ? WHERE id = ? AND status = ? AND transcribe_generation = ?",
		},
	}

	for _, tt := range tests {
		t.Run(string(tt.side), func(t *testing.T) {
			ub, err := buildRotateCommit(id, 2, tt.side, newID, prevID, next)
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

			// generation+1 is stored, the expected generation is compared
			if args[0] != 3 || args[6] != 2 || args[5] != "progressing" {
				t.Errorf("Wrong match. args: %v", args)
			}
		})
	}

	if _, err := buildRotateCommit(id, 2, interpret.Side(""), newID, prevID, next); err == nil {
		t.Errorf("Wrong match. an unknown side must be refused")
	}
}
