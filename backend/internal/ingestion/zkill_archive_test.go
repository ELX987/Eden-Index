package ingestion

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"eden-index/internal/service"
)

type zkillArchiveTestReporter struct {
	mu       sync.Mutex
	progress []string
	errors   []string
	items    int
}

func (r *zkillArchiveTestReporter) Progress(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progress = append(r.progress, msg)
}

func (r *zkillArchiveTestReporter) Error(ctx string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errors = append(r.errors, ctx+": "+err.Error())
}

func (r *zkillArchiveTestReporter) AddItems(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items += n
}

func (r *zkillArchiveTestReporter) errorCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.errors)
}

func (r *zkillArchiveTestReporter) itemCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.items
}

type zkillArchiveTestFixture struct {
	db         *service.Database
	combat     *service.Combat
	imp        *ZkillArchiveImporter
	srv        *httptest.Server
	totals     map[string]int
	index      map[string][]byte
	raw        map[string][]byte
	totalsReqs atomic.Int64
	indexReqs  atomic.Int64
	rawReqs    atomic.Int64
	namesReqs  atomic.Int64
	failRaw    atomic.Bool
	now        time.Time
}

func zkillArchiveTestKillmail(id int64, at time.Time, systemID int, victimChar, attackerChar int64) map[string]any {
	return map[string]any{
		"killmail_id":     id,
		"killmail_time":   at.UTC().Format(time.RFC3339),
		"solar_system_id": systemID,
		"victim": map[string]any{
			"character_id":   victimChar,
			"corporation_id": 98000001,
			"alliance_id":    99000001,
			"ship_type_id":   582,
			"damage_taken":   100,
			"items": []map[string]any{
				{"item_type_id": 34, "quantity_destroyed": 100, "quantity_dropped": 25, "flag": 5, "singleton": 0},
				{"item_type_id": 582, "quantity_destroyed": 1, "flag": 0, "singleton": 0},
			},
		},
		"attackers": []map[string]any{
			{
				"character_id": attackerChar, "corporation_id": 98000002, "alliance_id": 99000002,
				"ship_type_id": 583, "weapon_type_id": 35, "damage_done": 100,
				"final_blow": true, "security_status": 1.0,
			},
		},
	}
}

func zkillArchiveTestArchive(day string) []byte {
	base, err := time.Parse(zkillArchiveDayLayout, day)
	if err != nil {
		panic(err)
	}
	base = base.UTC()
	archive := map[string]any{
		"1001": zkillArchiveTestKillmail(1001, base.Add(10*time.Hour), 30000142, 90000001, 90000002),
		"1002": zkillArchiveTestKillmail(1002, base.Add(10*time.Hour+2*time.Minute), 30000142, 90000003, 90000002),
		"1003": zkillArchiveTestKillmail(1003, base.Add(10*time.Hour+4*time.Minute), 30000142, 90000006, 90000002),
		"2001": zkillArchiveTestKillmail(2001, base.Add(11*time.Hour), 30000144, 90000004, 90000005),
		"2002": zkillArchiveTestKillmail(2002, base.Add(11*time.Hour+2*time.Minute), 30000144, 90000007, 90000005),
		"9999": map[string]any{
			"killmail_id":     9999,
			"killmail_time":   base.Add(12 * time.Hour).Format(time.RFC3339),
			"solar_system_id": 30000142,
			"victim":          map[string]any{"character_id": 90000009, "items": []any{}},
			"attackers":       []any{},
		},
	}
	body, err := json.Marshal(archive)
	if err != nil {
		panic(err)
	}
	return body
}

func zkillArchiveTestIndex(day string) []byte {
	_ = day
	h := func(n int) string {
		return strings.Repeat(fmt.Sprintf("%x", n%16), 40)
	}
	idx := map[string]any{
		"1001": h(1),
		"1002": h(2),
		"1003": map[string]any{"hash": h(3)},
		"2001": h(4),
		"2002": h(5),
		"9999": h(6),
	}
	body, err := json.Marshal(idx)
	if err != nil {
		panic(err)
	}
	return body
}

