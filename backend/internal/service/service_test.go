package service

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMarkOutliers(t *testing.T) {
	var rows []HistoryRow
	for i := 0; i < 30; i++ {
		rows = append(rows, HistoryRow{Day: time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), Average: 100 + float64(i%3), Volume: 10})
	}
	rows[10].Average = 1    // dumped far below value
	rows[20].Average = 9000 // fat-fingered sale
	MarkOutliers(rows)
	checkOutliers(t, rows, 10, 20)

	// Bimodal thin market: real trades near 100 with heavy volume, frequent
	// tiny-volume prints at 10,300 into a scam order.
	rows = rows[:0]
	for i := 0; i < 30; i++ {
		r := HistoryRow{Day: time.Date(2026, 2, 1+i%28, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), Average: 100, Volume: 50000}
		if i%2 == 1 {
			r.Average, r.Volume = 10300, 500
		}
		rows = append(rows, r)
	}
	MarkOutliers(rows)
	for i, r := range rows {
		if r.Outlier != (i%2 == 1) {
			t.Errorf("bimodal day %d (avg %v): outlier=%v", i, r.Average, r.Outlier)
		}
	}
}

func checkOutliers(t *testing.T, rows []HistoryRow, want ...int) {
	t.Helper()
	isWant := map[int]bool{}
	for _, w := range want {
		isWant[w] = true
	}
	for i, r := range rows {
		if r.Outlier != isWant[i] {
			t.Errorf("day %d (avg %v): outlier=%v want %v", i, r.Average, r.Outlier, isWant[i])
		}
	}
}

func TestRebind(t *testing.T) {
	d := &Database{driver: "postgres"}
	if got := d.rebind("a=? AND b IN (?,?)"); got != "a=$1 AND b IN ($2,$3)" {
		t.Fatal(got)
	}
	d.driver = "sqlite"
	if got := d.rebind("a=?"); got != "a=?" {
		t.Fatal(got)
	}
}

func f(v float64) *float64 { return &v }

func TestStoreAndAnalysisSQLite(t *testing.T) {
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	testStoreAndAnalysis(t, db)
}

