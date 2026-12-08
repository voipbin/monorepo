package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-interpret-manager/models/interpret"
)

const (
	interpretTable = "interpret_interprets"

	// reapLimit is the most rows one group of the reaper scan returns. The reaper runs every
	// few seconds, so a larger backlog is taken over by the next scans.
	reapLimit = 100
)

// interpretGetFromRow scans the interpret from the row.
func (h *handler) interpretGetFromRow(row *sql.Rows) (*interpret.Interpret, error) {
	res := &interpret.Interpret{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. interpretGetFromRow. err: %w", err)
	}

	return res, nil
}

// isZeroBytes returns true when every byte is zero (the nil uuid).
func isZeroBytes(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}

	return true
}

// statusStrings converts the statuses to plain strings for the IN clause.
func statusStrings(statuses []interpret.Status) []string {
	res := make([]string, 0, len(statuses))
	for _, s := range statuses {
		res = append(res, string(s))
	}

	return res
}

// InterpretCreate creates a new interpret record.
func (h *handler) InterpretCreate(ctx context.Context, i *interpret.Interpret) error {
	now := h.utilHandler.TimeNow()

	// tm_update is set at the creation too: it is the heartbeat of the reaper
	i.TMCreate = now
	i.TMUpdate = now
	i.TMDelete = nil

	fields, err := commondatabasehandler.PrepareFields(i)
	if err != nil {
		return fmt.Errorf("could not prepare fields. InterpretCreate. err: %w", err)
	}

	// an unset call id is NULL, not 16 zero bytes: the unbound peer row is found by call_id IS NULL
	// and peer_call_id IS NOT NULL
	for _, f := range []interpret.Field{interpret.FieldCallID, interpret.FieldPeerCallID} {
		if v, ok := fields[string(f)].([]byte); ok && isZeroBytes(v) {
			fields[string(f)] = nil
		}
	}

	query, args, err := squirrel.
		Insert(interpretTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. InterpretCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. InterpretCreate. err: %w", err)
	}

	return nil
}

