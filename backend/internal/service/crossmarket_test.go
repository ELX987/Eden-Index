package service_test

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"eden-index/internal/ingestion"
	"eden-index/internal/service"
)

func ptr(v float64) *float64 { return &v }

func TestCrossMarketGapLiveAndPersist(t *testing.T) {
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "crossmarket.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, r := range []service.Region{
		{RegionID: service.ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"},
		{RegionID: 10000070, Name: "Pochven", SpaceClass: "Pochven"},
	} {
		if err := db.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.UpsertTypeNames(ctx, []service.Type{{TypeID: 34, Name: "Tritanium"}}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, service.ReferenceRegion, day, []service.Snapshot{{
		TypeID: 34, SellMin: ptr(8.5), SellP5: ptr(9.0), SellVolume: 50000, BuyVolume: 5000,
		SellOrders: 40, BuyOrders: 10,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceSnapshot(ctx, 10000070, day, []service.Snapshot{{
		TypeID: 34, SellMin: ptr(9.0), SellP5: ptr(9.6), SellVolume: 30000, BuyVolume: 3000,
		SellOrders: 20, BuyOrders: 5,
	}}); err != nil {
		t.Fatal(err)
	}
	for _, regionID := range []int{service.ReferenceRegion, 10000070} {
		if err := db.SetRegionSnapshotMeta(ctx, regionID, day, 1, 1); err != nil {
			t.Fatal(err)
		}
	}

	an := service.NewAnalysis(db)
	g, err := an.CrossMarketGap(ctx, 34, 10000070, service.ReferenceRegion)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(g.GapPct-(9.6/9.0*100-100)) > 0.01 {
		t.Fatalf("gap_pct = %v, want ~6.67", g.GapPct)
	}
	if g.ProfitUnit <= 0 {
		t.Fatalf("profit_unit = %v, want > 0", g.ProfitUnit)
	}
	if g.Confidence <= 0 || g.Confidence > 100 {
		t.Fatalf("confidence = %v, want in (0,100]", g.Confidence)
	}
	if err := db.RecordCrossMarketGap(ctx, *g); err != nil {
		t.Fatal(err)
	}

	got, err := an.TopCrossMarketGaps(ctx, 10000070, service.ReferenceRegion, 1, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || math.Abs(got[0].GapPct-g.GapPct) > 1e-9 {
		t.Fatalf("top gaps = %+v, want one row for %v", got, g.GapPct)
	}
	if n, err := db.CrossMarketGapCount(ctx, 10000070, service.ReferenceRegion); err != nil || n != 1 {
		t.Fatalf("count = %d, err = %v", n, err)
	}
	if _, err := an.CrossMarketGap(ctx, 34, 10000070, 60003760); !errors.Is(err, service.ErrGapUnavailable) {
		t.Fatalf("missing hub error = %v, want ErrGapUnavailable", err)
	}
}

func TestCrossMarketJob(t *testing.T) {
	ctx := context.Background()
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "crossmarket.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, r := range []service.Region{
		{RegionID: service.ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"},
		{RegionID: 10000043, Name: "Domain", SpaceClass: "Empire"},
	} {
		if err := db.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.UpsertTypeNames(ctx, []service.Type{{TypeID: 34, Name: "Tritanium"}}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, service.ReferenceRegion, day, []service.Snapshot{{
		TypeID: 34, SellP5: ptr(9.0), SellVolume: 50000, SellOrders: 40,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceSnapshot(ctx, 10000043, day, []service.Snapshot{{
		TypeID: 34, SellP5: ptr(9.6), SellVolume: 30000, SellOrders: 20,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceSnapshot(ctx, service.ReferenceHub, day, []service.Snapshot{{
		TypeID: 34, SellP5: ptr(8.5), SellVolume: 10000, SellOrders: 100,
	}}); err != nil {
		t.Fatal(err)
	}
	for _, regionID := range []int{service.ReferenceRegion, 10000043} {
		if err := db.SetRegionSnapshotMeta(ctx, regionID, day, 1, 1); err != nil {
			t.Fatal(err)
		}
	}

	esi := ingestion.NewESIClient("http://127.0.0.1:1", "test", 100, 2)
	ing := ingestion.NewIngestor(esi, db)
	w := ingestion.NewWorker(ing, db, ingestion.Options{})
	rep := &crossMarketReporter{}
	if err := w.RunCrossMarketJob(ctx, rep); err != nil {
		t.Fatal(err)
	}
	gaps, err := db.CrossMarketGapList(ctx, 10000043, service.ReferenceHub, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(gaps) == 0 {
		t.Fatal("job stored no gaps")
	}
}

type crossMarketReporter struct{}

func (crossMarketReporter) Progress(string) {}

func (crossMarketReporter) Error(string, error) {}

func (crossMarketReporter) AddItems(int) {}
