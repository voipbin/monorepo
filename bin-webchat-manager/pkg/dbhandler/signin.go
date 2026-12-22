package dbhandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-webchat-manager/models/signin"
)

const (
	poppyKeysTable               = "webchat_poppy_keys"
	poppyGrantsTable             = "webchat_poppy_grants"
	poppyAuthorizationCodesTable = "webchat_poppy_authorization_codes"
	poppyDeviceCodesTable        = "webchat_poppy_device_codes"
	poppyRefreshTokensTable      = "webchat_poppy_refresh_tokens"
)

const (
	// signinTxAttempts is how often a write transaction is run when the database asks to retry it.
	signinTxAttempts = 3

	// signinCleanupBatch and signinCleanupRounds limit one cleanup pass.
	signinCleanupBatch  uint64 = 100
	signinCleanupRounds int    = 100
)

// SigninExchange describes one exchange of a single use item (an authorization code, an approved
// device code or a refresh token) for a new refresh token. Exactly one of the three hashes is set.
type SigninExchange struct {
	GrantID uuid.UUID

	AuthorizationCodeHash []byte
	DeviceCodeHash        []byte
	RefreshTokenHash      []byte

	// GrantExpire, when set, is the new expiry of the grant (at a redemption).
	GrantExpire *time.Time

	// Token is stored when the item was not used before.
	Token *signin.RefreshToken

	// SuccessorSeed is stored on the rotated refresh token, in the write that marks it used.
	SuccessorSeed []byte

	// KeepGrantOnReuse reports a used item without revoking the grant, so that the caller decides.
	KeepGrantOnReuse bool
}

// SigninExchangeResult is the outcome of an exchange.
type SigninExchangeResult int

// list of exchange results
const (
	// SigninExchangeDone: the item is used now and the new token is stored.
	SigninExchangeDone SigninExchangeResult = iota
	// SigninExchangeReused: the item was used before; the grant is revoked unless KeepGrantOnReuse.
	SigninExchangeReused
	// SigninExchangeUnavailable: the grant is revoked, expired or gone; nothing changed.
	SigninExchangeUnavailable
)

// PoppyKeyCreate stores a signing key.
func (h *handler) PoppyKeyCreate(ctx context.Context, k *signin.Key) error {
	k.TMCreate = h.utilHandler.TimeNow()

	return h.signinInsert(ctx, h.db, poppyKeysTable, k)
}

// PoppyKeyList returns the signing keys of the configuration, the newest first.
func (h *handler) PoppyKeyList(ctx context.Context, poppyID uuid.UUID) ([]*signin.Key, error) {
	q := squirrel.
		Select(commondatabasehandler.GetDBFields(&signin.Key{})...).
		From(poppyKeysTable).
		Where(squirrel.Eq{"poppy_id": poppyID.Bytes()}).
		OrderBy("tm_create DESC", "kid DESC").
		PlaceholderFormat(squirrel.Question)

	return signinSelect[signin.Key](ctx, h.db, q)
}

// SigninGrantGet returns the grant.
func (h *handler) SigninGrantGet(ctx context.Context, id uuid.UUID) (*signin.Grant, error) {
	return signinSelectOne[signin.Grant](ctx, h.db, poppyGrantsTable, squirrel.Eq{"id": id.Bytes()})
}

// SigninGrantRevoke revokes the grant. A grant that is already revoked keeps its first revocation time.
func (h *handler) SigninGrantRevoke(ctx context.Context, id uuid.UUID) error {
	_, err := h.signinRevoke(ctx, h.db, id)

	return err
}

func (h *handler) signinRevoke(ctx context.Context, db signinExecer, id uuid.UUID) (int64, error) {
	now := h.utilHandler.TimeNow()

	return signinExec(ctx, db, squirrel.Update(poppyGrantsTable).
		Set("tm_revoke", now).
		Set("tm_update", now).
		Where(squirrel.Eq{"id": id.Bytes(), "tm_revoke": nil}))
}

// SigninAuthorizationCodeCreate stores a grant and its authorization code.
func (h *handler) SigninAuthorizationCodeCreate(ctx context.Context, g *signin.Grant, c *signin.AuthorizationCode) error {
	return h.signinTx(ctx, func(tx *sql.Tx) error {
		g.TMCreate = h.utilHandler.TimeNow()
		c.TMCreate = g.TMCreate
		if err := h.signinInsert(ctx, tx, poppyGrantsTable, g); err != nil {
			return err
		}

		return h.signinInsert(ctx, tx, poppyAuthorizationCodesTable, c)
	})
}

