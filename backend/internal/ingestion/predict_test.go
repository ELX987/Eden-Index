package ingestion

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"eden-index/internal/service"
)

type predictTestReporter struct {
	progress int
	errors   int
}

func fPtr(v float64) *float64 { return &v }

func (r *predictTestReporter) Progress(string) { r.progress++ }
func (r *predictTestReporter) Error(string, error) {
	r.errors++
}
func (r *predictTestReporter) AddItems(int) {}

func TestPredictJob(t *testing.T) {
	db, err := service.NewDatabase("sqlite", filepath.Join(t.TempDir(), "ingest.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.UpsertRegion(ctx, service.Region{RegionID: 10000002, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	group := 1857
	if err := db.UpsertTypeNames(ctx, []service.Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &group}}); err != nil {
		t.Fatal(err)
	}
	const days = 40
	rows := make([]service.HistoryRow, 0, days)
	for i := 0; i < days; i++ {
		avg := 10 + 0.02*float64(i)
		rows = append(rows, service.HistoryRow{Day: time.Now().UTC().AddDate(0, 0, -days+1+i).Format("2006-01-02"), Average: avg, Highest: avg, Lowest: avg, Volume: 100})
	}
	if err := db.ReplaceHistory(ctx, 10000002, 34, rows); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if err := db.ReplaceSnapshot(ctx, 10000002, day, []service.Snapshot{{TypeID: 34, SellP5: fPtr(10), BuyP5: fPtr(9), SellVolume: 100}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, 10000002, day, 1, 1); err != nil {
		t.Fatal(err)
	}

	w := NewWorker(NewIngestor(nil, db), db, Options{})
	rep := &predictTestReporter{}
	if err := w.runPredictionJob(ctx, rep); err != nil {
		t.Fatal(err)
	}
	n, err := db.PredictionCount(ctx, 10000002)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("predictions stored = %d, want >= 1", n)
	}
	if rep.progress == 0 {
		t.Error("prediction job reported no progress")
	}
	if rep.errors != 0 {
		t.Errorf("prediction job reported %d unexpected errors", rep.errors)
	}
}
