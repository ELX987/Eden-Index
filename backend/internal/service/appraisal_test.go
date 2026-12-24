package service

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf8"
)

func TestParseAppraisal(t *testing.T) {
	text := "Tritanium\t1,000\tMineral\t\t\t10 m3\n" + // inventory window
		"Pyerite\t2.500\n" +
		"tritanium x500\n" + // merged with the first line, case-insensitively
		"3x Mexallon\n" +
		"Isogen 1 000\n" +
		"[Rifter, My fit]\n" +
		"[Empty High slot]\n" +
		"200mm AutoCannon II, EMP S\n" +
		"125mm Gatling AutoCannon II\n" + // leading digits are part of the name
		"Damage Control II*\n" + // offline module marker
		"\n   \n"
	got := ParseAppraisal(text)
	want := []AppraisalLine{
		{Name: "Tritanium", Qty: 1500},
		{Name: "Pyerite", Qty: 2500},
		{Name: "Mexallon", Qty: 3, Raw: "3x Mexallon"},
		{Name: "Isogen", Qty: 1000, Raw: "Isogen 1 000"},
		{Name: "Rifter", Qty: 1},
		{Name: "200mm AutoCannon II, EMP S", Qty: 1},
		{Name: "125mm Gatling AutoCannon II", Qty: 1},
		{Name: "Damage Control II", Qty: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d lines: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func TestParseQty(t *testing.T) {
	for in, want := range map[string]int64{"1,000": 1000, "1.000": 1000, "1 000": 1000, "12'345": 12345, "7": 7} {
		if n, ok := parseQty(in); !ok || n != want {
			t.Errorf("parseQty(%q) = %d,%v", in, n, ok)
		}
	}
	for _, in := range []string{"", "abc", "0", "1e5"} {
		if _, ok := parseQty(in); ok {
			t.Errorf("parseQty(%q) should fail", in)
		}
	}
}

func TestAppraise(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	v := 0.01
	_ = db.UpsertTypeNames(ctx, []Type{
		{TypeID: 34, Name: "Tritanium", MarketGroupID: &g},
		{TypeID: 35, Name: "Pyerite", MarketGroupID: &g},
		{TypeID: 2205, Name: "200mm AutoCannon II", MarketGroupID: &g},
		{TypeID: 12608, Name: "EMP S", MarketGroupID: &g},
	})
	_, _ = db.DB.Exec(`UPDATE types SET packaged_volume=? WHERE type_id=34`, v)
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 34, SellP5: p(4), SellMin: p(3.9), BuyMax: p(3.5), SellVolume: 1e6, BuyVolume: 1e6},
		{TypeID: 2205, SellP5: p(1e6), BuyMax: p(9e5), SellVolume: 10, BuyVolume: 10},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceSnapshot(ctx, 60008494, day, []Snapshot{
		{TypeID: 34, SellP5: p(4.5), BuyMax: p(3.8), SellVolume: 1e6, BuyVolume: 1e6},
	}); err != nil {
		t.Fatal(err)
	}

	a := NewAnalysis(db)
	res, err := a.Appraise(ctx, "Tritanium 1000\n200mm AutoCannon II, EMP S\nPyerite\t5\nNot An Item\n", ReferenceHub)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Unknown) != 1 || res.Unknown[0] != "Not An Item" {
		t.Errorf("unknown: %v", res.Unknown)
	}
	if len(res.Items) != 4 {
		t.Fatalf("items: %+v", res.Items)
	}
	// Sorted by value: the autocannon first.
	if res.Items[0].TypeID != 2205 {
		t.Errorf("first item %d", res.Items[0].TypeID)
	}
	if want := 1e6 + 4*1000.0; res.Totals.Sell != want {
		t.Errorf("sell total %v want %v", res.Totals.Sell, want)
	}
	if res.Totals.Missing != 2 { // Pyerite and EMP S have no orders
		t.Errorf("missing %d", res.Totals.Missing)
	}
	if res.VolumeM3 != 10 {
		t.Errorf("volume %v", res.VolumeM3)
	}
	for _, it := range res.Items {
		if it.TypeID == 34 && it.BestBuyHub != 60008494 {
			t.Errorf("best buy hub for Tritanium: %d", it.BestBuyHub)
		}
	}
	if len(res.Hubs) != len(Hubs) {
		t.Errorf("hub totals: %d", len(res.Hubs))
	}
}

func TestAppraiseWithOptionsPercentAndPrediction(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "opt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	_ = db.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &g}})
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 34, SellP5: p(4), SellMin: p(3.9), BuyMax: p(3.5)},
	}); err != nil {
		t.Fatal(err)
	}
	// A forecast stored for the hub's region, not the station id.
	if err := db.RecordPrediction(ctx, PricePrediction{
		TypeID: 34, RegionID: 10000002, Method: "damped-holt",
		PredictedSellP5: 6, Low80: 5, High80: 7, AsOf: day, ComputedAt: day,
	}); err != nil {
		t.Fatal(err)
	}

	res, err := NewAnalysis(db).AppraiseWithOptions(ctx, "Tritanium 1000", ReferenceHub, AppraisalOptions{PricePercent: 50, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-6 }
	if res.PricePercent != 50 || res.RefineYield != 50 {
		t.Errorf("options: percent %v yield %v", res.PricePercent, res.RefineYield)
	}
	if len(res.Items) != 1 || !near(*res.Items[0].SellP5, 2) || !near(*res.Items[0].BuyMax, 1.75) {
		t.Fatalf("scaled item: %+v", res.Items)
	}
	if !near(res.Totals.Sell, 2000) || !near(res.Totals.Buy, 1750) {
		t.Errorf("scaled totals: sell %v buy %v", res.Totals.Sell, res.Totals.Buy)
	}
	if !near(res.Hubs[0].Sell, 2000) {
		t.Errorf("scaled hub sell %v", res.Hubs[0].Sell)
	}
	it := res.Items[0]
	if it.PredictedSellP5 == nil || !near(*it.PredictedSellP5, 3) {
		t.Fatalf("predicted sell: %+v", it.PredictedSellP5)
	}
	if it.PredictedLow80 == nil || !near(*it.PredictedLow80, 2.5) || it.PredictedHigh80 == nil || !near(*it.PredictedHigh80, 3.5) {
		t.Errorf("predicted interval: %+v %+v", it.PredictedLow80, it.PredictedHigh80)
	}
	if !near(res.Totals.PredictedSell, 3000) || !near(res.Totals.PredictedBuy, 2625) {
		t.Errorf("predicted totals: sell %v buy %v", res.Totals.PredictedSell, res.Totals.PredictedBuy)
	}
	if !near(res.Totals.ForecastGainPct, 50) {
		t.Errorf("forecast gain %v", res.Totals.ForecastGainPct)
	}
}