// SigninAuthorizationCodeGet returns the authorization code of the hash.
func (h *handler) SigninAuthorizationCodeGet(ctx context.Context, codeHash []byte) (*signin.AuthorizationCode, error) {
	return signinSelectOne[signin.AuthorizationCode](ctx, h.db, poppyAuthorizationCodesTable, squirrel.Eq{"code_hash": codeHash})
}

// SigninDeviceCodeCreate stores a device code. A user code already stored for the configuration is a
// duplicate error (see IsErrDuplicate).
func (h *handler) SigninDeviceCodeCreate(ctx context.Context, c *signin.DeviceCode) error {
	c.TMCreate = h.utilHandler.TimeNow()

	return h.signinInsert(ctx, h.db, poppyDeviceCodesTable, c)
}

// SigninDeviceCodeGet returns the device code of the hash.
func (h *handler) SigninDeviceCodeGet(ctx context.Context, deviceCodeHash []byte) (*signin.DeviceCode, error) {
	return signinSelectOne[signin.DeviceCode](ctx, h.db, poppyDeviceCodesTable, squirrel.Eq{"device_code_hash": deviceCodeHash})
}

// SigninDeviceCodeGetByUserCode returns the device code of the user code of the configuration.
func (h *handler) SigninDeviceCodeGetByUserCode(ctx context.Context, poppyID uuid.UUID, userCodeHash []byte) (*signin.DeviceCode, error) {
	return signinSelectOne[signin.DeviceCode](ctx, h.db, poppyDeviceCodesTable, squirrel.Eq{"poppy_id": poppyID.Bytes(), "user_code_hash": userCodeHash})
}

// SigninDeviceCodeApprove approves a pending, not expired device code and stores its grant.
// It returns false, and stores nothing, when the code is not pending any more.
func (h *handler) SigninDeviceCodeApprove(ctx context.Context, deviceCodeHash []byte, g *signin.Grant) (bool, error) {
	res := false
	err := h.signinTx(ctx, func(tx *sql.Tx) error {
		res = false
		now := h.utilHandler.TimeNow()

		n, err := signinExec(ctx, tx, squirrel.Update(poppyDeviceCodesTable).
			Set("status", string(signin.DeviceCodeStatusApproved)).
			Set("grant_id", g.ID.Bytes()).
			Where(squirrel.Eq{"device_code_hash": deviceCodeHash, "status": string(signin.DeviceCodeStatusPending)}).
			Where(squirrel.Gt{"tm_expire": now}))
		if err != nil || n == 0 {
			return err
		}

		g.TMCreate = now
		if err := h.signinInsert(ctx, tx, poppyGrantsTable, g); err != nil {
			return err
		}
		res = true

		return nil
	})

	return res, err
}

// SigninDeviceCodeDeny denies a pending, not expired device code.
func (h *handler) SigninDeviceCodeDeny(ctx context.Context, deviceCodeHash []byte) (bool, error) {
	n, err := signinExec(ctx, h.db, squirrel.Update(poppyDeviceCodesTable).
		Set("status", string(signin.DeviceCodeStatusDenied)).
		Where(squirrel.Eq{"device_code_hash": deviceCodeHash, "status": string(signin.DeviceCodeStatusPending)}).
		Where(squirrel.Gt{"tm_expire": h.utilHandler.TimeNow()}))

	return n > 0, err
}

// SigninDeviceCodePollMark records a poll, unless the last recorded one is after notAfter.
func (h *handler) SigninDeviceCodePollMark(ctx context.Context, deviceCodeHash []byte, notAfter time.Time) (bool, error) {
	n, err := signinExec(ctx, h.db, squirrel.Update(poppyDeviceCodesTable).
		Set("tm_last_poll", h.utilHandler.TimeNow()).
		Where(squirrel.Eq{"device_code_hash": deviceCodeHash}).
		Where(squirrel.Or{squirrel.Eq{"tm_last_poll": nil}, squirrel.LtOrEq{"tm_last_poll": notAfter}}))

	return n > 0, err
}

