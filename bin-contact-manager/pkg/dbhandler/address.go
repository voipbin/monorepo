package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-contact-manager/models/contact"
)

const (
	// addressTable is the unified store for a contact's identifiers
	// (phone numbers and emails), replacing the legacy contact_phone_numbers
	// and contact_emails tables (VOIP-1207).
	addressTable = "contact_addresses"
)

// addressRow mirrors the contact_addresses columns the handler reads back.
type addressRow struct {
	ID         uuid.UUID  `db:"id,uuid"`
	CustomerID uuid.UUID  `db:"customer_id,uuid"`
	ContactID  uuid.UUID  `db:"contact_id,uuid"`
	Type       string     `db:"type"`
	Target     string     `db:"target"`
	TargetName string     `db:"target_name"`
	Name       string     `db:"name"`
	Detail     string     `db:"detail"`
	IsPrimary  bool       `db:"is_primary"`
	TMCreate   *time.Time `db:"tm_create"`
}

// addressRowColumns is the ordered SELECT column list matching addressRow.
func addressRowColumns() []string {
	return commondatabasehandler.GetDBFields(&addressRow{})
}

// scanFullAddressRow scans a single contact_addresses row into contact.Address.
func scanFullAddressRow(rows *sql.Rows) (*contact.Address, error) {
	r := &addressRow{}
	if err := commondatabasehandler.ScanRow(rows, r); err != nil {
		return nil, fmt.Errorf("could not scan the row. scanFullAddressRow. err: %w", err)
	}
	return &contact.Address{
		Address: commonaddress.Address{
			Type:       commonaddress.Type(r.Type),
			Target:     r.Target,
			TargetName: r.TargetName,
			Name:       r.Name,
			Detail:     r.Detail,
		},
		ID:         r.ID,
		CustomerID: r.CustomerID,
		ContactID:  r.ContactID,
		IsPrimary:  r.IsPrimary,
		TMCreate:   r.TMCreate,
	}, nil
}

// AddressCreate creates a new address in contact_addresses, wrapping
// AddressCreateTx (design §5.1) in a BeginTx/commit/retry loop. Retries
// on ErrDeadlock up to addressMaxDeadlockRetries (design §5.3), the same
// 1062-classification idiom used elsewhere in this package. On
// ErrDuplicateTarget (design
// §4 round-27/28/32's duplicate-key path), attempts a stale-row repair in
// its OWN fresh transaction (round-32: never inside the poisoned
// transaction that saw the 1062), then retries the create attempt once
// more in a normal loop iteration -- three separate §5.1 transactions
// total (poisoned insert, repair, retry), never a live-owner collision
// silently swallowed. The repair attempt (at most once, per
// repairAttempted) does NOT consume from the deadlock-retry budget
// (round-3 code review fix): it is a distinct, bounded, one-shot
// operation, not a deadlock retry, so it cannot cause a
// repair-succeeded-but-write-never-retried outcome by exhausting
// deadlockAttempts on its own turn.
func (h *handler) AddressCreate(ctx context.Context, a *contact.Address) error {
	var lastErr error
	repairAttempted := false
	deadlockAttempts := 0
	for deadlockAttempts < addressMaxDeadlockRetries {
		err := h.addressCreateAttempt(ctx, a)
		if err == nil {
			lastErr = nil
			break
		}
		if err == ErrDeadlock {
			deadlockAttempts++
			lastErr = err
			continue
		}
		if err == ErrDuplicateTarget && !repairAttempted && a.ContactID != uuid.Nil {
			repairAttempted = true
			retry, repairErr := h.attemptStaleRowRepairNewTx(ctx, a.CustomerID, a.Type, a.Target, false)
			if repairErr == ErrDeadlock {
				// The repair transaction itself deadlocked -- this
				// IS a deadlock-class event, so it consumes budget
				// like any other (design §5.3), but it must not be
				// conflated with "repair succeeded, nothing left to
				// retry": lastErr carries the deadlock, and the loop
				// re-enters at the top, retrying the ORIGINAL create
				// (repairAttempted stays true -- repair is one-shot
				// regardless of how it failed).
				deadlockAttempts++
				lastErr = repairErr
				continue
			}
			if repairErr != nil {
				return repairErr
			}
			if retry {
				lastErr = nil
				continue // retry the create in a fresh transaction -- not a deadlock-budget consumer
			}
		}
		return err
	}
	if lastErr != nil {
		return fmt.Errorf("could not create address: exhausted retries under sustained deadlock. err: %w", lastErr)
	}

	// update the contact cache (skip for unresolved addresses -- there is
	// no contact to refresh yet)
	if a.ContactID != uuid.Nil {
		_ = h.contactUpdateToCache(ctx, a.ContactID)
	}
	return nil
}

