package service

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6*math.Max(1, math.Abs(b)) }

func TestComputeLiquidityAndTTL(t *testing.T) {
	now := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)
	var rows []HistoryRow
	for i := 0; i < 30; i++ {
		rows = append(rows, HistoryRow{Day: now.AddDate(0, 0, -29+i).Format("2006-01-02"), Average: 100, Volume: 50})
	}
	rows = append([]HistoryRow{{Day: "2025-01-01", Average: 1, Volume: 1e9}}, rows...) // outside the window
	l := ComputeLiquidity(34, rows, 30, now)
	if !near(l.DailyVolume, 50) || l.TradeDays != 30 || l.AvgPrice == nil || !near(*l.AvgPrice, 100) {
		t.Fatalf("liquidity %+v", l)
	}
	if l.Volatility == nil || *l.Volatility != 0 {
		t.Errorf("flat prices should have zero volatility, got %v", l.Volatility)
	}
	// First unit to the next buyer (1/50 day), 99 more at 20% of 50/day.
	if ttl := TimeToLiquidate(100, &l); ttl == nil || !near(*ttl, 9.92) {
		t.Errorf("ttl = %v, want 9.92", ttl)
	}
	// One unit of an item that trades monthly waits about a month.
	if ttl := TimeToLiquidate(1, &Liquidity{DailyVolume: 1.0 / 30}); ttl == nil || !near(*ttl, 30) {
		t.Errorf("rare item ttl = %v, want 30", ttl)
	}
	if TimeToLiquidate(1, nil) != nil {
		t.Error("unknown liquidity must give nil ttl")
	}
	if ttl := TimeToLiquidate(1, &Liquidity{}); ttl == nil || *ttl != MaxTTLDays {
		t.Errorf("no trades must cap ttl, got %v", ttl)
	}
	if s := LiquidityScore(ptr(1.0)); s != 100 {
		t.Errorf("score(1d)=%v", s)
	}
	if s := LiquidityScore(ptr(4.0)); !near(s, 60) {
		t.Errorf("score(4d)=%v", s)
	}
	if b := LiquidityBand(ptr(10.0)); b != "normal" {
		t.Errorf("band %s", b)
	}
	if r := PriceRisk(ptr(2.0), ptr(9.0)); r == nil || !near(*r, 6) {
		t.Errorf("price risk %v", r)
	}
}

