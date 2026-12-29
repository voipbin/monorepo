package dbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	commonaddress "monorepo/bin-common-handler/models/address"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-call-manager/models/groupcall"
)

var (
	groupcallTable = "call_groupcalls"
)

// groupcallGetFromRow gets the groupcall from the row.
func (h *handler) groupcallGetFromRow(row *sql.Rows) (*groupcall.Groupcall, error) {
	res := &groupcall.Groupcall{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. groupcallGetFromRow. err: %w", err)
	}

	// Initialize nil values to defaults
	if res.Source == nil {
		res.Source = &commonaddress.Address{}
	}
	if res.Destinations == nil {
		res.Destinations = []commonaddress.Address{}
	}
	if res.CallIDs == nil {
		res.CallIDs = []uuid.UUID{}
	}
	if res.GroupcallIDs == nil {
		res.GroupcallIDs = []uuid.UUID{}
	}

	return res, nil
}

// GroupcallCreate sets groupcall.
func (h *handler) GroupcallCreate(ctx context.Context, c *groupcall.Groupcall) error {
	now := h.utilHandler.TimeNow()

	// Set timestamps
	c.TMCreate = now
	c.TMUpdate = nil
	c.TMDelete = nil

	// Initialize nil slices/pointers
	if c.Source == nil {
		c.Source = &commonaddress.Address{}
	}
	if c.Destinations == nil {
		c.Destinations = []commonaddress.Address{}
	}
	if c.CallIDs == nil {
		c.CallIDs = []uuid.UUID{}
	}
	if c.GroupcallIDs == nil {
		c.GroupcallIDs = []uuid.UUID{}
	}

	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(c)
	if err != nil {
		return fmt.Errorf("could not prepare fields. GroupcallCreate. err: %w", err)
	}

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(groupcallTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. GroupcallCreate. err: %w", err)
	}

	if _, err := execContext(ctx, h.db, query, args...); err != nil {
		return errors.Wrap(err, "could not execute. GroupcallCreate.")
	}

	// update the cache
	_ = h.groupcallUpdateToCache(ctx, c.ID)

	return nil
}

// GroupcallGet returns groupcall.
//
// It always reads the database. The cache is filled by "read the row, then write the cache", so concurrent
// writers can leave an old value in it, and the groupcall's answer and ending decisions must not use one.
func (h *handler) GroupcallGet(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	res, err := h.groupcallGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.groupcallSetToCache(ctx, res)

	return res, nil
}