func (h *handler) addressCreateAttempt(ctx context.Context, a *contact.Address) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin transaction. AddressCreate. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if err := h.AddressCreateTx(ctx, tx, a); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction. AddressCreate. err: %w", err)
	}
	committed = true
	return nil
}

// AddressClaim attaches contact_id to a currently-unresolved address.
// Returns ErrConflict if the address is already resolved to a DIFFERENT,
// LIVE contact_id -- unless force is true, in which case the previous
// live owner's open ownership period is closed and the claim proceeds
// (design DESIGN.md §4.2/§4.3, v7). No-ops (success) if already resolved
// to the SAME contact_id. If resolved to a DIFFERENT contact_id that
// turns out to be TOMBSTONED (an A9-b/A9-c version-skew artifact), design
// §4 round-27(a)/28's repair-in-place applies regardless of force -- the
// transactional path resets the row to unresolved and completes the
// claim, rather than a pre-lock ErrConflict.
// Wraps AddressClaimTx in a BeginTx/commit/retry loop (design §5.1/§5.3).
func (h *handler) AddressClaim(ctx context.Context, customerID, addressID, contactID uuid.UUID, force bool) error {
	// Note: unlike an earlier version of this check, a non-Nil
	// existing.ContactID does NOT short-circuit to ErrConflict here --
	// the owner might be tombstoned (design §4 round-27(a)'s
	// repair-in-place case), which only the transactional path below
	// (with its own contact_contacts read under lock) can determine
	// definitively. The pre-lock read above is purely an optimization
	// for the common already-claimed-by-me case; every other outcome
	// is decided post-lock, inside addressClaimAttempt. The read is repeated
	// on every iteration: an update or delete of the unresolved address can
	// move the row between two attempts.

	var lastErr error
	for attempt := 0; attempt < addressMaxDeadlockRetries; attempt++ {
		existing, err := h.AddressGet(ctx, customerID, addressID) // tenant-scoped fetch
		if err != nil {
			return err // ErrNotFound propagates as-is
		}
		if existing.ContactID == contactID {
			return nil // already claimed by this contact -- idempotent success
		}

		err = h.addressClaimAttempt(ctx, customerID, addressID, contactID, existing.Type, existing.Target, force)
		if err == nil {
			lastErr = nil
			break
		}
		if err == ErrDeadlock || err == ErrStaleTarget {
			lastErr = err
			continue
		}
		return err
	}
	if lastErr != nil {
		return fmt.Errorf("could not claim address: exhausted retries under sustained deadlock. err: %w", lastErr)
	}

	// Refresh the contact-body cache, mirroring AddressUpdate/AddressDelete.
	_ = h.contactUpdateToCache(ctx, contactID)
	return nil
}

