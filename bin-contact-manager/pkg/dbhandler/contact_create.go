package dbhandler

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-contact-manager/models/contact"
)

// The whole contact is one transaction, so concurrent creates of neighbouring
// targets deadlock on the gap locks more often than a single address write.
// The retries wait a random, growing time so that they do not collide again.
const (
	contactCreateMaxDeadlockRetries = 10
	contactCreateRetryStep          = 20 * time.Millisecond
)

// ContactCreateWithRelations creates a contact with its addresses and tag
// assignments in one transaction: either all of them are written or none.
//
// Deadlocks retry the whole transaction. A duplicate address target rolls it
// back, runs the stale-row repair (a row left by a deleted contact) in its own
// transaction, at most once per address, and retries. Returns ErrConflict or
// ErrDuplicateTarget when an address belongs to someone else.
func (h *handler) ContactCreateWithRelations(ctx context.Context, c *contact.Contact, addresses []contact.Address, tagIDs []uuid.UUID) error {
	repaired := map[string]bool{}

	deadlocks := 0
	for {
		failed, err := h.contactCreateAttempt(ctx, c, addresses, tagIDs)
		if err == nil {
			break
		}

		if err == ErrDuplicateTarget && failed != nil {
			key := string(failed.Type) + " " + failed.Target
			if repaired[key] {
				return err
			}

			retry, errRepair := h.attemptStaleRowRepairNewTx(ctx, c.CustomerID, failed.Type, failed.Target, false)
			if errRepair == nil {
				if !retry {
					return err
				}
				// marked only after a repair that ran: a deadlocked one is tried again
				repaired[key] = true
				continue
			}
			err = errRepair
		}

		if err != ErrDeadlock {
			return err
		}
		deadlocks++
		if deadlocks >= contactCreateMaxDeadlockRetries {
			return fmt.Errorf("could not create the contact: exhausted retries under sustained deadlock. err: %w", err)
		}
		if errWait := waitRetry(ctx, deadlocks); errWait != nil {
			return errWait
		}
	}

	// update the cache
	_ = h.contactUpdateToCache(ctx, c.ID)

	return nil
}

// waitRetry waits a random time that grows with the number of the attempt.
func waitRetry(ctx context.Context, attempt int) error {
	wait := time.Duration(1+rand.Int64N(int64(contactCreateRetryStep))) * time.Duration(attempt) //nolint:gosec // jitter only, not a secret

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

// contactCreateAttempt runs one transaction. On an address failure it also
// returns that address.
func (h *handler) contactCreateAttempt(ctx context.Context, c *contact.Contact, addresses []contact.Address, tagIDs []uuid.UUID) (*contact.Address, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("could not begin transaction. ContactCreateWithRelations. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if err := h.contactInsert(ctx, tx, c); err != nil {
		return nil, err
	}

	for i := range addresses {
		a := addresses[i]
		if err := h.AddressCreateTx(ctx, tx, &a); err != nil {
			return &a, err
		}
	}

	done := map[uuid.UUID]bool{}
	for _, tagID := range tagIDs {
		if done[tagID] {
			continue
		}
		done[tagID] = true
		if err := h.tagAssignmentInsert(ctx, tx, c.ID, tagID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("could not commit transaction. ContactCreateWithRelations. err: %w", err)
	}
	committed = true

	return nil, nil
}

// contactInsert inserts the contact row on the given executor.
func (h *handler) contactInsert(ctx context.Context, execer sqlExecutor, c *contact.Contact) error {
	c.TMCreate = h.utilHandler.TimeNow()
	c.TMUpdate = nil
	c.TMDelete = nil

	// prepare fields for insert
	fields, err := commondatabasehandler.PrepareFields(c)
	if err != nil {
		return fmt.Errorf("could not prepare fields. contactInsert. err: %w", err)
	}

	query, args, err := sq.Insert(contactTable).SetMap(fields).ToSql()
	if err != nil {
		return fmt.Errorf("could not build query. contactInsert. err: %w", err)
	}

	if _, err := execer.ExecContext(ctx, query, args...); err != nil {
		if isMySQLDeadlock(err) {
			return ErrDeadlock
		}
		return fmt.Errorf("could not execute. contactInsert. err: %w", err)
	}

	return nil
}
