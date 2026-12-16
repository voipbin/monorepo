package dbhandler

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Test_noStatementBypassesTheMetricHelpers pins that every statement of the package goes through the helpers of
// metrics.go (VOIP-1794), so a call site that is added later cannot be left out of call_manager_db_query_seconds.
// The only raw call that stays is BeginTx of CallTXStart, which observes tx_begin itself.
func Test_noStatementBypassesTheMetricHelpers(t *testing.T) {
	raw := regexp.MustCompile(`\.(ExecContext|QueryContext|QueryRowContext|Exec|Query|QueryRow|Prepare|PrepareContext|Rollback|Commit|BeginTx|Begin)\(`)

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || strings.HasPrefix(file, "mock_") || file == "metrics.go" {
			continue
		}

		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		for i, line := range strings.Split(string(content), "\n") {
			code := line
			if idx := strings.Index(code, "//"); idx >= 0 {
				code = code[:idx]
			}

			match := raw.FindString(code)
			if match == "" {
				continue
			}

			// the begin of CallTXStart is observed by the line after it.
			if file == "call.go" && match == ".BeginTx(" && strings.Contains(code, "h.db.BeginTx(ctx, nil)") {
				continue
			}

			t.Errorf("Wrong match. %s:%d calls %s directly: %s", file, i+1, match, strings.TrimSpace(line))
		}
	}
}