// SigninRefreshTokenGet returns the refresh token of the hash.
func (h *handler) SigninRefreshTokenGet(ctx context.Context, tokenHash []byte) (*signin.RefreshToken, error) {
	return signinSelectOne[signin.RefreshToken](ctx, h.db, poppyRefreshTokensTable, squirrel.Eq{"token_hash": tokenHash})
}

// SigninExchange marks the item used and stores the new refresh token, in one transaction.
// The grant row is updated first, which serializes the exchanges of one grant. The transaction has
// no plain read, so no consistent snapshot is taken.
func (h *handler) SigninExchange(ctx context.Context, e *SigninExchange) (SigninExchangeResult, error) {
	res := SigninExchangeUnavailable
	err := h.signinTx(ctx, func(tx *sql.Tx) error {
		res = SigninExchangeUnavailable
		now := h.utilHandler.TimeNow()

		lock := squirrel.Update(poppyGrantsTable).
			Set("tm_update", now).
			Where(squirrel.Eq{"id": e.GrantID.Bytes(), "tm_revoke": nil}).
			Where(squirrel.Gt{"tm_expire": now})
		if e.GrantExpire != nil {
			lock = lock.Set("tm_expire", e.GrantExpire)
		}
		n, err := signinExec(ctx, tx, lock)
		if err != nil || n == 0 {
			return err
		}

		var use squirrel.UpdateBuilder
		switch {
		case e.AuthorizationCodeHash != nil:
			use = squirrel.Update(poppyAuthorizationCodesTable).
				Set("tm_used", now).
				Where(squirrel.Eq{"code_hash": e.AuthorizationCodeHash, "tm_used": nil})
		case e.DeviceCodeHash != nil:
			use = squirrel.Update(poppyDeviceCodesTable).
				Set("status", string(signin.DeviceCodeStatusConsumed)).
				Where(squirrel.Eq{"device_code_hash": e.DeviceCodeHash, "status": string(signin.DeviceCodeStatusApproved)})
		case e.RefreshTokenHash != nil:
			use = squirrel.Update(poppyRefreshTokensTable).
				Set("tm_used", now).
				Set("successor_seed", e.SuccessorSeed).
				Where(squirrel.Eq{"token_hash": e.RefreshTokenHash, "tm_used": nil})
		default:
			return fmt.Errorf("the exchange has no item")
		}

		n, err = signinExec(ctx, tx, use)
		if err != nil {
			return err
		}
		if n == 0 {
			if !e.KeepGrantOnReuse {
				if _, errRevoke := h.signinRevoke(ctx, tx, e.GrantID); errRevoke != nil {
					return errRevoke
				}
			}
			res = SigninExchangeReused

			return nil
		}

		e.Token.TMCreate = now
		if err := h.signinInsert(ctx, tx, poppyRefreshTokensTable, e.Token); err != nil {
			return err
		}
		res = SigninExchangeDone

		return nil
	})
	if err != nil {
		return SigninExchangeUnavailable, err
	}

	return res, nil
}

// SigninCleanup removes the grants that expired or were revoked before the given time, together with
// their codes and tokens, and the device codes without a grant that expired before it. It reads the
// ids in batches and deletes by key, so it does not lock rows of live grants.
func (h *handler) SigninCleanup(ctx context.Context, before time.Time) error {
	for _, column := range []string{"tm_expire", "tm_revoke"} {
		for round := 0; round < signinCleanupRounds; round++ {
			ids, err := h.signinCleanupGrantIDs(ctx, column, before)
			if err != nil {
				return fmt.Errorf("could not list the ended grants. err: %w", err)
			}
			if len(ids) == 0 {
				break
			}

			for _, table := range []string{poppyAuthorizationCodesTable, poppyDeviceCodesTable, poppyRefreshTokensTable} {
				if _, err := signinExec(ctx, h.db, squirrel.Delete(table).Where(squirrel.Eq{"grant_id": ids})); err != nil {
					return fmt.Errorf("could not delete the items of ended grants. table: %s, err: %w", table, err)
				}
			}
			if _, err := signinExec(ctx, h.db, squirrel.Delete(poppyGrantsTable).Where(squirrel.Eq{"id": ids})); err != nil {
				return fmt.Errorf("could not delete the ended grants. err: %w", err)
			}
		}
	}

	for round := 0; round < signinCleanupRounds; round++ {
		codes, err := signinSelect[signin.DeviceCode](ctx, h.db, squirrel.
			Select(commondatabasehandler.GetDBFields(&signin.DeviceCode{})...).
			From(poppyDeviceCodesTable).
			Where(squirrel.Eq{"grant_id": nil}).
			Where(squirrel.Lt{"tm_expire": before}).
			Limit(signinCleanupBatch))
		if err != nil {
			return fmt.Errorf("could not list the expired device codes. err: %w", err)
		}
		if len(codes) == 0 {
			break
		}

		hashes := make([][]byte, 0, len(codes))
		for _, c := range codes {
			hashes = append(hashes, c.DeviceCodeHash)
		}
		// a code without a grant that has expired can not be approved any more
		if _, err := signinExec(ctx, h.db, squirrel.Delete(poppyDeviceCodesTable).Where(squirrel.Eq{"device_code_hash": hashes})); err != nil {
			return fmt.Errorf("could not delete the expired device codes. err: %w", err)
		}
	}

	return nil
}

