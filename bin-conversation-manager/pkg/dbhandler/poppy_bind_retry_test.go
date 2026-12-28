package dbhandler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"

	"monorepo/bin-conversation-manager/models/poppy"
)

// deadlockDB fails every transaction with a deadlock and counts them.
type deadlockDB struct{ begins int }

func (d *deadlockDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *deadlockDB) Driver() driver.Driver                        { return nil }
func (d *deadlockDB) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("not used") }
func (d *deadlockDB) Close() error                                 { return nil }
func (d *deadlockDB) Begin() (driver.Tx, error) {
	d.begins++
	return nil, &mysql.MySQLError{Number: mysqlDeadlock}
}

// Test_PoppyAccountBind_retry: a deadlock is retried once.
func Test_PoppyAccountBind_retry(t *testing.T) {
	fake := &deadlockDB{}
	db := sql.OpenDB(fake)
	defer func() { _ = db.Close() }()

	h := &handler{db: db}
	err := h.PoppyAccountBind(context.Background(), uuid.Must(uuid.NewV4()), poppy.Account{Email: "a@example.com"}, "")
	if err == nil || fake.begins != 2 {
		t.Errorf("Wrong match. expect: an error after 2 tries, got: %v after %d", err, fake.begins)
	}
}
