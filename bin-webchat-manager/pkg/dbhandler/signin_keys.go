package dbhandler

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-webchat-manager/models/signin"
)

// signinClockSkew covers a clock difference between the instances that write and select grants.
const signinClockSkew = time.Minute

// PoppyKeyListAll returns the signing keys of every configuration.
func (h *handler) PoppyKeyListAll(ctx context.Context) ([]*signin.Key, error) {
	q := squirrel.
		Select(commondatabasehandler.GetDBFields(&signin.Key{})...).
		From(poppyKeysTable).
		PlaceholderFormat(squirrel.Question)

	return signinSelect[signin.Key](ctx, h.db, q)
}

// PoppyKeyDelete removes the signing keys.
func (h *handler) PoppyKeyDelete(ctx context.Context, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}

	values := make([][]byte, 0, len(ids))
	for _, id := range ids {
		values = append(values, id.Bytes())
	}

	_, err := signinExec(ctx, h.db, squirrel.Delete(poppyKeysTable).Where(squirrel.Eq{"id": values}))

	return err
}

// PoppyKeyUpdateEncryption replaces the stored private key when it still has the old encryption key
// version. It reports whether the row was changed.
func (h *handler) PoppyKeyUpdateEncryption(ctx context.Context, id uuid.UUID, oldVersion int, ciphertext []byte, version int) (bool, error) {
	n, err := signinExec(ctx, h.db, squirrel.Update(poppyKeysTable).
		Set("private_key_ciphertext", ciphertext).
		Set("encryption_key_version", version).
		Where(squirrel.Eq{"id": id.Bytes(), "encryption_key_version": oldVersion}))
	if err != nil {
		return false, err
	}

	return n > 0, nil
}

// PoppyKeyCleanup removes the keys that were superseded before supersededBefore (a newer key of the
// configuration was created before then), and the keys of configurations deleted before
// deletedBefore. The ids are selected first and the rows deleted by primary key.
func (h *handler) PoppyKeyCleanup(ctx context.Context, supersededBefore time.Time, deletedBefore time.Time) error {
	superseded := squirrel.
		Select("k.id").
		From(poppyKeysTable + " k").
		Where(squirrel.Expr("EXISTS (SELECT 1 FROM "+poppyKeysTable+" n WHERE n.poppy_id = k.poppy_id"+
			" AND n.tm_create < ? AND (n.tm_create > k.tm_create OR (n.tm_create = k.tm_create AND n.kid > k.kid)))", supersededBefore))
	deleted := squirrel.
		Select("k.id").
		From(poppyKeysTable + " k").
		Join(webchatPoppiesTable + " p ON p.id = k.poppy_id").
		Where(squirrel.Lt{"p.tm_delete": deletedBefore})

	for _, q := range []squirrel.SelectBuilder{superseded, deleted} {
		for round := 0; round < signinCleanupRounds; round++ {
			ids, err := h.signinIDs(ctx, q.Limit(signinCleanupBatch))
			if err != nil {
				return fmt.Errorf("could not list the keys to remove. err: %w", err)
			}
			if len(ids) == 0 {
				break
			}
			if err := h.PoppyKeyDelete(ctx, ids); err != nil {
				return fmt.Errorf("could not delete the signing keys. err: %w", err)
			}
		}
	}

	return nil
}

// SigninGrantRevokeByPoppy revokes the live grants of the configuration and returns their number.
// The grants are read in batches without locks and updated by primary key, so that rows of other
// configurations are not locked.
func (h *handler) SigninGrantRevokeByPoppy(ctx context.Context, poppyID uuid.UUID) (int64, error) {
	start := *h.utilHandler.TimeNow()

	q := squirrel.
		Select("id").
		From(poppyGrantsTable).
		Where(squirrel.Eq{"poppy_id": poppyID.Bytes(), "tm_revoke": nil}).
		Where(squirrel.Gt{"tm_expire": start.Add(-signinClockSkew)}).
		Where(squirrel.LtOrEq{"tm_create": start.Add(signinClockSkew)}).
		Limit(signinCleanupBatch)

	res := int64(0)
	for {
		ids, err := h.signinIDs(ctx, q)
		if err != nil {
			return res, fmt.Errorf("could not list the grants. err: %w", err)
		}
		if len(ids) == 0 {
			return res, nil
		}

		values := make([][]byte, 0, len(ids))
		for _, id := range ids {
			values = append(values, id.Bytes())
		}

		now := h.utilHandler.TimeNow()
		n, err := signinExec(ctx, h.db, squirrel.Update(poppyGrantsTable).
			Set("tm_revoke", now).
			Set("tm_update", now).
			Where(squirrel.Eq{"id": values, "tm_revoke": nil}))
		if err != nil {
			return res, fmt.Errorf("could not revoke the grants. err: %w", err)
		}
		res += n
	}
}

// signinIDs returns the ids of the query, which selects one id column.
func (h *handler) signinIDs(ctx context.Context, q squirrel.SelectBuilder) ([]uuid.UUID, error) {
	query, args, err := q.PlaceholderFormat(squirrel.Question).ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build the query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not run the query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []uuid.UUID{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("could not read the id. err: %w", err)
		}
		id, err := uuid.FromBytes(raw)
		if err != nil {
			return nil, fmt.Errorf("could not parse the id. err: %w", err)
		}
		res = append(res, id)
	}

	return res, rows.Err()
}
