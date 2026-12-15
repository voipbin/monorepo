package main

import (
	"testing"
	"time"

	"monorepo/bin-call-manager/pkg/listenhandler"
	"monorepo/bin-call-manager/pkg/subscribehandler"
)

func Test_databasePool(t *testing.T) {
	if databasePool.MaxOpenConns != 48 {
		t.Errorf("MaxOpenConns. expect: 48, got: %d", databasePool.MaxOpenConns)
	}
	if databasePool.MaxIdleConns != 36 {
		t.Errorf("MaxIdleConns. expect: 36, got: %d", databasePool.MaxIdleConns)
	}
	if databasePool.ConnMaxLifetime != 30*time.Minute {
		t.Errorf("ConnMaxLifetime. expect: 30m, got: %v", databasePool.ConnMaxLifetime)
	}
	if databasePool.ConnMaxIdleTime != 10*time.Minute {
		t.Errorf("ConnMaxIdleTime. expect: 10m, got: %v", databasePool.ConnMaxIdleTime)
	}
}

// Test_databasePool_sizing checks the relations between the worker counts and the pool. A
// transaction holder (an RPC worker) can use two connections, and the connections of all subscribe
// workers and all holders must fit the open limit; the idle limit covers the workers plus a spare.
func Test_databasePool_sizing(t *testing.T) {
	n := subscribehandler.ConsumerWorkers
	r := listenhandler.ConsumerWorkers

	if n+2*r > databasePool.MaxOpenConns {
		t.Errorf("worst case usage exceeds MaxOpenConns. N+2R: %d, MaxOpenConns: %d", n+2*r, databasePool.MaxOpenConns)
	}
	if databasePool.MaxIdleConns != n+r+2 {
		t.Errorf("MaxIdleConns. expect: N+R+2 = %d, got: %d", n+r+2, databasePool.MaxIdleConns)
	}
}
