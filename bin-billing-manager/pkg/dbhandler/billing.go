package dbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-billing-manager/models/billing"
)

const (
	billingsTable = "billing_billings"

	// postCommitTimeout bounds the reads after the transaction commit in
	// BillingConsumeAndRecord. They run on a context detached from the request
	// so that a cancellation does not turn an already committed charge into a failure.
	postCommitTimeout = 5 * time.Second
)

// billingGetFromRow gets the billing from the row.
func (h *handler) billingGetFromRow(row *sql.Rows) (*billing.Billing, error) {
	res := &billing.Billing{}

	if err := commondatabasehandler.ScanRow(row, res); err != nil {
		return nil, fmt.Errorf("could not scan the row. billingGetFromRow. err: %w", err)
	}

	return res, nil
}

// BillingCreate creates new billing record. The TMUpdate of the given record is kept: a speaking
// billing stores there the time of the event that started it.
// It returns ErrDuplicateKey when a record with the same unique key exists.
func (h *handler) BillingCreate(ctx context.Context, c *billing.Billing) error {
	c.TMCreate = h.utilHandler.TimeNow()
	c.TMDelete = nil

	fields, err := commondatabasehandler.PrepareFields(c)
	if err != nil {
		return fmt.Errorf("BillingCreate: could not prepare fields. err: %w", err)
	}

	query, args, err := sq.Insert(billingsTable).SetMap(fields).ToSql()
	if err != nil {
		return fmt.Errorf("BillingCreate: could not build query. err: %w", err)
	}

	_, err = h.db.ExecContext(ctx, query, args...)
	if err != nil {
		// duplicate key error (MySQL error 1062)
		if isDuplicateKeyError(err) {
			return fmt.Errorf("BillingCreate: %w. err: %w", ErrDuplicateKey, err)
		}
		return fmt.Errorf("BillingCreate: could not execute query. err: %w", err)
	}

	// update the cache
	_ = h.billingUpdateToCache(ctx, c.ID)

	return nil
}

// billingGetFromCache returns billing from the cache.
func (h *handler) billingGetFromCache(ctx context.Context, id uuid.UUID) (*billing.Billing, error) {
	res, err := h.cache.BillingGet(ctx, id)
	if err != nil {
		return nil, err
	}

	// only an ended record is cached. Anything else is read from the database.
	if res.Status != billing.StatusEnd {
		return nil, ErrNotFound
	}

	return res, nil
}

// billingGetByReferenceIDFromCache returns billing of the given reference id from the cache.
func (h *handler) billingGetByReferenceIDFromCache(ctx context.Context, referenceID uuid.UUID) (*billing.Billing, error) {
	res, err := h.cache.BillingGetByReferenceID(ctx, referenceID)
	if err != nil {
		return nil, err
	}

	// only an ended record is cached. Anything else is read from the database.
	if res.Status != billing.StatusEnd {
		return nil, ErrNotFound
	}

	return res, nil
}

