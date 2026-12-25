package dbhandler

import (
	"context"
	"fmt"

	sq "github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
)

// The writes of an unresolved address (contact_id IS NULL) touch the row only:
// an unresolved address has no ownership period. Both require the row to be
// still unresolved and return ErrStaleTarget when it is not (a claim or a
// delete came first), so the caller reads it again.

// AddressUpdateUnresolved updates target, name and detail of an unresolved
// address. A target held by a row of a deleted contact is repaired once, like
// AddressUpdate does; any other holder is ErrDuplicateTarget.
func (h *handler) AddressUpdateUnresolved(ctx context.Context, customerID, id uuid.UUID, fields map[string]any) error {
	err := h.addressUpdateUnresolvedOnce(ctx, customerID, id, fields)
	if err != ErrDuplicateTarget {
		return err
	}

	target, ok := fields["target"].(string)
	if !ok {
		return err
	}
	current, errGet := h.AddressGet(ctx, customerID, id)
	if errGet != nil {
		return errGet
	}
	retry, errRepair := h.attemptStaleRowRepairNewTx(ctx, customerID, commonaddress.Type(current.Type), target, false)
	if errRepair != nil {
		return errRepair
	}
	if !retry {
		return ErrDuplicateTarget
	}
	return h.addressUpdateUnresolvedOnce(ctx, customerID, id, fields)
}

func (h *handler) addressUpdateUnresolvedOnce(ctx context.Context, customerID, id uuid.UUID, fields map[string]any) error {
	// tm_update always changes, so an unchanged value still counts as a row
	q := sq.Update(addressTable).
		Set("tm_update", h.utilHandler.TimeNow()).
		Where(sq.Eq{"id": id.Bytes()}).
		Where(sq.Eq{"customer_id": customerID.Bytes()}).
		Where(sq.Eq{"contact_id": nil})
	for _, k := range []string{"target", "name", "detail"} {
		if v, ok := fields[k]; ok {
			q = q.Set(k, v)
		}
	}

	query, args, err := q.ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. AddressUpdateUnresolved. err: %w", err)
	}
	res, err := h.db.ExecContext(ctx, query, args...)
	if err != nil {
		if isDuplicateTargetErr(err) {
			return ErrDuplicateTarget
		}
		return fmt.Errorf("could not execute. AddressUpdateUnresolved. err: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("could not read rows affected. AddressUpdateUnresolved. err: %w", err)
	} else if n == 0 {
		return ErrStaleTarget
	}
	return nil
}

// AddressDeleteUnresolved deletes an unresolved address.
func (h *handler) AddressDeleteUnresolved(ctx context.Context, customerID, id uuid.UUID) error {
	query, args, err := sq.Delete(addressTable).
		Where(sq.Eq{"id": id.Bytes()}).
		Where(sq.Eq{"customer_id": customerID.Bytes()}).
		Where(sq.Eq{"contact_id": nil}).
		ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. AddressDeleteUnresolved. err: %w", err)
	}
	res, err := h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("could not execute. AddressDeleteUnresolved. err: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("could not read rows affected. AddressDeleteUnresolved. err: %w", err)
	} else if n == 0 {
		return ErrStaleTarget
	}
	return nil
}