func zkillArchiveTestWriteJSON(w http.ResponseWriter, r *http.Request, body []byte, gzipBody bool) {
	w.Header().Set("Content-Type", "application/json")
	if gzipBody && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = zw.Write(body)
		_ = zw.Close()
		return
	}
	_, _ = w.Write(body)
}

func newZkillArchiveTestFixture(t *testing.T, now time.Time, totals map[string]int, archives map[string][]byte) *zkillArchiveTestFixture {
	t.Helper()
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "zkill-archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	seed := []string{
		`INSERT INTO regions (region_id, name, space_class) VALUES (10000002, 'The Forge', 'Empire')`,
		`INSERT INTO solar_systems (system_id, name, region_id, security, security_band, constellation) VALUES
			(30000142, 'Jita', 10000002, 0.95, 'high', 'Kimotoro'),
			(30000144, 'Perimeter', 10000002, 0.90, 'high', 'Kimotoro')`,
		`INSERT INTO sde_types (type_id, name, group_name, category_name, category_id, base_price) VALUES
			(582, 'Rifter', 'Frigate', 'Ship', 6, 500000),
			(583, 'Slasher', 'Frigate', 'Ship', 6, 400000),
			(34, 'Tritanium', 'Mineral', 'Material', 4, 5)`,
		`INSERT INTO types (type_id, name, average_price, adjusted_price) VALUES
			(582, 'Rifter', 1000000, 900000),
			(583, 'Slasher', 800000, 700000),
			(34, 'Tritanium', 5, 4)`,
	}
	for _, stmt := range seed {
		if _, err := db.DB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	f := &zkillArchiveTestFixture{
		db:     db,
		combat: service.NewCombat(db),
		totals: totals,
		index:  map[string][]byte{},
		raw:    archives,
		now:    now,
	}
	for day := range archives {
		f.index[day] = zkillArchiveTestIndex(day)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/history/totals.json":
			f.totalsReqs.Add(1)
			body, _ := json.Marshal(f.totals)
			zkillArchiveTestWriteJSON(w, r, body, false)
		case path == "/universe/names/" && r.Method == http.MethodPost:
			f.namesReqs.Add(1)
			var ids []int
			if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			out := make([]ESIName, 0, len(ids))
			for _, id := range ids {
				cat := "character"
				switch {
				case id >= 98000000 && id < 99000000:
					cat = "corporation"
				case id >= 99000000 && id < 100000000:
					cat = "alliance"
				}
				out = append(out, ESIName{ID: id, Name: "Entity " + strconv.Itoa(id), Category: cat})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		case strings.HasPrefix(path, "/history/raw/") && strings.HasSuffix(path, ".json"):
			f.rawReqs.Add(1)
			day := strings.TrimSuffix(strings.TrimPrefix(path, "/history/raw/"), ".json")
			if f.failRaw.CompareAndSwap(true, false) {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			body, ok := f.raw[day]
			if !ok {
				http.NotFound(w, r)
				return
			}
			zkillArchiveTestWriteJSON(w, r, body, true)
		case strings.HasPrefix(path, "/history/") && strings.HasSuffix(path, ".json"):
			f.indexReqs.Add(1)
			day := strings.TrimSuffix(strings.TrimPrefix(path, "/history/"), ".json")
			body, ok := f.index[day]
			if !ok {
				http.NotFound(w, r)
				return
			}
			zkillArchiveTestWriteJSON(w, r, body, false)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)

	esi := NewESIClient(f.srv.URL, "test-agent", 1000, 8)
	f.imp = NewZkillArchiveImporter(db, f.combat, esi, ZkillArchiveOptions{
		BaseURL:       f.srv.URL,
		Dir:           filepath.Join(t.TempDir(), "archives"),
		UserAgent:     "EdenIndex-test/1.0",
		MaxDaysPerRun: 2,
		Now:           func() time.Time { return now },
	})
	return f
}

func (f *zkillArchiveTestFixture) requestCount() int64 {
	return f.totalsReqs.Load() + f.indexReqs.Load() + f.rawReqs.Load() + f.namesReqs.Load()
}

func TestZkillArchiveProcessDayAndSkip(t *testing.T) {
	ctx := context.Background()
	day := "20260301"
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	f := newZkillArchiveTestFixture(t, now, map[string]int{day: 6}, map[string][]byte{day: zkillArchiveTestArchive(day)})
	f.failRaw.Store(true) // first raw attempt returns 429 Retry-After: 0

	res, err := f.imp.ProcessDay(ctx, day)
	if err != nil {
		t.Fatalf("ProcessDay: %v", err)
	}
	if res.Status != "completed" {
		t.Fatalf("status = %q, want completed", res.Status)
	}
	if res.KillmailCount != 5 || res.NewKillmails != 5 {
		t.Fatalf("counts = killmails %d new %d, want 5/5", res.KillmailCount, res.NewKillmails)
	}
	if res.InvalidCount != 1 {
		t.Fatalf("invalid = %d, want 1", res.InvalidCount)
	}
	if res.BattleCount != 2 {
		t.Fatalf("battles = %d, want 2", res.BattleCount)
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("warnings empty, want invalid-entry warning")
	}
	wantRawURL := f.srv.URL + "/history/raw/" + day + ".json"
	if res.RawURL != wantRawURL {
		t.Fatalf("raw_url = %q, want %q", res.RawURL, wantRawURL)
	}
	if res.CompletedAt == "" {
		t.Fatalf("completed_at empty")
	}
	if got := f.rawReqs.Load(); got != 2 {
		t.Fatalf("raw requests = %d, want 2 (429 retry + success)", got)
	}
	if got := f.totalsReqs.Load(); got != 1 {
		t.Fatalf("totals requests = %d, want 1", got)
	}
	if got := f.namesReqs.Load(); got == 0 {
		t.Fatalf("names requests = 0, want > 0")
	}

	var kmCount, battleCount int
	if err := f.db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM battle_killmails`).Scan(&kmCount); err != nil {
		t.Fatal(err)
	}
	if kmCount != 5 {
		t.Fatalf("battle_killmails rows = %d, want 5", kmCount)
	}
	if err := f.db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM battles`).Scan(&battleCount); err != nil {
		t.Fatal(err)
	}
	if battleCount != 2 {
		t.Fatalf("battles rows = %d, want 2", battleCount)
	}

	var marker string
	if err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveDayKey(day)).Scan(&marker); err != nil {
		t.Fatalf("day marker: %v", err)
	}
	var stored ArchiveDayResult
	if err := json.Unmarshal([]byte(marker), &stored); err != nil {
		t.Fatalf("decode marker: %v", err)
	}
	if stored.Status != "completed" || stored.KillmailCount != 5 {
		t.Fatalf("marker = %+v", stored)
	}

	var pilotName, corpName, allianceName string
	if err := f.db.DB.QueryRowContext(ctx, `SELECT name FROM eve_names WHERE id=?`, 90000002).Scan(&pilotName); err != nil {
		t.Fatalf("pilot name: %v", err)
	}
	if pilotName != "Entity 90000002" {
		t.Fatalf("pilot name = %q", pilotName)
	}
	if err := f.db.DB.QueryRowContext(ctx, `SELECT name FROM eve_names WHERE id=?`, 98000002).Scan(&corpName); err != nil {
		t.Fatalf("corp name: %v", err)
	}
	if corpName != "Entity 98000002" {
		t.Fatalf("corp name = %q", corpName)
	}
	if err := f.db.DB.QueryRowContext(ctx, `SELECT name FROM eve_names WHERE id=? AND category='alliance'`, 99000002).Scan(&allianceName); err != nil {
		t.Fatalf("alliance name/category: %v", err)
	}
	if allianceName != "Entity 99000002" {
		t.Fatalf("alliance name = %q", allianceName)
	}

	last, pending, err := f.imp.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if last != day || len(pending) != 0 {
		t.Fatalf("Status = last %q pending %v, want %q empty", last, pending, day)
	}

	before := f.requestCount()
	res2, err := f.imp.ProcessDay(ctx, day)
	if err != nil {
		t.Fatalf("second ProcessDay: %v", err)
	}
	if res2.Status != "skipped" {
		t.Fatalf("second status = %q, want skipped", res2.Status)
	}
	if res2.KillmailCount != 5 {
		t.Fatalf("second killmail count = %d, want cached 5", res2.KillmailCount)
	}
	if after := f.requestCount(); after != before {
		t.Fatalf("second ProcessDay made %d additional HTTP requests", after-before)
	}
}

