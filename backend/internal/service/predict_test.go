package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func predictDay(offset int) string {
	return time.Now().UTC().AddDate(0, 0, -offset).Format("2006-01-02")
}

func newPredictTestDB(t *testing.T) (*Database, context.Context, *Analysis) {
	t.Helper()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "predict.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	group := 1857
	if err := db.UpsertMarketGroups(ctx, []MarketGroup{{MarketGroupID: group, Name: "Minerals", HasTypes: true}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &group}}); err != nil {
		t.Fatal(err)
	}
	return db, ctx, NewAnalysis(db)
}

func TestHoltForecast(t *testing.T) {
	db, ctx, analysis := newPredictTestDB(t)
	const days = 40
	rows := make([]HistoryRow, 0, days)
	for i := 0; i < days; i++ {
		avg := 10 + 0.02*float64(i)
		rows = append(rows, HistoryRow{
			Day: predictDay(days - 1 - i), Average: avg, Highest: avg, Lowest: avg, Volume: 100,
		})
	}
	if err := db.ReplaceHistory(ctx, ReferenceRegion, 34, rows); err != nil {
		t.Fatal(err)
	}
	day := predictDay(0)
	if err := db.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{{
		TypeID: 34, SellMin: f(11), SellP5: f(10), BuyMax: f(8), BuyP5: f(9), SellVolume: 100, BuyVolume: 100,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, ReferenceRegion, day, 1, 1); err != nil {
		t.Fatal(err)
	}

	p, err := analysis.PredictPrice(ctx, 34, ReferenceRegion)
	if err != nil {
		t.Fatal(err)
	}
	if p.HistoryDays != days {
		t.Errorf("history days = %d, want %d", p.HistoryDays, days)
	}
	if p.PredictedAvg <= 10 {
		t.Errorf("predicted avg = %v, want > 10", p.PredictedAvg)
	}
	if p.PredictedSellP5 <= 0 || p.PredictedBuyMax <= 0 || p.PredictedSellP5 > p.PredictedAvg || p.PredictedBuyMax > p.PredictedSellP5 {
		t.Errorf("invalid prediction bands: %+v", p)
	}
	if p.Low80 > p.High80 || p.Low95 > p.Low80 || p.High95 < p.High80 {
		t.Errorf("invalid intervals: %+v", p)
	}
	if p.Confidence <= 0 || p.Confidence > 100 {
		t.Errorf("confidence = %v, want (0,100]", p.Confidence)
	}
	if math.Abs(p.CurrentSellP5-10) > 1e-9 {
		t.Errorf("current sell p5 = %v, want 10", p.CurrentSellP5)
	}
	if p.VsCurrentPct <= 0 {
		t.Errorf("vs current = %v, want > 0", p.VsCurrentPct)
	}
	if p.Method != "damped-holt" {
		t.Errorf("method = %q", p.Method)
	}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal prediction: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal prediction: %v", err)
	}
	if raw["predicted_avg"] == nil {
		t.Fatal("predicted_avg missing from JSON")
	}
}

func TestDampedHoltTrendUsesFullWindowSpan(t *testing.T) {
	const (
		n     = 20
		slope = 0.01
	)
	y := make([]float64, n)
	for i := range y {
		y[i] = 10 + slope*float64(i)
	}
	_, trend, _, constant := dampedHoltForecast(y)
	if !constant {
		t.Fatal("expected exponential-smoothing path for 20 points")
	}
	if math.Abs(trend-slope) > 1e-6 {
		t.Fatalf("trend = %v, want %v (not divided by 7)", trend, slope)
	}
}

func TestPredictInsufficientHistory(t *testing.T) {
	db, ctx, analysis := newPredictTestDB(t)
	rows := make([]HistoryRow, 0, 5)
	for i := 0; i < 5; i++ {
		rows = append(rows, HistoryRow{Day: predictDay(4 - i), Average: 10, Highest: 10, Lowest: 10, Volume: 10})
	}
	if err := db.ReplaceHistory(ctx, ReferenceRegion, 34, rows); err != nil {
		t.Fatal(err)
	}
	_, err := analysis.PredictPrice(ctx, 34, ReferenceRegion)
	if !errors.Is(err, ErrInsufficientHistory) {
		t.Fatalf("err = %v, want ErrInsufficientHistory", err)
	}
}

func TestPredictionList(t *testing.T) {
	db, ctx, analysis := newPredictTestDB(t)
	group := 1857
	names := map[int]string{34: "Tritanium", 35: "Pyerite", 36: "Merctopium"}
	for id, name := range names {
		if err := db.UpsertTypeNames(ctx, []Type{{TypeID: id, Name: name, MarketGroupID: &group}}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	preds := []PricePrediction{
		{TypeID: 34, RegionID: ReferenceRegion, Method: "damped-holt", PredictedAvg: 10, Confidence: 80, HistoryDays: 40, AsOf: now, ComputedAt: now},
		{TypeID: 35, RegionID: ReferenceRegion, Method: "damped-holt", PredictedAvg: 11, Confidence: 90, HistoryDays: 40, AsOf: now, ComputedAt: now},
		{TypeID: 36, RegionID: ReferenceRegion, Method: "damped-holt", PredictedAvg: 12, Confidence: 70, HistoryDays: 40, AsOf: now, ComputedAt: now},
	}
	for _, p := range preds {
		p.Low80 = p.PredictedAvg - 1
		p.High80 = p.PredictedAvg + 1
		p.Low95 = p.PredictedAvg - 2
		p.High95 = p.PredictedAvg + 2
		p.PredictedSellP5 = p.PredictedAvg
		p.PredictedBuyMax = p.PredictedAvg
		p.PredictedVolume = 100
		if err := db.RecordPrediction(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	list, err := analysis.PredictTop(ctx, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if list == nil {
		t.Fatal("prediction list is nil")
	}
	if len(list) != 3 {
		t.Fatalf("prediction count = %d, want 3", len(list))
	}
	if list[0].Confidence < list[1].Confidence || list[1].Confidence < list[2].Confidence {
		t.Errorf("predictions not sorted by confidence: %v %v %v", list[0].Confidence, list[1].Confidence, list[2].Confidence)
	}
	if list[0].Confidence != 90 || list[0].TypeName != "Pyerite" {
		t.Errorf("top prediction = %+v", list[0])
	}
	if n, err := db.PredictionCount(ctx, ReferenceRegion); err != nil || n != 3 {
		t.Errorf("prediction count = %d, %v; want 3", n, err)
	}
	filtered, err := analysis.PredictTop(ctx, ReferenceRegion, 85, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].Confidence != 90 {
		t.Errorf("filtered predictions = %+v", filtered)
	}
}