func TestAppraisalPredictedBuyUsesStoredBuyMax(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "appraisal-pred.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &g}}); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 34, SellP5: p(4), SellMin: p(3.9), BuyMax: p(3.5)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordPrediction(ctx, PricePrediction{
		TypeID: 34, RegionID: ReferenceRegion, Method: "damped-holt",
		PredictedSellP5: 6, PredictedBuyMax: 5, Low80: 5, High80: 7, AsOf: day, ComputedAt: day,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := NewAnalysis(db).AppraiseWithOptions(ctx, "Tritanium 1000", ReferenceHub, AppraisalOptions{PricePercent: 50, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals.PredictedSell, 3000) || !near(res.Totals.PredictedBuy, 2500) {
		t.Fatalf("predicted totals sell=%v buy=%v, want 3000/2500", res.Totals.PredictedSell, res.Totals.PredictedBuy)
	}
}

func TestAppraiseRefiningAndCompression(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "refine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	_ = db.UpsertTypeNames(ctx, []Type{
		{TypeID: 34, Name: "Tritanium", MarketGroupID: &g},
		{TypeID: 1230, Name: "Veldspar", MarketGroupID: &g},
		{TypeID: 62568, Name: "Compressed Veldspar", MarketGroupID: &g},
	})
	_, _ = db.DB.Exec(`UPDATE types SET packaged_volume=? WHERE type_id=?`, 0.01, 62568)
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 1230, SellP5: p(100)},
		{TypeID: 34, SellP5: p(10)},
		{TypeID: 62568, SellP5: p(5)},
	}); err != nil {
		t.Fatal(err)
	}
	a := NewAnalysis(db)

	res, err := a.AppraiseWithOptions(ctx, "Veldspar 1000", ReferenceHub, AppraisalOptions{PricePercent: 100, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refining) != 1 {
		t.Fatalf("refining: %+v", res.Refining)
	}
	line := res.Refining[0]
	if len(line.Outputs) != 1 || line.Outputs[0].Name != "Tritanium" {
		t.Fatalf("outputs: %+v", line.Outputs)
	}
	if math.Abs(line.Outputs[0].Qty-2000) > 1e-6 {
		t.Errorf("refined qty %v", line.Outputs[0].Qty)
	}
	if math.Abs(line.InputValue-100000) > 1e-6 || math.Abs(line.OutputValue-20000) > 1e-6 || math.Abs(line.Profit+80000) > 1e-6 {
		t.Errorf("refining values: %+v", line)
	}

	// Compression is 1:1 by quantity: 100 Compressed Veldspar refines exactly
	// like 100 Veldspar, not 10,000 Veldspar.
	res, err = a.AppraiseWithOptions(ctx, "Compressed Veldspar 100", ReferenceHub, AppraisalOptions{PricePercent: 100, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refining) != 1 || math.Abs(res.Refining[0].Outputs[0].Qty-200) > 1e-6 {
		t.Fatalf("compressed refining: %+v", res.Refining)
	}

	res, err = a.AppraiseWithOptions(ctx, "Tritanium 400", ReferenceHub, AppraisalOptions{PricePercent: 100, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Compression) != 1 {
		t.Fatalf("compression: %+v", res.Compression)
	}
	c := res.Compression[0]
	if c.OreName != "Veldspar" || math.Abs(c.OreUnits-200) > 1e-6 || math.Abs(c.CompressedUnits-200) > 1e-6 {
		t.Errorf("compression source: %+v", c)
	}
	if math.Abs(c.Cost-1000) > 1e-6 {
		t.Errorf("compression cost %v", c.Cost)
	}
	if c.CompressedVolume == nil || math.Abs(*c.CompressedVolume-2) > 1e-6 {
		t.Errorf("compressed volume %+v", c.CompressedVolume)
	}
}

func TestAppraisalHistory(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	_ = db.UpsertTypeNames(ctx, []Type{{TypeID: 34, Name: "Tritanium", MarketGroupID: &g}})
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 34, SellP5: p(4), BuyMax: p(2)},
	}); err != nil {
		t.Fatal(err)
	}
	d1 := now.AddDate(0, 0, -2).Format("2006-01-02")
	d2 := now.AddDate(0, 0, -1).Format("2006-01-02")
	if err := db.ReplaceHistory(ctx, 10000002, 34, []HistoryRow{
		{Day: d1, Average: 2, Volume: 10, OrderCount: 1},
		{Day: d2, Average: 3, Volume: 10, OrderCount: 1},
	}); err != nil {
		t.Fatal(err)
	}

	res, err := NewAnalysis(db).AppraisalHistory(ctx, "Tritanium 1000", ReferenceHub, 90, 50)
	if err != nil {
		t.Fatal(err)
	}
	if res.Days != 90 || res.LocationID != ReferenceHub {
		t.Errorf("history header: %+v", res)
	}
	if len(res.Points) != 2 {
		t.Fatalf("points: %+v", res.Points)
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 1e-6 }
	if res.Points[0].Day != d1 || !near(res.Points[0].Sell, 1000) || !near(res.Points[0].Buy, 500) || res.Points[0].Items != 1 {
		t.Errorf("point 0: %+v", res.Points[0])
	}
	if res.Points[1].Day != d2 || !near(res.Points[1].Sell, 1500) || !near(res.Points[1].Buy, 750) {
		t.Errorf("point 1: %+v", res.Points[1])
	}
}

