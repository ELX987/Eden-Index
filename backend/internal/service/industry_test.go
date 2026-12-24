package service

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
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
	p := IndustryProfile{TE: 20, IndustryLevel: 5, AdvancedIndustryLevel: 5, RequiredSkillLevel: 5}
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

func TestSkillTimeBonuses(t *testing.T) {
	types := map[int]SDEType{
		4001: {TypeID: 4001, Name: "Skill A", TimeBonusPerLevel: -1},
		4002: {TypeID: 4002, Name: "Skill B", TimeBonusPerLevel: -2},
	}
	r := RecipeRecord{Activity: "manufacturing", BaseTimeSeconds: 1000,
		Skills: []RecipeSkillRecord{{SkillTypeID: 4001, Level: 5}, {SkillTypeID: 4002, Level: 5}}}
	p := IndustryProfile{TE: 20, IndustryLevel: 5, AdvancedIndustryLevel: 5, RequiredSkillLevel: 5}
	// Base 544; -1%/level at level 5 = 0.95, -2%/level at level 5 = 0.90.
	if got := JobTimeSecondsWithTypes(r, p, types); !nearF(got, 544*0.95*0.90) {
		t.Fatalf("bonus manufacturing time = %v want %v", got, 544*0.95*0.90)
	}
	p.RequiredSkillLevel = 3
	if got := JobTimeSecondsWithTypes(r, p, types); !nearF(got, 544*0.97*0.94) {
		t.Fatalf("level-3 time = %v want %v", got, 544*0.97*0.94)
	}
	// Reactions ignore blueprint-skill time bonuses.
	r.Activity = "reaction"
	r.Skills = nil
	if got := JobTimeSecondsWithTypes(r, p, types); !nearF(got, JobTimeSeconds(r, p)) {
		t.Fatalf("reaction time changed: %v", got)
	}
	r.Activity = "manufacturing"
	r.Skills = []RecipeSkillRecord{{SkillTypeID: 4002, Level: 5}}
	p.RequiredSkillLevel = 5
	// -2%/level * 5 = -10%, but factor clamp >= 0.1; a huge bonus clamps.
	huge := map[int]SDEType{4002: {TypeID: 4002, TimeBonusPerLevel: -100}}
	if got := JobTimeSecondsWithTypes(r, p, huge); !nearF(got, 544*0.1) {
		t.Fatalf("clamped time = %v want %v", got, 544*0.1)
	}
}

func TestUnmetSkillRequirementWarningAndConfidence(t *testing.T) {
	ind := &Industry{}
	g := fixtureGraph()
	// Add a skill that reduces manufacturing time by 1%/level and require level 5.
	g.Types[4001] = SDEType{TypeID: 4001, Name: "Industrial Skill", TimeBonusPerLevel: -1}
	for i := range g.ByBlueprint[9001] {
		if g.ByBlueprint[9001][i].Activity == "manufacturing" {
			g.ByBlueprint[9001][i].Skills = []RecipeSkillRecord{{SkillTypeID: 4001, Level: 5}}
			g.ByBlueprint[9001][i].RecipeID = 2
		}
	}
	// Rebuild graph index so PrimaryByOutput carries the updated recipe.
	var recipes []RecipeRecord
	for _, recs := range g.ByBlueprint {
		recipes = append(recipes, recs...)
	}
	g = NewIndustryGraph(recipes, g.Types, "test", &SDEImport{Build: "test"})
	prices, globals, sci := fixturePrices()
	level := 3
	res, err := ind.computeCost(IndustryCostRequest{TypeID: 200, Quantity: 1, Mode: "direct", Profile: "npc-max",
		Overrides: &IndustryOverrides{RequiredSkillLevel: &level}, RegionID: ReferenceRegion}, g, prices, globals, sci, "2026-12-19")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "Industrial Skill requires level 5; profile assumes 3") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected unmet skill warning, got %v", res.Warnings)
	}
	if !nearF(res.CostTree.JobTimeSeconds, 600*0.8*0.8*0.85*0.97) {
		t.Fatalf("job time = %v", res.CostTree.JobTimeSeconds)
	}
	if res.Confidence != 97 {
		t.Fatalf("confidence = %v want 97 (100 - 3 per unmet requirement)", res.Confidence)
	}
}

