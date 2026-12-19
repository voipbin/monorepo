package main

import (
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// resetState isolates a test from the process wide viper and logrus state.
// Tests in this package must not run in parallel.
func resetState(t *testing.T) {
	t.Helper()

	prevFormatter := logrus.StandardLogger().Formatter
	prevLevel := logrus.GetLevel()
	viper.Reset()

	t.Cleanup(func() {
		viper.Reset()
		logrus.SetFormatter(prevFormatter)
		logrus.SetLevel(prevLevel)
	})
}

func Test_subcommandConstructors(t *testing.T) {
	tests := []struct {
		name string

		build func() *cobra.Command

		expectUse   string
		expectFlags map[string]string // flag name -> default value
	}{
		{
			name:        "get",
			build:       cmdGet,
			expectUse:   "get",
			expectFlags: map[string]string{"id": ""},
		},
		{
			name:        "list",
			build:       cmdList,
			expectUse:   "list",
			expectFlags: map[string]string{"limit": "100", "token": "", "customer-id": ""},
		},
		{
			name:        "delete",
			build:       cmdDelete,
			expectUse:   "delete",
			expectFlags: map[string]string{"id": ""},
		},
		{
			name:        "update-status",
			build:       cmdUpdateStatus,
			expectUse:   "update-status",
			expectFlags: map[string]string{"id": "", "status": ""},
		},
		{
			name:        "hangup",
			build:       cmdHangup,
			expectUse:   "hangup",
			expectFlags: map[string]string{"id": "", "reason": "normal"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := tt.build()

			if cmd.Use != tt.expectUse {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectUse, cmd.Use)
			}
			if cmd.RunE == nil {
				t.Errorf("Wrong match. expect: RunE set, got: nil")
			}

			for name, def := range tt.expectFlags {
				f := cmd.Flags().Lookup(name)
				if f == nil {
					t.Errorf("Wrong match. expect flag %q to exist", name)
					continue
				}
				if f.DefValue != def {
					t.Errorf("Wrong match. flag %q expect default: %q, got: %q", name, def, f.DefValue)
				}
			}
		})
	}
}

func Test_initCommand(t *testing.T) {
	resetState(t)

	root := initCommand()

	if root.Use != "call-control" {
		t.Errorf("Wrong match. expect: call-control, got: %s", root.Use)
	}
	if root.PersistentPreRunE == nil {
		t.Errorf("Wrong match. expect: PersistentPreRunE set, got: nil")
	}

	for _, name := range []string{"rabbitmq_address", "database_dsn", "redis_address", "redis_database", "asterisk_ws_port"} {
		if root.PersistentFlags().Lookup(name) == nil {
			t.Errorf("Wrong match. expect persistent flag %q to exist", name)
		}
	}

	sub, _, err := root.Find([]string{"call"})
	if err != nil || sub == nil || sub.Use != "call" {
		t.Fatalf("Wrong match. expect: call command, got: %v, err: %v", sub, err)
	}

	got := map[string]bool{}
	for _, c := range sub.Commands() {
		got[c.Use] = true
	}
	for _, name := range []string{"get", "list", "delete", "update-status", "hangup"} {
		if !got[name] {
			t.Errorf("Wrong match. expect call subcommand %q to exist", name)
		}
	}
	if len(got) != 5 {
		t.Errorf("Wrong match. expect 5 call subcommands, got: %d", len(got))
	}

	migrate, _, err := root.Find([]string{"migrate"})
	if err != nil || migrate == nil || migrate.Name() != "migrate" {
		t.Errorf("Wrong match. expect: migrate command, got: %v, err: %v", migrate, err)
	}
}
