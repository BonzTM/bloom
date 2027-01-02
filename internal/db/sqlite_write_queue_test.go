package db_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

const (
	queueTestWriters = 12
	// In a queue, each other writer goes first once at most. The rest is room for
	// a goroutine that loses the processor between its write and its count.
	maxOvertaken = 6 * queueTestWriters
)

// Writers without a pause keep the lock for a millisecond each, as a write to a
// disk does. Without a queue, one of them waits while hundreds of others pass.
func TestSQLiteWriterIsNotOvertaken(t *testing.T) {
	pool := openSQLiteFile(t, filepath.Join(t.TempDir(), "bloom.db"), "5000")
	pool.SetMaxOpenConns(queueTestWriters)
	var served atomic.Int64
	started := time.Now()
	// A slow computer goes on until it has enough writes, and a stuck one gives up.
	running := func() bool {
		ran := time.Since(started)
		return ran < 2*time.Second || served.Load() < 2*maxOvertaken && ran < time.Minute
	}
	longest := make([]int64, queueTestWriters)
	var writers sync.WaitGroup
	for i := range longest {
		writers.Go(func() {
			for running() {
				before := served.Load()
				if err := holdWriteLockBriefly(t.Context(), pool); err != nil {
					t.Errorf("write: %v", err)
					return
				}
				longest[i] = max(longest[i], served.Add(1)-1-before)
			}
		})
	}
	writers.Wait()
	overtaken := slices.Max(longest)
	t.Logf("%d writes, and one waited for %d others", served.Load(), overtaken)
	if served.Load() < 2*maxOvertaken {
		t.Fatalf("only %d writes, which proves nothing", served.Load())
	}
	if overtaken > maxOvertaken {
		t.Fatalf("one write waited for %d others, want at most %d", overtaken, maxOvertaken)
	}
}

func holdWriteLockBriefly(ctx context.Context, pool *sql.DB) error {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	time.Sleep(time.Millisecond)
	return tx.Commit()
}

// Another program holds the lock. Each caller learns that this is temporary,
// whether the busy timeout or its own deadline ends first.
func TestSQLiteLockOfAnotherProgramIsTemporary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bloom.db")
	pool := openSQLiteFile(t, path, "300")
	if err := db.Migrate(t.Context(), pool, config.DriverSQLite); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	sessions, err := db.NewSessionStore(pool, config.DriverSQLite, nil, discardLogger(), testutil.NewFakeClock(time.Now()))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	commit := func(ctx context.Context) error {
		return sessions.CommitCtx(ctx, "token", []byte("data"), time.Now().Add(time.Hour))
	}
	other := holdSQLiteWriteLock(t, openSQLiteFile(t, path, "300"))
	if err := commit(t.Context()); !errors.Is(err, core.ErrDatabaseBusy) {
		t.Errorf("session after the busy timeout = %v, want ErrDatabaseBusy", err)
	}
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := commit(short); !errors.Is(err, core.ErrDatabaseBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("session after its deadline = %v, want ErrDatabaseBusy and the deadline", err)
	}
	if err := other.Rollback(); err != nil {
		t.Fatalf("release the lock: %v", err)
	}
	if err := commit(t.Context()); err != nil {
		t.Errorf("session after the other program ended: %v", err)
	}
}

// When every connection is taken, a request never reaches the queue.
func TestSQLiteSessionWithoutFreeConnectionIsTemporary(t *testing.T) {
	pool := openSQLiteFile(t, filepath.Join(t.TempDir(), "bloom.db"), "5000")
	pool.SetMaxOpenConns(1)
	sessions, err := db.NewSessionStore(pool, config.DriverSQLite, nil, discardLogger(), testutil.NewFakeClock(time.Now()))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("take the connection: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := sessions.FindCtx(ctx, "token"); !errors.Is(err, core.ErrDatabaseBusy) {
		t.Errorf("session without a free connection = %v, want ErrDatabaseBusy", err)
	}
}

// BenchmarkSQLiteWriteAlone measures one write without competition.
func BenchmarkSQLiteWriteAlone(b *testing.B) {
	pool, err := db.Open(b.Context(), config.DatabaseConfig{
		Driver: config.DriverSQLite, MaxOpenConns: 4, MaxIdleConns: 4,
		DSN: "file:" + filepath.Join(b.TempDir(), "bloom.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)",
	}, discardLogger())
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = pool.Close() })
	if err := db.Migrate(b.Context(), pool, config.DriverSQLite); err != nil {
		b.Fatalf("Migrate: %v", err)
	}
	for i := 0; b.Loop(); i++ {
		if _, err := pool.ExecContext(b.Context(), "UPDATE roles SET description = $1", strconv.Itoa(i)); err != nil {
			b.Fatalf("write: %v", err)
		}
	}
}
