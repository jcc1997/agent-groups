package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCanceledQueryDoesNotLeakReadSnapshot is the regression test for the
// intermittent SQLITE_BUSY_SNAPSHOT (517) failure seen under concurrent hub
// traffic (delivery inserts, node heartbeats, MCP project_create and stale
// token lookups all at once).
//
// Root cause (modernc.org/sqlite v1.34.4, stmt.query): when the query context
// is canceled while the driver's cancellation watcher has already claimed the
// "done" flag, the deferred result handler replaced an already-created *rows
// with (nil, ctx.Err()) without closing it. The statement was therefore never
// finalized, leaving an open read transaction (WAL read snapshot) on a pooled
// *sql.Conn. database/sql still considered the connection valid and handed it
// out again: reads on it observed an old snapshot (missing tokens -> 401
// UNAUTHORIZED "invalid token"), and writes / BEGIN IMMEDIATE on it failed with
// SQLITE_BUSY_SNAPSHOT (517) as soon as another connection committed.
//
// The test races canceled query contexts against query start while a writer
// continuously commits rows on the same small pool. For every verification
// read, the newest committed row id is captured before the read starts; any
// read after that point must observe id >= that lower bound. A read below the
// bound proves a pooled connection kept a stale read snapshot. Any non-cancel
// error (in particular "database is locked (517)") is also a failure.
//
// On v1.34.4 this fails within a few milliseconds. With the fix, the driver
// closes the dropped rows before returning ctx.Err(), so the statement and its
// read transaction are finalized and the connection stays clean.
func TestCanceledQueryDoesNotLeakReadSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The test runs one writer + six readers (7 goroutines) while Open() sets
	// MaxOpenConns(4). With more goroutines than connections database/sql
	// queues connRequests, and any connection discarded as ErrBadConn (for
	// example ResetSession after a canceled query's interrupt) makes its
	// background connectionOpener open a replacement. db.Close() does not join
	// that opener, so it can still be creating hub.db-wal / hub.db-shm while
	// t.TempDir cleanup removes the directory ("directory not empty") even
	// though every assertion passed. Keeping the pool above the goroutine
	// count removes queued requests: every connection is opened synchronously
	// by goroutines this test joins before Close/cleanup.
	db.SetMaxOpenConns(16)
	if _, err := db.Exec(`CREATE TABLE zzz (id INTEGER PRIMARY KEY AUTOINCREMENT, v TEXT)`); err != nil {
		t.Fatal(err)
	}
	seed, err := db.Exec(`INSERT INTO zzz (v) VALUES ('seed')`)
	if err != nil {
		t.Fatal(err)
	}
	seedID, _ := seed.LastInsertId()

	var maxCommitted atomic.Int64
	maxCommitted.Store(seedID)
	var stop atomic.Bool
	var failure atomic.Value // string; first failure wins
	fail := func(msg string) {
		if failure.CompareAndSwap(nil, msg) {
			stop.Store(true)
		}
	}

	// Writer: continuously commits rows so the WAL advances and any stale read
	// snapshot becomes observable / any write on a poisoned conn fails 517.
	var writerWg sync.WaitGroup
	writerWg.Add(1)
	go func() {
		defer writerWg.Done()
		for !stop.Load() {
			res, err := db.ExecContext(ctx, `INSERT INTO zzz (v) VALUES ('w')`)
			if err != nil {
				fail(fmt.Sprintf("writer: %v", err))
				return
			}
			id, _ := res.LastInsertId()
			maxCommitted.Store(id)
		}
	}()

	// Readers: race a context cancel against query start, then verify the next
	// read sees at least everything committed before it began.
	const workers = 6
	const perWorker = 400
	var readerWg sync.WaitGroup
	for w := 0; w < workers; w++ {
		readerWg.Add(1)
		go func(w int) {
			defer readerWg.Done()
			for i := 0; i < perWorker && !stop.Load(); i++ {
				qctx, cancel := context.WithCancel(ctx)
				delay := time.Duration((w*7+i*3)%30) * time.Microsecond
				go func() {
					if delay > 0 {
						time.Sleep(delay)
					}
					cancel()
				}()
				var racing int64
				err := db.QueryRowContext(qctx, `SELECT COALESCE(MAX(id),0) FROM zzz`).Scan(&racing)
				cancel()
				if err != nil && !errors.Is(err, context.Canceled) {
					fail(fmt.Sprintf("racing query: %v", err))
					return
				}
				// Lower bound: every row committed before this load is
				// complete happened-before the verification read below, so any
				// read snapshot started for it must include it.
				expected := maxCommitted.Load()
				var got int64
				if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM zzz`).Scan(&got); err != nil {
					fail(fmt.Sprintf("verification read: %v", err))
					return
				}
				if got < expected {
					fail(fmt.Sprintf("stale read snapshot: got max(id)=%d, committed lower bound=%d", got, expected))
					return
				}
			}
		}(w)
	}

	readersDone := make(chan struct{})
	go func() {
		readerWg.Wait()
		close(readersDone)
	}()
	select {
	case <-readersDone:
	case <-time.After(60 * time.Second):
		fail("timeout")
	}
	stop.Store(true)
	writerWg.Wait()
	if f, _ := failure.Load().(string); f != "" {
		t.Fatalf("canceled-query snapshot regression: %s", f)
	}
}
