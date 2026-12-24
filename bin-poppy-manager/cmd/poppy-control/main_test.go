package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"

	"monorepo/bin-poppy-manager/internal/config"
)

// resetGlobals gives a test a clean viper and puts the logrus settings and the
// config value back afterwards. The sync.Once inside the config package is
// private and stays consumed once LoadGlobalConfig ran, so only the value is
// restored and tests must not assert on the config singleton.
func resetGlobals(t *testing.T) {
	t.Helper()

	formatter := logrus.StandardLogger().Formatter
	level := logrus.GetLevel()
	saved := *config.Get()

	viper.Reset()
	t.Cleanup(func() {
		viper.Reset()
		logrus.SetFormatter(formatter)
		logrus.SetLevel(level)
		*config.Get() = saved
	})
}

func Test_initCommand_structure(t *testing.T) {
	expectDefaults := map[string]string{
		"prometheus_endpoint":       "/metrics",
		"prometheus_listen_address": ":2112",
		"redis_address":             "127.0.0.1:6379",
		"redis_password":            "",
		"redis_database":            "1",
	}
	// flags whose defaults look like connection strings are only checked for existence
	expectExisting := []string{"database_dsn", "rabbitmq_address"}

	// the same assertions run twice to catch state leaking between two builds
	for i := 0; i < 2; i++ {
		resetGlobals(t)

		cmd := initCommand()
		if cmd.Use != "poppy-control" {
			t.Errorf("Wrong command name. expect: poppy-control, got: %s", cmd.Use)
		}

		for name, expect := range expectDefaults {
			f := cmd.PersistentFlags().Lookup(name)
			if f == nil {
				t.Errorf("Missing flag: %s", name)
				continue
			}
			if f.DefValue != expect {
				t.Errorf("Wrong default. flag: %s, expect: %q, got: %q", name, expect, f.DefValue)
			}
		}
		for _, name := range expectExisting {
			if cmd.PersistentFlags().Lookup(name) == nil {
				t.Errorf("Missing flag: %s", name)
			}
		}

		found := map[string]bool{}
		for _, sub := range cmd.Commands() {
			found[sub.Name()] = true
		}
		for _, name := range []string{"poppy-key", "migrate"} {
			if !found[name] {
				t.Errorf("The %s subcommand is not registered.", name)
			}
		}
	}
}

func Test_initCommand_persistentPreRun(t *testing.T) {
	resetGlobals(t)
	t.Setenv("DATABASE_DSN", "fake-dsn-value")

	cmd := initCommand()
	if err := cmd.PersistentPreRunE(cmd, nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the environment binding built by initCommand
	if got := viper.GetString("database_dsn"); got != "fake-dsn-value" {
		t.Errorf("Wrong value. expect: fake-dsn-value, got: %s", got)
	}
}

// captureStdout returns a function that restores os.Stdout and gives back what
// was written. The pipe is read in a goroutine so a large output can not block.
func captureStdout(t *testing.T) func() string {
	t.Helper()

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("could not create the pipe. err: %v", err)
	}
	os.Stdout = w

	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	restored := false
	restore := func() string {
		if restored {
			return ""
		}
		restored = true

		os.Stdout = orig
		_ = w.Close()
		return <-done
	}
	t.Cleanup(func() { _ = restore() })

	return restore
}

func Test_main_help(t *testing.T) {
	resetGlobals(t)

	origArgs := os.Args
	t.Cleanup(func() { os.Args = origArgs })
	os.Args = []string{"poppy-control", "--help"}

	restore := captureStdout(t)
	main() // the help output returns without exiting the process
	out := restore()

	for _, expect := range []string{"poppy-control", "poppy-key", "--database_dsn"} {
		if !strings.Contains(out, expect) {
			t.Errorf("Wrong output. expect: containing %q, got: %s", expect, out)
		}
	}
}