func TestAppraiseIceRefiningUsesIceBatch(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "ice.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	_ = db.UpsertTypeNames(ctx, []Type{
		{TypeID: 16264, Name: "Blue Ice", MarketGroupID: &g},
		{TypeID: 16265, Name: "Compressed Blue Ice", MarketGroupID: &g},
		{TypeID: 16272, Name: "Heavy Water", MarketGroupID: &g},
		{TypeID: 16273, Name: "Liquid Ozone", MarketGroupID: &g},
		{TypeID: 16275, Name: "Strontium Clathrates", MarketGroupID: &g},
		{TypeID: 17887, Name: "Oxygen Isotopes", MarketGroupID: &g},
	})
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 16264, SellP5: p(1000)},
		{TypeID: 16265, SellP5: p(1000)},
		{TypeID: 16272, SellP5: p(100)},
		{TypeID: 16273, SellP5: p(100)},
		{TypeID: 16275, SellP5: p(100)},
		{TypeID: 17887, SellP5: p(100)},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := NewAnalysis(db).AppraiseWithOptions(ctx, "Blue Ice 100", ReferenceHub, AppraisalOptions{PricePercent: 100, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refining) != 1 {
		t.Fatalf("refining: %+v", res.Refining)
	}
	got := map[string]float64{}
	for _, o := range res.Refining[0].Outputs {
		got[o.Name] = o.Qty
	}
	// One ice batch is 1 unit, so 100 units at 50% yield produce half of the
	// per-unit table (69/35/1/414), not 1/100th of it.
	for name, want := range map[string]float64{
		"Heavy Water": 3450, "Liquid Ozone": 1750, "Strontium Clathrates": 50, "Oxygen Isotopes": 20700,
	} {
		if math.Abs(got[name]-want) > 1e-6 {
			t.Errorf("%s: got %v want %v (all %+v)", name, got[name], want, got)
		}
	}
	res, err = NewAnalysis(db).AppraiseWithOptions(ctx, "Compressed Blue Ice 100", ReferenceHub, AppraisalOptions{PricePercent: 100, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Refining) != 1 {
		t.Fatalf("compressed ice refining: %+v", res.Refining)
	}
	hw := 0.0
	for _, o := range res.Refining[0].Outputs {
		if o.Name == "Heavy Water" {
			hw = o.Qty
		}
	}
	if math.Abs(hw-3450) > 1e-6 {
		t.Fatalf("compressed ice refining: %+v", res.Refining)
	}
}

func TestAppraiseGasCompression(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "gas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := 1857
	_ = db.UpsertTypeNames(ctx, []Type{
		{TypeID: 30370, Name: "Fullerite-C50", MarketGroupID: &g},
		{TypeID: 62399, Name: "Compressed Fullerite-C50", MarketGroupID: &g},
	})
	_, _ = db.DB.Exec(`UPDATE types SET packaged_volume=? WHERE type_id=?`, 0.1, 62399)
	day := time.Now().UTC().Format("2006-01-02")
	p := func(x float64) *float64 { return &x }
	if err := db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{
		{TypeID: 30370, SellP5: p(10)},
		{TypeID: 62399, SellP5: p(5)},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := NewAnalysis(db).AppraiseWithOptions(ctx, "Fullerite-C50 1000", ReferenceHub, AppraisalOptions{PricePercent: 100, RefineYield: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Compression) != 1 {
		t.Fatalf("gas compression: %+v", res.Compression)
	}
	c := res.Compression[0]
	if c.Kind != "gas" || math.Abs(c.CompressedUnits-1000) > 1e-6 || math.Abs(c.Cost-5000) > 1e-6 {
		t.Errorf("gas compression line: %+v", c)
	}
	if c.CompressedVolume == nil || math.Abs(*c.CompressedVolume-100) > 1e-6 {
		t.Errorf("gas compressed volume: %+v", c.CompressedVolume)
	}
}

func TestTruncateUTF8(t *testing.T) {
	s := "Jita – 4·4" // multi-byte runes
	for n := 0; n <= len(s)+1; n++ {
		got := TruncateUTF8(s, n)
		if len(got) > n || !utf8.ValidString(got) {
			t.Fatalf("TruncateUTF8(%q, %d) = %q", s, n, got)
		}
	}
}