// Set EDEN_TEST_PG_DSN to a scratch PostgreSQL database to run the same
// checks against Postgres. Every table in the current schema is dropped before
// and after the test so repeated or parallel runs stay isolated.
func TestStoreAndAnalysisPostgres(t *testing.T) {
	dsn := os.Getenv("EDEN_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("EDEN_TEST_PG_DSN not set")
	}
	resetPostgresTables(t, dsn, true)
	db, err := NewDatabase("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Cleanup(func() { resetPostgresTables(t, dsn, false) })
	testStoreAndAnalysis(t, db)
}

func resetPostgresTables(t *testing.T, dsn string, skipUnavailable bool) {
	t.Helper()
	raw, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := raw.PingContext(ctx); err != nil {
		if skipUnavailable {
			t.Skipf("EDEN_TEST_PG_DSN set but PostgreSQL unavailable: %v", err)
		}
		t.Fatalf("reset postgres: ping: %v", err)
	}
	rows, err := raw.QueryContext(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		t.Fatalf("list postgres tables: %v", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatalf("scan postgres table: %v", err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("list postgres tables: %v", err)
	}
	rows.Close()
	for _, tbl := range tables {
		ident := `"` + strings.ReplaceAll(tbl, `"`, `""`) + `"`
		if _, err := raw.ExecContext(ctx, `DROP TABLE IF EXISTS `+ident+` CASCADE`); err != nil {
			t.Fatalf("drop postgres table %s: %v", tbl, err)
		}
	}
}

func testStoreAndAnalysis(t *testing.T, db *Database) {
	ctx := context.Background()

	for _, r := range []Region{{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}, {RegionID: 10000070, Name: "Pochven", SpaceClass: "Pochven"}} {
		if err := db.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	root, leaf := 1, 2
	if err := db.UpsertMarketGroups(ctx, []MarketGroup{{MarketGroupID: root, Name: "Materials"}, {MarketGroupID: leaf, ParentID: &root, Name: "Minerals", HasTypes: true}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &leaf}, {TypeID: 35, Name: "Pyerite", MarketGroupID: &leaf}}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{{TypeID: 34, SellMin: f(3.9), SellP5: f(4), BuyMax: f(3.8), SellVolume: 1000}, {TypeID: 35, SellP5: f(10), SellMin: f(10), SellVolume: 5}}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceSnapshot(ctx, 10000070, day, []Snapshot{{TypeID: 34, SellMin: f(4.8), SellP5: f(5), BuyMax: f(4.5), BuyP5: f(4.5), SellVolume: 10, BuyVolume: 1000}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{ReferenceRegion, 10000070} {
		if err := db.SetRegionSnapshotMeta(ctx, id, day, 1, 1); err != nil {
			t.Fatal(err)
		}
	}

	// Two months of history in The Forge: 4.0 then 5.0 -> +25% MoM.
	now := time.Now().UTC()
	cur := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	prev := cur.AddDate(0, -1, 0)
	var hist []HistoryRow
	for i := 0; i < 5; i++ {
		hist = append(hist, HistoryRow{Day: prev.AddDate(0, 0, i).Format("2006-01-02"), Average: 4, Highest: 4, Lowest: 4, Volume: 100})
	}
	hist = append(hist, HistoryRow{Day: cur.Format("2006-01-02"), Average: 5, Highest: 5, Lowest: 5, Volume: 100})
	if err := db.ReplaceHistory(ctx, ReferenceRegion, 34, hist); err != nil {
		t.Fatal(err)
	}

	an := NewAnalysis(db)
	cmp, err := an.CompareItem(ctx, 34)
	if err != nil {
		t.Fatal(err)
	}
	var poch *RegionPrice
	for i := range cmp.Regions {
		if cmp.Regions[i].RegionID == 10000070 {
			poch = &cmp.Regions[i]
		}
	}
	if poch == nil || poch.VsRefPct == nil || *poch.VsRefPct < 24.9 || *poch.VsRefPct > 25.1 {
		t.Fatalf("Pochven vs Jita wrong: %+v", poch)
	}

	ov, err := an.GroupOverview(ctx, root, ReferenceRegion, MonthOf(now), 100)
	if err != nil {
		t.Fatal(err)
	}
	if ov.TotalItems != 2 || len(ov.Subgroups) != 1 || ov.Subgroups[0].Types != 2 {
		t.Fatalf("group overview wrong: %+v", ov)
	}
	var trit GroupItem
	for _, it := range ov.Items {
		if it.TypeID == 34 {
			trit = it
		}
	}
	if trit.MoMPct == nil || *trit.MoMPct < 24.9 || *trit.MoMPct > 25.1 {
		t.Fatalf("MoM wrong: %+v", trit)
	}

	arb, err := an.Arbitrage(ctx, ArbitrageParams{From: ReferenceRegion, To: 10000070, Mode: "instant", SalesTaxPct: 0, MinMarginPct: 5, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(arb) != 1 || arb[0].TypeID != 34 || arb[0].ProfitUnit < 0.49 || arb[0].ProfitUnit > 0.51 {
		t.Fatalf("arbitrage wrong: %+v", arb)
	}

	idx, err := an.EdenIndex(ctx, []int{34, 35}, 3)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range idx.Regions {
		if r.RegionID == 10000070 {
			found = true
			if r.Current == nil || *r.Current < 124.9 || *r.Current > 125.1 {
				t.Fatalf("index wrong: %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("Pochven missing from index")
	}

	hits, err := db.SearchTypes(ctx, "trit", 5)
	if err != nil || len(hits) != 1 || hits[0].TypeID != 34 {
		t.Fatalf("search: %v %+v", err, hits)
	}

	// Job bookkeeping and the remaining read paths.
	runID, err := db.StartRun(ctx, "snapshots")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddError(ctx, runID, "snapshots", "ctx", "boom"); err != nil {
		t.Fatal(err)
	}
	if err := db.FinishRun(ctx, runID, "partial", 3, 1, "done"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.LastRuns(ctx); err != nil || ok["snapshots"].ID != runID {
		t.Fatalf("last runs: %v %+v", err, ok)
	}
	if err := db.TrackType(ctx, 34, "user"); err != nil {
		t.Fatal(err)
	}
	if tr, err := db.TrackedTypes(ctx); err != nil || len(tr) != 1 || tr[0].Regions != 1 {
		t.Fatalf("tracked: %v %+v", err, tr)
	}
	if mv, err := an.Movers(ctx, ReferenceRegion, MonthOf(now), 5); err != nil || mv == nil {
		t.Fatalf("movers: %v", err)
	}
	if hm, err := an.Heatmap(ctx, root, []int{10000070}, 10); err != nil || len(hm.Cells) != 2 {
		t.Fatalf("heatmap: %v %+v", err, hm)
	}
	if _, err := db.Counts(ctx); err != nil {
		t.Fatal(err)
	}
	// Hub station books live alongside regions but must not leak into region queries.
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{{TypeID: 34, SellMin: f(3.95), SellP5: f(3.96), BuyMax: f(3.9), SellVolume: 500}}); err != nil {
		t.Fatal(err)
	}
	if hub, err := db.CurrentSnapshotsForTypes(ctx, []int{34}, []int{ReferenceHub}); err != nil || len(hub) != 1 || *hub[0].SellP5 != 3.96 {
		t.Fatalf("hub snapshot: %v %+v", err, hub)
	}
	if reg, err := db.CurrentSnapshotsForType(ctx, 34); err != nil || len(reg) != 2 {
		t.Fatalf("region snapshots should exclude hubs: %v %d", err, len(reg))
	}
	if cmp, err := an.CompareItem(ctx, 34); err != nil || len(cmp.Hubs) != len(Hubs) || cmp.Hubs[0].Snapshot == nil {
		t.Fatalf("compare hubs: %v %+v", err, cmp)
	}

	if err := db.SetKV(ctx, "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetKV(ctx, "k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, _ := db.GetKV(ctx, "k"); v != "v2" {
		t.Fatalf("kv = %q", v)
	}
}

func TestVolatilityAndTrend(t *testing.T) {
	flat := make([]float64, 20)
	for i := range flat {
		flat[i] = 100
	}
	if v := Volatility(flat); v == nil || *v != 0 {
		t.Fatalf("flat volatility = %v", v)
	}
	if Volatility(flat[:5]) != nil {
		t.Fatal("too few points should be nil")
	}
	rising := make([]float64, 20)
	for i := range rising {
		rising[i] = 100 + float64(i)
	}
	if tr := Trend(rising); tr == nil || *tr <= 0 {
		t.Fatalf("rising trend = %v", tr)
	}
}

func TestAlerts(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1
	_ = db.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &g}})
	day := time.Now().UTC().Format("2006-01-02")
	_ = db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{{TypeID: 34, SellP5: f(4), SellMin: f(3.9), BuyMax: f(3.8)}})
	below, _ := db.CreateAlert(ctx, Alert{TypeID: 34, LocationID: ReferenceHub, Metric: "sell_p5", Op: "below", Threshold: 5})
	_, _ = db.CreateAlert(ctx, Alert{TypeID: 34, LocationID: ReferenceHub, Metric: "buy_max", Op: "above", Threshold: 10})
	fired, err := db.EvaluateAlerts(ctx)
	if err != nil || len(fired) != 1 || fired[0].ID != below || fired[0].TypeName != "Tritanium" {
		t.Fatalf("first evaluation: %v %+v", err, fired)
	}
	// Still true: must not fire again.
	if fired, _ := db.EvaluateAlerts(ctx); len(fired) != 0 {
		t.Fatalf("re-fired: %+v", fired)
	}
	// Price rises above threshold, then drops again: fires a second time.
	_ = db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{{TypeID: 34, SellP5: f(6)}})
	if fired, _ := db.EvaluateAlerts(ctx); len(fired) != 0 {
		t.Fatalf("should reset: %+v", fired)
	}
	_ = db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{{TypeID: 34, SellP5: f(4.5)}})
	if fired, _ := db.EvaluateAlerts(ctx); len(fired) != 1 {
		t.Fatalf("should fire again: %+v", fired)
	}
	list, _ := db.ListAlerts(ctx)
	if len(list) != 2 || list[1].LastValue == nil || *list[1].LastValue != 4.5 {
		t.Fatalf("list: %+v", list)
	}
}

func TestSnapshotRollupFallback(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "rollup.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"})
	g := 7
	_ = db.UpsertMarketGroups(ctx, []MarketGroup{{MarketGroupID: g, Name: "Things", HasTypes: true}})
	_ = db.UpsertTypeNames(ctx, []Type{{TypeID: 99, Name: "Widget", MarketGroupID: &g}})

	now := time.Now().UTC()
	cur := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	prev := cur.AddDate(0, -1, 0)
	var lastDay string
	for i := 0; i < 4; i++ {
		_ = db.ReplaceSnapshot(ctx, ReferenceRegion, prev.AddDate(0, 0, i).Format("2006-01-02"), []Snapshot{{TypeID: 99, SellP5: f(100), SellMin: f(100)}})
		lastDay = cur.AddDate(0, 0, i).Format("2006-01-02")
		_ = db.ReplaceSnapshot(ctx, ReferenceRegion, lastDay, []Snapshot{{TypeID: 99, SellP5: f(110), SellMin: f(110)}})
	}
	_ = db.SetRegionSnapshotMeta(ctx, ReferenceRegion, lastDay, 1, 1)
	n, err := db.RollupSnapshots(ctx, []string{MonthOf(cur), MonthOf(prev)})
	if err != nil || n != 2 {
		t.Fatalf("rollup: %v rows=%d", err, n)
	}
	// Re-running is idempotent.
	if n, err := db.RollupSnapshots(ctx, []string{MonthOf(cur), MonthOf(prev)}); err != nil || n != 2 {
		t.Fatalf("rollup rerun: %v rows=%d", err, n)
	}
	ov, err := NewAnalysis(db).GroupOverview(ctx, g, ReferenceRegion, MonthOf(cur), 10)
	if err != nil || len(ov.Items) != 1 {
		t.Fatalf("overview: %v %+v", err, ov)
	}
	it := ov.Items[0]
	if it.MoMSource != "orders" || it.MoMPct == nil || *it.MoMPct < 9.99 || *it.MoMPct > 10.01 {
		t.Fatalf("fallback MoM wrong: %+v", it)
	}

	tr, err := NewAnalysis(db).GroupTrend(ctx, g, ReferenceRegion, 3)
	if err != nil || len(tr.Points) != 3 {
		t.Fatalf("trend: %v %+v", err, tr)
	}
	last := tr.Points[2]
	if last.RegionLevel == nil || *last.RegionLevel < 109.99 || *last.RegionLevel > 110.01 {
		t.Fatalf("trend level wrong: %+v", last)
	}
}
