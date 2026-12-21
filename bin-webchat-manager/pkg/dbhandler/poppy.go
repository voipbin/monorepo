package dbhandler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-webchat-manager/models/poppy"
)

const (
	webchatPoppiesTable = "webchat_poppies"
)

// poppyGetFromRow gets the poppy from the row.
// A NULL list column is returned as an empty list, so a read never yields a nil list.
func (h *handler) poppyGetFromRow(row *sql.Rows) (*poppy.Poppy, error) {
	res := &poppy.Poppy{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. poppyGetFromRow. err: %w", err)
	}

	if res.Domains == nil {
		res.Domains = []string{}
	}
	if res.BlockedClientIDs == nil {
		res.BlockedClientIDs = []string{}
	}

	return res, nil
}

// PoppyCreate creates new poppy record.
func (h *handler) PoppyCreate(ctx context.Context, p *poppy.Poppy) error {
	now := h.utilHandler.TimeNow()

	// Set timestamps
	p.TMCreate = now
	p.TMUpdate = nil
	p.TMDelete = nil

	fields, err := commondatabasehandler.PrepareFields(p)
	if err != nil {
		return fmt.Errorf("could not prepare fields. PoppyCreate. err: %w", err)
	}

	sb := squirrel.
		Insert(webchatPoppiesTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. PoppyCreate. err: %w", err)
	}

	// the error is wrapped with %w and keeps the driver text, so IsErrDuplicate still matches it.
	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. PoppyCreate. err: %w", err)
	}

	// update the cache
	_ = h.poppyUpdateToCache(ctx, p.ID)

	return nil
}

// poppyUpdateToCache gets the poppy from the DB and updates the cache.
func (h *handler) poppyUpdateToCache(ctx context.Context, id uuid.UUID) error {
	res, err := h.poppyGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.poppySetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// poppySetToCache sets the given poppy to the cache
func (h *handler) poppySetToCache(ctx context.Context, p *poppy.Poppy) error {
	if err := h.cache.PoppySet(ctx, p); err != nil {
		return err
	}

	return nil
}

// poppyGetFromCache returns poppy from the cache.
func (h *handler) poppyGetFromCache(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	res, err := h.cache.PoppyGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// poppyGetFromDB returns poppy from the DB.
func (h *handler) poppyGetFromDB(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	fields := commondatabasehandler.GetDBFields(&poppy.Poppy{})
	query, args, err := squirrel.
		Select(fields...).
		From(webchatPoppiesTable).
		Where(squirrel.Eq{string(poppy.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. poppyGetFromDB. err: %w", err)
	}

	return h.poppyQueryOne(ctx, "poppyGetFromDB", query, args)
}

// poppyQueryOne runs the query and returns the first row as a poppy, or ErrNotFound.
func (h *handler) poppyQueryOne(ctx context.Context, caller string, query string, args []any) (*poppy.Poppy, error) {
	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. %s. err: %w", caller, err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. %s. err: %w", caller, err)
		}
		return nil, ErrNotFound
	}

	res, err := h.poppyGetFromRow(row)
	if err != nil {
		return nil, fmt.Errorf("could not get data from row. %s. err: %w", caller, err)
	}

	return res, nil
}

// PoppyGet get poppy from the database. A deleted poppy is returned too (tm_delete is set).
func (h *handler) PoppyGet(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	res, err := h.poppyGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.poppyGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.poppySetToCache(ctx, res)

	return res, nil
}

// PoppyGetActiveBySlug returns the poppy of the slug that is not deleted and is active.
// It reads the database directly (no cache).
func (h *handler) PoppyGetActiveBySlug(ctx context.Context, slug string) (*poppy.Poppy, error) {
	fields := commondatabasehandler.GetDBFields(&poppy.Poppy{})
	query, args, err := squirrel.
		Select(fields...).
		From(webchatPoppiesTable).
		Where(squirrel.Eq{string(poppy.FieldSlug): slug}).
		Where(squirrel.Eq{string(poppy.FieldStatus): string(poppy.StatusActive)}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. PoppyGetActiveBySlug. err: %w", err)
	}

	return h.poppyQueryOne(ctx, "PoppyGetActiveBySlug", query, args)
}

// PoppyList returns poppies.
func (h *handler) PoppyList(ctx context.Context, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&poppy.Poppy{})
	sb := squirrel.
		Select(fields...).
		From(webchatPoppiesTable).
		Where(squirrel.Lt{string(poppy.FieldTMCreate): token}).
		OrderBy(string(poppy.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. PoppyList. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. PoppyList. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. PoppyList. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*poppy.Poppy{}
	for rows.Next() {
		u, err := h.poppyGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. PoppyList, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. PoppyList. err: %w", err)
	}

	return res, nil
}

// PoppyUpdate updates poppy fields of a poppy that is not deleted.
// A write that finds no live row is a no-op; the caller decides from a re-read.
func (h *handler) PoppyUpdate(ctx context.Context, id uuid.UUID, fields map[poppy.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[poppy.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("PoppyUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(webchatPoppiesTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(poppy.FieldID): id.Bytes()}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("PoppyUpdate: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("PoppyUpdate: exec failed: %w", err)
	}

	_ = h.poppyUpdateToCache(ctx, id)
	return nil
}

// PoppyDelete soft-deletes the poppy. A poppy that is already deleted keeps its first deletion time.
func (h *handler) PoppyDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	fields := map[poppy.Field]any{
		poppy.FieldTMUpdate: ts,
		poppy.FieldTMDelete: ts,
	}

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("PoppyDelete: prepare fields failed: %w", err)
	}

	sb := squirrel.Update(webchatPoppiesTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(poppy.FieldID): id.Bytes()}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("PoppyDelete: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("PoppyDelete: exec failed: %w", err)
	}

	// update the cache
	_ = h.poppyUpdateToCache(ctx, id)

	return nil
}