func TestZkillArchiveRunAndFastPathSkip(t *testing.T) {
	ctx := context.Background()
	day := "20260301"
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	f := newZkillArchiveTestFixture(t, now, map[string]int{day: 6}, map[string][]byte{day: zkillArchiveTestArchive(day)})
	rep := &zkillArchiveTestReporter{}

	if err := f.imp.Run(ctx, rep); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if f.totalsReqs.Load() != 1 {
		t.Fatalf("totals requests = %d, want 1", f.totalsReqs.Load())
	}
	if f.rawReqs.Load() != 1 {
		t.Fatalf("raw requests = %d, want 1", f.rawReqs.Load())
	}
	if rep.itemCount() != 5 {
		t.Fatalf("reporter items = %d, want 5", rep.itemCount())
	}
	var startVal, lastVal, marker string
	if err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveKVStart).Scan(&startVal); err != nil {
		t.Fatalf("start kv: %v", err)
	}
	if startVal != day {
		t.Fatalf("start kv = %q, want %q", startVal, day)
	}
	if err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveKVLastDay).Scan(&lastVal); err != nil {
		t.Fatalf("last kv: %v", err)
	}
	if lastVal != day {
		t.Fatalf("last kv = %q, want %q", lastVal, day)
	}
	if err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveDayKey(day)).Scan(&marker); err != nil {
		t.Fatalf("day marker: %v", err)
	}
	var res ArchiveDayResult
	if err := json.Unmarshal([]byte(marker), &res); err != nil || res.Status != "completed" {
		t.Fatalf("marker = %q err=%v", marker, err)
	}

	before := f.requestCount()
	if err := f.imp.Run(ctx, rep); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if after := f.requestCount(); after != before {
		t.Fatalf("second Run made %d additional HTTP requests, want fast-path 0", after-before)
	}
	last, pending, err := f.imp.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if last != day || len(pending) != 0 {
		t.Fatalf("Status = last %q pending %v, want %q empty", last, pending, day)
	}
}