func (h *handler) signinCleanupGrantIDs(ctx context.Context, column string, before time.Time) ([][]byte, error) {
	grants, err := signinSelect[signin.Grant](ctx, h.db, squirrel.
		Select(commondatabasehandler.GetDBFields(&signin.Grant{})...).
		From(poppyGrantsTable).
		Where(squirrel.Lt{column: before}).
		Limit(signinCleanupBatch))
	if err != nil {
		return nil, err
	}

	res := make([][]byte, 0, len(grants))
	for _, g := range grants {
		res = append(res, g.ID.Bytes())
	}

	return res, nil
}

// signinExecer is what *sql.DB and *sql.Tx share.
type signinExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// signinTx runs f in a transaction, again when the database asks to retry it.
func (h *handler) signinTx(ctx context.Context, f func(tx *sql.Tx) error) error {
	var err error
	for attempt := 0; attempt < signinTxAttempts; attempt++ {
		if err = h.signinTxOnce(ctx, f); !isErrRetryable(err) {
			return err
		}
	}

	return err
}

func (h *handler) signinTxOnce(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin the transaction. err: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // no-op after a commit
	}()

	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit the transaction. err: %w", err)
	}

	return nil
}

// isErrRetryable reports a deadlock, a lock wait timeout or a "record has changed" error.
func isErrRetryable(err error) bool {
	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) {
		return false
	}

	return mysqlErr.Number == 1213 || mysqlErr.Number == 1205 || mysqlErr.Number == 1020
}

func (h *handler) signinInsert(ctx context.Context, db signinExecer, table string, v any) error {
	fields, err := commondatabasehandler.PrepareFields(v)
	if err != nil {
		return fmt.Errorf("could not prepare fields. table: %s, err: %w", table, err)
	}

	query, args, err := squirrel.Insert(table).SetMap(fields).PlaceholderFormat(squirrel.Question).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. table: %s, err: %w", table, err)
	}

	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("could not insert. table: %s, err: %w", table, err)
	}

	return nil
}

// signinExec runs an update or a delete and returns the number of affected rows.
func signinExec(ctx context.Context, db signinExecer, b squirrel.Sqlizer) (int64, error) {
	query, args, err := b.ToSql()
	if err != nil {
		return 0, fmt.Errorf("could not build query. err: %w", err)
	}

	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("could not execute query. err: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("could not get the affected rows. err: %w", err)
	}

	return n, nil
}

func signinSelect[T any](ctx context.Context, db *sql.DB, b squirrel.SelectBuilder) ([]*T, error) {
	query, args, err := b.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. err: %w", err)
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. err: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	res := []*T{}
	for rows.Next() {
		v := new(T)
		if err := commondatabasehandler.ScanRow(rows, v); err != nil {
			return nil, fmt.Errorf("could not scan the row. err: %w", err)
		}
		res = append(res, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error. err: %w", err)
	}

	return res, nil
}

func signinSelectOne[T any](ctx context.Context, db *sql.DB, table string, where squirrel.Eq) (*T, error) {
	res, err := signinSelect[T](ctx, db, squirrel.
		Select(commondatabasehandler.GetDBFields(new(T))...).
		From(table).
		Where(where).
		PlaceholderFormat(squirrel.Question))
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, ErrNotFound
	}

	return res[0], nil
}
