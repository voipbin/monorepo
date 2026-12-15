package databasehandler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type poolFakeConn struct{ closed *atomic.Int32 }

func (c *poolFakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (c *poolFakeConn) Close() error                        { c.closed.Add(1); return nil }
func (c *poolFakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }

type poolFakeConnector struct {
	opened  atomic.Int32
	closed  atomic.Int32
	failErr error
}

func (f *poolFakeConnector) Connect(context.Context) (driver.Conn, error) {
	if f.failErr != nil {
		return nil, f.failErr
	}
	f.opened.Add(1)
	return &poolFakeConn{closed: &f.closed}, nil
}
func (f *poolFakeConnector) Driver() driver.Driver { return nil }

// holdAndRelease opens n connections at the same time, then releases them all.
func holdAndRelease(t *testing.T, db *sql.DB, n int) {
	t.Helper()

	ctx := context.Background()
	conns := make([]*sql.Conn, 0, n)
	for i := 0; i < n; i++ {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("could not open connection %d: %v", i, err)
		}
		conns = append(conns, c)
	}

	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Add(1)
		go func(c *sql.Conn) {
			defer wg.Done()
			_ = c.Close()
		}(c)
	}
	wg.Wait()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("condition not met in time")
}

func Test_connectWith(t *testing.T) {
	newOpen := func(fc *poolFakeConnector, openCalled *int) func() (*sql.DB, error) {
		return func() (*sql.DB, error) {
			*openCalled++
			return sql.OpenDB(fc), nil
		}
	}

	t.Run("max open and max idle are applied", func(t *testing.T) {
		fc := &poolFakeConnector{}
		called := 0
		db, err := connectWith(newOpen(fc, &called), PoolConfig{MaxOpenConns: 6, MaxIdleConns: 4})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		if got := db.Stats().MaxOpenConnections; got != 6 {
			t.Errorf("MaxOpenConnections. expect: 6, got: %d", got)
		}

		holdAndRelease(t, db, 6)
		if got := db.Stats().Idle; got != 4 {
			t.Errorf("Idle. expect: 4, got: %d", got)
		}
	})

	t.Run("zero values keep the database/sql default", func(t *testing.T) {
		fc := &poolFakeConnector{}
		called := 0
		db, err := connectWith(newOpen(fc, &called), PoolConfig{})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		if got := db.Stats().MaxOpenConnections; got != 0 {
			t.Errorf("MaxOpenConnections. expect: 0, got: %d", got)
		}

		holdAndRelease(t, db, 6)
		if got := db.Stats().Idle; got != 2 {
			t.Errorf("Idle. expect: 2 (default), got: %d", got)
		}
	})

	t.Run("max idle time closes idle connections", func(t *testing.T) {
		fc := &poolFakeConnector{}
		called := 0
		db, err := connectWith(newOpen(fc, &called), PoolConfig{MaxIdleConns: 4, ConnMaxIdleTime: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		holdAndRelease(t, db, 3)
		waitFor(t, func() bool { return db.Stats().MaxIdleTimeClosed > 0 })
	})

	t.Run("max lifetime closes connections", func(t *testing.T) {
		fc := &poolFakeConnector{}
		called := 0
		db, err := connectWith(newOpen(fc, &called), PoolConfig{MaxIdleConns: 4, ConnMaxLifetime: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		holdAndRelease(t, db, 3)
		waitFor(t, func() bool { return db.Stats().MaxLifetimeClosed > 0 })
	})

	t.Run("negative value is rejected before open", func(t *testing.T) {
		pools := []PoolConfig{
			{MaxOpenConns: -1},
			{MaxIdleConns: -1},
			{ConnMaxLifetime: -time.Second},
			{ConnMaxIdleTime: -time.Second},
		}
		for _, p := range pools {
			fc := &poolFakeConnector{}
			called := 0
			db, err := connectWith(newOpen(fc, &called), p)
			if err == nil || db != nil {
				t.Errorf("expect error for %+v, got: %v, %v", p, db, err)
			}
			if called != 0 {
				t.Errorf("open must not be called for %+v", p)
			}
		}
	})

	t.Run("ping failure closes the opened db", func(t *testing.T) {
		fc := &poolFakeConnector{failErr: errors.New("down")}
		var opened *sql.DB
		db, err := connectWith(func() (*sql.DB, error) {
			opened = sql.OpenDB(fc)
			return opened, nil
		}, PoolConfig{MaxOpenConns: 2})
		if err == nil || db != nil {
			t.Fatalf("expect error, got: %v, %v", db, err)
		}
		if _, errConn := opened.Conn(context.Background()); errConn == nil || errConn.Error() != "sql: database is closed" {
			t.Errorf("expect the db to be closed, got: %v", errConn)
		}
	})

	t.Run("open error is returned", func(t *testing.T) {
		errOpen := errors.New("open failed")
		db, err := connectWith(func() (*sql.DB, error) { return nil, errOpen }, PoolConfig{})
		if db != nil || !errors.Is(err, errOpen) {
			t.Errorf("expect the open error, got: %v, %v", db, err)
		}
	})
}

func Test_ConnectPassesPool(t *testing.T) {
	var gotPool PoolConfig
	var calls int
	fn := func(dsn string, pool PoolConfig) (*sql.DB, error) {
		gotPool = pool
		calls++
		return nil, nil
	}
	prev := connectFunc.Swap(&fn)
	defer connectFunc.Store(prev)

	if _, err := Connect("dsn"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || gotPool != (PoolConfig{}) {
		t.Errorf("Connect must pass an empty pool. calls: %d, got: %+v", calls, gotPool)
	}

	want := PoolConfig{MaxOpenConns: 3, MaxIdleConns: 2, ConnMaxLifetime: time.Minute, ConnMaxIdleTime: time.Second}
	if _, err := ConnectWithPool("dsn", want); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || gotPool != want {
		t.Errorf("ConnectWithPool must pass the pool. calls: %d, got: %+v", calls, gotPool)
	}
}

func Test_SetConnectFunc_ignoresPool(t *testing.T) {
	fakeDB := &sql.DB{}
	restore := SetConnectFunc(func(string) (*sql.DB, error) { return fakeDB, nil })
	defer restore()

	db, err := ConnectWithPool("dsn", PoolConfig{MaxOpenConns: 9, MaxIdleConns: 5})
	if err != nil || db != fakeDB {
		t.Fatalf("expect the injected db, got: %v, %v", db, err)
	}
	if got := db.Stats().MaxOpenConnections; got != 0 {
		t.Errorf("the pool must not be applied to an injected db. MaxOpenConnections: %d", got)
	}
}
