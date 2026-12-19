package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneRollsUpBeforeDeletingAndBackfillRestoresMissingMonths(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "rollup-prune.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	ptr := func(v float64) *float64 { return &v }

	now := time.Now().UTC()
	curStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	prunedStart := curStart.AddDate(0, -2, 0)
	prunedMonth := MonthOf(prunedStart)
	for i := 2; i <= 3; i++ {
		day := prunedStart.AddDate(0, 0, i).Format("2006-01-02")
		if err := db.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{{TypeID: 34, SellP5: ptr(100), SellMin: ptr(99)}}); err != nil {
			t.Fatal(err)
		}
	}
	missing, err := db.MissingRollupMonths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(missing, prunedMonth) {
		t.Fatalf("expected missing rollup for %s, got %v", prunedMonth, missing)
	}

	// Simulate a missed rollup followed by pruning: the rollup must be created
	// from daily data before those days are deleted.
	deleted, err := db.PruneSnapshots(ctx, 30)
	if err != nil || deleted < 2 {
		t.Fatalf("prune: deleted=%d err=%v", deleted, err)
	}
	rolled, err := db.SnapshotMonthly(ctx, nil, []int{ReferenceRegion}, []string{prunedMonth})
	if err != nil {
		t.Fatal(err)
	}
	if len(rolled) != 1 || rolled[0].Days != 2 || rolled[0].SellP5 == nil || *rolled[0].SellP5 != 100 {
		t.Fatalf("pruned month rollup = %+v, want 2 days @100", rolled)
	}

	// A month that somehow lost its rollup (or was never rolled up) is
	// restored by the reconciliation/backfill pass while daily data remains.
	olderStart := curStart.AddDate(0, -5, 0)
	olderMonth := MonthOf(olderStart)
	for i := 2; i <= 3; i++ {
		day := olderStart.AddDate(0, 0, i).Format("2006-01-02")
		if err := db.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{{TypeID: 34, SellP5: ptr(200), SellMin: ptr(199)}}); err != nil {
			t.Fatal(err)
		}
	}
	missing, err = db.MissingRollupMonths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(missing, olderMonth) {
		t.Fatalf("expected missing rollup for %s, got %v", olderMonth, missing)
	}
	n, err := db.BackfillRollups(ctx)
	if err != nil || n < 1 {
		t.Fatalf("backfill: rows=%d err=%v", n, err)
	}
	restored, err := db.SnapshotMonthly(ctx, nil, []int{ReferenceRegion}, []string{olderMonth})
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 1 || restored[0].Days != 2 || restored[0].SellP5 == nil || *restored[0].SellP5 != 200 {
		t.Fatalf("backfilled month rollup = %+v, want 2 days @200", restored)
	}
	missing, err = db.MissingRollupMonths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if containsString(missing, olderMonth) {
		t.Fatalf("month %s still missing after backfill: %v", olderMonth, missing)
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
