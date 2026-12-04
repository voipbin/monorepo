package main

import (
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"

	"monorepo/bin-interpret-manager/internal/config"
)

// Test_logStartup pins that the startup line never carries the credentials.
func Test_logStartup(t *testing.T) {
	logger, hook := logtest.NewNullLogger()
	logger.SetLevel(logrus.DebugLevel)

	cfg := &config.Config{
		DatabaseDSN:            "user:fake-db-password@tcp(db.invalid:3306)/test",
		RabbitMQAddress:        "amqp://user:fake-mq-password@mq.invalid:5672",
		RedisPassword:          "fake-redis-password",
		GoogleAPIKey:           "fake-translate-key",
		TranslateModel:         "test-model",
		MaxSessionsPerCustomer: 4,
	}

	logStartup(logrus.NewEntry(logger), cfg)

	if len(hook.Entries) != 1 {
		t.Fatalf("Wrong match. expect: 1 entry, got: %d", len(hook.Entries))
	}

	entry := hook.LastEntry()
	if entry.Data["translate_key_configured"] != true || entry.Data["max_sessions_per_customer"] != 4 || entry.Data["translate_model"] != "test-model" {
		t.Errorf("Wrong match. got: %v", entry.Data)
	}

	line, err := entry.String()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, secret := range []string{"fake-db-password", "fake-mq-password", "fake-redis-password", "fake-translate-key"} {
		if strings.Contains(line, secret) {
			t.Errorf("Wrong match. the startup log must not contain %s", secret)
		}
	}
}
