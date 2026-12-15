package main

import (
	"testing"
	"time"
)

func Test_databasePool(t *testing.T) {
	if databasePool.MaxOpenConns != 48 {
		t.Errorf("MaxOpenConns. expect: 48, got: %d", databasePool.MaxOpenConns)
	}
	if databasePool.MaxIdleConns != 32 {
		t.Errorf("MaxIdleConns. expect: 32, got: %d", databasePool.MaxIdleConns)
	}
	if databasePool.ConnMaxLifetime != 30*time.Minute {
		t.Errorf("ConnMaxLifetime. expect: 30m, got: %v", databasePool.ConnMaxLifetime)
	}
	if databasePool.ConnMaxIdleTime != 10*time.Minute {
		t.Errorf("ConnMaxIdleTime. expect: 10m, got: %v", databasePool.ConnMaxIdleTime)
	}
}
