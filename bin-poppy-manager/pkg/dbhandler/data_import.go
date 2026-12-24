package dbhandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// The rows of the Poppy tables of bin-webchat-manager are copied into the tables of this service once. The
// copy and its marker are committed together, so there is no half copy, and the marker keeps a restart from
// copying again: a signing key or a grant that was removed after the copy does not come back.

const (
	dataImportsTable = "poppy_data_imports"

	// dataImportName is the marker of the copy from bin-webchat-manager.
	dataImportName = "webchat"

	// dataImportSourceVersionTable and dataImportSourceVersion: the source tables are complete from this
	// migration version of bin-webchat-manager on.
	dataImportSourceVersionTable = "webchat_schema_migrations"
	dataImportSourceVersion      = 11
)

// ErrDataImportSourceNotReady is returned while the tables of bin-webchat-manager can not be copied yet.
var ErrDataImportSourceNotReady = errors.New("the tables of webchat-manager are not ready")

// DataImportResult is the outcome of a DataImport call that found or made the copy.
type DataImportResult struct {
	// Copied tells whether this call copied the rows. It is false when they were copied before.
	Copied bool
	// Rows is the number of copied rows of each table.
	Rows map[string]int64
}

// dataImportTable is one table to copy. The columns are listed, so that the copy does not depend on the order
// of the columns of either table.
type dataImportTable struct {
	source  string
	target  string
	columns string
}

var dataImportTables = []dataImportTable{
	{"webchat_poppies", poppiesTable, "id, customer_id, name, slug, status, organization_name, agent_description, " +
		"domains, session_flow_id, message_flow_id, domain_status, tm_domain_check, blocked_client_ids, tm_create, " +
		"tm_update, tm_delete, sign_in_enabled, sign_in_source_number, sign_in_scopes, sign_in_daily_send_limit"},
	{"webchat_poppy_keys", poppyKeysTable, "id, poppy_id, kid, public_jwk, private_key_ciphertext, " +
		"encryption_key_version, tm_create"},
	{"webchat_poppy_grants", poppyGrantsTable, "id, customer_id, poppy_id, client_id, phone_number, scopes, " +
		"tm_create, tm_update, tm_expire, tm_revoke"},
	{"webchat_poppy_authorization_codes", poppyAuthorizationCodesTable, "code_hash, grant_id, redirect_uri, " +
		"code_challenge, tm_create, tm_expire, tm_used"},
	{"webchat_poppy_device_codes", poppyDeviceCodesTable, "device_code_hash, poppy_id, user_code_hash, client_id, " +
		"scopes, status, grant_id, tm_last_poll, tm_create, tm_expire"},
	{"webchat_poppy_refresh_tokens", poppyRefreshTokensTable, "token_hash, grant_id, tm_create, tm_expire, tm_used, " +
		"successor_seed"},
}

// DataImportDone tells whether the rows were copied.
func (h *handler) DataImportDone(ctx context.Context) (bool, error) {
	var count int
	query := "SELECT COUNT(*) FROM " + dataImportsTable + " WHERE name = ?"
	if err := h.db.QueryRowContext(ctx, query, dataImportName).Scan(&count); err != nil {
		return false, fmt.Errorf("could not read the data import marker. err: %w", err)
	}

	return count > 0, nil
}

// DataImport copies the rows of the tables of bin-webchat-manager, unless that was done before. It is one
// attempt: it returns ErrDataImportSourceNotReady when the source tables can not be copied yet.
//
// Of two instances that copy at the same time one waits on the marker of the other, and finds it taken when
// the other committed.
func (h *handler) DataImport(ctx context.Context) (*DataImportResult, error) {
	done, err := h.DataImportDone(ctx)
	if err != nil {
		return nil, err
	}
	if done {
		return &DataImportResult{}, nil
	}

	if errSource := h.dataImportCheckSource(ctx); errSource != nil {
		return nil, errSource
	}

	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("could not begin the data import. err: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // no effect after the commit
	}()

	// the marker is the first statement: it is what two instances wait for each other on
	marker := "INSERT INTO " + dataImportsTable + " (name, tm_complete) VALUES (?, ?)"
	if _, errMarker := tx.ExecContext(ctx, marker, dataImportName, h.utilHandler.TimeNow()); errMarker != nil {
		if IsErrDuplicate(errMarker) {
			return &DataImportResult{}, nil
		}
		return nil, fmt.Errorf("could not write the data import marker. err: %w", errMarker)
	}

	res := &DataImportResult{Copied: true, Rows: map[string]int64{}}
	for _, t := range dataImportTables {
		rows, errCopy := dataImportCopy(ctx, tx, t)
		if errCopy != nil {
			return nil, errCopy
		}
		res.Rows[t.target] = rows
	}

	if errCommit := tx.Commit(); errCommit != nil {
		return nil, fmt.Errorf("could not commit the data import. err: %w", errCommit)
	}

	return res, nil
}

// dataImportCheckSource reads the migration state of bin-webchat-manager.
func (h *handler) dataImportCheckSource(ctx context.Context) error {
	var version int
	var dirty bool
	query := "SELECT version, dirty FROM " + dataImportSourceVersionTable + " LIMIT 1"
	if err := h.db.QueryRowContext(ctx, query).Scan(&version, &dirty); err != nil {
		return fmt.Errorf("%w. could not read %s: %w", ErrDataImportSourceNotReady, dataImportSourceVersionTable, err)
	}

	if version < dataImportSourceVersion || dirty {
		return fmt.Errorf("%w. version: %d, dirty: %t, required version: %d", ErrDataImportSourceNotReady, version, dirty, dataImportSourceVersion)
	}

	return nil
}

// dataImportCopy copies one table. The target has to be empty: rows without the marker were written by hand,
// and copying next to them would mix two states.
func dataImportCopy(ctx context.Context, tx *sql.Tx, t dataImportTable) (int64, error) {
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t.target).Scan(&count); err != nil {
		return 0, fmt.Errorf("could not count the rows. table: %s, err: %w", t.target, err)
	}
	if count != 0 {
		return 0, fmt.Errorf("the table is not empty, the data is not copied. table: %s", t.target)
	}

	query := "INSERT INTO " + t.target + " (" + t.columns + ") SELECT " + t.columns + " FROM " + t.source //nolint:gosec // G202: constant names
	res, err := tx.ExecContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("could not copy the rows. table: %s, err: %w", t.source, err)
	}

	rows, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("could not count the copied rows. table: %s, err: %w", t.source, err)
	}

	return rows, nil
}