func (h *handler) addressClaimAttempt(ctx context.Context, customerID, addressID, contactID uuid.UUID, addrType commonaddress.Type, target string, force bool) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin transaction. AddressClaim. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// Post-lock re-read: design §4's round-8/39 stale-target hazard --
	// confirm the row is still unresolved and still has this target
	// under this tx before writing the period.
	current, err := addressTypeTargetContactByID(ctx, tx, addressID)
	if err != nil {
		return err
	}
	if current.Type != string(addrType) || current.Target != target {
		return ErrStaleTarget
	}
	// expectedOwner is the contact_id the final UPDATE requires the row to
	// still have.
	expectedOwner := current.ContactID
	if current.ContactID != uuid.Nil && current.ContactID != contactID {
		tmDelete, tombErr := contactTombstoneTx(ctx, tx, current.ContactID)
		if tombErr != nil {
			return tombErr
		}
		if tmDelete == nil {
			// 살아있는 소유자
			if !force {
				return ErrConflict // live owner -- lost the race, genuine conflict
			}
			// force:true -- 이전(살아있는) 소유자의 open ownership
			// period를 CLOSE한다. staleRowRepairTx(tombstone 전용,
			// 살아있는 소유자에 대해 no-op)는 재사용하지 않는다
			// (design DESIGN.md §4.3, v7 Round 2 리뷰로 확정).
			if err := h.closeOwnOpenPeriodTx(ctx, tx, customerID, current.ContactID, addrType, target); err != nil {
				return err
			}
			// contact_addresses 행 자체의 NULL 리셋은 불필요 --
			// AddressClaimTx의 UPDATE가 곧바로 새 contact_id를
			// 덮어쓴다.
		} else {
			// tombstone된 소유자: 기존 repair-in-place 경로, 변경 없음.
			if _, repairErr := h.staleRowRepairTx(ctx, tx, customerID, addrType, target, true); repairErr != nil {
				return repairErr
			}
			// The row is now unresolved (contact_id reset to NULL) --
			// AddressClaimTx's final UPDATE below proceeds exactly as the
			// ordinary unresolved-address claim path.
			expectedOwner = uuid.Nil
		}
	}

	if err := h.AddressClaimTx(ctx, tx, customerID, addressID, contactID, expectedOwner, addrType, target); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction. AddressClaim. err: %w", err)
	}
	committed = true
	return nil
}

// AddressGet returns a single address by id, scoped to customerID for tenant isolation.
// Returns ErrNotFound if absent or belongs to a different customer.
func (h *handler) AddressGet(ctx context.Context, customerID, id uuid.UUID) (*contact.Address, error) {
	query, args, err := sq.Select(addressRowColumns()...).
		From(addressTable).
		Where(sq.Eq{"id": id.Bytes()}).
		Where(sq.Eq{"customer_id": customerID.Bytes()}).
		Limit(1).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. AddressGet. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. AddressGet. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("could not iterate rows. AddressGet. err: %w", err)
		}
		return nil, ErrNotFound
	}

	a, err := scanFullAddressRow(rows)
	if err != nil {
		return nil, fmt.Errorf("could not scan. AddressGet. err: %w", err)
	}

	return a, nil
}