// GroupcallGets returns a list of groupcalls.
func (h *handler) GroupcallList(ctx context.Context, size uint64, token string, filters map[groupcall.Field]any) ([]*groupcall.Groupcall, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	dbFields := commondatabasehandler.GetDBFields(&groupcall.Groupcall{})
	sb := squirrel.
		Select(dbFields...).
		From(groupcallTable).
		Where(squirrel.Lt{string(groupcall.FieldTMCreate): token}).
		OrderBy(string(groupcall.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. GroupcallGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. GroupcallGets. err: %w", err)
	}

	rows, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. GroupcallGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*groupcall.Groupcall{}
	for rows.Next() {
		u, err := h.groupcallGetFromRow(rows)
		if err != nil {
			return nil, errors.Wrap(err, "Could not get data. GroupcallGets.")
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. GroupcallGets. err: %w", err)
	}

	return res, nil
}

// GroupcallUpdate updates groupcall fields using a generic typed field map
func (h *handler) GroupcallUpdate(ctx context.Context, id uuid.UUID, fields map[groupcall.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[groupcall.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("GroupcallUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(groupcallTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(groupcall.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("GroupcallUpdate: build SQL failed: %w", err)
	}

	if _, err := execContext(ctx, h.db, sqlStr, args...); err != nil {
		return fmt.Errorf("GroupcallUpdate: exec failed: %w", err)
	}

	_ = h.groupcallUpdateToCache(ctx, id)
	return nil
}

// groupcallUpdateIf updates the groupcall only when its row matches the given condition. It returns
// ErrGroupcallNotUpdated when no row was changed. tm_update is always written, so a matched row is always
// a changed row. The cache is refreshed in both cases.
func (h *handler) groupcallUpdateIf(ctx context.Context, id uuid.UUID, fields map[groupcall.Field]any, condition squirrel.Sqlizer) error {
	fields[groupcall.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("groupcallUpdateIf: prepare fields failed: %w", err)
	}

	query, args, err := squirrel.Update(groupcallTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(groupcall.FieldID): id.Bytes()}).
		Where(condition).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("groupcallUpdateIf: build SQL failed: %w", err)
	}

	res, err := execContext(ctx, h.db, query, args...)
	if err != nil {
		return fmt.Errorf("groupcallUpdateIf: exec failed: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("groupcallUpdateIf: could not get the affected rows: %w", err)
	}

	_ = h.groupcallUpdateToCache(ctx, id)

	if count == 0 {
		return ErrGroupcallNotUpdated
	}

	return nil
}

// groupcallEmptyID matches a uuid column which holds no id.
func groupcallEmptyID(field groupcall.Field) squirrel.Sqlizer {
	return squirrel.Or{
		squirrel.Eq{string(field): nil},
		squirrel.Expr(string(field)+" = ?", uuid.Nil.Bytes()),
	}
}

// groupcallUnanswered matches a groupcall which is progressing and has no answer.
func groupcallUnanswered() squirrel.Sqlizer {
	return squirrel.And{
		squirrel.Eq{string(groupcall.FieldStatus): groupcall.StatusProgressing},
		groupcallEmptyID(groupcall.FieldAnswerCallID),
		groupcallEmptyID(groupcall.FieldAnswerGroupcallID),
	}
}

// GroupcallSetAnswerCallID updates the answer call id.
//
// The first answer wins: it is refused when a chained groupcall answered already. A chained groupcall, and a top level
// one which hangs up the others, also refuse a second answer and an answer which arrives after their hangup started,
// because the caller has to hang that call up. Any other top level groupcall keeps the last answered call; the same
// call reporting its answer again changes nothing.
func (h *handler) GroupcallSetAnswerCallID(ctx context.Context, id uuid.UUID, answerCallID uuid.UUID) error {
	return h.groupcallUpdateIf(ctx, id, map[groupcall.Field]any{
		groupcall.FieldAnswerCallID: answerCallID,
	}, squirrel.And{
		groupcallEmptyID(groupcall.FieldAnswerGroupcallID),
		squirrel.Or{
			squirrel.And{
				groupcallEmptyID(groupcall.FieldMasterGroupcallID),
				squirrel.NotEq{string(groupcall.FieldAnswerMethod): groupcall.AnswerMethodHangupOthers},
				squirrel.Or{
					groupcallEmptyID(groupcall.FieldAnswerCallID),
					squirrel.Expr(string(groupcall.FieldAnswerCallID)+" != ?", answerCallID.Bytes()),
				},
			},
			groupcallUnanswered(),
		},
	})
}

// GroupcallAddCallID adds one call to the groupcall: it writes the given call ids and increments the call count in the
// database, so a concurrent hangup of another call is not lost. It is refused when the groupcall is not progressing,
// has dialed again since it was read, or (unanswered true) is answered already.
func (h *handler) GroupcallAddCallID(ctx context.Context, id uuid.UUID, callIDs []uuid.UUID, dialIndex int, unanswered bool) error {
	condition := squirrel.And{
		squirrel.Eq{string(groupcall.FieldStatus): groupcall.StatusProgressing},
		squirrel.Eq{string(groupcall.FieldDialIndex): dialIndex},
	}
	if unanswered {
		condition = append(condition, groupcallUnanswered())
	}

	tmp, err := json.Marshal(normalizeSlice(callIDs))
	if err != nil {
		return fmt.Errorf("GroupcallAddCallID: could not marshal the call ids: %w", err)
	}

	query, args, err := squirrel.Update(groupcallTable).
		Set(string(groupcall.FieldCallIDs), tmp).
		Set(string(groupcall.FieldCallCount), squirrel.Expr(string(groupcall.FieldCallCount)+" + 1")).
		Set(string(groupcall.FieldTMUpdate), h.utilHandler.TimeNow()).
		Where(squirrel.Eq{string(groupcall.FieldID): id.Bytes()}).
		Where(condition).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("GroupcallAddCallID: build SQL failed: %w", err)
	}

	res, err := execContext(ctx, h.db, query, args...)
	if err != nil {
		return fmt.Errorf("GroupcallAddCallID: exec failed: %w", err)
	}
	count, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("GroupcallAddCallID: could not get the affected rows: %w", err)
	}

	_ = h.groupcallUpdateToCache(ctx, id)

	if count == 0 {
		return ErrGroupcallNotUpdated
	}

	return nil
}

// GroupcallSetAnswerGroupcallID updates the answer groupcall id and the call which answered in it.
// It is refused when the groupcall is answered already or is not progressing.
func (h *handler) GroupcallSetAnswerGroupcallID(ctx context.Context, id uuid.UUID, answerGroupcallID uuid.UUID, answerCallID uuid.UUID) error {
	return h.groupcallUpdateIf(ctx, id, map[groupcall.Field]any{
		groupcall.FieldAnswerGroupcallID: answerGroupcallID,
		groupcall.FieldAnswerCallID:      answerCallID,
	}, groupcallUnanswered())
}

// groupcallGetFromDB returns groupcall from the DB.
func (h *handler) groupcallGetFromDB(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	fields := commondatabasehandler.GetDBFields(&groupcall.Groupcall{})
	query, args, err := squirrel.
		Select(fields...).
		From(groupcallTable).
		Where(squirrel.Eq{string(groupcall.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. groupcallGetFromDB. err: %w", err)
	}

	row, err := queryContext(ctx, h.db, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. groupcallGetFromDB. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. groupcallGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.groupcallGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get call. groupcallGetFromDB, err: %w", err)
	}

	return res, nil
}

// groupcallUpdateToCache gets the groupcall from the DB and update the cache.
func (h *handler) groupcallUpdateToCache(ctx context.Context, id uuid.UUID) error {
	res, err := h.groupcallGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.groupcallSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// groupcallSetToCache sets the given groupcall to the cache
func (h *handler) groupcallSetToCache(ctx context.Context, data *groupcall.Groupcall) error {
	if err := h.cache.GroupcallSet(ctx, data); err != nil {
		return err
	}
	return nil
}

// GroupcallDelete deletes the groupcall
func (h *handler) GroupcallDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()
	return h.GroupcallUpdate(ctx, id, map[groupcall.Field]any{
		groupcall.FieldTMUpdate: ts,
		groupcall.FieldTMDelete: ts,
	})
}

// buildGroupcallDecreaseCount builds an atomic `<column> = <column> - 1` update.
//
// WHY squirrel.Expr: the decrement must be evaluated by the database so the
// operation stays atomic — reading the value into Go and writing back value-1
// would introduce a lost-update race. squirrel's builder has no arithmetic
// form, so the expression is emitted raw. Sanctioned by
// docs/conventions/database.md §7.1, whose own example is exactly this
// arithmetic case. Precedent: bin-rag-manager/pkg/dbhandler/document.go:355
// ("retry_count": sq.Expr("retry_count + 1") inside SetMap).
//
// This deliberately does NOT route through GroupcallUpdate: that helper runs
// values through PrepareFields, which would reflect over the squirrel.Expr
// struct and JSON-marshal it instead of inlining it as SQL.
func buildGroupcallDecreaseCount(column string, id uuid.UUID, tmUpdate any) squirrel.UpdateBuilder {
	return squirrel.
		Update(groupcallTable).
		Set(column, squirrel.Expr(column+" - 1")).
		Set(string(groupcall.FieldTMUpdate), tmUpdate).
		Where(squirrel.Eq{string(groupcall.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)
}

// groupcallDecreaseCount executes the atomic decrement for the given column.
func (h *handler) groupcallDecreaseCount(ctx context.Context, column string, id uuid.UUID, funcName string) error {
	q, args, err := buildGroupcallDecreaseCount(column, id, h.utilHandler.TimeNow()).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. %s. err: %w", funcName, err)
	}

	if _, err := execContext(ctx, h.db, q, args...); err != nil {
		return fmt.Errorf("could not execute. %s. err: %w", funcName, err)
	}

	_ = h.groupcallUpdateToCache(ctx, id)
	return nil
}

// GroupcallDecreaseCallCount decreases the call count
func (h *handler) GroupcallDecreaseCallCount(ctx context.Context, id uuid.UUID) error {
	return h.groupcallDecreaseCount(ctx, string(groupcall.FieldCallCount), id, "GroupcallDecreaseCallCount")
}

// GroupcallDecreaseGroupcallCount decreases the groupcall count
func (h *handler) GroupcallDecreaseGroupcallCount(ctx context.Context, id uuid.UUID) error {
	return h.groupcallDecreaseCount(ctx, string(groupcall.FieldGroupcallCount), id, "GroupcallDecreaseGroupcallCount")
}

// GroupcallSetStatus updates the status. A hangup status is final: it is never written again.
func (h *handler) GroupcallSetStatus(ctx context.Context, id uuid.UUID, status groupcall.Status) error {
	return h.groupcallUpdateIf(ctx, id, map[groupcall.Field]any{
		groupcall.FieldStatus: status,
	}, squirrel.NotEq{string(groupcall.FieldStatus): groupcall.StatusHangup})
}

// GroupcallSetCallIDsAndCallCountAndDialIndex updates the call_ids and call_count and dial_index.
// It records the next dialing, so it is refused when the groupcall is answered or is not progressing.
func (h *handler) GroupcallSetCallIDsAndCallCountAndDialIndex(ctx context.Context, id uuid.UUID, callIDs []uuid.UUID, callCount int, dialIndex int) error {
	// normalizeSlice preserves this site's pre-migration behavior: a nil callIDs
	// slice must be stored as the JSON literal "[]", not "null". See the R-A
	// write table in normalization.go ("groupcall.CallIDs |
	// GroupcallSetCallIDsAndCallCountAndDialIndex | YES nil->[]").
	return h.groupcallUpdateIf(ctx, id, map[groupcall.Field]any{
		groupcall.FieldCallIDs:   normalizeSlice(callIDs),
		groupcall.FieldCallCount: callCount,
		groupcall.FieldDialIndex: dialIndex,
	}, groupcallUnanswered())
}

// GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex updates the groupcall_ids and groupcall_count and dial_index.
// It records the next dialing, so it is refused when the groupcall is answered or is not progressing.
func (h *handler) GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx context.Context, id uuid.UUID, groupcallIDs []uuid.UUID, groupcallCount int, dialIndex int) error {
	// normalizeSlice preserves this site's pre-migration behavior: a nil
	// groupcallIDs slice must be stored as the JSON literal "[]", not "null".
	// See the R-A write table in normalization.go ("groupcall.GroupcallIDs |
	// GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex | YES nil->[]").
	return h.groupcallUpdateIf(ctx, id, map[groupcall.Field]any{
		groupcall.FieldGroupcallIDs:   normalizeSlice(groupcallIDs),
		groupcall.FieldGroupcallCount: groupcallCount,
		groupcall.FieldDialIndex:      dialIndex,
	}, groupcallUnanswered())
}
