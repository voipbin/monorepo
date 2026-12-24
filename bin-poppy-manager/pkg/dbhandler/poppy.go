package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-poppy-manager/models/poppy"
)

// The tables are owned and migrated by this service.
const (
	poppiesTable = "poppy_poppies"
)

// poppyGetFromRow gets the poppy from the row.
// A NULL list column is returned as an empty list, so a read never yields a nil list.
func (h *handler) poppyGetFromRow(row *sql.Rows) (*poppy.Poppy, error) {
	res := &poppy.Poppy{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. poppyGetFromRow. err: %w", err)
	}

	res.Normalize()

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
		Insert(poppiesTable).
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
	res.Normalize() // an entry written by an earlier instance lacks the later fields

	return res, nil
}

// poppyGetFromDB returns poppy from the DB.
func (h *handler) poppyGetFromDB(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	fields := commondatabasehandler.GetDBFields(&poppy.Poppy{})
	query, args, err := squirrel.
		Select(fields...).
		From(poppiesTable).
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

// PoppyGetActiveByID returns the poppy of the id that is not deleted and is active.
// It reads the database directly and writes nothing to the cache: anonymous requests use it.
func (h *handler) PoppyGetActiveByID(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	fields := commondatabasehandler.GetDBFields(&poppy.Poppy{})
	query, args, err := squirrel.
		Select(fields...).
		From(poppiesTable).
		Where(squirrel.Eq{string(poppy.FieldID): id.Bytes()}).
		Where(squirrel.Eq{string(poppy.FieldStatus): string(poppy.StatusActive)}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. PoppyGetActiveByID. err: %w", err)
	}

	return h.poppyQueryOne(ctx, "PoppyGetActiveByID", query, args)
}

// PoppyList returns poppies.
func (h *handler) PoppyList(ctx context.Context, size uint64, token string, filters map[poppy.Field]any) ([]*poppy.Poppy, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&poppy.Poppy{})
	sb := squirrel.
		Select(fields...).
		From(poppiesTable).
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

	q := squirrel.Update(poppiesTable).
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

// PoppyUpdateIfUnchanged updates the fields only if the poppy was not changed since it was read:
// baseTMUpdate is the tm_update of that read (nil when it was never updated). It returns false when
// nothing was written because the poppy was changed or deleted.
func (h *handler) PoppyUpdateIfUnchanged(ctx context.Context, id uuid.UUID, baseTMUpdate *time.Time, fields map[poppy.Field]any) (bool, error) {
	fields[poppy.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateIfUnchanged: prepare fields failed: %w", err)
	}

	q := squirrel.Update(poppiesTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(poppy.FieldID): id.Bytes()}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		PlaceholderFormat(squirrel.Question)

	if baseTMUpdate == nil {
		q = q.Where(squirrel.Eq{string(poppy.FieldTMUpdate): nil})
	} else {
		q = q.Where(squirrel.Eq{string(poppy.FieldTMUpdate): *baseTMUpdate})
	}

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateIfUnchanged: build SQL failed: %w", err)
	}

	result, err := h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateIfUnchanged: exec failed: %w", err)
	}

	// tm_update always changes to the time of this write, so a matching row is counted as affected
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateIfUnchanged: could not get the affected rows: %w", err)
	}

	_ = h.poppyUpdateToCache(ctx, id)

	return affected > 0, nil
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

	sb := squirrel.Update(poppiesTable).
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

// PoppyGetFresh returns the poppy from the database, ignoring the cache, and writes it to the cache.
// A deleted poppy is returned too (tm_delete is set).
func (h *handler) PoppyGetFresh(ctx context.Context, id uuid.UUID) (*poppy.Poppy, error) {
	res, err := h.poppyGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// heal the cache
	_ = h.poppySetToCache(ctx, res)

	return res, nil
}

// PoppyListDomainCheckDue returns the active poppies that are not deleted and whose domains were not checked
// before the given time (never checked included), the least recently checked first.
func (h *handler) PoppyListDomainCheckDue(ctx context.Context, before *time.Time, limit uint64) ([]*poppy.Poppy, error) {
	sb := domainCheckCandidates(limit).
		Where(squirrel.Or{
			squirrel.Eq{string(poppy.FieldTMDomainCheck): nil},
			squirrel.Lt{string(poppy.FieldTMDomainCheck): before},
		}).
		OrderBy(string(poppy.FieldTMDomainCheck)+" ASC", string(poppy.FieldTMCreate)+" ASC")

	return h.poppyListByBuilder(ctx, "PoppyListDomainCheckDue", sb)
}