// AddressList returns addresses for the customer with optional filters.
// filters keys: "contact_id" (uuid.UUID), "type" (string), "target"
// (string), "unresolved" (bool — when true, restricts to rows where
// contact_id IS NULL and takes precedence over "contact_id" if both are
// given).
func (h *handler) AddressList(ctx context.Context, customerID uuid.UUID, filters map[string]any, pageToken string, pageSize uint64) ([]contact.Address, error) {
	q := sq.Select(addressRowColumns()...).
		From(addressTable).
		Where(sq.Eq{"customer_id": customerID.Bytes()}).
		OrderBy("tm_create desc")

	// unresolved=true takes precedence over contact_id per the OpenAPI spec
	// ("if both are given, unresolved=true wins and contact_id is ignored").
	// PR review finding: applying both filters unconditionally produced a
	// self-contradictory `contact_id = ? AND contact_id IS NULL` clause that
	// always returned zero rows.
	unresolved := false
	if v, ok := filters["unresolved"]; ok {
		if b, ok2 := v.(bool); ok2 && b {
			unresolved = true
			q = q.Where(sq.Eq{"contact_id": nil}) // squirrel renders IS NULL for nil
		}
	}
	if !unresolved {
		if v, ok := filters["contact_id"]; ok {
			if cid, ok2 := v.(uuid.UUID); ok2 && cid != uuid.Nil {
				q = q.Where(sq.Eq{"contact_id": cid.Bytes()})
			}
		}
	}
	if v, ok := filters["type"]; ok {
		if t, ok2 := v.(string); ok2 && t != "" {
			q = q.Where(sq.Eq{"type": t})
		}
	}
	if v, ok := filters["target"]; ok {
		if t, ok2 := v.(string); ok2 && t != "" {
			q = q.Where(sq.Eq{"target": t})
		}
	}
	if pageSize > 0 {
		q = q.Limit(pageSize)
	}
	if pageToken != "" {
		q = q.Where(sq.Lt{"tm_create": pageToken})
	}

	query, args, err := q.ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. AddressList. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. AddressList. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []contact.Address{}
	for rows.Next() {
		a, err := scanFullAddressRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not scan the row. AddressList. err: %w", err)
		}
		res = append(res, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error. AddressList. err: %w", err)
	}

	return res, nil
}

// AddressListByContactID returns a contact's addresses, filtered to
// contact.ReachableAddressTypes (today: tel, email). contact_addresses
// has no soft-delete. Shared by ContactGet/ContactList/
// contactUpdateToCache to populate the public Contact.Addresses API
// field. The design §6.1 constraint this comment used to reference
// concerns NOT reusing this function for the separate ownership-period
// interaction-matching read path (see
// pkg/contacthandler/interaction_read.go's own comment at that call
// site) -- it does not mean this function's own query may never change;
// see docs/plans/2026-07-21-contact-address-reachable-type-filter-design.md.
func (h *handler) AddressListByContactID(ctx context.Context, contactID uuid.UUID) ([]contact.Address, error) {
	reachable := make([]string, 0, len(contact.ReachableAddressTypes))
	for _, t := range contact.ReachableAddressTypes {
		reachable = append(reachable, string(t))
	}

	query, args, err := sq.Select(addressRowColumns()...).
		From(addressTable).
		Where(sq.Eq{"contact_id": contactID.Bytes()}).
		Where(sq.Eq{"type": reachable}).
		OrderBy("is_primary desc", "tm_create asc").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. AddressListByContactID. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. AddressListByContactID. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []contact.Address{}
	for rows.Next() {
		a, err := scanFullAddressRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not scan the row. AddressListByContactID. err: %w", err)
		}
		res = append(res, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error. AddressListByContactID. err: %w", err)
	}

	return res, nil
}