func TestZkillArchiveRunRecentMissingTotalsLeavesPending(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	day := "20260301"
	f := newZkillArchiveTestFixture(t, now, map[string]int{"20260228": 10}, map[string][]byte{})
	rep := &zkillArchiveTestReporter{}

	if err := f.imp.Run(ctx, rep); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if f.totalsReqs.Load() != 1 {
		t.Fatalf("totals requests = %d, want 1", f.totalsReqs.Load())
	}
	if f.indexReqs.Load() != 0 || f.rawReqs.Load() != 0 {
		t.Fatalf("index/raw requests = %d/%d, want 0/0", f.indexReqs.Load(), f.rawReqs.Load())
	}
	if rep.errorCount() != 0 {
		t.Fatalf("reporter errors = %d, want 0 for recent missing day", rep.errorCount())
	}
	var marker string
	err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveDayKey(day)).Scan(&marker)
	if err == nil && strings.TrimSpace(marker) != "" {
		t.Fatalf("day marker unexpectedly set: %q", marker)
	}
	last, pending, err := f.imp.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if last != "" {
		t.Fatalf("last completed day = %q, want empty", last)
	}
	if len(pending) != 1 || pending[0] != day {
		t.Fatalf("pending = %v, want [%s]", pending, day)
	}
}

func TestZkillArchiveRunZeroTotalMarksEmptyWithoutRawFetch(t *testing.T) {
	ctx := context.Background()
	day := "20260301"
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	f := newZkillArchiveTestFixture(t, now, map[string]int{day: 0}, map[string][]byte{})
	rep := &zkillArchiveTestReporter{}

	if err := f.imp.Run(ctx, rep); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if f.totalsReqs.Load() != 1 || f.rawReqs.Load() != 0 || f.indexReqs.Load() != 0 {
		t.Fatalf("requests totals/raw/index = %d/%d/%d, want 1/0/0", f.totalsReqs.Load(), f.rawReqs.Load(), f.indexReqs.Load())
	}
	var marker string
	if err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveDayKey(day)).Scan(&marker); err != nil {
		t.Fatalf("day marker: %v", err)
	}
	var res ArchiveDayResult
	if err := json.Unmarshal([]byte(marker), &res); err != nil {
		t.Fatalf("decode marker: %v", err)
	}
	if res.Status != "empty" || res.KillmailCount != 0 {
		t.Fatalf("marker = %+v, want status empty with 0 killmails", res)
	}
	last, pending, err := f.imp.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if last != "" || len(pending) != 0 {
		t.Fatalf("Status = last %q pending %v, want empty/empty", last, pending)
	}

	before := f.requestCount()
	if err := f.imp.Run(ctx, rep); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if after := f.requestCount(); after != before {
		t.Fatalf("second Run made %d additional HTTP requests", after-before)
	}
}

