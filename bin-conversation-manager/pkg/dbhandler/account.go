package dbhandler

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-conversation-manager/models/account"
)

var (
	accountsTable = "conversation_accounts"
)

// accountGetFromRow gets the account from the row.
func (h *handler) accountGetFromRow(row *sql.Rows) (*account.Account, error) {
	res := &account.Account{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. accountGetFromRow. err: %w", err)
	}

	return res, nil
}

// AccountCreate creates a new account record
func (h *handler) AccountCreate(ctx context.Context, ac *account.Account) error {
	now := h.utilHandler.TimeNow()

	// Set timestamps
	ac.TMCreate = now
	ac.TMUpdate = nil
	ac.TMDelete = nil

	// Use PrepareFields to get field map
	fields, err := commondatabasehandler.PrepareFields(ac)
	if err != nil {
		return fmt.Errorf("could not prepare fields. AccountCreate. err: %w", err)
	}

	// Use SetMap instead of Columns/Values
	sb := squirrel.
		Insert(accountsTable).
		SetMap(fields).
		PlaceholderFormat(squirrel.Question)

	query, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. AccountCreate. err: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not execute query. AccountCreate. err: %w", err)
	}

	_ = h.accountUpdateToCache(ctx, ac.ID)
	return nil
}

// accountGetFromDB gets the account info from the db.
func (h *handler) accountGetFromDB(ctx context.Context, id uuid.UUID) (*account.Account, error) {
	fields := commondatabasehandler.GetDBFields(&account.Account{})
	query, args, err := squirrel.
		Select(fields...).
		From(accountsTable).
		Where(squirrel.Eq{string(account.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build sql. accountGetFromDB. err: %w", err)
	}

	row, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. accountGetFromDB. err: %w", err)
	}
	defer func() {
		_ = row.Close()
	}()

	if !row.Next() {
		if err := row.Err(); err != nil {
			return nil, fmt.Errorf("row iteration error. accountGetFromDB. err: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.accountGetFromRow(row)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get account from row. accountGetFromDB. id: %s", id)
	}

	return res, nil
}

// accountUpdateToCache gets the account from the DB and update the cache.
func (h *handler) accountUpdateToCache(ctx context.Context, id uuid.UUID) error {

	res, err := h.accountGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.accountSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// accountSetToCache sets the given account to the cache
func (h *handler) accountSetToCache(ctx context.Context, u *account.Account) error {
	if err := h.cache.AccountSet(ctx, u); err != nil {
		return err
	}

	return nil
}

// accountGetFromCache returns account from the cache.
func (h *handler) accountGetFromCache(ctx context.Context, id uuid.UUID) (*account.Account, error) {

	// get from cache
	res, err := h.cache.AccountGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// AccountGetFromDB returns the account from the database without reading or writing the cache.
func (h *handler) AccountGetFromDB(ctx context.Context, id uuid.UUID) (*account.Account, error) {
	return h.accountGetFromDB(ctx, id)
}

// AccountGet returns the messagetarget.
func (h *handler) AccountGet(ctx context.Context, id uuid.UUID) (*account.Account, error) {

	res, err := h.accountGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.accountGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	_ = h.accountSetToCache(ctx, res)

	return res, nil
}

// AccountGets returns a list of account.
func (h *handler) AccountList(ctx context.Context, size uint64, token string, filters map[account.Field]any) ([]*account.Account, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	fields := commondatabasehandler.GetDBFields(&account.Account{})
	sb := squirrel.
		Select(fields...).
		From(accountsTable).
		Where(squirrel.Lt{string(account.FieldTMCreate): token}).
		OrderBy(string(account.FieldTMCreate) + " DESC").
		Limit(size).
		PlaceholderFormat(squirrel.Question)

	sb, err := commondatabasehandler.ApplyFields(sb, filters)
	if err != nil {
		return nil, fmt.Errorf("could not apply filters. AccountGets. err: %w", err)
	}

	query, args, err := sb.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. AccountGets. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. AccountGets. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*account.Account{}
	for rows.Next() {
		u, err := h.accountGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not get data. AccountGets, err: %w", err)
		}
		res = append(res, u)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. AccountGets. err: %w", err)
	}

	return res, nil
}

// AccountUpdate updates the account info.
func (h *handler) AccountUpdate(ctx context.Context, id uuid.UUID, fields map[account.Field]any) error {
	if len(fields) == 0 {
		return nil
	}

	fields[account.FieldTMUpdate] = h.utilHandler.TimeNow()

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("AccountUpdate: prepare fields failed: %w", err)
	}

	q := squirrel.Update(accountsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{"id": id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("AccountUpdate: build SQL failed: %w", err)
	}

	if _, err := h.db.ExecContext(ctx, sqlStr, args...); err != nil {
		return fmt.Errorf("AccountUpdate: exec failed: %w", err)
	}

	_ = h.accountUpdateToCache(ctx, id)
	return nil
}

func (h *handler) AccountDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	fields := map[account.Field]any{
		account.FieldTMUpdate: ts,
		account.FieldTMDelete: ts,
	}

	tmpFields, err := commondatabasehandler.PrepareFields(fields)
	if err != nil {
		return fmt.Errorf("AccountDelete: prepare fields failed: %w", err)
	}

	sb := squirrel.Update(accountsTable).
		SetMap(tmpFields).
		Where(squirrel.Eq{string(account.FieldID): id.Bytes()}).
		PlaceholderFormat(squirrel.Question)

	sqlStr, args, err := sb.ToSql()
	if err != nil {
		return fmt.Errorf("AccountDelete: build SQL failed: %w", err)
	}

	result, err := h.db.ExecContext(ctx, sqlStr, args...)
	if err != nil {
		return fmt.Errorf("AccountDelete: exec failed: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return errors.Wrapf(err, "could not get rows affected: %v", err)
	} else if rowsAffected == 0 {
		return ErrNotFound
	}

	_ = h.accountUpdateToCache(ctx, id)
	return nil
}
