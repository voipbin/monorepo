package dbhandler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"
)

const speakingTable = "tts_manager_speaking"

func (h *dbHandler) speakingGetFromRow(row *sql.Rows) (*speaking.Speaking, error) {
	res := &speaking.Speaking{}
	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. speakingGetFromRow. err: %w", err)
	}
	return res, nil
}

func (h *dbHandler) SpeakingCreate(ctx context.Context, s *speaking.Speaking) error {
	s.TMCreate = h.util.TimeNow()

	fields, err := commondatabasehandler.PrepareFields(s)
	if err != nil {
		return fmt.Errorf("could not prepare fields. SpeakingCreate. err: %w", err)
	}

	query, args, err := squirrel.
		Insert(speakingTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. SpeakingCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. SpeakingCreate. err: %w", err)
	}

	return nil
}

func (h *dbHandler) SpeakingGet(ctx context.Context, id uuid.UUID) (*speaking.Speaking, error) {
	cols := commondatabasehandler.GetDBFields(&speaking.Speaking{})

	query, args, err := squirrel.
		Select(cols...).
		From(speakingTable).
		Where(squirrel.Eq{string(speaking.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. SpeakingGet. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. SpeakingGet. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("row error. SpeakingGet. err: %w", err)
		}
		return nil, ErrNotFound
	}

	return h.speakingGetFromRow(rows)
}

func (h *dbHandler) SpeakingGets(ctx context.Context, token string, size uint64, filters map[speaking.Field]any) ([]*speaking.Speaking, error) {
	if token == "" {
		token = h.util.TimeGetCurTime()
	}

	cols := commondatabasehandler.GetDBFields(&speaking.Speaking{})

	sb := squirrel.
		Select(cols...).
		From(speakingTable).
		Where(squirrel.Lt{string(speaking.FieldTMCreate): token}).
		OrderBy(string(speaking.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. SpeakingGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. SpeakingGets. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. SpeakingGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*speaking.Speaking{}
	for rows.Next() {
		s, err := h.speakingGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not scan row. SpeakingGets. err: %w", err)
		}
		res = append(res, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error. SpeakingGets. err: %w", err)
	}

	return res, nil
}

func (h *dbHandler) SpeakingUpdate(ctx context.Context, id uuid.UUID, fields map[speaking.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[speaking.FieldTMUpdate] = h.util.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("could not prepare fields. SpeakingUpdate. err: %w", err)
	}

	query, args, err := squirrel.
		Update(speakingTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{"id": id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. SpeakingUpdate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. SpeakingUpdate. err: %w", err)
	}

	return nil
}

func (h *dbHandler) SpeakingDelete(ctx context.Context, id uuid.UUID) error {
	now := h.util.TimeNow()
	fields := map[speaking.Field]any{
		speaking.FieldTMDelete: now,
		speaking.FieldTMUpdate: now,
	}

	return h.SpeakingUpdate(ctx, id, fields)
}

// SpeakingUpdateStatus changes the status of the speaking to `to` only when its status is one of
// `from`. It reports whether the row was changed, so that of concurrent callers only one acts.
func (h *dbHandler) SpeakingUpdateStatus(ctx context.Context, id uuid.UUID, from []speaking.Status, to speaking.Status) (bool, error) {
	fields, err := commondatabasehandler.PrepareFields(map[speaking.Field]any{
		speaking.FieldStatus:   to,
		speaking.FieldTMUpdate: h.util.TimeNow(),
	})
	if err != nil {
		return false, fmt.Errorf("could not prepare fields. SpeakingUpdateStatus. err: %w", err)
	}

	query, args, err := squirrel.
		Update(speakingTable).
		SetMap(fields).
		Where(squirrel.Eq{string(speaking.FieldID): id.Bytes()}).
		Where(squirrel.Eq{string(speaking.FieldStatus): from}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("could not build query. SpeakingUpdateStatus. err: %w", err)
	}

	res, err := h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("could not execute query. SpeakingUpdateStatus. err: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("could not get the affected rows. SpeakingUpdateStatus. err: %w", err)
	}

	return count > 0, nil
}

// SpeakingGetsByReference returns the sessions of the reference that are not stopped, deleted ones
// included.
func (h *dbHandler) SpeakingGetsByReference(ctx context.Context, referenceTypes []streaming.ReferenceType, referenceID uuid.UUID) ([]*speaking.Speaking, error) {
	cols := commondatabasehandler.GetDBFields(&speaking.Speaking{})

	query, args, err := squirrel.
		Select(cols...).
		From(speakingTable).
		Where(squirrel.Eq{string(speaking.FieldReferenceType): referenceTypes}).
		Where(squirrel.Eq{string(speaking.FieldReferenceID): referenceID.Bytes()}).
		Where(squirrel.Eq{string(speaking.FieldStatus): []speaking.Status{speaking.StatusInitiating, speaking.StatusActive}}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. SpeakingGetsByReference. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. SpeakingGetsByReference. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*speaking.Speaking{}
	for rows.Next() {
		s, err := h.speakingGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not scan row. SpeakingGetsByReference. err: %w", err)
		}
		res = append(res, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error. SpeakingGetsByReference. err: %w", err)
	}

	return res, nil
}
