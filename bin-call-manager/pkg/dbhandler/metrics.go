package dbhandler

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-call-manager/models/common"
	commonoutline "monorepo/bin-common-handler/models/outline"
)

// Metrics of the database access (VOIP-1794). Every ExecContext and QueryContext of the package goes through
// execContext and queryContext, which observe the time once, on the success path and on the error path.
//
// The time of one query is the wait for a pool connection plus the round trip. For QueryContext it ends when the
// rows are available: the scan of the rows is not part of it. The begin, commit and rollback of the transactions
// of CallTXStart and CallTXFinish are observed as tx_begin, tx_commit and tx_rollback. The time that a transaction
// holds its row locks (begin until finish) is not observed.
var (
	metricsNamespace = commonoutline.GetMetricNameSpace(common.Servicename)

	promDBQuery = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "db_query_seconds",
			Help:      "Time of one database statement of the call manager by op (<verb>.<table>, tx_begin, tx_commit, tx_rollback or other) and result (ok or error).",
			Buckets: []float64{
				0.0005, 0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1,
			},
		},
		[]string{"op", "result"},
	)
)

func init() {
	prometheus.MustRegister(promDBQuery)
}

// Values of the result label.
const (
	resultOK    = "ok"
	resultError = "error"
)

// Values of the op label that are not <verb>.<table>.
const (
	opTxBegin    = "tx_begin"
	opTxCommit   = "tx_commit"
	opTxRollback = "tx_rollback"
	opOther      = "other"
)

// sqlRunner is what *sql.DB and *sql.Tx have in common.
type sqlRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// execContext runs the statement and observes its time.
func execContext(ctx context.Context, r sqlRunner, query string, args ...any) (sql.Result, error) {
	start := time.Now()
	res, err := r.ExecContext(ctx, query, args...)
	observeDB(opName(query), start, err)

	return res, err
}

// queryContext runs the query and observes the time until the rows are available.
func queryContext(ctx context.Context, r sqlRunner, query string, args ...any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := r.QueryContext(ctx, query, args...)
	observeDB(opName(query), start, err)

	return rows, err
}

// txCommit commits the transaction and observes its time.
func txCommit(tx *sql.Tx) error {
	start := time.Now()
	err := tx.Commit()
	observeDB(opTxCommit, start, err)

	return err
}

// txRollback rolls the transaction back and observes its time. The error of a rollback is not used by any caller.
func txRollback(tx *sql.Tx) {
	start := time.Now()
	err := tx.Rollback()
	observeDB(opTxRollback, start, err)
}

func observeDB(op string, start time.Time, err error) {
	result := resultOK
	if err != nil {
		result = resultError
	}

	promDBQuery.WithLabelValues(op, result).Observe(time.Since(start).Seconds())
}

// the verbs and tables that opName recognizes. The table names are the tables that this service owns.
var (
	opVerbs  = []string{"select", "insert", "update", "delete"}
	opTables = []string{
		bridgeTable,
		callTable,
		channelTable,
		confbridgeTable,
		groupcallTable,
		outboundConfigTable,
		recordingTable,
	}

	// opNames[verb][table] is "<verb>.<table>", built once so that opName does not allocate.
	opNames = func() [4][7]string {
		var res [4][7]string
		for v, verb := range opVerbs {
			for t, table := range opTables {
				res[v][t] = verb + "." + table
			}
		}
		return res
	}()

	opTableIndex = func() map[string]int {
		res := map[string]int{}
		for i, table := range opTables {
			res[table] = i
		}
		return res
	}()
)

const (
	opVerbSelect = iota
	opVerbInsert
	opVerbUpdate
	opVerbDelete
)

// opName returns the op label of the given statement: "<verb>.<table>", or "other" for a statement that it does not
// recognize. The verb is the first word. The table is the first word after FROM (select, delete), INTO (insert) or the
// verb itself (update). A suffix like FOR UPDATE is never read as a table. The function is pure and does not cache.
func opName(query string) string {
	q := strings.TrimLeft(query, " \t\r\n")
	end := strings.IndexAny(q, " \t\r\n")
	if end < 0 {
		return opOther
	}
	verb := q[:end]

	var verbIndex int
	var table string
	switch {
	case strings.EqualFold(verb, opVerbs[opVerbSelect]):
		verbIndex = opVerbSelect
		table = wordAfter(q, "FROM", " FROM ")

	case strings.EqualFold(verb, opVerbs[opVerbInsert]):
		verbIndex = opVerbInsert
		table = wordAfter(q, "INTO", " INTO ")

	case strings.EqualFold(verb, opVerbs[opVerbUpdate]):
		verbIndex = opVerbUpdate
		table = firstWord(q[end:])

	case strings.EqualFold(verb, opVerbs[opVerbDelete]):
		verbIndex = opVerbDelete
		table = wordAfter(q, "FROM", " FROM ")

	default:
		return opOther
	}

	tableIndex, ok := opTableIndex[table]
	if !ok {
		return opOther
	}

	return opNames[verbIndex][tableIndex]
}

// wordAfter returns the first word after the first occurrence of the keyword as a word of its own (compared without
// case). The keyword is given without spaces and, as the second argument, with one space on each side: the builders of
// this package write the keywords in upper case with single spaces, which strings.Index finds fast. Any other spelling
// takes the slower scan.
func wordAfter(s, keyword, spacedKeyword string) string {
	if i := strings.Index(s, spacedKeyword); i >= 0 {
		return firstWord(s[i+len(spacedKeyword):])
	}

	n := len(keyword)
	for i := 0; i+1+n < len(s); i++ {
		if !isSpace(s[i]) {
			continue
		}
		if strings.EqualFold(s[i+1:i+1+n], keyword) && isSpace(s[i+1+n]) {
			return firstWord(s[i+1+n:])
		}
	}

	return ""
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// firstWord returns the first word of s without quotes. A word ends at a space, a comma or a parenthesis.
func firstWord(s string) string {
	s = strings.TrimLeft(s, " \t\r\n`")
	end := strings.IndexAny(s, " \t\r\n,()`")
	if end < 0 {
		return s
	}

	return s[:end]
}
