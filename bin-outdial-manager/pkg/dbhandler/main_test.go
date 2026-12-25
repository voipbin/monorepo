package dbhandler

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/sirupsen/logrus"
	"github.com/smotes/purse"
)

var dbTest *sql.DB = nil // database for test

// sqliteTestDriver is sqlite3 with the JSON functions used by the available query.
// The test build of sqlite has no JSON extension, and MariaDB/MySQL are the
// authority for their semantics: these cover only the flat "$.target" path.
const sqliteTestDriver = "sqlite3_outdial"

func init() {
	sql.Register(sqliteTestDriver, &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			for name, fn := range map[string]any{
				"json_extract": sqliteJSONExtract,
				"json_type":    sqliteJSONType,
				"json_unquote": sqliteJSONUnquote,
			} {
				if err := conn.RegisterFunc(name, fn, true); err != nil {
					return err
				}
			}
			return nil
		},
	})
}

// sqliteText returns the text of a sqlite function argument. A NULL is empty.
func sqliteText(v any) string {
	switch s := v.(type) {
	case []byte:
		return string(s)
	case string:
		return s
	}
	return ""
}

// sqliteJSONExtract returns the raw JSON of the "$.target" key, or nil if the document has no such key.
func sqliteJSONExtract(doc any, _ string) []byte {
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(sqliteText(doc)), &m); err != nil {
		return nil
	}
	return []byte(m["target"])
}

func sqliteJSONType(v any) string {
	switch s := sqliteText(v); {
	case s == "" || s == "null":
		return "NULL"
	case s[0] == '"':
		return "STRING"
	}
	return "OTHER"
}

// sqliteJSONUnquote unquotes a JSON string. Like MariaDB and MySQL, it returns
// the text of any other value as is, so a JSON null becomes "null".
func sqliteJSONUnquote(v any) string {
	s := sqliteText(v)
	res := ""
	if len(s) > 0 && s[0] == '"' && json.Unmarshal([]byte(s), &res) == nil {
		return res
	}
	return s
}

func TestMain(m *testing.M) {
	db, err := sql.Open(sqliteTestDriver, `file::memory:?cache=shared`)
	if err != nil {
		logrus.Errorf("err: %v", err)
	}
	db.SetMaxOpenConns(1)

	// Load all SQL files from specified directory into a map
	ps, err := purse.New(filepath.Join("../../scripts/database_scripts"))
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

func Test_GetCurTime(t *testing.T) {
	result := GetCurTime()
	if result == "" {
		t.Error("Expected non-empty time string")
	}
	// Verify it's in the expected format (basic check)
	if len(result) < 10 {
		t.Errorf("Time string seems too short: %s", result)
	}
}