// PoppyListDomainCheckAfterImport returns the active poppies to check right after the data import: the due
// ones and every one that is not verified, whatever the age of its result. The ones that are not verified
// come first, so the limit cuts off verified ones.
func (h *handler) PoppyListDomainCheckAfterImport(ctx context.Context, before *time.Time, limit uint64) ([]*poppy.Poppy, error) {
	sb := domainCheckCandidates(limit).
		Where(squirrel.Or{
			squirrel.NotEq{string(poppy.FieldDomainStatus): string(poppy.DomainStatusVerified)},
			squirrel.Eq{string(poppy.FieldTMDomainCheck): nil},
			squirrel.Lt{string(poppy.FieldTMDomainCheck): before},
		}).
		OrderByClause("CASE WHEN "+string(poppy.FieldDomainStatus)+" = ? THEN 1 ELSE 0 END", string(poppy.DomainStatusVerified)).
		OrderBy(string(poppy.FieldTMDomainCheck)+" ASC", string(poppy.FieldTMCreate)+" ASC")

	return h.poppyListByBuilder(ctx, "PoppyListDomainCheckAfterImport", sb)
}

// domainCheckCandidates selects the active, not deleted poppies.
func domainCheckCandidates(limit uint64) squirrel.SelectBuilder {
	return squirrel.
		Select(commondatabasehandler.GetDBFields(&poppy.Poppy{})...).
		From(poppiesTable).
		Where(squirrel.Eq{string(poppy.FieldStatus): string(poppy.StatusActive)}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		Limit(limit).
		PlaceholderFormat(squirrel.Question)
}

// poppyListByBuilder runs the select and reads the poppies. name is the caller, for the errors.
func (h *handler) poppyListByBuilder(ctx context.Context, name string, sb squirrel.SelectBuilder) ([]*poppy.Poppy, error) {
	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. %s. err: %w", name, err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. %s. err: %w", name, err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*poppy.Poppy{}
	for rows.Next() {
		u, err := h.poppyGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. PoppyListDomainCheckDue, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. %s. err: %w", name, err)
	}

	return res, nil
}

// PoppyUpdateDomainCheck writes the result of a domain check, only if the poppy was not changed since it was
// read: baseTMUpdate is the tm_update of that read (nil when it was never updated). It returns false when
// the result was not written (the poppy was changed, deleted or written by another check), and the caller
// discards the result. tm_update is set to the time of the write.
func (h *handler) PoppyUpdateDomainCheck(ctx context.Context, id uuid.UUID, baseTMUpdate *time.Time, status poppy.DomainStatus, checkedAt *time.Time) (bool, error) {
	now := h.utilHandler.TimeNow()

	fields, err := commondatabasehandler.PrepareFields(map[poppy.Field]any{
		poppy.FieldDomainStatus:  status,
		poppy.FieldTMDomainCheck: checkedAt,
		poppy.FieldTMUpdate:      now,
	})
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateDomainCheck: prepare fields failed: %w", err)
	}

	q := squirrel.Update(poppiesTable).
		SetMap(fields).
		Where(squirrel.Eq{string(poppy.FieldID): id.Bytes()}).
		Where(squirrel.Eq{string(poppy.FieldTMDelete): nil}).
		PlaceholderFormat(squirrel.Question)

	if baseTMUpdate == nil {
		q = q.Where(squirrel.Eq{string(poppy.FieldTMUpdate): nil})
	} else {
		q = q.Where(squirrel.Eq{string(poppy.FieldTMUpdate): *baseTMUpdate})
	}

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateDomainCheck: build SQL failed: %w", err)
	}

	result, err := h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateDomainCheck: exec failed: %w", err)
	}

	// tm_update always changes to the time of this write, so a matching row is always counted as affected
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("PoppyUpdateDomainCheck: could not get the affected rows: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	_ = h.poppyUpdateToCache(ctx, id)

	return true, nil
}
