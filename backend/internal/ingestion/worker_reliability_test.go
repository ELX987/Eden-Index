package ingestion

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"eden-index/internal/service"
)

func openIngestTestDB(t *testing.T) *service.Database {
	t.Helper()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "ingest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func testWorker(db *service.Database, ing *Ingestor) *Worker {
	w := &Worker{
		Ingestor:    ing,
		DB:          db,
		jobs:        map[string]*job{},
		staticReady: make(chan struct{}),
		active:      map[int64]bool{},
	}
	w.History = newHistoryQueue(ing, 1)
	w.markStaticReady()
	return w
}

func TestFetchHistoryClearsStaleRowsOnEmptyAndNotFound(t *testing.T) {
	ctx := context.Background()
	db := openIngestTestDB(t)
	const regionID, typeID = 10000002, 34
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]ESIHistory{{Date: "2026-11-01", Average: 10, Highest: 11, Lowest: 9, Volume: 100, OrderCount: 5}})
		case 1:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
		case 2:
			http.NotFound(w, r)
		default:
			http.Error(w, "bad request", http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	ing := NewIngestor(NewESIClient(srv.URL, "test", 1000, 1), db)
	prior := []service.HistoryRow{{Day: "2026-11-01", Average: 10, Highest: 11, Lowest: 9, Volume: 100, OrderCount: 5}}
	const oldFetched = "2000-01-01T00:00:00Z"
	seed := func() {
		t.Helper()
		if err := db.ReplaceHistory(ctx, regionID, typeID, prior); err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB.ExecContext(ctx, `UPDATE history_status SET fetched_at=?, row_count=? WHERE region_id=? AND type_id=?`,
			oldFetched, len(prior), regionID, typeID); err != nil {
			t.Fatal(err)
		}
	}
	status := func() (fetched string, count int) {
		t.Helper()
		if err := db.DB.QueryRowContext(ctx, `SELECT fetched_at, row_count FROM history_status WHERE region_id=? AND type_id=?`,
			regionID, typeID).Scan(&fetched, &count); err != nil {
			t.Fatal(err)
		}
		return fetched, count
	}
	rows := func() []service.HistoryRow {
		t.Helper()
		out, err := db.History(ctx, typeID, []int{regionID}, "2000-01-01")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Empty 200 clears previously stored history and refreshes fetched_at.
	seed()
	if got := rows(); len(got) != 1 {
		t.Fatalf("prior rows = %d", len(got))
	}
	mode.Store(1)
	n, err := ing.FetchHistory(ctx, regionID, typeID)
	if err != nil || n != 0 {
		t.Fatalf("empty fetch: n=%d err=%v", n, err)
	}
	if got := rows(); len(got) != 0 {
		t.Fatalf("stale rows survived empty response: %+v", got)
	}
	if fetched, count := status(); fetched == oldFetched || count != 0 {
		t.Fatalf("history_status after empty = fetched %q count %d", fetched, count)
	}

	// A 404 is treated as "no history" too, not as a fetch error.
	seed()
	mode.Store(2)
	n, err = ing.FetchHistory(ctx, regionID, typeID)
	if err != nil || n != 0 {
		t.Fatalf("404 fetch: n=%d err=%v", n, err)
	}
	if got := rows(); len(got) != 0 {
		t.Fatalf("stale rows survived 404: %+v", got)
	}
	if fetched, count := status(); fetched == oldFetched || count != 0 {
		t.Fatalf("history_status after 404 = fetched %q count %d", fetched, count)
	}

	// A real upstream error leaves the stored series and fetch timestamp alone.
	seed()
	mode.Store(3)
	if _, err := ing.FetchHistory(ctx, regionID, typeID); err == nil {
		t.Fatal("upstream 400 was not returned as an error")
	}
	if got := rows(); len(got) != 1 {
		t.Fatalf("error fetch deleted stored rows: %+v", got)
	}
	if fetched, count := status(); fetched != oldFetched || count != 1 {
		t.Fatalf("history_status after error = fetched %q count %d", fetched, count)
	}
}

func TestRunOnceDrainsHistoryQueueAndStopsWorkers(t *testing.T) {
	ctx := context.Background()
	db := openIngestTestDB(t)
	const regionID = 10000002
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]ESIHistory{{Date: "2026-11-01", Average: 10, Highest: 11, Lowest: 9, Volume: 100}})
	}))
	defer srv.Close()
	ing := NewIngestor(NewESIClient(srv.URL, "test", 1000, 1), db)
	w := NewWorker(ing, db, Options{})
	w.add("enqueue", time.Hour, func(ctx context.Context, rep JobReporter) error {
		_, err := w.History.EnqueueRegionTypes(ctx, regionID, []int{34})
		rep.AddItems(1)
		return err
	})
	if err := w.RunOnce(ctx, "enqueue"); err != nil {
		t.Fatal(err)
	}
	stats := w.History.Stats()
	if stats.Pending != 0 || stats.Failed != 0 || stats.Done != 1 {
		t.Fatalf("queue stats after RunOnce = %+v", stats)
	}
	rows, err := db.History(ctx, 34, []int{regionID}, "2000-01-01")
	if err != nil || len(rows) != 1 {
		t.Fatalf("queued history not stored: rows=%d err=%v", len(rows), err)
	}
	// Queue workers must have exited so a second RunOnce can start them again.
	w.History.mu.Lock()
	running := w.History.running
	w.History.mu.Unlock()
	if running != 0 {
		t.Fatalf("queue workers leaked: running=%d", running)
	}
	if _, err := db.DB.ExecContext(ctx, `UPDATE history_status SET fetched_at=? WHERE region_id=? AND type_id=?`,
		"2000-01-01T00:00:00Z", regionID, 34); err != nil {
		t.Fatal(err)
	}
	if err := w.RunOnce(ctx, "enqueue"); err != nil {
		t.Fatal(err)
	}
	stats = w.History.Stats()
	if stats.Pending != 0 || stats.Done != 2 {
		t.Fatalf("second RunOnce queue stats = %+v, hits=%d", stats, hits.Load())
	}
}

