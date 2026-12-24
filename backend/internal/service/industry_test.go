package service

import (
	"context"
	"math"
	"path/filepath"
	"testing"
)

func nearF(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestAdjustedMEQuantity(t *testing.T) {
	cases := []struct {
		name string
		base float64
		runs int
		me   int
		st   float64
		rig  float64
		want float64
	}{
		{"no modifiers", 100, 1, 0, 0, 0, 100},
		{"me10", 100, 1, 10, 0, 0, 90},
		{"structure 1%", 100, 1, 10, 0.01, 0, 90}, // 89.1 -> ceil 90
		{"batch rounding per job", 100, 3, 10, 0.01, 0, 268},
		{"floor at runs", 0.1, 5, 0, 0, 0, 5},
		{"rig bonus", 100, 1, 0, 0, -0.048, 96},
	}
	for _, c := range cases {
		if got := AdjustedMEQuantity(c.base, c.runs, c.me, c.st, c.rig); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestJobTimeSeconds(t *testing.T) {
	r := RecipeRecord{Activity: "manufacturing", BaseTimeSeconds: 1000}
	p := IndustryProfile{TE: 20, IndustryLevel: 5, AdvancedIndustryLevel: 5}
	// 1000 * 0.8 * (1-0.20) * (1-0.15) = 544
	if got := JobTimeSeconds(r, p); !nearF(got, 544) {
		t.Fatalf("manufacturing time = %v want 544", got)
	}
	r.Activity = "reaction"
	p.ReactionsLevel = 5
	// Reactions use 4% per level and do not get Advanced Industry.
	if got := JobTimeSeconds(r, p); !nearF(got, 1000*0.8*0.8) {
		t.Fatalf("reaction time = %v want 640", got)
	}
}

func fixtureGraph() *IndustryGraph {
	types := map[int]SDEType{
		34:   {TypeID: 34, Name: "Tritanium", CategoryID: 4, CategoryName: "Material", GroupName: "Mineral", Published: true},
		100:  {TypeID: 100, Name: "Widget", CategoryID: 17, CategoryName: "Commodity", GroupName: "Construction Components", MetaGroupID: 1, Published: true},
		200:  {TypeID: 200, Name: "Gadget", CategoryID: 7, CategoryName: "Module", GroupName: "Shield Booster", MetaGroupID: 2, TechLevel: 2, Published: true},
		300:  {TypeID: 300, Name: "Ship", CategoryID: 6, CategoryName: "Ship", GroupName: "Frigate", MetaGroupID: 1, TechLevel: 1, Published: true},
		9000: {TypeID: 9000, Name: "Widget Blueprint", CategoryID: 9, GroupName: "Blueprint", Published: true},
		9001: {TypeID: 9001, Name: "Gadget Blueprint", CategoryID: 9, GroupName: "Blueprint", Published: true},
		9002: {TypeID: 9002, Name: "Ship Blueprint", CategoryID: 9, GroupName: "Blueprint", Published: true},
	}
	recipes := []RecipeRecord{
		{RecipeID: 1, BlueprintTypeID: 9000, Activity: "manufacturing", OutputTypeID: 100, OutputQuantity: 1, Probability: 1,
			BaseTimeSeconds: 120, MaxRuns: 300, SDEVersion: "test",
			Inputs: []RecipeInputRecord{{MaterialTypeID: 34, BaseQuantity: 10, ConsumptionClass: "material"}}},
		{RecipeID: 2, BlueprintTypeID: 9001, Activity: "manufacturing", OutputTypeID: 200, OutputQuantity: 1, Probability: 1,
			BaseTimeSeconds: 600, MaxRuns: 300, SDEVersion: "test",
			Inputs: []RecipeInputRecord{{MaterialTypeID: 34, BaseQuantity: 20, ConsumptionClass: "material"},
				{MaterialTypeID: 100, BaseQuantity: 2, ConsumptionClass: "material"}}},
		{RecipeID: 3, BlueprintTypeID: 9002, Activity: "manufacturing", OutputTypeID: 300, OutputQuantity: 2, Probability: 1,
			BaseTimeSeconds: 1000, MaxRuns: 50, SDEVersion: "test",
			Inputs: []RecipeInputRecord{{MaterialTypeID: 34, BaseQuantity: 10, ConsumptionClass: "material"},
				{MaterialTypeID: 100, BaseQuantity: 1, ConsumptionClass: "material"}}},
		{RecipeID: 4, BlueprintTypeID: 9001, Activity: "invention", OutputTypeID: 9999, OutputQuantity: 10, Probability: 0.5,
			BaseTimeSeconds: 6300, MaxRuns: 1, SDEVersion: "test",
			Inputs: []RecipeInputRecord{{MaterialTypeID: 34, BaseQuantity: 4, ConsumptionClass: "invention_material"}},
			Skills: []RecipeSkillRecord{{SkillTypeID: 11442, Level: 1}}},
	}
	return NewIndustryGraph(recipes, types, "test", &SDEImport{Build: "test"})
}

func fixturePrices() (map[int]PriceQuote, map[int]GlobalPrice, map[string]float64) {
	prices := map[int]PriceQuote{
		34:  {TypeID: 34, SellP5: 10, BuyMax: 9, SellMin: 10, BuyP5: 9, SellVolume: 50000, BuyVolume: 50000, Available: true},
		100: {TypeID: 100, SellP5: 120, BuyMax: 110, SellMin: 120, BuyP5: 110, SellVolume: 50000, BuyVolume: 50000, Available: true},
		200: {TypeID: 200, SellP5: 500, BuyMax: 480, SellMin: 500, BuyP5: 480, SellVolume: 50000, BuyVolume: 50000, Available: true},
		300: {TypeID: 300, SellP5: 400, BuyMax: 380, SellMin: 400, BuyP5: 380, SellVolume: 50000, BuyVolume: 50000, Available: true},
	}
	globals := map[int]GlobalPrice{
		34: {Adjusted: 10, Average: 10}, 100: {Adjusted: 50, Average: 50}, 200: {Adjusted: 400, Average: 400},
	}
	sci := map[string]float64{"manufacturing": 0.01}
	return prices, globals, sci
}

func TestDirectAndFullChainCost(t *testing.T) {
	ind := &Industry{}
	g := fixtureGraph()
	prices, globals, sci := fixturePrices()
	// Direct: 20*10 + 2*120 = 440. EIV = 20*10 + 2*50 = 300.
	// Fee = 300*(0.01 + 0.04 + 0.0025) = 15.75. Unit cost 455.75.
	prof := "npc-max"
	direct, err := ind.computeCost(IndustryCostRequest{TypeID: 200, Quantity: 1, Mode: "direct", Profile: prof, RegionID: ReferenceRegion}, g, prices, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	if !nearF(direct.UnitCost, 435.75) {
		t.Fatalf("direct unit cost = %v want 435.75", direct.UnitCost)
	}
	if direct.Coverage.PricedInputs != 2 || direct.Coverage.TotalInputs != 2 {
		t.Fatalf("coverage = %+v", direct.Coverage)
	}
	// Full chain: build Widget at 10*10=100 + fee 100*0.0525=5.25 = 105.25 (vs 120 buy).
	// Gadget material = 200 + 210.5 = 410.5, fee 15.75 => 426.25.
	full, err := ind.computeCost(IndustryCostRequest{TypeID: 200, Quantity: 1, Mode: "full_chain", Profile: prof, RegionID: ReferenceRegion}, g, prices, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	if !nearF(full.UnitCost, 386.25) {
		t.Fatalf("full chain unit cost = %v want 386.25", full.UnitCost)
	}
	if full.CostTree == nil || len(full.CostTree.Children) != 2 {
		t.Fatalf("expected 2 children")
	}
	built := 0
	for _, ch := range full.CostTree.Children {
		if ch.Decision == "build" {
			built++
		}
	}
	if built != 1 {
		t.Fatalf("expected one built child, got %d", built)
	}
	// Make the component cheaper to buy than build: optimal buys it, while
	// full_chain still expands and builds every buildable component.
	expensiveBuild := map[int]PriceQuote{}
	for k, v := range prices {
		expensiveBuild[k] = v
	}
	expensiveBuild[100] = PriceQuote{TypeID: 100, SellP5: 60, BuyMax: 50, SellMin: 60, BuyP5: 50, SellVolume: 50000, BuyVolume: 50000, Available: true}
	fullModes, err := ind.computeCost(IndustryCostRequest{TypeID: 200, Quantity: 1, Mode: "full_chain", Profile: prof, RegionID: ReferenceRegion}, g, expensiveBuild, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	optModes, err := ind.computeCost(IndustryCostRequest{TypeID: 200, Quantity: 1, Mode: "optimal", Profile: prof, RegionID: ReferenceRegion}, g, expensiveBuild, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	decision := func(root *CostNode, typeID int) string {
		for _, ch := range root.Children {
			if ch.TypeID == typeID {
				return ch.Decision
			}
		}
		return ""
	}
	if got := decision(fullModes.CostTree, 100); got != "build" {
		t.Fatalf("full_chain Widget decision = %q, want build", got)
	}
	if got := decision(optModes.CostTree, 100); got != "buy" {
		t.Fatalf("optimal Widget decision = %q, want buy", got)
	}
	if fullModes.UnitCost <= optModes.UnitCost {
		t.Fatalf("full_chain cost %v should exceed optimal cost %v when components are cheaper to buy", fullModes.UnitCost, optModes.UnitCost)
	}

	if len(full.Bottlenecks) == 0 {
		t.Fatal("expected bottlenecks")
	}
}

func TestInventionCostAndBatchOutput(t *testing.T) {
	ind := &Industry{}
	g := fixtureGraph()
	prices, globals, sci := fixturePrices()
	// Ship blueprint produces 2 per run; quantity 4 means runs 2.
	res, err := ind.computeCost(IndustryCostRequest{TypeID: 300, Quantity: 4, Mode: "direct", Profile: "npc-max", RegionID: ReferenceRegion}, g, prices, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	if res.Runs != 2 || res.ProducedQuantity != 4 {
		t.Fatalf("runs=%d produced=%d", res.Runs, res.ProducedQuantity)
	}
	if !nearF(res.UnitCost*4, res.TotalCost) {
		t.Fatalf("total mismatch")
	}
	one, err := ind.computeCost(IndustryCostRequest{TypeID: 300, Quantity: 1, Mode: "direct", Profile: "npc-max", RegionID: ReferenceRegion}, g, prices, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	if one.Runs != 1 || one.ProducedQuantity != 2 || one.Quantity != 1 {
		t.Fatalf("single batch runs=%d produced=%d quantity=%d", one.Runs, one.ProducedQuantity, one.Quantity)
	}
	if !nearF(one.UnitCost*2, one.TotalCost) {
		t.Fatalf("batch total cost = %v, want 2 units = %v", one.TotalCost, one.UnitCost*2)
	}
	if res.Invention != nil {
		t.Fatalf("unexpected invention for T1 recipe")
	}

	// A blueprint that is output by invention gets expected invention cost.
	g2 := fixtureGraph()
	g2.InventionByBlueprint[9001] = g2.ByBlueprint[9001][1]
	res2, err := ind.computeCost(IndustryCostRequest{TypeID: 200, Quantity: 1, Mode: "direct", Profile: "npc-max", RegionID: ReferenceRegion}, g2, prices, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	if res2.Invention == nil || res2.Invention.SuccessChance != 0.5 {
		t.Fatalf("expected invention detail: %+v", res2.Invention)
	}
	// attempt cost 4*10=40, attempts 2 -> 80 per success, 2 runs per success?
	// Invention output quantity is 10 runs per success, job needs 1 run -> 1 copy.
	if !nearF(res2.Invention.ExpectedSuccessCost, 80) {
		t.Fatalf("expected success cost = %v", res2.Invention.ExpectedSuccessCost)
	}
	if !nearF(res2.Breakdown.Invention, 80) {
		t.Fatalf("breakdown invention = %v", res2.Breakdown.Invention)
	}
}

func TestStoreSDEAndCost(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "industry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := fixtureGraph()
	var recipes []RecipeRecord
	for _, recs := range g.ByBlueprint {
		recipes = append(recipes, recs...)
	}
	if err := db.ReplaceSDE(ctx, SDEImport{Build: "test-build", Source: "fixture"}, mapValues(g.Types), recipes); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	f := func(v float64) *float64 { return &v }
	day := "2026-12-19"
	if err := db.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{
		{TypeID: 34, SellP5: f(10), BuyMax: f(9), SellMin: f(10), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 100, SellP5: f(120), BuyMax: f(110), SellMin: f(120), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 200, SellP5: f(500), BuyMax: f(480), SellMin: f(500), SellVolume: 50000, BuyVolume: 50000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, ReferenceRegion, day, 3, 3); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceIndustrySystemIndex(ctx, []IndustrySystemIndex{{SystemID: 30000142, Activity: "manufacturing", CostIndex: 0.01, FetchedAt: "2026-12-19T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTypePrices(ctx, map[int][2]float64{34: {10, 10}, 100: {50, 50}, 200: {400, 400}}); err != nil {
		t.Fatal(err)
	}
	ind := NewIndustry(db)
	res, err := ind.ComputeCost(ctx, IndustryCostRequest{TypeID: 200, Mode: "direct", Profile: "npc-max", Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !nearF(res.UnitCost, 435.75) {
		t.Fatalf("unit cost = %v want 435.75", res.UnitCost)
	}
	if res.Market.MarginPct <= 0 {
		t.Fatalf("expected positive margin, got %+v", res.Market)
	}
	// Opportunities table should compute and store rows.
	opps, err := ind.Opportunities(ctx, OpportunityOptions{RegionID: ReferenceRegion, ProfileID: "npc-max", Limit: 10, Recompute: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(opps) == 0 {
		t.Fatal("expected stored opportunities")
	}
	// Item summary should find the recipe.
	sum, err := ind.ItemSummary(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !sum.Buildable || sum.Direct == nil {
		t.Fatalf("summary = %+v", sum)
	}
}

func mapValues(m map[int]SDEType) []SDEType {
	out := make([]SDEType, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}





func TestHistoryForecastPlanAndBPC(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "industry2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	g := fixtureGraph()
	var recipes []RecipeRecord
	for _, recs := range g.ByBlueprint {
		recipes = append(recipes, recs...)
	}
	if err := db.ReplaceSDE(ctx, SDEImport{Build: "test-build", Source: "fixture"}, mapValues(g.Types), recipes); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	f := func(v float64) *float64 { return &v }
	day := "2026-12-19"
	if err := db.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{
		{TypeID: 34, SellP5: f(10), BuyMax: f(9), SellMin: f(10), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 100, SellP5: f(120), BuyMax: f(110), SellMin: f(120), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 200, SellP5: f(500), BuyMax: f(480), SellMin: f(500), SellVolume: 50000, BuyVolume: 50000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, ReferenceRegion, day, 3, 3); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceIndustrySystemIndex(ctx, []IndustrySystemIndex{{SystemID: 30000142, Activity: "manufacturing", CostIndex: 0.01, FetchedAt: "2026-12-19T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTypePrices(ctx, map[int][2]float64{34: {10, 10}, 100: {50, 50}, 200: {400, 400}}); err != nil {
		t.Fatal(err)
	}
	ind := NewIndustry(db)
	base := IndustryCostRequest{TypeID: 200, Mode: "direct", Profile: "npc-max", RegionID: ReferenceRegion}
	hist, err := ind.History(ctx, base, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist.Series) != 1 || !nearF(hist.Series[0].UnitCost, 435.75) {
		t.Fatalf("history series = %+v", hist.Series)
	}
	if err := db.RecordPrediction(ctx, PricePrediction{
		TypeID: 200, RegionID: ReferenceRegion, Method: "damped-holt", PredictedSellP5: 500, PredictedBuyMax: 450,
		Low80: 450, High80: 550, Confidence: 70, HistoryDays: 40, AsOf: day, ComputedAt: day,
	}); err != nil {
		t.Fatal(err)
	}
	fc, err := ind.Forecast(ctx, base, 30)
	if err != nil {
		t.Fatal(err)
	}
	if fc.TypeID != 200 || len(fc.Sensitivities) != 2 || !nearF(fc.PredictedSellP5, 500) {
		t.Fatalf("forecast = %+v", fc)
	}
	if !nearF(fc.Confidence, 70) {
		t.Fatalf("forecast confidence = %v, want 70 (not scaled by 100)", fc.Confidence)
	}
	planReq := IndustryPlanRequest{IndustryCostRequest: base}
	planReq.Quantity = 2
	planReq.DeadlineDays = 7
	plan, err := ind.Plan(ctx, planReq)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.ShoppingList) != 2 || !nearF(plan.UnitCost, 435.75) || !nearF(plan.TotalCost, 871.5) {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Jobs != 1 || !plan.BudgetOK || !plan.DeadlineOK {
		t.Fatalf("plan flags/jobs = %+v", plan)
	}
	bpc, err := ind.BPCValue(ctx, 9001, 10, 20, 10, ReferenceRegion)
	if err != nil {
		t.Fatal(err)
	}
	if bpc.ProductTypeID != 200 || bpc.ModeledValue <= 0 || len(bpc.Assumptions) == 0 {
		t.Fatalf("bpc = %+v", bpc)
	}
	if bpc.ResearchPremium < 0 {
		t.Fatalf("negative research premium: %v", bpc.ResearchPremium)
	}
	if _, err := db.exec(ctx, `INSERT INTO solar_systems (system_id, name, region_id, security, security_band) VALUES (30000142, 'Jita', 10000002, 0.95, 'high')`); err != nil {
		t.Fatal(err)
	}
	region, err := ind.RegionSummary(ctx, ReferenceRegion, "npc-max")
	if err != nil {
		t.Fatal(err)
	}
	if !region.SDEImported || len(region.Activities) == 0 || len(region.Systems) == 0 {
		t.Fatalf("region summary = %+v", region)
	}
	if region.Systems[0].SystemName != "Jita" || region.Systems[0].Manufacturing == nil {
		t.Fatalf("region system = %+v", region.Systems[0])
	}
	basket, err := ind.BasketCost(ctx, IndustryBasketRequest{
		Items: []IndustryBasketItemRequest{{TypeID: 200, Quantity: 2}, {TypeID: 34, Quantity: 10}},
		Profile: "npc-max", RegionID: ReferenceRegion, LocationID: ReferenceRegion,
	})
	if err != nil {
		t.Fatal(err)
	}
	if basket.BuildableItems != 1 || len(basket.Lines) != 2 || !nearF(basket.TotalBuildCost, 871.5) {
		t.Fatalf("basket = %+v", basket)
	}
	if basket.Lines[1].Buildable || basket.Lines[1].Error == "" {
		t.Fatalf("raw material should not be buildable: %+v", basket.Lines[1])
	}
}