func TestValueContract(t *testing.T) {
	now := time.Now()
	g := 4
	types := map[int]Type{
		34:    {TypeID: 34, Name: "Tritanium", MarketGroupID: &g},
		587:   {TypeID: 587, Name: "Rifter", MarketGroupID: &g},
		691:   {TypeID: 691, Name: "Rifter Blueprint"},
		99999: {TypeID: 99999, Name: "Odd Thing", AveragePrice: ptr(500.0)},
	}
	quotes := map[int]Quote{
		34:  {Sell: ptr(5.0), Buy: ptr(4.0)},
		587: {Sell: ptr(1_000_000.0), Buy: ptr(800_000.0)},
		691: {Sell: ptr(3_000_000.0)}, // the BPO price must not be used for a BPC
	}
	liq := map[int]*Liquidity{
		34:  {TypeID: 34, DailyVolume: 1e9},
		587: {TypeID: 587, DailyVolume: 10, Volatility: ptr(2.0)},
	}
	c := &Contract{ContractID: 1, Type: "item_exchange", Price: 1_500_000}
	items := []ContractItem{
		{RecordID: 1, TypeID: 34, Quantity: 100_000, Included: true},
		{RecordID: 2, TypeID: 587, Quantity: 2, Included: true, Singleton: true},
		{RecordID: 3, TypeID: 691, Quantity: 1, Included: true, BPC: true},
		{RecordID: 4, TypeID: 99999, Quantity: 2, Included: true},
		{RecordID: 5, TypeID: 34, Quantity: 1000, Included: false}, // the issuer wants this
	}
	v, lines := ValueContract(c, items, quotes, liq, types, now)
	if !near(v.ValueSell, 100_000*5+2*1_000_000) || !near(v.ValueBuy, 100_000*4+2*800_000) {
		t.Fatalf("values sell=%v buy=%v", v.ValueSell, v.ValueBuy)
	}
	if !near(v.ValueWanted, 5000) || v.WantedItems != 1 {
		t.Errorf("wanted %v (%d)", v.ValueWanted, v.WantedItems)
	}
	if v.ItemsTotal != 4 || v.ItemsPriced != 2 || v.BPCs != 1 || v.Singletons != 1 || !near(v.UnpricedEst, 1000) {
		t.Errorf("counts %+v", v)
	}
	if v.TopTypeID != 587 || v.TopQty != 2 || v.SingleType {
		t.Errorf("top %d x%d single=%v", v.TopTypeID, v.TopQty, v.SingleType)
	}
	// Rifters: 1/10 + 1/(0.2*10) = 0.6 day; Tritanium is instant.
	if v.TTLDays == nil || !near(*v.TTLDays, 0.6) || !near(v.HistoryCover, 1) || !near(v.Liquid7d, 1) {
		t.Errorf("ttl %v cover %v liquid7 %v", v.TTLDays, v.HistoryCover, v.Liquid7d)
	}
	if len(lines) != 5 || lines[2].Priced || lines[2].Note == "" {
		t.Errorf("bpc line %+v", lines[2])
	}
	if v.BPCModelledLines != 0 || v.BPCModelledTotal != 0 || v.ValueSellWithBPC != v.ValueSell || lines[2].BPCModelledValue != nil {
		t.Errorf("unmodelled BPC should not change canonical value: %+v line %+v", v, lines[2])
	}

	// A thin market's absurd ask is capped at 1.5x the traded average.
	tv, tl := ValueContract(&Contract{ContractID: 9, Type: "item_exchange", Price: 1}, []ContractItem{{RecordID: 1, TypeID: 587, Quantity: 1, Included: true}},
		map[int]Quote{587: {Sell: ptr(50e6), Buy: ptr(40e6)}}, map[int]*Liquidity{587: {TypeID: 587, DailyVolume: 1, AvgPrice: ptr(1e6)}}, types, now)
	if tv.Capped != 1 || !near(tv.ValueSell, 1.5e6) || !near(tv.ValueBuy, 1.5e6) || tl[0].Note == "" {
		t.Errorf("thin market cap: %+v", tv)
	}

	// An item that never trades at Jita is valued at the best bid, not the ask.
	iv, _ := ValueContract(&Contract{ContractID: 10, Type: "item_exchange", Price: 1}, []ContractItem{{RecordID: 1, TypeID: 587, Quantity: 1, Included: true}},
		map[int]Quote{587: {Sell: ptr(320e9), Buy: ptr(2e9)}}, map[int]*Liquidity{587: {TypeID: 587}}, types, now)
	if iv.Capped != 1 || !near(iv.ValueSell, 2e9) || iv.TTLDays == nil || *iv.TTLDays != MaxTTLDays {
		t.Errorf("illiquid valuation: %+v", iv)
	}

	// List mode: 2.5M * (1 - 4.87%) - (1.5M + 5000 wanted).
	o := EvaluateContract(c, &v, DefaultContractParams(), false, now)
	want := 2_500_000*(1-0.0487) - 1_505_000
	if o.NetProfit == nil || !near(*o.NetProfit, want) || !near(o.Cost, 1_505_000) {
		t.Fatalf("net %v want %v (cost %v)", o.NetProfit, want, o.Cost)
	}
	// Only the Rifters have a volatility (2%/day over 0.6 days -> 2%): 40K ISK
	// at risk on 80% of the value, scaled to the whole contract = 50K.
	if !near(v.RiskISK, 40_000) || !near(v.RiskCover, 0.8) || o.Profit1Sigma == nil || !near(*o.Profit1Sigma, want-50_000) {
		t.Errorf("risk isk %v cover %v profit@1σ %v", v.RiskISK, v.RiskCover, o.Profit1Sigma)
	}
	for _, tag := range []string{"BPC", "SINGLETON_ITEM", "WANTS_ITEMS", "LOW_CONFIDENCE", "HIGH_MARGIN", "NEEDS_HAULING"} {
		if !hasTag(o.Tags, tag) {
			t.Errorf("missing tag %s in %v", tag, o.Tags)
		}
	}
	if o.Classification != "underpriced" || o.Score <= 0 || o.Score > 100 {
		t.Errorf("classification %s score %v", o.Classification, o.Score)
	}
	// Instant mode sells into buy orders and pays no broker fee.
	o = EvaluateContract(c, &v, ContractParams{Mode: "instant", SalesTaxPct: 0}, false, now)
	if !near(*o.NetProfit, 2_000_000-1_505_000) {
		t.Errorf("instant net %v", *o.NetProfit)
	}
}

