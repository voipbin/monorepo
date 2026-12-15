package databasehandler

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Masterminds/squirrel"
	_ "github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

// PoolConfig is the connection pool setting of the sql.DB that ConnectWithPool opens.
// A field with the zero value is not applied and keeps the database/sql default.
// A negative value is rejected, because database/sql reads it as a different setting
// (unlimited open connections, no idle connection, or no time limit).
// A MaxIdleConns above MaxOpenConns is not an error: database/sql lowers the idle limit to the open limit.
type PoolConfig struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

func (p PoolConfig) validate() error {
	if p.MaxOpenConns < 0 || p.MaxIdleConns < 0 || p.ConnMaxLifetime < 0 || p.ConnMaxIdleTime < 0 {
		return fmt.Errorf("invalid pool config: negative value. pool: %+v", p)
	}
	return nil
}

// connectFunc opens the database connection. Tests replace it with SetConnectFunc.
var connectFunc atomic.Pointer[func(dsn string, pool PoolConfig) (*sql.DB, error)]

func init() {
	SetConnectFunc(nil)
}

func defaultConnect(dsn string, pool PoolConfig) (*sql.DB, error) {
	return connectWith(func() (*sql.DB, error) { return sql.Open("mysql", dsn) }, pool)
}

// connectWith opens the database with open, applies the pool setting and pings.
// The pool setting is validated before open is called and applied before the ping,
// so the ping connection follows the limits too.
func connectWith(open func() (*sql.DB, error), pool PoolConfig) (*sql.DB, error) {
	if err := pool.validate(); err != nil {
		return nil, err
	}

	res, err := open()
	if err != nil {
		return nil, errors.Wrap(err, "database open error")
	}

	if pool.MaxOpenConns > 0 {
		res.SetMaxOpenConns(pool.MaxOpenConns)
	}
	if pool.MaxIdleConns > 0 {
		res.SetMaxIdleConns(pool.MaxIdleConns)
	}
	if pool.ConnMaxLifetime > 0 {
		res.SetConnMaxLifetime(pool.ConnMaxLifetime)
	}
	if pool.ConnMaxIdleTime > 0 {
		res.SetConnMaxIdleTime(pool.ConnMaxIdleTime)
	}

	if err := res.PingContext(context.Background()); err != nil {
		_ = res.Close()
		return nil, errors.Wrap(err, "database ping error")
	}

	return res, nil
}

// SetConnectFunc replaces the function that Connect and ConnectWithPool use to open the connection
// and returns a function that puts the previous one back. A nil f installs the default.
// The injected function does not receive the pool setting, so a test database (for example an
// in-memory sqlite) is never limited by it.
// It is meant for tests: call the returned function with defer or t.Cleanup, in reverse order of
// the calls, and do not run such a test in parallel with a test that expects the default.
func SetConnectFunc(f func(dsn string) (*sql.DB, error)) (restore func()) {
	g := defaultConnect
	if f != nil {
		g = func(dsn string, _ PoolConfig) (*sql.DB, error) { return f(dsn) }
	}

	prev := connectFunc.Swap(&g)
	return func() {
		connectFunc.Store(prev)
	}
}

// Connect opens the database with the database/sql default pool setting.
func Connect(dsn string) (*sql.DB, error) {
	return (*connectFunc.Load())(dsn, PoolConfig{})
}

// ConnectWithPool opens the database and applies the pool setting.
func ConnectWithPool(dsn string, pool PoolConfig) (*sql.DB, error) {
	return (*connectFunc.Load())(dsn, pool)
}

func Close(db *sql.DB) {
	if db == nil {
		return
	}

	if errClose := db.Close(); errClose != nil {
		logrus.Errorf("Could not close the database connection err: %v", errClose)
		return
	}
}

