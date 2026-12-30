package dbhandler

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/sirupsen/logrus"
	"github.com/smotes/purse"
)

var dbTest *sql.DB = nil // database for test

// sqliteTestDriver is sqlite3 with the JSON functions used by the self and peer lookup.
// The test build of sqlite has no JSON extension, and MariaDB/MySQL are the
// authority for their semantics: these cover only the flat "$.type" and "$.target" paths.
const sqliteTestDriver = "sqlite3_conversation"

func init() {
	sql.Register(sqliteTestDriver, &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			if err := conn.RegisterFunc("json_extract", sqliteJSONExtract, true); err != nil {
				return err
			}
			return conn.RegisterFunc("json_unquote", sqliteJSONUnquote, true)
		},
	})
}

// sqliteJSONExtract returns the raw JSON of the key, or an empty text if the document has no such key.
func sqliteJSONExtract(doc string, path string) (string, error) {
	if path != "$.type" && path != "$.target" {
		return "", fmt.Errorf("unsupported path: %s", path)
	}

	m := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		return "", err
	}
	return string(m[path[2:]]), nil
}

// sqliteJSONUnquote unquotes a JSON string. Any other value is returned as is.
func sqliteJSONUnquote(v string) string {
	res := ""
	if err := json.Unmarshal([]byte(v), &res); err != nil {
		return v
	}
	return res
}

func TestMain(m *testing.M) {
	db, err := sql.Open(sqliteTestDriver, `file::memory:?cache=shared`)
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