// billingGetFromDB returns billing from the DB.
func (h *handler) billingGetFromDB(ctx context.Context, id uuid.UUID) (*billing.Billing, error) {
	cols := commondatabasehandler.GetDBFields(billing.Billing{})

	query, args, err := sq.Select(cols...).
		From(billingsTable).
		Where(sq.Eq{"id": id.Bytes()}).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("billingGetFromDB: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("billingGetFromDB: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("billingGetFromDB: row iteration error: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.billingGetFromRow(rows)
	if err != nil {
		return nil, fmt.Errorf("billingGetFromDB: could not scan row. err: %w", err)
	}

	return res, nil
}

// billingGetByReferenceIDFromDB returns billing of the given reference id from the DB.
func (h *handler) billingGetByReferenceIDFromDB(ctx context.Context, referenceID uuid.UUID) (*billing.Billing, error) {
	cols := commondatabasehandler.GetDBFields(billing.Billing{})

	query, args, err := sq.Select(cols...).
		From(billingsTable).
		Where(sq.Eq{"reference_id": referenceID.Bytes()}).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("billingGetByReferenceIDFromDB: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("billingGetByReferenceIDFromDB: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("billingGetByReferenceIDFromDB: row iteration error: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.billingGetFromRow(rows)
	if err != nil {
		return nil, fmt.Errorf("billingGetByReferenceIDFromDB: could not scan row. err: %w", err)
	}

	return res, nil
}

// billingGetByReferenceTypeAndIDFromDB returns an active billing matching the reference type and id.
func (h *handler) billingGetByReferenceTypeAndIDFromDB(ctx context.Context, referenceType billing.ReferenceType, referenceID uuid.UUID) (*billing.Billing, error) {
	cols := commondatabasehandler.GetDBFields(billing.Billing{})

	query, args, err := sq.Select(cols...).
		From(billingsTable).
		Where(sq.Eq{
			"reference_type": string(referenceType),
			"reference_id":   referenceID.Bytes(),
		}).
		Where(sq.Expr("tm_delete IS NULL")).
		Limit(1).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("billingGetByReferenceTypeAndIDFromDB: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("billingGetByReferenceTypeAndIDFromDB: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("billingGetByReferenceTypeAndIDFromDB: row iteration error: %w", err)
		}
		return nil, ErrNotFound
	}

	res, err := h.billingGetFromRow(rows)
	if err != nil {
		return nil, fmt.Errorf("billingGetByReferenceTypeAndIDFromDB: could not scan row. err: %w", err)
	}

	return res, nil
}

// BillingGetByReferenceTypeAndID returns an active billing matching the reference type and id.
func (h *handler) BillingGetByReferenceTypeAndID(ctx context.Context, referenceType billing.ReferenceType, referenceID uuid.UUID) (*billing.Billing, error) {
	res, err := h.billingGetByReferenceTypeAndIDFromDB(ctx, referenceType, referenceID)
	if err != nil {
		return nil, err
	}

	_ = h.billingSetToCache(ctx, res)

	return res, nil
}

// billingUpdateToCache gets the billing from the DB and update the cache.
func (h *handler) billingUpdateToCache(ctx context.Context, id uuid.UUID) error {
	res, err := h.billingGetFromDB(ctx, id)
	if err != nil {
		return err
	}

	if err := h.billingSetToCache(ctx, res); err != nil {
		return err
	}

	return nil
}

// billingSetToCache sets the given billing to the cache.
// A record that is not ended is not cached: a late cache write must not show an ended record as
// progressing.
func (h *handler) billingSetToCache(ctx context.Context, c *billing.Billing) error {
	if c.Status != billing.StatusEnd {
		return nil
	}

	if err := h.cache.BillingSet(ctx, c); err != nil {
		return err
	}

	return nil
}

// BillingGet returns billing.
func (h *handler) BillingGet(ctx context.Context, id uuid.UUID) (*billing.Billing, error) {
	res, err := h.billingGetFromCache(ctx, id)
	if err == nil {
		return res, nil
	}

	res, err = h.billingGetFromDB(ctx, id)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.billingSetToCache(ctx, res)

	return res, nil
}

// BillingGetByReferenceID returns billing by reference id.
func (h *handler) BillingGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*billing.Billing, error) {
	res, err := h.billingGetByReferenceIDFromCache(ctx, referenceID)
	if err == nil {
		return res, nil
	}

	res, err = h.billingGetByReferenceIDFromDB(ctx, referenceID)
	if err != nil {
		return nil, err
	}

	// set to the cache
	_ = h.billingSetToCache(ctx, res)

	return res, nil
}

// BillingList returns a list of billing.
func (h *handler) BillingList(ctx context.Context, size uint64, token string, filters map[billing.Field]any) ([]*billing.Billing, error) {
	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	cols := commondatabasehandler.GetDBFields(billing.Billing{})

	builder := sq.Select(cols...).
		From(billingsTable).
		Where(sq.Lt{"tm_create": token}).
		OrderBy("tm_create desc").
		Limit(size)

	builder, err := commondatabasehandler.ApplyFields(builder, filters)
	if err != nil {
		return nil, fmt.Errorf("BillingList: could not apply filters. err: %w", err)
	}

	query, args, err := builder.ToSql()
	if err != nil {
		return nil, fmt.Errorf("BillingList: could not build query. err: %w", err)
	}

	rows, err := h.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("BillingList: could not query. err: %w", err)
	}
	defer func() { _ = rows.Close() }()

	res := []*billing.Billing{}
	for rows.Next() {
		u, err := h.billingGetFromRow(rows)
		if err != nil {
			return nil, fmt.Errorf("BillingList: could not scan row. err: %w", err)
		}
		res = append(res, u)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("BillingList: row iteration error. err: %w", err)
	}

	return res, nil
}

// BillingUpdate updates the billing fields.
func (h *handler) BillingUpdate(ctx context.Context, id uuid.UUID, fields map[billing.Field]any) error {
	updateFields := make(map[string]any)
	for k, v := range fields {
		updateFields[string(k)] = v
	}
	updateFields["tm_update"] = h.utilHandler.TimeNow()

	preparedFields, err := commondatabasehandler.PrepareFields(updateFields)
	if err != nil {
		return fmt.Errorf("BillingUpdate: could not prepare fields. err: %w", err)
	}

	query, args, err := sq.Update(billingsTable).
		SetMap(preparedFields).
		Where(sq.Eq{"id": id.Bytes()}).
		ToSql()
	if err != nil {
		return fmt.Errorf("BillingUpdate: could not build query. err: %w", err)
	}

	_, err = h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("BillingUpdate: could not execute. err: %w", err)
	}

	// update the cache
	_ = h.billingUpdateToCache(ctx, id)

	return nil
}

