package service

import (
	"context"
	"path/filepath"
	"testing"
)

func TestIndustrySplitStores(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	stores, err := OpenStores("sqlite", StoreDSNs{
		Market:    filepath.Join(dir, "market.db"),
		Contracts: filepath.Join(dir, "contracts.db"),
		Industry:  filepath.Join(dir, "industry.db"),
		Combat:    filepath.Join(dir, "combat.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stores.Close() }()

	g := fixtureGraph()
	var recipes []RecipeRecord
	for _, recs := range g.ByBlueprint {
		recipes = append(recipes, recs...)
	}
	if err := stores.Industry.ReplaceSDE(ctx, SDEImport{Build: "test-build", Source: "fixture"}, mapValues(g.Types), recipes); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Region{
		{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"},
		{RegionID: 10000043, Name: "Domain", SpaceClass: "Empire"},
	} {
		if err := stores.Market.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := stores.Market.UpsertSolarSystems(ctx, []SolarSystem{
		{SystemID: 30000142, Name: "Jita", RegionID: ReferenceRegion, Security: 0.95, SecurityBand: "high"},
		{SystemID: 30002187, Name: "Amarr", RegionID: 10000043, Security: 0.9, SecurityBand: "high"},
	}); err != nil {
		t.Fatal(err)
	}
	f := func(v float64) *float64 { return &v }
	day := "2026-12-19"
	if err := stores.Market.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{
		{TypeID: 34, SellP5: f(10), BuyMax: f(9), SellMin: f(10), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 100, SellP5: f(120), BuyMax: f(110), SellMin: f(120), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 200, SellP5: f(500), BuyMax: f(480), SellMin: f(500), SellVolume: 50000, BuyVolume: 50000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := stores.Market.SetRegionSnapshotMeta(ctx, ReferenceRegion, day, 3, 3); err != nil {
		t.Fatal(err)
	}
	if err := stores.Market.ReplaceSnapshot(ctx, 10000043, day, []Snapshot{
		{TypeID: 34, SellP5: f(5), BuyMax: f(4), SellMin: f(5), SellVolume: 20000, BuyVolume: 20000},
		{TypeID: 100, SellP5: f(110), BuyMax: f(100), SellMin: f(110), SellVolume: 20000, BuyVolume: 20000},
		{TypeID: 200, SellP5: f(500), BuyMax: f(480), SellMin: f(500), SellVolume: 20000, BuyVolume: 20000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := stores.Market.SetRegionSnapshotMeta(ctx, 10000043, day, 3, 3); err != nil {
		t.Fatal(err)
	}
	if err := stores.Market.UpdateTypePrices(ctx, map[int][2]float64{34: {10, 10}, 100: {50, 50}, 200: {400, 400}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []PricePrediction{
		{TypeID: 200, RegionID: ReferenceRegion, Method: "damped-holt", PredictedSellP5: 500, PredictedBuyMax: 450,
			Low80: 450, High80: 550, Confidence: 70, HistoryDays: 40, AsOf: day, ComputedAt: day},
		{TypeID: 34, RegionID: ReferenceRegion, Method: "damped-holt", PredictedSellP5: 20, PredictedBuyMax: 18,
			Low80: 18, High80: 22, Low95: 17, High95: 23, Confidence: 80, HistoryDays: 40, AsOf: day, ComputedAt: day},
		{TypeID: 100, RegionID: ReferenceRegion, Method: "damped-holt", PredictedSellP5: 100, PredictedBuyMax: 90,
			Low80: 90, High80: 110, Low95: 85, High95: 115, Confidence: 75, HistoryDays: 40, AsOf: day, ComputedAt: day},
	} {
		if err := stores.Market.RecordPrediction(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := stores.Industry.ReplaceIndustrySystemIndex(ctx, []IndustrySystemIndex{
		{SystemID: 30000142, Activity: "manufacturing", CostIndex: 0.01, FetchedAt: "2026-12-19T00:00:00Z"},
		{SystemID: 30002187, Activity: "manufacturing", CostIndex: 0.005, FetchedAt: "2026-12-19T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	ind := NewIndustryWithStores(stores)

	direct, err := ind.ComputeCost(ctx, IndustryCostRequest{TypeID: 200, Mode: "direct", Profile: "npc-max", Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !nearF(direct.UnitCost, 435.75) {
		t.Fatalf("direct unit cost = %v want 435.75", direct.UnitCost)
	}
	if direct.AsOf != day || !direct.Market.Available || !nearF(direct.Market.SellP5, 500) {
		t.Fatalf("direct market data = %+v asOf %q", direct.Market, direct.AsOf)
	}
	tree, err := ind.ComputeCost(ctx, IndustryCostRequest{TypeID: 200, Mode: "full_chain", Profile: "npc-max", Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !nearF(tree.UnitCost, 386.25) || tree.CostTree == nil || len(tree.CostTree.Children) != 2 {
		t.Fatalf("full chain = %+v tree=%+v", tree, tree.CostTree)
	}
	built := 0
	for _, ch := range tree.CostTree.Children {
		if ch.Decision == "build" {
			built++
		}
	}
	if built != 1 {
		t.Fatalf("full chain built children = %d, want 1", built)
	}

	level := 3
	src, err := ind.Sourcing(ctx, SourcingRequest{
		TypeID: 200, RegionID: ReferenceRegion, Profile: "npc-max", Mode: "direct", Quantity: 1,
		Overrides: &IndustryOverrides{RequiredSkillLevel: &level}, FreightISKPerM3: 100, FreightSet: true, CargoM3: 60000, Limit: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if src.Profile.RequiredSkillLevel != 3 || src.TypeName != "Gadget" || src.RegionName != "The Forge" || len(src.InputSourcing) != 2 {
		t.Fatalf("sourcing = %+v inputs=%+v", src, src.InputSourcing)
	}
	var trit *SourcingInput
	for i := range src.InputSourcing {
		if src.InputSourcing[i].MaterialTypeID == 34 {
			trit = &src.InputSourcing[i]
		}
	}
	if trit == nil || !nearF(trit.LocalUnitPrice, 10) || !nearF(trit.BestUnitPrice, 5) || trit.BestRegionID != 10000043 || trit.RecommendedSource != "Domain" {
		t.Fatalf("trit sourcing = %+v", trit)
	}
	if len(src.BuildLocations) != 2 || src.BuildLocations[0].SystemID != 30002187 ||
		src.BuildLocations[0].SystemName != "Amarr" || src.BuildLocations[0].RegionName != "Domain" ||
		!nearF(src.BuildLocations[0].UnitCost, 324.25) {
		t.Fatalf("build locations = %+v", src.BuildLocations)
	}

	base := IndustryCostRequest{TypeID: 200, Mode: "direct", Profile: "npc-max", RegionID: ReferenceRegion}
	hist, err := ind.History(ctx, base, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Series) != 1 || !nearF(hist.Series[0].UnitCost, 435.75) {
		t.Fatalf("history series = %+v", hist.Series)
	}
	fc, err := ind.Forecast(ctx, base, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !nearF(fc.PredictedSellP5, 500) || !nearF(fc.CurrentUnitCost, 435.75) || !nearF(fc.ForecastUnitCost, 575.75) ||
		fc.InputsWithForecast != 2 || fc.InputsTotal != 2 {
		t.Fatalf("forecast = %+v", fc)
	}

	opps, err := ind.Opportunities(ctx, OpportunityOptions{RegionID: ReferenceRegion, ProfileID: "npc-max", Limit: 10, Recompute: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range opps {
		if o.TypeID == 200 {
			found = true
			if o.SellVolume != 50000 || o.BuyVolume != 50000 || o.CategoryName != "Module" {
				t.Fatalf("opportunity = %+v", o)
			}
		}
	}
	if !found {
		t.Fatalf("expected Gadget opportunity, got %+v", opps)
	}

	reg, err := ind.RegionSummary(ctx, ReferenceRegion, "npc-max")
	if err != nil {
		t.Fatal(err)
	}
	if !reg.SDEImported || len(reg.Activities) == 0 || len(reg.Systems) == 0 || len(reg.TopOpportunities) == 0 {
		t.Fatalf("region summary = %+v", reg)
	}
	if reg.Systems[0].SystemName != "Jita" || reg.Systems[0].Manufacturing == nil {
		t.Fatalf("region system = %+v", reg.Systems[0])
	}
}