func TestZkillArchiveMissingRawReturns404WithoutRetry(t *testing.T) {
	ctx := context.Background()
	day := "20260301"
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	f := newZkillArchiveTestFixture(t, now, map[string]int{day: 6}, map[string][]byte{})

	_, err := f.imp.ProcessDay(ctx, day)
	if err == nil {
		t.Fatal("ProcessDay succeeded, want 404 error")
	}
	if !strings.Contains(err.Error(), "archive not available (404)") {
		t.Fatalf("error = %v, want archive not available (404)", err)
	}
	if got := f.rawReqs.Load(); got != 1 {
		t.Fatalf("raw requests = %d, want 1 (no retry on 404)", got)
	}
	var marker string
	qerr := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveDayKey(day)).Scan(&marker)
	if qerr == nil && strings.TrimSpace(marker) != "" {
		t.Fatalf("day marker unexpectedly set after failure: %q", marker)
	}
	var errMeta string
	if err := f.db.DB.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, zkillArchiveErrorKey(day)).Scan(&errMeta); err != nil {
		t.Fatalf("error metadata: %v", err)
	}
	if !strings.Contains(errMeta, "404") {
		t.Fatalf("error metadata = %q, want 404 info", errMeta)
	}
}

func TestZkillArchiveInvalidDayAndStartDay(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	f := newZkillArchiveTestFixture(t, now, map[string]int{}, map[string][]byte{})

	if _, err := f.imp.ProcessDay(ctx, "2026-03-01"); err == nil {
		t.Fatal("ProcessDay accepted invalid day format")
	}
	f.imp.Opt.StartDay = "not-a-day"
	if err := f.imp.Run(ctx, &zkillArchiveTestReporter{}); err == nil {
		t.Fatal("Run accepted invalid StartDay")
	}
	if f.requestCount() != 0 {
		t.Fatalf("invalid input made %d HTTP requests, want 0", f.requestCount())
	}
}
