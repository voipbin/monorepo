package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-interpret-manager/models/utterance"
)

const (
	utteranceTable = "interpret_utterances"
)

// utteranceGetFromRow scans the utterance from the row.
func (h *handler) utteranceGetFromRow(row *sql.Rows) (*utterance.Utterance, error) {
	res := &utterance.Utterance{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. utteranceGetFromRow. err: %w", err)
	}

	return res, nil
}

// UtteranceCreate creates a new utterance record.
func (h *handler) UtteranceCreate(ctx context.Context, u *utterance.Utterance) error {
	u.TMCreate = h.utilHandler.TimeNow()
	u.TMDelete = nil

	fields, err := commondatabasehandler.PrepareFields(u)
	if err != nil {
		return fmt.Errorf("could not prepare fields. UtteranceCreate. err: %w", err)
	}

	query, args, err := squirrel.
		Insert(utteranceTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. UtteranceCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. UtteranceCreate. err: %w", err)
	}

	return nil
}

// UtteranceList returns the utterances.
func (h *handler) UtteranceList(ctx context.Context, size uint64, token string, filters map[utterance.Field]any) ([]*utterance.Utterance, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&utterance.Utterance{})
	sb := squirrel.
		Select(fields...).
		From(utteranceTable).
		Where(squirrel.Lt{string(utterance.FieldTMCreate): token}).
		OrderBy(string(utterance.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. UtteranceList. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. UtteranceList. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. UtteranceList. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*utterance.Utterance{}
	for rows.Next() {
		u, err := h.utteranceGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. UtteranceList. err: %w", err)
		}
		res = append(res, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. UtteranceList. err: %w", err)
	}

	return res, nil
}

// execer is what a database and a transaction have in common.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// utteranceSoftDelete soft deletes the not yet deleted utterances of the interpret.
func utteranceSoftDelete(ctx context.Context, e execer, interpretID uuid.UUID, ts *time.Time) error {
	query, args, err := squirrel.
		Update(utteranceTable).
		Set(string(utterance.FieldTMDelete), ts).
		Where(squirrel.Eq{
			string(utterance.FieldInterpretID): interpretID.Bytes(),
			string(utterance.FieldTMDelete):    nil,
		}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. utteranceSoftDelete. err: %w", err)
	}

	if _, err := e.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. utteranceSoftDelete. err: %w", err)
	}

	return nil
}

// utteranceSoftDeleteTx soft deletes the utterances inside the given transaction.
func utteranceSoftDeleteTx(ctx context.Context, tx *sql.Tx, interpretID uuid.UUID, ts *time.Time) error {
	return utteranceSoftDelete(ctx, tx, interpretID, ts)
}

// UtteranceDeleteByInterpret soft deletes all utterances of the interpret.
func (h *handler) UtteranceDeleteByInterpret(ctx context.Context, interpretID uuid.UUID) error {
	return utteranceSoftDelete(ctx, h.db, interpretID, h.utilHandler.TimeNow())
}