// BillingSetStatusEnd sets the billing status to end with ledger columns.
// It returns ErrAlreadyEnded if the record is already ended, and ErrNotFound if there is no record.
func (h *handler) BillingSetStatusEnd(ctx context.Context, id uuid.UUID, billableUnits int, usageDuration int, amountToken int64, amountCredit int64, balanceTokenSnapshot int64, balanceCreditSnapshot int64, tmBillingEnd *time.Time) error {
	q := `
	UPDATE billing_billings
	SET
		status = ?,
		billable_units = ?,
		usage_duration = ?,
		amount_token = ?,
		amount_credit = ?,
		balance_token_snapshot = ?,
		balance_credit_snapshot = ?,
		tm_billing_end = ?,
		tm_update = ?
	WHERE
		id = ? AND status <> ?
	`
	res, err := h.db.ExecContext(ctx, q, billing.StatusEnd, billableUnits, usageDuration, amountToken, amountCredit, balanceTokenSnapshot, balanceCreditSnapshot, tmBillingEnd, h.utilHandler.TimeNow(), id.Bytes(), billing.StatusEnd)
	if err != nil {
		return fmt.Errorf("could not execute. BillingSetStatusEnd. err: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("could not read rows affected. BillingSetStatusEnd. err: %w", err)
	}
	if affected == 0 {
		cur, errGet := h.billingGetFromDB(ctx, id)
		if errGet != nil {
			return fmt.Errorf("could not check the billing. BillingSetStatusEnd. err: %w", errGet)
		}
		if cur.Status == billing.StatusEnd {
			return ErrAlreadyEnded
		}
		return fmt.Errorf("could not end the billing. BillingSetStatusEnd. status: %s", cur.Status)
	}

	_ = h.billingUpdateToCache(ctx, id)
	return nil
}

// DeductionResult holds the calculated token and credit deductions for a billing operation.
type DeductionResult struct {
	TokenDeducted  int64
	CreditDeducted int64
}

// CalculateTokenCreditDeduction computes how many tokens and credits to deduct
// for a given billing operation using the cost type's mode.
func CalculateTokenCreditDeduction(balanceToken int64, billableUnits int, costInfo billing.CostInfo) DeductionResult {
	if billableUnits <= 0 {
		return DeductionResult{}
	}

	switch costInfo.Mode {
	case billing.CostModeFree, billing.CostModeDisabled:
		return DeductionResult{}

	case billing.CostModeCreditOnly:
		return DeductionResult{
			TokenDeducted:  0,
			CreditDeducted: int64(billableUnits) * costInfo.CreditPerUnit,
		}

	case billing.CostModeTokenFirst:
		totalTokenCost := int64(billableUnits) * costInfo.TokenPerUnit
		if totalTokenCost > 0 && balanceToken > 0 {
			if balanceToken >= totalTokenCost {
				return DeductionResult{TokenDeducted: totalTokenCost, CreditDeducted: 0}
			}
			fullUnitsInTokens := balanceToken / costInfo.TokenPerUnit
			tokenDeducted := fullUnitsInTokens * costInfo.TokenPerUnit
			remainingUnits := int64(billableUnits) - fullUnitsInTokens
			creditDeducted := remainingUnits * costInfo.CreditPerUnit
			return DeductionResult{TokenDeducted: tokenDeducted, CreditDeducted: creditDeducted}
		}
		return DeductionResult{TokenDeducted: 0, CreditDeducted: int64(billableUnits) * costInfo.CreditPerUnit}
	}

	return DeductionResult{}
}

// BillingConsumeAndRecord atomically deducts from account and records in billing ledger.
// It charges only a record that is not ended and returns ErrAlreadyEnded otherwise. The account row
// is locked first, then the billing row.
func (h *handler) BillingConsumeAndRecord(ctx context.Context, bill *billing.Billing, accountID uuid.UUID, billableUnits int, usageDuration int, costInfo billing.CostInfo, tmBillingEnd *time.Time) (*billing.Billing, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("BillingConsumeAndRecord: could not begin transaction. err: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Lock account row and read current balances
	var balanceToken, balanceCredit int64
	row := tx.QueryRowContext(ctx,
		"SELECT balance_token, balance_credit FROM billing_accounts WHERE id = ? FOR UPDATE",
		accountID.Bytes())
	if err := row.Scan(&balanceToken, &balanceCredit); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("BillingConsumeAndRecord: could not read account. err: %w", err)
	}

	// Lock the billing row. The same end event can be processed more than once.
	var status string
	rowBilling := tx.QueryRowContext(ctx,
		"SELECT status FROM billing_billings WHERE id = ? FOR UPDATE",
		bill.ID.Bytes())
	if err := rowBilling.Scan(&status); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("BillingConsumeAndRecord: could not read billing. err: %w", err)
	}
	if billing.Status(status) == billing.StatusEnd {
		return nil, ErrAlreadyEnded
	}

	// Calculate token and credit deductions
	d := CalculateTokenCreditDeduction(balanceToken, billableUnits, costInfo)
	tokenDeducted := d.TokenDeducted
	creditDeducted := d.CreditDeducted

	// Calculate new balances.
	// Note: newBalanceCredit may go negative for concurrent calls. This is intentional —
	// the pre-flight IsValidBalance check is optimistic, and credit reservations (LockedCredit)
	// are deferred to future work.
	newBalanceToken := balanceToken - tokenDeducted
	newBalanceCredit := balanceCredit - creditDeducted

	// Update account balances
	now := h.utilHandler.TimeNow()
	_, err = tx.ExecContext(ctx,
		"UPDATE billing_accounts SET balance_token = ?, balance_credit = ?, tm_update = ? WHERE id = ?",
		newBalanceToken, newBalanceCredit, now, accountID.Bytes())
	if err != nil {
		return nil, fmt.Errorf("BillingConsumeAndRecord: could not update account balances. err: %w", err)
	}

	// Update billing record with final amounts and snapshots
	_, err = tx.ExecContext(ctx,
		`UPDATE billing_billings SET
			status = ?,
			usage_duration = ?,
			billable_units = ?,
			rate_token_per_unit = ?,
			rate_credit_per_unit = ?,
			amount_token = ?,
			amount_credit = ?,
			balance_token_snapshot = ?,
			balance_credit_snapshot = ?,
			tm_billing_end = ?,
			tm_update = ?
		WHERE id = ?`,
		billing.StatusEnd,
		usageDuration,
		billableUnits,
		costInfo.TokenPerUnit,
		costInfo.CreditPerUnit,
		-tokenDeducted,  // Negative: usage deducts
		-creditDeducted, // Negative: usage deducts
		newBalanceToken,
		newBalanceCredit,
		tmBillingEnd,
		now,
		bill.ID.Bytes())
	if err != nil {
		return nil, fmt.Errorf("BillingConsumeAndRecord: could not update billing. err: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("BillingConsumeAndRecord: could not commit. err: %w", err)
	}

	// The charge is committed. Run the rest on a context that ignores the cancellation
	// of the request, so a committed charge is not reported as a failure.
	postCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postCommitTimeout)
	defer cancel()

	// Update caches
	_ = h.accountUpdateToCache(postCtx, accountID)
	_ = h.billingUpdateToCache(postCtx, bill.ID)

	// Return updated billing
	updated, err := h.billingGetFromDB(postCtx, bill.ID)
	if err != nil {
		// the charge is committed. Return what the transaction wrote.
		logrus.WithField("func", "BillingConsumeAndRecord").Errorf("Could not re-read the billing. billing_id: %s, err: %v", bill.ID, err)

		res := *bill
		res.Status = billing.StatusEnd
		res.UsageDuration = usageDuration
		res.BillableUnits = billableUnits
		res.RateTokenPerUnit = costInfo.TokenPerUnit
		res.RateCreditPerUnit = costInfo.CreditPerUnit
		res.AmountToken = -tokenDeducted
		res.AmountCredit = -creditDeducted
		res.BalanceTokenSnapshot = newBalanceToken
		res.BalanceCreditSnapshot = newBalanceCredit
		res.TMBillingEnd = tmBillingEnd
		res.TMUpdate = now

		return &res, nil
	}

	return updated, nil
}