func TestSnapshotRunOnceRunsSweepFollowUpInline(t *testing.T) {
	ctx := context.Background()
	db := openIngestTestDB(t)
	if err := db.UpsertRegion(ctx, service.Region{RegionID: 10000002, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()
	ing := NewIngestor(NewESIClient(srv.URL, "test", 1000, 1), db)
	w := NewWorker(ing, db, Options{HistorySweep: 1})
	if err := w.RunOnce(ctx, JobSnapshots); err != nil {
		t.Fatal(err)
	}
	last, _, err := db.LastRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := last[JobSnapshots]; !ok || r.Status != "ok" {
		t.Fatalf("snapshots run = %+v ok=%v", r, ok)
	}
	if r, ok := last[JobSweep]; !ok || r.Status != "ok" {
		t.Fatalf("inline sweep run = %+v ok=%v", r, ok)
	}
	if n := len(w.jobs[JobSweep].trigger); n != 0 {
		t.Fatalf("RunOnce left %d unprocessed sweep triggers", n)
	}
}

type rollupTestReporter struct {
	progress int
	items    int
}

func (r *rollupTestReporter) Progress(string)     { r.progress++ }
func (r *rollupTestReporter) AddItems(n int)      { r.items += n }
func (r *rollupTestReporter) Error(string, error) {}

func TestRunRollupJobBackfillsMissingMonths(t *testing.T) {
	ctx := context.Background()
	db := openIngestTestDB(t)
	w := testWorker(db, NewIngestor(nil, db))
	v := 100.0
	if err := db.ReplaceSnapshot(ctx, 10000002, "2020-01-05", []service.Snapshot{{TypeID: 34, SellP5: &v}}); err != nil {
		t.Fatal(err)
	}
	rep := &rollupTestReporter{}
	if err := w.runRollupJob(ctx, rep); err != nil {
		t.Fatal(err)
	}
	rows, err := db.SnapshotMonthly(ctx, nil, []int{10000002}, []string{"2020-01"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Days != 1 {
		t.Fatalf("backfilled rollup = %+v, want one day for 2020-01", rows)
	}
	if rep.progress == 0 {
		t.Fatal("rollup job did not report progress")
	}
}

func TestWorkerShutdownWaitsForInFlightAndMarksAborted(t *testing.T) {
	db := openIngestTestDB(t)
	ing := NewIngestor(nil, db)
	w := testWorker(db, ing)
	started := make(chan struct{})
	w.add("slow", time.Hour, func(ctx context.Context, rep JobReporter) error {
		close(started)
		time.Sleep(150 * time.Millisecond) // in-flight write ignores cancellation briefly
		rep.Progress("finished in-flight write")
		return nil
	})
	w.Start(context.Background())
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("slow job did not start")
	}
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := w.Shutdown(sctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	last, _, err := db.LastRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	run, ok := last["slow"]
	if !ok || run.Status != "aborted" || run.FinishedAt == "" {
		t.Fatalf("interrupted run = %+v ok=%v, want aborted with finished_at", run, ok)
	}
}

func TestWorkerShutdownTimeoutBlocksWritesAfterClose(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "shutdown-race.db")
	db, err := service.NewDatabase("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	ing := NewIngestor(nil, db)
	w := testWorker(db, ing)
	started := make(chan struct{})
	release := make(chan struct{})
	w.add("stuck", time.Hour, func(ctx context.Context, rep JobReporter) error {
		close(started)
		<-release // deliberately ignores cancellation
		rep.Progress("late write")
		return nil
	})
	w.Start(context.Background())
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck job did not start")
	}
	sctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	err = w.Shutdown(sctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown timeout error = %v, want deadline exceeded", err)
	}
	last, _, err := db.LastRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if run := last["stuck"]; run.Status != "aborted" {
		t.Fatalf("run before close = %+v, want aborted", run)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Let the stuck job return after the DB is closed. Its late progress and
	// FinishRun writes must be dropped rather than hitting a closed database.
	close(release)
	w.wg.Wait()

	db2, err := service.NewDatabase("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	last, _, err = db2.LastRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, ok := last["stuck"]
	if !ok || run.Status != "aborted" {
		t.Fatalf("run after close = %+v ok=%v, want aborted", run, ok)
	}
	if run.Message == "late write" || run.Message == "ok" {
		t.Fatalf("late write reached disk: %+v", run)
	}
}