// NotEq wraps a filter value to signal "<>" instead of ApplyFields' default
// "=". It is a typed wrapper rather than another hardcoded field-name special
// case (the "deleted" branch in ApplyFields is not a pattern to extend), so any
// caller can express an exclusion on any field without this package learning
// that field's name.
//
// SCOPE WARNING -- this is deliberately narrower than it looks. ApplyFields'
// per-field switch normalizes some value types before comparing (a uuid.UUID
// goes through .Bytes(); a bool named "deleted" maps onto tm_delete IS [NOT]
// NULL). NotEq bypasses all of that and hands the raw value to squirrel. Only
// use it with string-kind values until it is extended to route through the same
// normalization. A NotEq{Value: someUUID} would silently compare against the
// wrong byte representation.
//
// Introduced by docs/plans/2026-09-03-insight-ai-realtime-listen-design.md
// §5.4.5 step 3.
type NotEq struct{ Value any }

// ApplyFields dynamically adds WHERE clauses to a squirrel.SelectBuilder based on the provided fields map.
// It handles various data types for filter values:
// - uuid.UUID: Converted to bytes for equality comparison.
// - string, int, int64, uint, uint64, float32, float64: Used directly for equality comparison.
// - bool:
//   - If the key is "deleted" and value is false, it applies a special condition: "tm_delete" IS NULL.
//   - Otherwise, used for equality comparison.
//   - Other string-based, integer-based, or float-based custom types (detected via reflection):
//     Converted to their base type for equality comparison.
//
// Parameters:
//   - sb: The squirrel.SelectBuilder to which WHERE clauses will be added.
//   - fields: A map where keys are of type K (a string or string-based custom type)
//     representing the database column names, and values are of type any
//     representing the filter values.
//
// Returns:
//
//	The modified squirrel.SelectBuilder with added WHERE clauses.
//	An error if an unsupported filter type is encountered.
func ApplyFields[K ~string](sb squirrel.SelectBuilder, fields map[K]any) (squirrel.SelectBuilder, error) {
	for k, v := range fields {
		key := string(k)

		switch val := v.(type) {

		case NotEq:
			// See NotEq's own doc comment for the value-type scope warning.
			sb = sb.Where(squirrel.NotEq{key: val.Value})

		case uuid.UUID:
			sb = sb.Where(squirrel.Eq{key: val.Bytes()})

		case string:
			sb = sb.Where(squirrel.Eq{key: val})

		case int, int64, uint, uint64, float32, float64:
			sb = sb.Where(squirrel.Eq{key: val})

		case bool:
			switch {
			case key == "deleted" && !val:
				// Filter for non-deleted records: tm_delete IS NULL
				sb = sb.Where(squirrel.Eq{"tm_delete": nil})
			case key == "deleted" && val:
				// Filter for deleted records: tm_delete IS NOT NULL
				sb = sb.Where(squirrel.NotEq{"tm_delete": nil})
			default:
				sb = sb.Where(squirrel.Eq{key: val})
			}

		default:
			rv := reflect.ValueOf(v)

			switch rv.Kind() {
			case reflect.String:
				sb = sb.Where(squirrel.Eq{key: rv.String()})

			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				sb = sb.Where(squirrel.Eq{key: rv.Int()})

			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				sb = sb.Where(squirrel.Eq{key: rv.Uint()})

			case reflect.Float32, reflect.Float64:
				sb = sb.Where(squirrel.Eq{key: rv.Float()})

			default:
				return sb, fmt.Errorf("unsupported filter type for %s: %T (Kind: %s)", key, v, rv.Kind())
			}
		}
	}

	return sb, nil
}

// GetQuerySelectField takes a slice of any type T that has an underlying type of string
// (e.g., string, or custom types like `type MyField string`).
// It converts each non-empty element of the slice to its string representation
// and joins them into a single comma-separated string.
// This is typically used to generate the field list for a SQL SELECT statement.
//
// Parameters:
//   - fields: A slice of type []T, where T is a string or a string-based custom type.
//     Elements that convert to an empty string are ignored.
//
// Returns:
//
//	A string containing the non-empty field names, separated by ", ".
//	Returns an empty string if the input slice is nil or empty, or if all
//	elements convert to empty strings.
func GetQuerySelectField[T ~string](fields []T) string {
	if len(fields) == 0 {
		return ""
	}

	stringFields := make([]string, 0, len(fields))
	for _, item := range fields {
		strValue := string(item)

		if strValue != "" {
			stringFields = append(stringFields, strValue)
		}
	}

	return strings.Join(stringFields, ", ")
}