// BillingSetStatus sets the billing status
func (h *handler) BillingSetStatus(ctx context.Context, id uuid.UUID, status billing.Status) error {
	fields := map[billing.Field]any{
		billing.FieldStatus: status,
	}

	return h.BillingUpdate(ctx, id, fields)
}

// BillingDelete deletes the billing
func (h *handler) BillingDelete(ctx context.Context, id uuid.UUID) error {
	ts := h.utilHandler.TimeNow()

	query, args, err := sq.Update(billingsTable).
		SetMap(map[string]any{
			"tm_update": ts,
			"tm_delete": ts,
		}).
		Where(sq.Eq{"id": id.Bytes()}).
		ToSql()
	if err != nil {
		return fmt.Errorf("BillingDelete: could not build query. err: %w", err)
	}

	_, err = h.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("BillingDelete: could not execute. err: %w", err)
	}

	// update the cache
	_ = h.billingUpdateToCache(ctx, id)

	return nil
}

// AccountTopUpTokens resets the account token balance and creates a ledger entry.
// The update is CAS-guarded on tm_next_topup so that a concurrent replica processing
// the same due account is a no-op instead of a duplicate ledger insert. applied=false
// with a nil error means the account was already topped up this cycle by a concurrent
// claimant — a normal outcome, not an error.
func (h *handler) AccountTopUpTokens(ctx context.Context, accountID uuid.UUID, customerID uuid.UUID, tokenAmount int64, planType string) (bool, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not begin transaction. err: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Lock account row
	var currentToken, currentCredit int64
	row := tx.QueryRowContext(ctx,
		"SELECT balance_token, balance_credit FROM billing_accounts WHERE id = ? FOR UPDATE",
		accountID.Bytes())
	if err := row.Scan(&currentToken, &currentCredit); err != nil {
		if err == sql.ErrNoRows {
			return false, ErrNotFound
		}
		return false, fmt.Errorf("AccountTopUpTokens: could not read account. err: %w", err)
	}

	now := h.utilHandler.TimeNow()

	// Reset balance_token to the plan limit (no rollover)
	newBalanceToken := tokenAmount

	// Calculate next top-up date (first of next month)
	nextMonth := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)

	// Update account. CAS guard: only apply when due (tm_next_topup unset, or already
	// past). A concurrent claimant that already topped up this cycle leaves 0 rows
	// affected here.
	res, err := tx.ExecContext(ctx,
		`UPDATE billing_accounts SET
			balance_token = ?,
			tm_last_topup = ?,
			tm_next_topup = ?,
			tm_update = ?
		WHERE id = ? AND (tm_next_topup IS NULL OR tm_next_topup <= ?)`,
		newBalanceToken, now, nextMonth, now, accountID.Bytes(), now)
	if err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not update account. err: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not read rows affected. err: %w", err)
	}
	if affected == 0 {
		// CAS-skip: already topped up this cycle by a concurrent claimant. Never let
		// the ledger insert below run on this path.
		_ = tx.Rollback()
		return false, nil
	}

	// Insert ledger entry for the top-up
	topupBilling := &billing.Billing{}
	topupBilling.ID = h.utilHandler.UUIDCreate()
	topupBilling.IdempotencyKey = topupBilling.ID
	topupBilling.CustomerID = customerID
	topupBilling.AccountID = accountID
	topupBilling.TransactionType = billing.TransactionTypeTopUp
	topupBilling.Status = billing.StatusEnd
	topupBilling.ReferenceType = billing.ReferenceTypeMonthlyAllowance
	// Deterministic reference ID per (account, year-month) for idempotency
	yearMonth := now.Format("2006-01")
	topupBilling.ReferenceID = uuid.NewV5(accountID, "topup:"+yearMonth)
	topupBilling.AmountToken = tokenAmount // positive: top-up adds
	topupBilling.AmountCredit = 0
	topupBilling.BalanceTokenSnapshot = newBalanceToken
	topupBilling.BalanceCreditSnapshot = currentCredit
	topupBilling.TMBillingStart = now
	topupBilling.TMBillingEnd = now
	topupBilling.TMCreate = now

	fields, err := commondatabasehandler.PrepareFields(topupBilling)
	if err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not prepare billing fields. err: %w", err)
	}

	query, args, err := sq.Insert(billingsTable).SetMap(fields).ToSql()
	if err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not build billing insert query. err: %w", err)
	}

	_, err = tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not insert billing record. err: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("AccountTopUpTokens: could not commit. err: %w", err)
	}

	// Invalidate caches
	_ = h.accountUpdateToCache(ctx, accountID)

	return true, nil
}

// isDuplicateKeyError checks if the error is a MySQL duplicate key error (1062)
// or a SQLite unique constraint violation.
func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	errMsg := err.Error()
	return strings.Contains(errMsg, "Duplicate entry") || strings.Contains(errMsg, "UNIQUE constraint failed")
}
