package migrations

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"monorepo/bin-common-handler/pkg/migrationhandler/migrationcheck"
)

// Test_noStrayFiles fails on files that exist on disk but are not embedded (for example a
// misspelled extension), because such a file would be neither checked nor applied.
func Test_noStrayFiles(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".go") {
			continue
		}
		if _, err := fs.Stat(FS, name); err != nil {
			t.Errorf("Wrong match. %s is not embedded, migration files must end with .sql", name)
		}
	}
}

func Test_embeddedMigrations(t *testing.T) {
	// the tables of this service use the database default table options, so no table option is declared.
	if problems := migrationcheck.Check(FS, migrationcheck.Options{}); len(problems) > 0 {
		t.Errorf("Wrong migration files:\n%s", strings.Join(problems, "\n"))
	}
}

// Test_baselineTables pins the tables and the version table that this service owns.
func Test_baselineTables(t *testing.T) {
	up, err := fs.ReadFile(FS, "000001_baseline.up.sql")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	for _, table := range []string{"interpret_interprets", "interpret_utterances"} {
		if !strings.Contains(string(up), "CREATE TABLE IF NOT EXISTS "+table+" (") {
			t.Errorf("Wrong match. the baseline must create %s", table)
		}
	}

	if VersionTable != "interpret_schema_migrations" {
		t.Errorf("Wrong match. expect: interpret_schema_migrations, got: %s", VersionTable)
	}
}

// Test_expandMigrations pins the non destructive expand steps (the per call session model and the
// leg scoped direction): one online statement per file, each down file marked lossy.
func Test_expandMigrations(t *testing.T) {
	tests := []struct {
		name   string
		expect string
	}{
		{"000002_interpret_interprets_add_column_call_id", "ADD COLUMN call_id binary(16) DEFAULT NULL"},
		{"000003_interpret_interprets_add_column_language", "ADD COLUMN language varchar(16) DEFAULT NULL"},
		{"000004_interpret_interprets_add_column_transcribe_id", "ADD COLUMN transcribe_id binary(16) DEFAULT NULL"},
		{"000005_interpret_interprets_add_column_prev_transcribe_id", "ADD COLUMN prev_transcribe_id binary(16) DEFAULT NULL"},
		{"000006_interpret_interprets_add_column_speaking_id", "ADD COLUMN speaking_id binary(16) DEFAULT NULL"},
		{"000007_interpret_interprets_add_column_speaking_pod_id", "ADD COLUMN speaking_pod_id varchar(255) DEFAULT NULL"},
		{"000008_interpret_interprets_add_index_call_id", "ADD INDEX idx_interpret_interprets_call_id (call_id)"},
		{"000009_interpret_interprets_add_column_stt_provider", "ADD COLUMN stt_provider varchar(16) DEFAULT NULL"},
		{"000010_interpret_interprets_add_column_direction", "ADD COLUMN direction varchar(8) NOT NULL DEFAULT 'out'"},
		{"000011_interpret_interprets_add_column_voice_id", "ADD COLUMN voice_id varchar(128) NOT NULL DEFAULT ''"},
		{"000012_interpret_interprets_add_column_in_transcribe_id", "ADD COLUMN in_transcribe_id binary(16) DEFAULT NULL"},
		{"000013_interpret_interprets_add_column_in_prev_transcribe_id", "ADD COLUMN in_prev_transcribe_id binary(16) DEFAULT NULL"},
		{"000014_interpret_interprets_add_column_in_speaking_id", "ADD COLUMN in_speaking_id binary(16) DEFAULT NULL"},
		{"000015_interpret_interprets_add_column_in_speaking_pod_id", "ADD COLUMN in_speaking_pod_id varchar(255) DEFAULT NULL"},
		{"000016_interpret_interprets_add_column_in_transcribe_generation", "ADD COLUMN in_transcribe_generation int NOT NULL DEFAULT 0"},
		{"000017_interpret_interprets_add_column_in_tm_rotate", "ADD COLUMN in_tm_rotate datetime(6) DEFAULT NULL"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up, err := fs.ReadFile(FS, tt.name+".up.sql")
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !strings.Contains(string(up), tt.expect) {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, up)
			}
			if !strings.Contains(string(up), "ALGORITHM=INPLACE, LOCK=NONE;") {
				t.Errorf("Wrong match. the up file must be an online statement, got: %s", up)
			}
			if got := strings.Count(string(up), ";"); got != 1 {
				t.Errorf("Wrong match. expect: one statement, got: %d", got)
			}

			down, err := fs.ReadFile(FS, tt.name+".down.sql")
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !strings.HasPrefix(string(down), "-- DOWN-LOSSY: ") {
				t.Errorf("Wrong match. the down file must start with the lossy marker, got: %s", down)
			}
			if !strings.Contains(string(down), "ALGORITHM=INPLACE, LOCK=NONE;") {
				t.Errorf("Wrong match. the down file must be an online statement, got: %s", down)
			}
		})
	}
}