// AddressListAllByContactID returns ALL of a contact's addresses,
// unfiltered by contact.ReachableAddressTypes -- unlike
// AddressListByContactID (which intentionally excludes types kept
// writable-but-not-reachable, e.g. web_session, VOIP-1270 §4.7). This is
// the query the ownership-period interaction-matching read path
// (pkg/contacthandler.InteractionList's contact_id branch) must use: that
// path needs every address genuinely owned by the contact to build its
// peer_events search filter, not just the subset considered safe to
// expose via the public Contact.Addresses API field. Using
// AddressListByContactID there instead was a pre-existing bug (predates
// VOIP-1270, silently present for every reachable type too) that
// VOIP-1270's write/read-whitelist split exposed for web_session --
// fixed in the same change since it directly undermines this feature's
// purpose (attributing a web_session address to a contact so its
// interaction history becomes visible).
func (h *handler) AddressListAllByContactID(ctx context.Context, contactID uuid.UUID) ([]contact.Address, error) {
	query, args, err := sq.Select(addressRowColumns()...).
		From(addressTable).
		Where(sq.Eq{"contact_id": contactID.Bytes()}).
		OrderBy("is_primary desc", "tm_create asc").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("could not build query. AddressListAllByContactID. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not query. AddressListAllByContactID. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []contact.Address{}
	for rows.Next() {
		a, err := scanFullAddressRow(rows)
		if err != nil {
			return nil, fmt.Errorf("could not scan the row. AddressListAllByContactID. err: %w", err)
		}
		res = append(res, *a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error. AddressListAllByContactID. err: %w", err)
	}

	return res, nil
}

// AddressUpdate updates target and/or is_primary for an address by id.
// fields keys: "target" (string), "is_primary" (bool). Wraps
// AddressUpdateTx in a BeginTx/commit/retry loop (design §5.1/§5.3),
// re-reading (type, target, contact_id) fresh on every retry iteration
// (design §4 round-45's fix for the composed-retry-loop hazard). Like
// AddressCreate, the one-shot stale-row repair attempt on
// ErrDuplicateTarget does NOT consume from the deadlock-retry budget
// (round-3 code review fix): it is a distinct, bounded operation, not a
// deadlock retry.
func (h *handler) AddressUpdate(ctx context.Context, id uuid.UUID, fields map[string]any) error {
	var lastErr error
	var contactID uuid.UUID
	repairAttempted := false
	deadlockAttempts := 0
	for deadlockAttempts < addressMaxDeadlockRetries {
		// Pre-lock read, re-run fresh every iteration (design §4
		// round-45). Fetched OUTSIDE any tx, before BeginTx, so it
		// never contends with the tx's own connection (the SQLite test
		// harness caps the pool at 1 connection).
		pre, err := addressTypeTargetContactByID(ctx, h.db, id)
		if err != nil {
			return err // ErrNotFound propagates immediately, never retried
		}
		contactID = pre.ContactID
		customerID, err := h.addressCustomerID(ctx, id)
		if err != nil {
			return err
		}

		err = h.addressUpdateAttempt(ctx, id, customerID, pre.ContactID, commonaddress.Type(pre.Type), pre.Target, fields)
		if err == nil {
			lastErr = nil
			break
		}
		if err == ErrDeadlock || err == ErrStaleTarget {
			deadlockAttempts++
			lastErr = err
			continue
		}
		if err == ErrDuplicateTarget && !repairAttempted {
			if newTarget, ok := fields["target"].(string); ok && newTarget != pre.Target {
				repairAttempted = true
				retry, repairErr := h.attemptStaleRowRepairNewTx(ctx, customerID, commonaddress.Type(pre.Type), newTarget, false)
				if repairErr == ErrDeadlock {
					// Repair transaction itself deadlocked -- a
					// genuine deadlock-class event, consumes budget
					// (design §5.3); repairAttempted stays true, the
					// original update retries next iteration.
					deadlockAttempts++
					lastErr = repairErr
					continue
				}
				if repairErr != nil {
					return repairErr
				}
				if retry {
					lastErr = nil
					continue // retry with a fresh pre-lock read + fresh transaction -- not a deadlock-budget consumer
				}
			}
		}
		return err
	}
	if lastErr != nil {
		return fmt.Errorf("could not update address: exhausted retries under sustained deadlock. err: %w", lastErr)
	}

	if contactID != uuid.Nil {
		_ = h.contactUpdateToCache(ctx, contactID)
	}
	return nil
}

func (h *handler) addressUpdateAttempt(ctx context.Context, id, customerID, contactID uuid.UUID, oldType commonaddress.Type, oldTarget string, fields map[string]any) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin transaction. AddressUpdate. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// Post-lock re-read: confirm the row hasn't moved since the
	// pre-lock read (design §4 round-39/53's stale-target hazard).
	current, err := addressTypeTargetContactByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if current.Type != string(oldType) || current.Target != oldTarget || current.ContactID != contactID {
		return ErrStaleTarget
	}

	if isPrimary, ok := fields["is_primary"].(bool); ok && isPrimary && contactID != uuid.Nil {
		if err := h.AddressResetPrimaryTx(ctx, tx, contactID); err != nil {
			return err
		}
	}

	if err := h.AddressUpdateTx(ctx, tx, id, customerID, contactID, oldType, oldTarget, fields); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction. AddressUpdate. err: %w", err)
	}
	committed = true
	return nil
}