// InterpretGet returns the interpret.
func (h *handler) InterpretGet(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	fields := commondatabasehandler.GetDBFields(&interpret.Interpret{})
	query, args, err := squirrel.
		Select(fields...).
		From(interpretTable).
		Where(squirrel.Eq{string(interpret.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. InterpretGet. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. InterpretGet. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. InterpretGet. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.interpretGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get data from row. InterpretGet. id: %s, err: %w", id, err)
	}

	return res, nil
}

// InterpretList returns the interprets.
func (h *handler) InterpretList(ctx context.Context, size uint64, token string, filters map[interpret.Field]any) ([]*interpret.Interpret, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&interpret.Interpret{})
	sb := squirrel.
		Select(fields...).
		From(interpretTable).
		Where(squirrel.Lt{string(interpret.FieldTMCreate): token}).
		OrderBy(string(interpret.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. InterpretList. err: %w", err)
	}

	return h.interpretQuery(ctx, sb, "InterpretList")
}

// interpretQuery runs the select and scans all rows.
func (h *handler) interpretQuery(ctx context.Context, sb squirrel.SelectBuilder, caller string) ([]*interpret.Interpret, error) {
	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. %s. err: %w", caller, err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. %s. err: %w", caller, err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*interpret.Interpret{}
	for rows.Next() {
		u, err := h.interpretGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. %s. err: %w", caller, err)
		}
		res = append(res, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. %s. err: %w", caller, err)
	}

	return res, nil
}

// InterpretUpdate updates the interpret fields.
func (h *handler) InterpretUpdate(ctx context.Context, id uuid.UUID, fields map[interpret.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	// do not write into the map of the caller
	data := make(map[interpret.Field]any, len(fields)+1)
	for k, v := range fields {
		data[k] = v
	}
	data[interpret.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmp, err := commondatabasehandler.PrepareFields(data)
	if err != nil {
		return fmt.Errorf("InterpretUpdate: prepare fields failed: %w", err)
	}

	query, args, err := squirrel.
		Update(interpretTable).
		SetMap(tmp).
		Where(squirrel.Eq{string(interpret.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("InterpretUpdate: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("InterpretUpdate: exec failed: %w", err)
	}

	return nil
}

// InterpretDelete soft deletes the interpret and its utterances in one transaction.
func (h *handler) InterpretDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("InterpretDelete: begin failed: %w", err)
	}
	defer func() {
		// no effect after a commit
		_ = tx.Rollback()
	}()

	if err := utteranceSoftDeleteTx(ctx, tx, id, ts); err != nil {
		return fmt.Errorf("InterpretDelete: %w", err)
	}

	tmp, err := commondatabasehandler.PrepareFields(map[interpret.Field]any{
		interpret.FieldTMUpdate: ts,
		interpret.FieldTMDelete: ts,
	})
	if err != nil {
		return fmt.Errorf("InterpretDelete: prepare fields failed: %w", err)
	}

	query, args, err := squirrel.
		Update(interpretTable).
		SetMap(tmp).
		Where(squirrel.Eq{string(interpret.FieldID): id.Bytes()}).
		Where(squirrel.Expr(string(interpret.FieldTMDelete) + " IS NULL")).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("InterpretDelete: build SQL failed: %w", err)
	}

	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("InterpretDelete: exec failed: %w", err)
	}
	// a row that is already deleted (or gone) is not deleted twice: the loser must not publish a second event
	if n, errRows := res.RowsAffected(); errRows == nil && n == 0 {
		return ErrNotFound
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("InterpretDelete: commit failed: %w", err)
	}

	return nil
}

// countWeightExpr sums the concurrent slots of the sessions: a both session runs two flows and uses two slots.
// The sum of no row is NULL, COALESCE makes it 0.
const countWeightExpr = "COALESCE(SUM(CASE WHEN " + string(interpret.FieldDirection) + " = 'both' THEN 2 ELSE 1 END), 0)"

// buildCountActiveByCustomer builds the query of the used slots of the customer.
func buildCountActiveByCustomer(customerID uuid.UUID) squirrel.SelectBuilder {
	return squirrel.
		Select(countWeightExpr).
		From(interpretTable).
		Where(squirrel.Eq{
			string(interpret.FieldCustomerID): customerID.Bytes(),
			string(interpret.FieldStatus):     statusStrings(interpret.ActiveStatuses()),
			string(interpret.FieldTMDelete):   nil,
		}).
		PlaceholderFormat(squirrel.Question)
}

// InterpretCountActiveByCustomer counts the concurrent slots that the active sessions of the customer use.
// A both session uses two, any other session one.
func (h *handler) InterpretCountActiveByCustomer(ctx context.Context, customerID uuid.UUID) (int, error) {
	query, args, err := buildCountActiveByCustomer(customerID).ToSql()
	if err != nil {
		return 0, fmt.Errorf("could not build query. InterpretCountActiveByCustomer. err: %w", err)
	}

	var res int
	if err := h.db.QueryRowContext(ctx, query, args...).Scan(&res); err != nil {
		return 0, fmt.Errorf("could not query. InterpretCountActiveByCustomer. err: %w", err)
	}

	return res, nil
}

// buildStatusCAS builds the compare-and-set update of the status.
func buildStatusCAS(id uuid.UUID, from []interpret.Status, to interpret.Status, endReason interpret.EndReason, fields map[interpret.Field]any, now *time.Time) (squirrel.UpdateBuilder, error) {
	data := map[interpret.Field]any{}

	// the defaults first, so that the extra fields of the caller win
	data[interpret.FieldTMUpdate] = now
	switch to {
	case interpret.StatusProgressing:
		data[interpret.FieldTMStart] = now
	case interpret.StatusEnded, interpret.StatusFailed:
		data[interpret.FieldTMEnd] = now
	}
	if endReason != interpret.EndReasonNone {
		data[interpret.FieldEndReason] = string(endReason)
	}
	for k, v := range fields {
		data[k] = v
	}
	data[interpret.FieldStatus] = string(to)

	tmp, err := commondatabasehandler.PrepareFields(data)
	if err != nil {
		return squirrel.UpdateBuilder{}, fmt.Errorf("prepare fields failed: %w", err)
	}

	return squirrel.
		Update(interpretTable).
		SetMap(tmp).
		Where(squirrel.Eq{
			string(interpret.FieldID):     id.Bytes(),
			string(interpret.FieldStatus): statusStrings(from),
		}).
		PlaceholderFormat(squirrel.Question), nil
}

// execCAS runs the update and reports whether a row was changed.
func (h *handler) execCAS(ctx context.Context, ub squirrel.UpdateBuilder, caller string) (bool, error) {
	query, args, err := ub.ToSql()
	if err != nil {
		return false, fmt.Errorf("%s: build SQL failed: %w", caller, err)
	}

	res, err := h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("%s: exec failed: %w", caller, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: could not get the affected rows: %w", caller, err)
	}

	return n > 0, nil
}

// InterpretStatusCAS moves the status of the interpret.
func (h *handler) InterpretStatusCAS(ctx context.Context, id uuid.UUID, from []interpret.Status, to interpret.Status, endReason interpret.EndReason, fields map[interpret.Field]any) (bool, error) {
	if len(from) == 0 {
		return false, fmt.Errorf("InterpretStatusCAS: the from statuses are empty")
	}

	ub, err := buildStatusCAS(id, from, to, endReason, fields, h.utilHandler.TimeNow())
	if err != nil {
		return false, fmt.Errorf("InterpretStatusCAS: %w", err)
	}

	return h.execCAS(ctx, ub, "InterpretStatusCAS")
}

// rotateColumns are the columns of one flow that the rotation reads and writes.
type rotateColumns struct {
	tmRotate   interpret.Field
	generation interpret.Field
	transcribe interpret.Field
	prev       interpret.Field
}

// rotateColumnsOf returns the columns of the flow: the out flow uses the columns without a prefix, the in
// flow the in_ columns.
func rotateColumnsOf(flow interpret.Flow) rotateColumns {
	if flow == interpret.FlowIn {
		return rotateColumns{
			tmRotate:   interpret.FieldInTMRotate,
			generation: interpret.FieldInTranscribeGeneration,
			transcribe: interpret.FieldInTranscribeID,
			prev:       interpret.FieldInPrevTranscribeID,
		}
	}

	return rotateColumns{
		tmRotate:   interpret.FieldTMRotate,
		generation: interpret.FieldTranscribeGeneration,
		transcribe: interpret.FieldTranscribeID,
		prev:       interpret.FieldPrevTranscribeID,
	}
}

// buildRotateLease builds the lease update of the rotation of one flow.
func buildRotateLease(id uuid.UUID, flow interpret.Flow, now time.Time, leaseUntil time.Time) squirrel.UpdateBuilder {
	c := rotateColumnsOf(flow)

	return squirrel.
		Update(interpretTable).
		Set(string(c.tmRotate), leaseUntil).
		Where(squirrel.Eq{
			string(interpret.FieldID):     id.Bytes(),
			string(interpret.FieldStatus): string(interpret.StatusProgressing),
		}).
		Where(squirrel.LtOrEq{string(c.tmRotate): now}).
		PlaceholderFormat(squirrel.Question)
}

// InterpretRotateLease claims the rotation of one flow of the interpret.
func (h *handler) InterpretRotateLease(ctx context.Context, id uuid.UUID, flow interpret.Flow, now time.Time, leaseUntil time.Time) (bool, error) {
	return h.execCAS(ctx, buildRotateLease(id, flow, now, leaseUntil), "InterpretRotateLease")
}

// buildRotateCommit builds the commit update of the rotation of one flow.
func buildRotateCommit(id uuid.UUID, flow interpret.Flow, generation int, newID uuid.UUID, prevID uuid.UUID, nextRotate time.Time) squirrel.UpdateBuilder {
	c := rotateColumnsOf(flow)

	return squirrel.
		Update(interpretTable).
		Set(string(c.generation), generation+1).
		Set(string(c.transcribe), newID.Bytes()).
		Set(string(c.prev), prevID.Bytes()).
		Set(string(c.tmRotate), nextRotate).
		Where(squirrel.Eq{
			string(interpret.FieldID):     id.Bytes(),
			string(interpret.FieldStatus): string(interpret.StatusProgressing),
			string(c.generation):          generation,
		}).
		PlaceholderFormat(squirrel.Question)
}

// InterpretRotateCommit commits the rotation of the transcribe of one flow of the session.
func (h *handler) InterpretRotateCommit(ctx context.Context, id uuid.UUID, flow interpret.Flow, generation int, newID uuid.UUID, prevID uuid.UUID, nextRotate time.Time) (bool, error) {
	return h.execCAS(ctx, buildRotateCommit(id, flow, generation, newID, prevID, nextRotate), "InterpretRotateCommit")
}

// buildListActiveByConfbridge builds the query of the active sessions of the confbridge.
// Soft deleted rows are not skipped: the media of a deleted session still has to be cleaned up.
func buildListActiveByConfbridge(confbridgeID uuid.UUID) squirrel.SelectBuilder {
	return squirrel.
		Select(commondatabasehandler.GetDBFields(&interpret.Interpret{})...).
		From(interpretTable).
		Where(squirrel.Eq{
			string(interpret.FieldConfbridgeID): confbridgeID.Bytes(),
			string(interpret.FieldStatus):       statusStrings(interpret.ActiveStatuses()),
		}).
		OrderBy(string(interpret.FieldTMCreate) + " ASC").
		PlaceholderFormat(squirrel.Question)
}

// InterpretListActiveByConfbridge returns every active session of the confbridge.
func (h *handler) InterpretListActiveByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error) {
	return h.interpretQuery(ctx, buildListActiveByConfbridge(confbridgeID), "InterpretListActiveByConfbridge")
}

// unboundWhere is the one definition of an unbound peer row: waiting in initiating, no call yet,
// and created with a peer call and a language (rows of the old pair model have no call_id either,
// but a NULL language, so they are never matched), and not soft deleted. The hangup lookup, the
// bind retry and the reaper use it.
func unboundWhere(sb squirrel.SelectBuilder) squirrel.SelectBuilder {
	return sb.Where(squirrel.Eq{string(interpret.FieldStatus): string(interpret.StatusInitiating)}).
		Where(squirrel.Expr(string(interpret.FieldCallID) + " IS NULL")).
		Where(squirrel.Expr(string(interpret.FieldPeerCallID) + " IS NOT NULL")).
		Where(squirrel.Expr(string(interpret.FieldLanguage) + " IS NOT NULL")).
		Where(squirrel.Expr(string(interpret.FieldTMDelete) + " IS NULL"))
}

// buildListUnboundByPeerCall builds the query of the unbound peer rows of a peer call.
func buildListUnboundByPeerCall(peerCallID uuid.UUID) squirrel.SelectBuilder {
	return unboundWhere(squirrel.
		Select(commondatabasehandler.GetDBFields(&interpret.Interpret{})...).
		From(interpretTable)).
		Where(squirrel.Eq{string(interpret.FieldPeerCallID): peerCallID.Bytes()}).
		OrderBy(string(interpret.FieldTMCreate) + " ASC").
		PlaceholderFormat(squirrel.Question)
}

// InterpretListUnboundByPeerCall returns the unbound peer rows whose peer call is the given call.
func (h *handler) InterpretListUnboundByPeerCall(ctx context.Context, peerCallID uuid.UUID) ([]*interpret.Interpret, error) {
	return h.interpretQuery(ctx, buildListUnboundByPeerCall(peerCallID), "InterpretListUnboundByPeerCall")
}

// buildListUnbound builds the query of the unbound peer rows, oldest first.
func buildListUnbound(limit uint64) squirrel.SelectBuilder {
	return unboundWhere(squirrel.
		Select(commondatabasehandler.GetDBFields(&interpret.Interpret{})...).
		From(interpretTable)).
		OrderBy(string(interpret.FieldTMCreate) + " ASC").
		Limit(limit).
		PlaceholderFormat(squirrel.Question)
}

// InterpretListUnbound returns at most limit unbound peer rows, oldest first.
func (h *handler) InterpretListUnbound(ctx context.Context, limit uint64) ([]*interpret.Interpret, error) {
	return h.interpretQuery(ctx, buildListUnbound(limit), "InterpretListUnbound")
}

// buildBindCall builds the compare-and-set update of the bind.
func buildBindCall(id uuid.UUID, callID uuid.UUID, now *time.Time) squirrel.UpdateBuilder {
	return squirrel.
		Update(interpretTable).
		Set(string(interpret.FieldCallID), callID.Bytes()).
		Set(string(interpret.FieldTMUpdate), now).
		Where(squirrel.Eq{
			string(interpret.FieldID):     id.Bytes(),
			string(interpret.FieldStatus): string(interpret.StatusInitiating),
		}).
		Where(squirrel.Expr(string(interpret.FieldCallID) + " IS NULL")).
		Where(squirrel.Expr(string(interpret.FieldTMDelete) + " IS NULL")).
		PlaceholderFormat(squirrel.Question)
}

// InterpretBindCall binds the call to an unbound initiating session. It returns true for the caller
// that did it, and false when the row was bound by another caller or is not initiating any more.
func (h *handler) InterpretBindCall(ctx context.Context, id uuid.UUID, callID uuid.UUID) (bool, error) {
	return h.execCAS(ctx, buildBindCall(id, callID, h.utilHandler.TimeNow()), "InterpretBindCall")
}

// rotateDueOrder orders the rows by the earlier of the two due columns. Each column is wrapped in COALESCE
// with the other one, because LEAST is NULL in MySQL as soon as one operand is NULL (a row has the in
// column only when it has an in flow).
const rotateDueOrder = "LEAST(COALESCE(" + string(interpret.FieldTMRotate) + ", " + string(interpret.FieldInTMRotate) + "), COALESCE(" +
	string(interpret.FieldInTMRotate) + ", " + string(interpret.FieldTMRotate) + ")) ASC"

// buildRotateDue builds the query of the progressing sessions that have a flow whose rotation is due. A NULL
// column is never due.
func buildRotateDue(fields []string, rotateDue time.Time) squirrel.SelectBuilder {
	return squirrel.
		Select(fields...).
		From(interpretTable).
		Where(squirrel.Eq{string(interpret.FieldStatus): string(interpret.StatusProgressing)}).
		Where(squirrel.Or{
			squirrel.LtOrEq{string(interpret.FieldTMRotate): rotateDue},
			squirrel.LtOrEq{string(interpret.FieldInTMRotate): rotateDue},
		}).
		OrderBy(rotateDueOrder).
		Limit(reapLimit).
		PlaceholderFormat(squirrel.Question)
}

// InterpretReapCandidates returns the sessions the reaper has to look at.
func (h *handler) InterpretReapCandidates(ctx context.Context, stuckBefore time.Time, rotateDue time.Time, initiatingBefore time.Time) (*interpret.ReapCandidates, error) {
	fields := commondatabasehandler.GetDBFields(&interpret.Interpret{})

	stuck, err := h.interpretQuery(ctx, squirrel.
		Select(fields...).
		From(interpretTable).
		Where(squirrel.Eq{string(interpret.FieldStatus): []string{string(interpret.StatusStarting), string(interpret.StatusEnding)}}).
		Where(squirrel.Lt{string(interpret.FieldTMUpdate): stuckBefore}).
		OrderBy(string(interpret.FieldTMUpdate)+" ASC").
		Limit(reapLimit).
		PlaceholderFormat(squirrel.Question), "InterpretReapCandidates(stuck)")
	if err != nil {
		return nil, err
	}

	due, err := h.interpretQuery(ctx, buildRotateDue(fields, rotateDue), "InterpretReapCandidates(rotate)")
	if err != nil {
		return nil, err
	}

	initiating, err := h.interpretQuery(ctx, squirrel.
		Select(fields...).
		From(interpretTable).
		Where(squirrel.Eq{string(interpret.FieldStatus): string(interpret.StatusInitiating)}).
		Where(squirrel.Lt{string(interpret.FieldTMCreate): initiatingBefore}).
		OrderBy(string(interpret.FieldTMCreate)+" ASC").
		Limit(reapLimit).
		PlaceholderFormat(squirrel.Question), "InterpretReapCandidates(initiating)")
	if err != nil {
		return nil, err
	}

	return &interpret.ReapCandidates{
		Stuck:      stuck,
		RotateDue:  due,
		Initiating: initiating,
	}, nil
}

// InterpretClaimStuck claims a stuck session by refreshing its tm_update.
func (h *handler) InterpretClaimStuck(ctx context.Context, id uuid.UUID, olderThan time.Time) (bool, error) {
	ub := squirrel.
		Update(interpretTable).
		Set(string(interpret.FieldTMUpdate), h.utilHandler.TimeNow()).
		Where(squirrel.Eq{
			string(interpret.FieldID):     id.Bytes(),
			string(interpret.FieldStatus): []string{string(interpret.StatusStarting), string(interpret.StatusEnding)},
		}).
		Where(squirrel.Lt{string(interpret.FieldTMUpdate): olderThan}).
		PlaceholderFormat(squirrel.Question)

	return h.execCAS(ctx, ub, "InterpretClaimStuck")
}

// InterpretUsageAdd adds to the usage counters.
func (h *handler) InterpretUsageAdd(ctx context.Context, id uuid.UUID, utterances int, translateInChars int, translateOutChars int, ttsChars int) error {
	query, args, err := squirrel.
		Update(interpretTable).
		Set(string(interpret.FieldUtteranceCount), squirrel.Expr(string(interpret.FieldUtteranceCount)+" + ?", utterances)).
		Set(string(interpret.FieldTranslateInChars), squirrel.Expr(string(interpret.FieldTranslateInChars)+" + ?", translateInChars)).
		Set(string(interpret.FieldTranslateOutChars), squirrel.Expr(string(interpret.FieldTranslateOutChars)+" + ?", translateOutChars)).
		Set(string(interpret.FieldTTSChars), squirrel.Expr(string(interpret.FieldTTSChars)+" + ?", ttsChars)).
		Where(squirrel.Eq{string(interpret.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("InterpretUsageAdd: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("InterpretUsageAdd: exec failed: %w", err)
	}

	return nil
}