func fixtureGraph() *IndustryGraph {
	types := map[int]SDEType{
		34:   {TypeID: 34, Name: "Tritanium", CategoryID: 4, CategoryName: "Material", GroupName: "Mineral", Published: true, Volume: 0.01, PackagedVolume: 0.01},
		100:  {TypeID: 100, Name: "Widget", CategoryID: 17, CategoryName: "Commodity", GroupName: "Construction Components", MetaGroupID: 1, Published: true, Volume: 1, PackagedVolume: 1},
		200:  {TypeID: 200, Name: "Gadget", CategoryID: 7, CategoryName: "Module", GroupName: "Shield Booster", MetaGroupID: 2, TechLevel: 2, Published: true, Volume: 5, PackagedVolume: 5},
		300:  {TypeID: 300, Name: "Ship", CategoryID: 6, CategoryName: "Ship", GroupName: "Frigate", MetaGroupID: 1, TechLevel: 1, Published: true, Volume: 10, PackagedVolume: 10},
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
	// Chain Explorer enrichment: root and build/buy nodes carry decision
	// economics, unit cost components, volumes and child coverage.
	root := full.CostTree
	if root.AlternativeCost <= 0 || root.AlternativeDecision != "buy" || root.Savings <= 0 ||
		root.MaterialsUnit <= 0 || root.JobFeeUnit <= 0 || root.VolumeM3 <= 0 ||
		root.Confidence <= 0 || root.PricedChildren != 2 || root.TotalChildren != 2 {
		t.Fatalf("root explorer fields = %+v", root)
	}
	var gapBuilt, widgetNode *CostNode
	for _, ch := range root.Children {
		if ch.TypeID == 100 {
			gapBuilt = ch
		}
	}
	if gapBuilt == nil || gapBuilt.Decision != "build" || gapBuilt.AlternativeCost != 120 || gapBuilt.Savings <= 0 ||
		gapBuilt.MaterialsUnit <= 0 || gapBuilt.JobFeeUnit <= 0 || gapBuilt.PricedChildren != 1 || gapBuilt.TotalChildren != 1 {
		t.Fatalf("built explorer node = %+v", gapBuilt)
	}
	for _, ch := range optModes.CostTree.Children {
		if ch.TypeID == 100 {
			widgetNode = ch
		}
	}
	if widgetNode == nil || widgetNode.Decision != "buy" || widgetNode.AlternativeCost <= 0 ||
		widgetNode.AlternativeDecision != "build" || widgetNode.Savings <= 0 {
		t.Fatalf("optimal buy explorer node = %+v", widgetNode)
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
	foundOpp := false
	for _, o := range opps {
		if o.TypeID == 200 {
			foundOpp = true
			wantScore := MarketDepthLiquidityScore(50000, 50000)
			if o.SellVolume != 50000 || o.BuyVolume != 50000 || !nearF(o.LiquidityScore, wantScore) {
				t.Fatalf("opportunity depth = %+v want score %v", o, wantScore)
			}
		}
	}
	if !foundOpp {
		t.Fatal("Gadget opportunity missing")
	}
	if MarketDepthLiquidityScore(1_000_000, 1_000_000) != 100 || MarketDepthLiquidityScore(0, 0) != 0 {
		t.Fatalf("liquidity score bounds wrong: %v %v", MarketDepthLiquidityScore(1_000_000, 1_000_000), MarketDepthLiquidityScore(0, 0))
	}
	byLiquidity, err := ind.Opportunities(ctx, OpportunityOptions{RegionID: ReferenceRegion, ProfileID: "npc-max", Limit: 10, Sort: "liquidity"})
	if err != nil || len(byLiquidity) == 0 {
		t.Fatalf("liquidity sort: %v %+v", err, byLiquidity)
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

func TestSourcingBuildLocationsAndMissingSDE(t *testing.T) {
	ctx := context.Background()
	// Missing SDE returns the normal ErrInvalidInput-style error.
	emptyDB, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer emptyDB.Close()
	if _, err := NewIndustry(emptyDB).Sourcing(ctx, SourcingRequest{TypeID: 200}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("missing SDE error = %v, want ErrInvalidInput", err)
	}

	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "sourcing.db"))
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
	for _, r := range []Region{
		{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"},
		{RegionID: 10000043, Name: "Domain", SpaceClass: "Empire"},
	} {
		if err := db.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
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
	if err := db.ReplaceSnapshot(ctx, 10000043, day, []Snapshot{
		{TypeID: 34, SellP5: f(5), BuyMax: f(4), SellMin: f(5), SellVolume: 20000, BuyVolume: 20000},
		{TypeID: 100, SellP5: f(110), BuyMax: f(100), SellMin: f(110), SellVolume: 20000, BuyVolume: 20000},
		{TypeID: 200, SellP5: f(500), BuyMax: f(480), SellMin: f(500), SellVolume: 20000, BuyVolume: 20000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRegionSnapshotMeta(ctx, 10000043, day, 3, 3); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceIndustrySystemIndex(ctx, []IndustrySystemIndex{
		{SystemID: 30000142, Activity: "manufacturing", CostIndex: 0.01, FetchedAt: "2026-12-19T00:00:00Z"},
		{SystemID: 30002187, Activity: "manufacturing", CostIndex: 0.005, FetchedAt: "2026-12-19T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTypePrices(ctx, map[int][2]float64{34: {10, 10}, 100: {50, 50}, 200: {400, 400}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.exec(ctx, `INSERT INTO solar_systems (system_id, name, region_id, security, security_band) VALUES
		(30000142, 'Jita', 10000002, 0.95, 'high'), (30002187, 'Amarr', 10000043, 0.9, 'high')`); err != nil {
		t.Fatal(err)
	}
	ind := NewIndustry(db)
	level := 3
	res, err := ind.Sourcing(ctx, SourcingRequest{TypeID: 200, RegionID: ReferenceRegion, Profile: "npc-max",
		Mode: "direct", Quantity: 1, Overrides: &IndustryOverrides{RequiredSkillLevel: &level},
		FreightISKPerM3: 100, FreightSet: true, CargoM3: 60000, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Profile.RequiredSkillLevel != 3 || res.TypeName != "Gadget" || res.RegionName != "The Forge" {
		t.Fatalf("sourcing profile/meta = %+v", res)
	}
	if len(res.InputSourcing) != 2 {
		t.Fatalf("input sourcing = %+v", res.InputSourcing)
	}
	var trit, widget *SourcingInput
	for i := range res.InputSourcing {
		switch res.InputSourcing[i].MaterialTypeID {
		case 34:
			trit = &res.InputSourcing[i]
		case 100:
			widget = &res.InputSourcing[i]
		}
	}
	if trit == nil || widget == nil {
		t.Fatalf("inputs = %+v", res.InputSourcing)
	}
	if !nearF(trit.LocalUnitPrice, 10) || !nearF(trit.BestUnitPrice, 5) || trit.BestRegionID != 10000043 ||
		!nearF(trit.FreightPerUnit, 1) || !nearF(trit.FreightEstimate, 1) || !nearF(trit.FreightTotal, 18) ||
		!nearF(trit.LandedUnitCost, 6) || !nearF(trit.SavingTotal, 72) ||
		!nearF(trit.VolumeM3, 0.18) || trit.RecommendedSource != "Domain" {
		t.Fatalf("trit sourcing = %+v", trit)
	}
	if !nearF(widget.LocalUnitPrice, 120) || widget.BestRegionID != ReferenceRegion || !nearF(widget.LandedUnitCost, 120) ||
		!nearF(widget.FreightPerUnit, 0) || !nearF(widget.SavingTotal, 0) || widget.RecommendedSource != "local" ||
		!nearF(widget.VolumeM3, 2) {
		t.Fatalf("widget sourcing = %+v", widget)
	}
	lg := res.EstimatedLogistics
	if !nearF(lg.ShoppingVolumeM3, 2.18) || !nearF(lg.TotalVolumeM3, 7.18) || lg.Trips != 1 ||
		lg.CargoM3 != 60000 || lg.FreightISKPerM3 != 100 || !nearF(lg.EstimatedFreightISK, 218) {
		t.Fatalf("logistics = %+v", lg)
	}
	if len(res.BuildLocations) != 2 {
		t.Fatalf("build locations = %+v", res.BuildLocations)
	}
	best := res.BuildLocations[0]
	if best.SystemID != 30002187 || best.RegionName != "Domain" || best.SystemName != "Amarr" ||
		!nearF(best.SCIManufacturing, 0.005) || !nearF(best.UnitCost, 324.25) || best.Confidence != 100 {
		t.Fatalf("best build location = %+v", best)
	}
	if res.BuildLocations[1].SystemID != 30000142 || !nearF(res.BuildLocations[1].UnitCost, 435.75) {
		t.Fatalf("forge build location = %+v", res.BuildLocations[1])
	}
	// Explicit runs overrides quantity: Gadget outputs 1, so runs=3 -> quantity 3.
	runsRes, err := ind.Sourcing(ctx, SourcingRequest{TypeID: 200, Quantity: 1, Runs: 3, Mode: "direct",
		Profile: "npc-max", FreightISKPerM3: 100, FreightSet: true, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if runsRes.Runs != 3 || runsRes.Quantity != 3 {
		t.Fatalf("runs sourcing = runs %d qty %d", runsRes.Runs, runsRes.Quantity)
	}
	for _, bad := range []SourcingRequest{
		{TypeID: 200, Mode: "bogus"},
		{TypeID: 200, Limit: 16},
		{TypeID: 200, FreightISKPerM3: -1, FreightSet: true},
		{TypeID: 200, Quantity: 100001},
	} {
		if _, err := ind.Sourcing(ctx, bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid request %+v error = %v", bad, err)
		}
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
	if err := db.RecordPrediction(ctx, PricePrediction{
		TypeID: 34, RegionID: ReferenceRegion, Method: "damped-holt", PredictedSellP5: 20, PredictedBuyMax: 18,
		Low80: 18, High80: 22, Low95: 17, High95: 23, Confidence: 80, HistoryDays: 40, AsOf: day, ComputedAt: day,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordPrediction(ctx, PricePrediction{
		TypeID: 100, RegionID: ReferenceRegion, Method: "damped-holt", PredictedSellP5: 100, PredictedBuyMax: 90,
		Low80: 90, High80: 110, Low95: 85, High95: 115, Confidence: 75, HistoryDays: 40, AsOf: day, ComputedAt: day,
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
	if fc.InputsTotal != 2 || fc.InputsWithForecast != 2 || fc.Method != "predicted_inputs_mid" {
		t.Fatalf("forecast input coverage = %+v", fc)
	}
	if !nearF(fc.CurrentUnitCost, 435.75) || !nearF(fc.ForecastUnitCost, 575.75) ||
		!nearF(fc.CostLow80, 519.75) || !nearF(fc.CostHigh80, 631.75) ||
		!nearF(fc.CostLow95, 491.75) || !nearF(fc.CostHigh95, 659.75) {
		t.Fatalf("forecast cost bands = current %v forecast %v low80 %v high80 %v low95 %v high95 %v",
			fc.CurrentUnitCost, fc.ForecastUnitCost, fc.CostLow80, fc.CostHigh80, fc.CostLow95, fc.CostHigh95)
	}
	netPred := 500 * (1 - (0.03 + 0.0187))
	wantProfit := netPred - 575.75
	if !nearF(fc.PredictedProfitPerJob, wantProfit) {
		t.Fatalf("predicted profit = %v want %v", fc.PredictedProfitPerJob, wantProfit)
	}
	if !nearF(fc.PredictedMarginPct, wantProfit/netPred*100) || !nearF(fc.PredictedROIPct, wantProfit/575.75*100) {
		t.Fatalf("predicted ratios = %+v", fc)
	}
	for _, s := range fc.Sensitivities {
		if s.UnitCostAfter != s.UpUnitCost || s.MarginPctAfter != s.UpMarginPct {
			t.Fatalf("sensitivity after fields = %+v", s)
		}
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
	// Quantity 2 needs 2 runs: 36 Tritanium * 0.01 + 4 Widget * 1 = 4.36 m3;
	// the output adds 2 * 5 m3 (Gadget packaged volume) = 10 m3.
	if !nearF(plan.ShoppingVolumeM3, 4.36) || !nearF(plan.TotalVolumeM3, 14.36) || plan.Trips != 1 ||
		plan.CargoM3 != 60000 || plan.EstimatedFreightISK != 0 || !nearF(plan.ShoppingList[0].VolumeM3+plan.ShoppingList[1].VolumeM3, 4.36) {
		t.Fatalf("plan logistics = %+v items=%+v", plan, plan.ShoppingList)
	}
	haulReq := planReq
	haulReq.CargoM3 = 1
	haulReq.FreightISKPerM3 = 1000
	haul, err := ind.Plan(ctx, haulReq)
	if err != nil {
		t.Fatal(err)
	}
	if haul.Trips != 5 || !nearF(haul.EstimatedFreightISK, 4360) || haul.CargoM3 != 1 || haul.FreightISKPerM3 != 1000 {
		t.Fatalf("haul logistics = %+v", haul)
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
		Items:   []IndustryBasketItemRequest{{TypeID: 200, Quantity: 2}, {TypeID: 34, Quantity: 10}},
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
