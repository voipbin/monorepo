package dbhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	mysql_driver "github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
)

// Test_OwnershipPeriodsLockAndResolveTx_rowErrorDeadlock verifies that a
// deadlock reported by the row iteration of the locking read is retriable: the
// mysql driver delivers it there, not from the query call.
func Test_OwnershipPeriodsLockAndResolveTx_rowErrorDeadlock(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("could not create the mock. err: %v", err)
	}
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	rows := sqlmock.NewRows(ownershipPeriodRowColumns()).
		AddRow(nil, nil, nil, nil).
		RowError(0, &mysql_driver.MySQLError{Number: 1213})
	mock.ExpectQuery("FROM contact_address_ownership_periods").WillReturnRows(rows)

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("could not begin. err: %v", err)
	}

	h := &handler{db: db}
	_, _, err = h.OwnershipPeriodsLockAndResolveTx(context.Background(), tx, uuid.Nil, uuid.Nil, commonaddress.TypeTel, "+15550000000")
	if !errors.Is(err, ErrDeadlock) {
		t.Errorf("error = %v, want ErrDeadlock", err)
	}
}
