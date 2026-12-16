package dbhandler

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	uuid "github.com/gofrs/uuid"

	commonutil "monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/dialroutestat"
)

// dialrouteStatsBuilder builds the aggregate of the outgoing calls that ended on the given dial routes.
//
// The window is on tm_create (it has an index); dialroute_id has none, so the cost grows with the calls of the window
// and the caller bounds the window and the id list.
//
// The calls of a provider diagnosis are left out: their metadata carries provider_diagnosis=true. The condition is
// COALESCE(<expr> = true, 0) = 0 so that a row without the key or without metadata stays in the count; a plain
// NOT (<expr> = true) is NULL for such a row and would drop it.
func dialrouteStatsBuilder(ids []uuid.UUID, start, end time.Time) squirrel.SelectBuilder {
	idArgs := make([]any, 0, len(ids))
	for _, id := range ids {
		idArgs = append(idArgs, id.Bytes())
	}

	// WHY squirrel.Expr: squirrel has no builder form for the MySQL JSON function and for the COALESCE expressions
	// below; the operands stay bound arguments (docs/conventions/database.md 7.1). The SQL text is pinned by a golden test
	// and executed on the two supported engines by the dbengine test.
	return squirrel.
		Select(
			"COALESCE("+string(call.FieldHangupReason)+", '')",
			"COUNT(*)",
			"SUM(CASE WHEN "+string(call.FieldTMProgressing)+" IS NOT NULL THEN 1 ELSE 0 END)",
		).
		From(callTable).
		Where(squirrel.Eq{string(call.FieldDirection): string(call.DirectionOutgoing)}).
		Where(squirrel.Eq{string(call.FieldStatus): string(call.StatusHangup)}).
		Where(squirrel.GtOrEq{string(call.FieldTMCreate): start.UTC().Format(commonutil.ISO8601Layout)}).
		Where(squirrel.Lt{string(call.FieldTMCreate): end.UTC().Format(commonutil.ISO8601Layout)}).
		Where(squirrel.Eq{string(call.FieldDialrouteID): idArgs}).
		Where(squirrel.Expr("COALESCE("+string(call.FieldHangupReason)+", '') <> ?", string(call.HangupReasonCanceled))).
		Where(squirrel.Expr("COALESCE(JSON_EXTRACT(" + string(call.FieldMetadata) + ", '$.provider_diagnosis') = true, 0) = 0")).
		GroupBy("1").
		PlaceholderFormat(squirrel.Question)
}

// CallDialrouteStats counts the hung up outgoing calls of [start, end) whose dialroute_id is one of the ids,
// by hangup reason. Calls cancelled by the originator and the calls of a provider diagnosis are not counted.
func (h *handler) CallDialrouteStats(ctx context.Context, ids []uuid.UUID, start, end time.Time) (*dialroutestat.Stats, error) {
	// the nil id is the default of dialroute_id: a call that took no route would match it
	valid := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil {
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return &dialroutestat.Stats{HangupReasons: map[string]int{}}, nil
	}
	ids = valid

	query, args, err := dialrouteStatsBuilder(ids, start, end).ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. CallDialrouteStats. err: %w", err)
	}

	rows, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. CallDialrouteStats. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := &dialroutestat.Stats{HangupReasons: map[string]int{}}
	for rows.Next() {
		var reason string
		var count, answered int
		if errScan := rows.Scan(&reason, &count, &answered); errScan != nil {
			return nil, fmt.Errorf("could not scan the row. CallDialrouteStats. err: %w", errScan)
		}

		if reason == "" {
			reason = dialroutestat.HangupReasonNone
		}
		res.HangupReasons[reason] += count
		res.Total += count
		res.Answered += answered
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. CallDialrouteStats. err: %w", err)
	}

	return res, nil
}
