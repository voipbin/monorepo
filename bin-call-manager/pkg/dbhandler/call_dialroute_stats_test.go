package dbhandler

import (
	"context"
	"reflect"
	"testing"
	"time"

	uuid "github.com/gofrs/uuid"
)

func Test_dialrouteStatsBuilder_golden(t *testing.T) {
	idA := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	idB := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000b2")
	start := time.Date(2026, 12, 7, 3, 4, 5, 0, time.UTC)
	end := time.Date(2026, 12, 8, 3, 4, 5, 123000000, time.UTC)

	sql, args := mustToSQL(t, dialrouteStatsBuilder([]uuid.UUID{idA, idB}, start, end))

	wantSQL := "SELECT COALESCE(hangup_reason, ''), COUNT(*), SUM(CASE WHEN tm_progressing IS NOT NULL THEN 1 ELSE 0 END) " +
		"FROM call_calls " +
		"WHERE direction = ? AND status = ? AND tm_create >= ? AND tm_create < ? AND dialroute_id IN (?,?) " +
		"AND COALESCE(hangup_reason, '') <> ? " +
		"AND COALESCE(JSON_EXTRACT(metadata, '$.provider_diagnosis') = true, 0) = 0 " +
		"GROUP BY 1"
	wantArgs := []any{
		"outgoing", "hangup", "2026-12-07T03:04:05.000000Z", "2026-12-08T03:04:05.123000Z",
		idA.Bytes(), idB.Bytes(), "cancel",
	}

	if sql != wantSQL {
		t.Errorf("unexpected SQL.\nwant: %s\ngot:  %s", wantSQL, sql)
	}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Errorf("unexpected args.\nwant: %#v\ngot:  %#v", wantArgs, args)
	}
}

func Test_CallDialrouteStats_empty(t *testing.T) {
	h := &handler{}

	res, err := h.CallDialrouteStats(context.Background(), nil, time.Now().Add(-time.Hour), time.Now())
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Total != 0 || res.Answered != 0 || res.HangupReasons == nil || len(res.HangupReasons) != 0 {
		t.Errorf("Wrong match. got: %+v", res)
	}
}

func Test_CallDialrouteStats_nilIDsOnly(t *testing.T) {
	// no database is set: a query would panic on the nil handle, so the nil id must not reach it
	h := &handler{}
	res, err := h.CallDialrouteStats(context.Background(), []uuid.UUID{uuid.Nil}, time.Now().Add(-time.Hour), time.Now())
	if err != nil || res.Total != 0 {
		t.Errorf("Wrong match. got: %+v, %v", res, err)
	}
}