func TestInferredUnitPrices(t *testing.T) {
	// 10 Rifters (100 each) + 1000 Tritanium (1 each): market value 2000, asked 1000.
	c := &Contract{ContractID: 1, Type: "item_exchange", Price: 1000}
	items := []ContractItem{{TypeID: 587, Quantity: 10, Included: true}, {TypeID: 34, Quantity: 1000, Included: true}}
	unit := map[int]float64{587: 100, 34: 1}
	v := &ContractValue{ValueSell: 2000, DistinctTypes: 2, ItemsTotal: 2, ItemsPriced: 2}
	got := InferredUnitPrices(c, v, items, unit)
	// Each item carries half the contract value, so both sell at half price.
	if !near(got[587], 50) || !near(got[34], 0.5) {
		t.Fatalf("icw %v", got)
	}
	v.ItemsPriced = 1 // an unpriced item would inflate the others' share
	if InferredUnitPrices(c, v, items, unit) != nil {
		t.Error("partly priced contracts must be skipped")
	}
}

func TestEvaluateCourierAndBait(t *testing.T) {
	now := time.Now()
	j := 10
	c := &Contract{ContractID: 2, Type: "courier", Reward: 30e6, Collateral: 3e9, Volume: 12000, Jumps: &j,
		DateExpired: now.Add(48 * time.Hour).UTC().Format(time.RFC3339)}
	o := EvaluateContract(c, nil, DefaultContractParams(), false, now)
	if o.ISKPerJump == nil || !near(*o.ISKPerJump, 3e6) || !near(*o.ISKPerM3, 2500) || !near(*o.RewardCollPct, 1) {
		t.Fatalf("courier %+v", o)
	}
	if !hasTag(o.Tags, "COURIER_LOW_REWARD") || o.Risk < 28 {
		t.Errorf("courier risk %v tags %v", o.Risk, o.Tags)
	}

	bait := &Contract{ContractID: 3, Type: "item_exchange", Title: "CHEAP firesale!!", Price: 1e6, RegionID: ReferenceRegion,
		DateExpired: now.Add(72 * time.Hour).UTC().Format(time.RFC3339)}
	if o := EvaluateContract(bait, &ContractValue{ValueSell: 100e6, ItemsTotal: 1, ItemsPriced: 1}, DefaultContractParams(), false, now); profitable(&o) {
		t.Error("contracts without trade history must not count as profitable")
	}
	v := &ContractValue{ValueSell: 100e6, ValueBuy: 90e6, ItemsTotal: 1, ItemsPriced: 1, HistoryCover: 1, TTLDays: ptr(0.5)}
	o = EvaluateContract(bait, v, DefaultContractParams(), true, now)
	if !hasTag(o.Tags, "POSSIBLE_BAIT") || !hasTag(o.Tags, "WATCHLIST_ITEM") || !hasTag(o.Tags, "FAST_SELL") || hasTag(o.Tags, "NEEDS_HAULING") {
		t.Errorf("bait tags %v", o.Tags)
	}
	if profitable(&o) && o.Risk < 27 {
		t.Errorf("bait should carry risk, got %v", o.Risk)
	}
}

func hasTag(tags []string, t string) bool {
	for _, x := range tags {
		if x == t {
			return true
		}
	}
	return false
}

