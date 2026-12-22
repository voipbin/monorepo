package dbhandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func Test_signinTx_retry(t *testing.T) {
	tests := []struct {
		name     string
		fails    int
		err      error
		expect   int
		expectOK bool
	}{
		{name: "deadlock twice", fails: 2, err: &mysql.MySQLError{Number: 1213}, expect: 3, expectOK: true},
		{name: "lock wait timeout", fails: 1, err: &mysql.MySQLError{Number: 1205}, expect: 2, expectOK: true},
		{name: "record has changed, wrapped", fails: 1, err: fmt.Errorf("x: %w", &mysql.MySQLError{Number: 1020}), expect: 2, expectOK: true},
		{name: "gives up", fails: 10, err: &mysql.MySQLError{Number: 1213}, expect: 3},
		{name: "another error", fails: 10, err: errors.New("other"), expect: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &handler{db: dbTest}

			count := 0
			err := h.signinTx(context.Background(), func(_ *sql.Tx) error {
				count++
				if count <= tt.fails {
					return tt.err
				}
				return nil
			})
			if count != tt.expect || (err == nil) != tt.expectOK {
				t.Errorf("Wrong match. count: %d, err: %v", count, err)
			}
		})
	}
}
