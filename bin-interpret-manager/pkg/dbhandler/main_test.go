package dbhandler

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/mattn/go-sqlite3"
	"github.com/sirupsen/logrus"
	"github.com/smotes/purse"
)

var dbTest *sql.DB = nil // database for test

// leastDriver is sqlite with a LEAST function, so that the rotate due query, which orders by LEAST, runs for
// real in the unit tests. The operands are texts (the stored times) and the query never passes a NULL because
// both operands are wrapped in COALESCE; the NULL rule of MySQL is pinned by the text of the query in the golden
// test.
const leastDriver = "sqlite3_least"

func init() {
	sql.Register(leastDriver, &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			return conn.RegisterFunc("LEAST", func(a, b string) string {
				if a <= b {
					return a
				}

				return b
			}, true)
		},
	})
}

func TestMain(m *testing.M) {
	db, err := sql.Open(leastDriver, `file::memory:?cache=shared`)
	if err != nil {
		logrus.Errorf("err: %v", err)
	}
	db.SetMaxOpenConns(1)

	// Load all SQL files from specified directory into a map
	ps, err := purse.New(filepath.Join("../../scripts/database_scripts_test"))
	if err != nil {
		logrus.Infof("Err. err: %v", err)
	}
	logrus.Infof("Script loaded. scripts: %v", ps)

	for _, file := range ps.Files() {
		// Get a file's contents
		contents, ok := ps.Get(file)
		if !ok {
			logrus.Info("SQL file not loaded")
		}

		ret, err := db.Exec(contents)
		if err != nil {
			logrus.Errorf("Could not execute the sql. err: %v", err)
		}
		logrus.Infof("executed sql file. ret: %v", ret)
	}

	dbTest = db
	defer func() {
		_ = dbTest.Close()
	}()

	os.Exit(m.Run())
}
