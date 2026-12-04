package service

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestComparePlexUsesGlobalMarket(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "plex-compare.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRegion(ctx, Region{RegionID: PlexRegion, Name: "Global PLEX Market", SpaceClass: "Global"}); err != nil {
		t.Fatal(err)
	}
	g := 1923
	if err := db.UpsertTypeNames(ctx, []Type{{TypeID: PlexTypeID, Name: "PLEX", MarketGroupID: &g}}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	p := func(v float64) *float64 { return &v }
	if err := db.ReplaceSnapshot(ctx, PlexRegion, day, []Snapshot{{TypeID: PlexTypeID, SellP5: p(5e6), BuyMax: p(4.9e6), SellVolume: 1000, BuyVolume: 1000}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, PlexRegion, day, 1000, 1); err != nil {
		t.Fatal(err)
	}
	cmp, err := NewAnalysis(db).CompareItem(ctx, PlexTypeID)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.ReferenceRegion != PlexRegion {
		t.Fatalf("reference region = %d, want %d", cmp.ReferenceRegion, PlexRegion)
	}
	var found *RegionPrice
	for i := range cmp.Regions {
		if cmp.Regions[i].RegionID == PlexRegion {
			found = &cmp.Regions[i]
		}
	}
	if found == nil || found.Snapshot == nil || found.Snapshot.SellP5 == nil || *found.Snapshot.SellP5 != 5e6 {
		t.Fatalf("global PLEX row missing: %+v", cmp.Regions)
	}
}

func TestAppraisePlexFallsBackToGlobal(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "plex-appraise.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertRegion(ctx, Region{RegionID: PlexRegion, Name: "Global PLEX Market", SpaceClass: "Global"}); err != nil {
		t.Fatal(err)
	}
	g := 1923
	if err := db.UpsertTypeNames(ctx, []Type{{TypeID: PlexTypeID, Name: "PLEX", MarketGroupID: &g}}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	p := func(v float64) *float64 { return &v }
	if err := db.ReplaceSnapshot(ctx, PlexRegion, day, []Snapshot{{TypeID: PlexTypeID, SellP5: p(5e6), BuyMax: p(4.9e6)}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, PlexRegion, day, 1, 1); err != nil {
		t.Fatal(err)
	}
	res, err := NewAnalysis(db).Appraise(ctx, "PLEX 10", ReferenceHub)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].SellP5 == nil || *res.Items[0].SellP5 != 5e6 {
		t.Fatalf("PLEX appraisal item: %+v", res.Items)
	}
	if math.Abs(res.Totals.Sell-50e6) > 1e-6 {
		t.Fatalf("PLEX appraisal total = %v", res.Totals.Sell)
	}
}

func TestRegionTradePlexSplit(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "plex-trade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRegion(ctx, Region{RegionID: PlexRegion, Name: "Global PLEX Market", SpaceClass: "Global"}); err != nil {
		t.Fatal(err)
	}
	g := 1923
	_ = db.UpsertTypeNames(ctx, []Type{
		{TypeID: 34, Name: "Tritanium", MarketGroupID: &g},
		{TypeID: PlexTypeID, Name: "PLEX", MarketGroupID: &g},
	})
	day := time.Now().UTC().Format("2006-01-02")
	_ = db.ReplaceHistory(ctx, ReferenceRegion, 34, []HistoryRow{{Day: day, Average: 4, Volume: 1000}})
	_ = db.ReplaceHistory(ctx, PlexRegion, PlexTypeID, []HistoryRow{{Day: day, Average: 5e6, Volume: 100}})
	totals, err := db.RegionTradeTotals(ctx, day, day)
	if err != nil {
		t.Fatal(err)
	}
	var total RegionTrade
	for _, rt := range totals {
		total.ISK += rt.ISK
		total.PlexISK += rt.PlexISK
		total.NonPlexISK += rt.NonPlexISK
	}
	if math.Abs(total.ISK-500004000) > 1e-6 || math.Abs(total.PlexISK-500000000) > 1e-6 || math.Abs(total.NonPlexISK-4000) > 1e-6 {
		t.Fatalf("trade split: %+v", total)
	}
}