func TestContractStoreAndAnalysis(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedContracts(t, db)
	an := NewAnalysis(db)

	n, err := an.RevalueContracts(ctx)
	if err != nil || n != 6 {
		t.Fatalf("revalue: %d %v", n, err)
	}
	if err := an.RecordContractIndex(ctx); err != nil {
		t.Fatal(err)
	}
	ov, err := an.ContractOverview(ctx, DefaultContractParams(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Totals.Active != 7 || ov.Totals.Couriers != 1 || ov.Totals.Indexed != 6 || ov.Totals.PriceIndex == nil {
		t.Fatalf("totals %+v", ov.Totals)
	}
	// Five Rifters at 90% and one at 50% of Jita: index between 50 and 100.
	if pi := *ov.Totals.PriceIndex; pi < 75 || pi > 90 {
		t.Errorf("price index %v", pi)
	}
	if len(ov.Top) == 0 || ov.Top[0].ContractID != 105 {
		t.Errorf("top opportunity: %+v", ov.Top)
	}

	opps, total, err := an.ContractOpportunities(ctx, OpportunityFilter{ContractParams: DefaultContractParams(), Types: []string{"item_exchange"}, MinProfit: 100_000, Sort: "profit"})
	if err != nil || total != 1 || opps[0].ContractID != 105 {
		t.Fatalf("opportunities %d %+v %v", total, opps, err)
	}
	cour, _, _ := an.ContractOpportunities(ctx, OpportunityFilter{ContractParams: DefaultContractParams(), Types: []string{"courier"}})
	if len(cour) != 1 || cour[0].EndName != "Amarr VIII" {
		t.Errorf("courier rows %+v", cour)
	}

	items, err := an.ContractItems(ctx, 0, 0, "", 10)
	if err != nil || len(items) != 1 || items[0].Contracts != 6 || items[0].BestContractID != 105 || items[0].DiscountPct == nil || items[0].MinUnit == nil {
		t.Fatalf("items %+v %v", items, err)
	}
	liq, err := an.ContractLiquidity(ctx, 0, 10)
	if err != nil || len(liq.Rows) != 1 || liq.Rows[0].TTLTypical == nil || liq.Coverage != 1 {
		t.Fatalf("liquidity %+v %v", liq, err)
	}

	d, err := an.ContractDetail(ctx, 105, DefaultContractParams())
	if err != nil || d == nil || len(d.Lines) != 1 || len(d.Curve) == 0 || d.Curve[len(d.Curve)-1].Share < 0.999 {
		t.Fatalf("detail %+v %v", d, err)
	}

	// A contract that disappears before it expires counts as a contract sale.
	later := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	var keep []Contract
	all, _ := db.ActiveContracts(ctx)
	for _, c := range all {
		if c.ContractID != 105 && c.RegionID == ReferenceRegion {
			keep = append(keep, c)
		}
	}
	if _, err := db.UpsertContracts(ctx, ReferenceRegion, keep, later); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkContractsGone(ctx, ReferenceRegion, later); err != nil {
		t.Fatal(err)
	}
	sales, err := db.ContractSales(ctx, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), 0)
	if err != nil || sales[587].Contracts != 1 || sales[587].Units != 1 {
		t.Fatalf("sales %+v %v", sales, err)
	}
	series, err := an.ContractIndexHistory(ctx, 30)
	if err != nil || len(series) != 2 || series[0].RegionID != 0 {
		t.Fatalf("series %+v %v", series, err)
	}
	if n, err := db.PruneContracts(ctx, -1); err != nil || n != 1 {
		t.Errorf("prune %d %v", n, err)
	}
}

// seedContracts stores six Rifter contracts in The Forge (one cheap), one
// courier, plus Jita prices and history for Rifters.
func seedContracts(t *testing.T, db *Database) {
	t.Helper()
	ctx := context.Background()
	day := time.Now().UTC().Format("2006-01-02")
	g := 64
	_ = db.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"})
	_ = db.UpsertMarketGroups(ctx, []MarketGroup{{MarketGroupID: g, Name: "Ships", HasTypes: true}})
	_ = db.UpsertTypeNames(ctx, []Type{{TypeID: 587, Name: "Rifter", MarketGroupID: &g}})
	_ = db.SetRegionSnapshotMeta(ctx, ReferenceRegion, day, 1, 1)
	_ = db.ReplaceSnapshot(ctx, ReferenceHub, day, []Snapshot{{TypeID: 587, SellP5: ptr(1e6), SellMin: ptr(1e6), BuyMax: ptr(9e5), BuyP5: ptr(9e5), SellVolume: 10, BuyVolume: 10}})
	var hist []HistoryRow
	for i := 0; i < 30; i++ {
		hist = append(hist, HistoryRow{Day: time.Now().UTC().AddDate(0, 0, -i).Format("2006-01-02"), Average: 1e6, Highest: 1e6, Lowest: 1e6, Volume: 100})
	}
	_ = db.ReplaceHistory(ctx, ReferenceRegion, 587, hist)
	_ = db.UpsertNames(ctx, []EveName{{ID: 60003760, Name: "Jita IV - Moon 4", Category: "station"}, {ID: 60008494, Name: "Amarr VIII", Category: "station"}})

	exp := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	iss := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	seen := time.Now().UTC().Format(time.RFC3339)
	var rows []Contract
	for i := 0; i < 6; i++ {
		price := 900_000.0
		if i == 5 {
			price = 500_000
		}
		rows = append(rows, Contract{ContractID: int64(100 + i), RegionID: ReferenceRegion, Type: "item_exchange", Price: price,
			StartLocationID: 60003760, DateIssued: iss, DateExpired: exp})
	}
	j := 9
	rows = append(rows, Contract{ContractID: 200, RegionID: ReferenceRegion, Type: "courier", Reward: 10e6, Collateral: 100e6,
		Volume: 1000, StartLocationID: 60003760, EndLocationID: 60008494, DateIssued: iss, DateExpired: exp})
	if n, err := db.UpsertContracts(ctx, ReferenceRegion, rows, seen); err != nil || n != 7 {
		t.Fatalf("upsert %d %v", n, err)
	}
	_ = db.SetContractJumps(ctx, 200, j)
	for i := 0; i < 6; i++ {
		id := int64(100 + i)
		if err := db.ReplaceContractItems(ctx, id, []ContractItem{{RecordID: 1, TypeID: 587, Quantity: 1, Included: true}}); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := db.ContractsNeedingItems(ctx, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending %v %v", pending, err)
	}
}

func TestContractBPCModelledValue(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "bpc.sqlite"))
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
	now := time.Now().UTC()
	seen := now.Format(time.RFC3339)
	c := Contract{ContractID: 777, RegionID: ReferenceRegion, Type: "item_exchange", Title: "BPC deal", Price: 100_000,
		DateIssued: seen, DateExpired: now.Add(48 * time.Hour).Format(time.RFC3339)}
	if _, err := db.UpsertContracts(ctx, ReferenceRegion, []Contract{c}, seen); err != nil {
		t.Fatal(err)
	}
	me, te, runs := 10, 20, 5
	if err := db.ReplaceContractItems(ctx, 777, []ContractItem{
		{RecordID: 1, TypeID: 34, Quantity: 100, Included: true},
		{RecordID: 2, TypeID: 9001, Quantity: 1, Included: true, BPC: true, ME: &me, TE: &te, Runs: &runs},
	}); err != nil {
		t.Fatal(err)
	}
	a := NewAnalysis(db)
	detail, err := a.ContractDetail(ctx, 777, DefaultContractParams())
	if err != nil {
		t.Fatal(err)
	}
	if detail.Value == nil || detail.Value.BPCModelledLines != 1 || detail.Value.BPCModelledTotal <= 0 {
		t.Fatalf("detail value = %+v", detail.Value)
	}
	if detail.Value.ValueSell != 1000 || detail.Value.ValueSellWithBPC != detail.Value.ValueSell+detail.Value.BPCModelledTotal {
		t.Fatalf("canonical value changed or BPC not separate: %+v", detail.Value)
	}
	var bpcLine *ValuedLine
	for i := range detail.Lines {
		if detail.Lines[i].BPC {
			bpcLine = &detail.Lines[i]
		}
	}
	if bpcLine == nil || bpcLine.Priced || bpcLine.BPCModelledValue == nil || *bpcLine.BPCModelledValue <= 0 ||
		bpcLine.BPCModelledConfidence == nil || bpcLine.BPCModelledNote == "" || bpcLine.BPCResearchPremium == nil {
		t.Fatalf("BPC line enrichment = %+v", bpcLine)
	}
	if detail.Opportunity.BPCModelledValue == nil || *detail.Opportunity.BPCModelledValue != detail.Value.BPCModelledTotal ||
		detail.Opportunity.ValueSellWithBPC == nil || *detail.Opportunity.ValueSellWithBPC != detail.Value.ValueSellWithBPC ||
		detail.Opportunity.NetProfitWithBPC == nil || detail.Opportunity.MarginPctWithBPC == nil {
		t.Fatalf("detail opportunity BPC fields = %+v", detail.Opportunity)
	}
	// The canonical net profit still excludes the BPC value.
	if detail.Opportunity.NetProfit == nil || *detail.Opportunity.NetProfit >= *detail.Opportunity.NetProfitWithBPC {
		t.Fatalf("canonical net profit %v vs with BPC %v", detail.Opportunity.NetProfit, detail.Opportunity.NetProfitWithBPC)
	}
	warned := false
	for _, w := range detail.Opportunity.Warnings {
		if strings.Contains(w, "shown separately") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("expected BPC modelled warning, got %v", detail.Opportunity.Warnings)
	}
	opps, total, err := a.ContractOpportunities(ctx, OpportunityFilter{ContractParams: DefaultContractParams(), Limit: 10})
	if err != nil || total != 1 || len(opps) != 1 {
		t.Fatalf("opportunities = %d %+v err %v", total, opps, err)
	}
	o := opps[0]
	if o.ContractID != 777 || o.BPCModelledValue == nil || *o.BPCModelledValue <= 0 ||
		o.ValueSellWithBPC == nil || o.NetProfitWithBPC == nil || o.MarginPctWithBPC == nil {
		t.Fatalf("opportunity BPC fields = %+v", o)
	}
	if o.NetProfit == nil || *o.NetProfit != *detail.Opportunity.NetProfit {
		t.Fatalf("opportunity canonical net profit differed: %v vs %v", o.NetProfit, detail.Opportunity.NetProfit)
	}
}
