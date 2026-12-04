package main

import "testing"

func Test_initCommand(t *testing.T) {
	cmd := initCommand()

	if cmd.Use != "interpret-control" {
		t.Errorf("Wrong match. expect: interpret-control, got: %s", cmd.Use)
	}

	migrate, _, err := cmd.Find([]string{"migrate"})
	if err != nil || migrate == nil || migrate.Name() != "migrate" {
		t.Fatalf("Wrong match. the migrate command must be registered. got: %v, err: %v", migrate, err)
	}

	for _, name := range []string{"status", "up", "down", "force"} {
		sub, _, err := cmd.Find([]string{"migrate", name})
		if err != nil || sub == nil || sub.Name() != name {
			t.Errorf("Wrong match. migrate %s must be registered. got: %v, err: %v", name, sub, err)
		}
	}

	// the settings are persistent flags, so every subcommand sees them
	for _, flag := range []string{"database_dsn", "redis_address", "google_api_key", "translate_model", "max_sessions_per_customer"} {
		if cmd.PersistentFlags().Lookup(flag) == nil {
			t.Errorf("Wrong match. the flag %s is not defined", flag)
		}
	}
}