// addressCustomerID returns the customer_id of an address row by id.
func (h *handler) addressCustomerID(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	query, args, err := sq.Select("customer_id").
		From(addressTable).
		Where(sq.Eq{"id": id.Bytes()}).
		ToSql()
	if err != nil {
		return uuid.Nil, fmt.Errorf("could not build query. addressCustomerID. err: %w", err)
	}
	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return uuid.Nil, fmt.Errorf("could not query. addressCustomerID. err: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return uuid.Nil, fmt.Errorf("could not iterate rows. addressCustomerID. err: %w", err)
		}
		return uuid.Nil, ErrNotFound
	}
	var customerIDBytes []byte
	if err := rows.Scan(&customerIDBytes); err != nil {
		return uuid.Nil, fmt.Errorf("could not scan customer_id. addressCustomerID. err: %w", err)
	}
	customerID, err := uuid.FromBytes(customerIDBytes)
	if err != nil {
		return uuid.Nil, fmt.Errorf("could not parse customer_id. addressCustomerID. err: %w", err)
	}
	return customerID, nil
}

// AddressDelete deletes an address by id. Wraps AddressDeleteTx in a
// BeginTx/commit/retry loop (design §5.1/§5.3), re-reading
// (type, target, contact_id, customer_id) fresh on every retry
// iteration.
func (h *handler) AddressDelete(ctx context.Context, id uuid.UUID) error {
	var lastErr error
	var contactID uuid.UUID
	for attempt := 0; attempt < addressMaxDeadlockRetries; attempt++ {
		pre, err := addressTypeTargetContactByID(ctx, h.db, id)
		if err != nil {
			return err
		}
		contactID = pre.ContactID
		customerID, err := h.addressCustomerID(ctx, id)
		if err != nil {
			return err
		}

		err = h.addressDeleteAttempt(ctx, id, customerID, pre.ContactID, commonaddress.Type(pre.Type), pre.Target)
		if err == nil {
			lastErr = nil
			break
		}
		if err == ErrDeadlock || err == ErrStaleTarget {
			lastErr = err
			continue
		}
		return err
	}
	if lastErr != nil {
		return fmt.Errorf("could not delete address: exhausted retries under sustained deadlock. err: %w", lastErr)
	}

	if contactID != uuid.Nil {
		_ = h.contactUpdateToCache(ctx, contactID)
	}
	return nil
}

func (h *handler) addressDeleteAttempt(ctx context.Context, id, customerID, contactID uuid.UUID, addrType commonaddress.Type, target string) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin transaction. AddressDelete. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	current, err := addressTypeTargetContactByID(ctx, tx, id)
	if err != nil {
		return err
	}
	if current.Type != string(addrType) || current.Target != target || current.ContactID != contactID {
		return ErrStaleTarget
	}

	if err := h.AddressDeleteTx(ctx, tx, id, customerID, contactID, addrType, target); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction. AddressDelete. err: %w", err)
	}
	committed = true
	return nil
}

// AddressResetPrimary clears is_primary for ALL addresses of a contact
// (cross-type). Wraps AddressResetPrimaryTx in a BeginTx/commit loop.
func (h *handler) AddressResetPrimary(ctx context.Context, contactID uuid.UUID) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("could not begin transaction. AddressResetPrimary. err: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if err := h.AddressResetPrimaryTx(ctx, tx, contactID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("could not commit transaction. AddressResetPrimary. err: %w", err)
	}
	committed = true

	_ = h.contactUpdateToCache(ctx, contactID)
	return nil
}
