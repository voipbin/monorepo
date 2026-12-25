package dbhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	mysql_driver "github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-contact-manager/models/contact"
	"monorepo/bin-contact-manager/pkg/cachehandler"
)

// Test_ContactCreateWithRelations_deadlockRetries verifies that a create
// survives more deadlocks than a single address write does, and gives up after
// its own limit.
func Test_ContactCreateWithRelations_deadlockRetries(t *testing.T) {
	tests := []struct {
		name      string
		deadlocks int
		ok        bool
	}{
		{"succeeds on the last attempt", contactCreateMaxDeadlockRetries - 1, true},
		{"gives up", contactCreateMaxDeadlockRetries, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("could not create the mock. err: %v", err)
			}
			defer func() { _ = db.Close() }()

			mockCache := cachehandler.NewMockCacheHandler(mc)
			h := &handler{db: db, cache: mockCache, utilHandler: utilhandler.NewUtilHandler()}

			for range tt.deadlocks {
				mock.ExpectBegin()
				mock.ExpectExec("INSERT INTO contact_contacts").WillReturnError(&mysql_driver.MySQLError{Number: 1213})
				mock.ExpectRollback()
			}
			if tt.ok {
				mock.ExpectBegin()
				mock.ExpectExec("INSERT INTO contact_contacts").WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
				// the cache refresh after the commit is best effort
				mock.ExpectQuery("SELECT").WillReturnError(errors.New("no refresh"))
			}

			c := &contact.Contact{Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("6c000000-0000-0000-0000-000000000001")}}
			err = h.ContactCreateWithRelations(context.Background(), c, nil, nil)
			if (err == nil) != tt.ok {
				t.Errorf("error = %v, want ok: %v", err, tt.ok)
			}
			if !tt.ok && !errors.Is(err, ErrDeadlock) {
				t.Errorf("error = %v, want ErrDeadlock", err)
			}
		})
	}
}
