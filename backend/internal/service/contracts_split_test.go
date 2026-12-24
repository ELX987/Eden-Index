package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openSplitTestStores(t *testing.T) *Stores {
	t.Helper()
	dir := t.TempDir()
	s, err := OpenStores("sqlite", StoreDSNs{
		Market:    filepath.Join(dir, "market.db"),
		Contracts: filepath.Join(dir, "contracts.db"),
		Industry:  filepath.Join(dir, "industry.db"),
		Combat:    filepath.Join(dir, "combat.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func seedSplitContractMarket(t *testing.T, s *Stores) {
	t.Helper()
	ctx := context.Background()
	day := time.Now().UTC().Format("2006-01-02")
	f := func(v float64) *float64 { return &v }
	group := 64
	if err := s.Market.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertMarketGroups(ctx, []MarketGroup{{MarketGroupID: group, Name: "Ships", HasTypes: true}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertTypeNames(ctx, []Type{{TypeID: 587, Name: "Rifter", MarketGroupID: &group}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.SetRegionSnapshotMeta(ctx, ReferenceRegion, day, 4, 4); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.ReplaceSnapshot(ctx, ReferenceRegion, day, []Snapshot{
		{TypeID: 587, SellP5: f(1e6), SellMin: f(1e6), BuyMax: f(9e5), BuyP5: f(9e5), SellVolume: 10, BuyVolume: 10},
		{TypeID: 34, SellP5: f(10), SellMin: f(10), BuyMax: f(9), BuyP5: f(9), SellVolume: 50000, BuyVolume: 50000},
		{TypeID: 200, SellP5: f(500), SellMin: f(500), BuyMax: f(480), BuyP5: f(480), SellVolume: 50000, BuyVolume: 50000},
	}); err != nil {
		t.Fatal(err)
	}
	var hist []HistoryRow
	for i := 0; i < 30; i++ {
		hist = append(hist, HistoryRow{
			Day:     time.Now().UTC().AddDate(0, 0, -i).Format("2006-01-02"),
			Average: 1e6, Highest: 1e6, Lowest: 1e6, Volume: 100,
		})
	}
	if err := s.Market.ReplaceHistory(ctx, ReferenceRegion, 587, hist); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertNames(ctx, []EveName{{ID: 60003760, Name: "Jita IV - Moon 4", Category: "station", SystemID: 30000142}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertSolarSystems(ctx, []SolarSystem{{
		SystemID: 30000142, Name: "Jita", RegionID: ReferenceRegion, Security: 0.2,
		SecurityBand: "low", Constellation: "Kimotoro", X: 1, Y: 2, Z: 3,
	}}); err != nil {
		t.Fatal(err)
	}
}

func seedSplitIndustryBPC(t *testing.T, s *Stores) {
	t.Helper()
	ctx := context.Background()
	sdeTypes := []SDEType{
		{TypeID: 34, Name: "Tritanium", CategoryID: 4, CategoryName: "Material", GroupName: "Mineral", Published: true, Volume: 0.01, PackagedVolume: 0.01},
		{TypeID: 200, Name: "Gadget", CategoryID: 7, CategoryName: "Module", GroupName: "Shield Booster", MetaGroupID: 2, TechLevel: 2, Published: true, Volume: 5, PackagedVolume: 5},
		{TypeID: 9001, Name: "Gadget Blueprint", CategoryID: 9, GroupName: "Blueprint", Published: true},
	}
	recipes := []RecipeRecord{{
		RecipeID: 1, BlueprintTypeID: 9001, Activity: "manufacturing", OutputTypeID: 200,
		OutputQuantity: 1, Probability: 1, BaseTimeSeconds: 600, MaxRuns: 300, SDEVersion: "test",
		Inputs: []RecipeInputRecord{{MaterialTypeID: 34, BaseQuantity: 20, ConsumptionClass: "material"}},
	}}
	if err := s.Industry.ReplaceSDE(ctx, SDEImport{Build: "split-test", Source: "fixture"}, sdeTypes, recipes); err != nil {
		t.Fatal(err)
	}
	if err := s.Industry.ReplaceIndustrySystemIndex(ctx, []IndustrySystemIndex{{
		SystemID: 30000142, Activity: "manufacturing", CostIndex: 0.01, FetchedAt: "2026-12-19T00:00:00Z",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpdateTypePrices(ctx, map[int][2]float64{34: {10, 10}, 200: {400, 400}}); err != nil {
		t.Fatal(err)
	}
}

func seedSplitContracts(t *testing.T, s *Stores) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	issued := now.Add(-time.Hour).Format(time.RFC3339)
	expires := now.Add(72 * time.Hour).Format(time.RFC3339)
	seen := now.Format(time.RFC3339)
	rows := []Contract{
		{ContractID: 101, RegionID: ReferenceRegion, Type: "item_exchange", Price: 900_000,
			StartLocationID: 60003760, EndLocationID: 60003760, DateIssued: issued, DateExpired: expires},
		{ContractID: 777, RegionID: ReferenceRegion, Type: "item_exchange", Title: "BPC deal", Price: 100_000,
			StartLocationID: 60003760, EndLocationID: 60003760, DateIssued: issued, DateExpired: expires},
	}
	if n, err := s.Contracts.UpsertContracts(ctx, ReferenceRegion, rows, seen); err != nil || n != len(rows) {
		t.Fatalf("upsert contracts = %d, %v", n, err)
	}
	if err := s.Contracts.ReplaceContractItems(ctx, 101, []ContractItem{{RecordID: 1, TypeID: 587, Quantity: 1, Included: true}}); err != nil {
		t.Fatal(err)
	}
	me, te, runs := 10, 20, 5
	if err := s.Contracts.ReplaceContractItems(ctx, 777, []ContractItem{
		{RecordID: 1, TypeID: 34, Quantity: 100, Included: true},
		{RecordID: 2, TypeID: 9001, Quantity: 1, Included: true, BPC: true, ME: &me, TE: &te, Runs: &runs},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSplitContractsAnalysis(t *testing.T) {
	ctx := context.Background()
	s := openSplitTestStores(t)
	seedSplitContractMarket(t, s)
	seedSplitIndustryBPC(t, s)
	seedSplitContracts(t, s)
	an := NewAnalysisWithStores(s)

	n, err := an.RevalueContracts(ctx)
	if err != nil || n != 2 {
		t.Fatalf("revalue = %d, %v", n, err)
	}
	if v, err := s.Contracts.GetContractValue(ctx, 101); err != nil || v == nil || v.ValueSell <= 0 {
		t.Fatalf("stored contract value = %+v, %v", v, err)
	}
	if err := an.RecordContractIndex(ctx); err != nil {
		t.Fatal(err)
	}

	detail, err := an.ContractDetail(ctx, 101, DefaultContractParams())
	if err != nil || detail == nil || detail.Value == nil || len(detail.Lines) != 1 {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	if detail.Value.ValueSell <= 0 || detail.Value.ItemsPriced != 1 || detail.Lines[0].Name != "Rifter" {
		t.Fatalf("detail value = %+v line=%+v", detail.Value, detail.Lines[0])
	}
	if detail.Lines[0].TTLDays == nil {
		t.Fatalf("expected liquidity from Market history: %+v", detail.Lines[0])
	}
	if detail.Opportunity.StartName != "Jita IV - Moon 4" {
		t.Fatalf("start name = %q", detail.Opportunity.StartName)
	}

	bpc, err := an.ContractDetail(ctx, 777, DefaultContractParams())
	if err != nil || bpc == nil || bpc.Value == nil {
		t.Fatalf("bpc detail = %+v, %v", bpc, err)
	}
	if bpc.Value.BPCs != 1 || bpc.Value.BPCModelledLines != 1 || bpc.Value.BPCModelledTotal <= 0 {
		t.Fatalf("bpc value = %+v", bpc.Value)
	}
	if bpc.Value.ValueSell != 1000 || bpc.Value.ValueSellWithBPC != bpc.Value.ValueSell+bpc.Value.BPCModelledTotal {
		t.Fatalf("bpc canonical value = %+v", bpc.Value)
	}
	if bpc.Opportunity.BPCModelledValue == nil || *bpc.Opportunity.BPCModelledValue != bpc.Value.BPCModelledTotal {
		t.Fatalf("bpc opportunity = %+v", bpc.Opportunity)
	}

	opps, total, err := an.ContractOpportunities(ctx, OpportunityFilter{
		ContractParams: DefaultContractParams(), Types: []string{"item_exchange"}, Limit: 10,
	})
	if err != nil || total != 2 || len(opps) != 2 {
		t.Fatalf("opportunities = %d %+v, %v", total, opps, err)
	}

	ov, err := an.ContractOverview(ctx, DefaultContractParams(), 0)
	if err != nil || ov.Totals.Active != 2 || ov.LastScan == "" {
		t.Fatalf("overview = %+v, %v", ov, err)
	}

	items, err := an.ContractItems(ctx, 0, 0, "", 10)
	if err != nil || len(items) == 0 {
		t.Fatalf("contract items = %+v, %v", items, err)
	}
	foundRifter := false
	for _, it := range items {
		if it.TypeID == 587 {
			foundRifter = true
			if it.Contracts != 1 {
				t.Fatalf("rifter contracts = %d", it.Contracts)
			}
		}
	}
	if !foundRifter {
		t.Fatalf("contract items missing Rifter: %+v", items)
	}

	series, err := an.ContractIndexHistory(ctx, 30)
	if err != nil || len(series) == 0 {
		t.Fatalf("index history = %+v, %v", series, err)
	}

	stats, err := s.Contracts.ContractSystemsSince(ctx, time.Now().UTC().AddDate(0, 0, -vulnerabilityWindowDays).Format("2006-01-02"))
	if err != nil || stats[30000142].Contracts != 2 {
		t.Fatalf("contract systems = %+v, %v", stats, err)
	}
}

func TestSplitVulnerabilityAcrossHandles(t *testing.T) {
	ctx := context.Background()
	s := openSplitTestStores(t)
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	if err := s.Market.UpsertRegion(ctx, Region{RegionID: ReferenceRegion, Name: "The Forge", SpaceClass: "Empire"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertSolarSystems(ctx, []SolarSystem{{
		SystemID: 30000142, Name: "Jita", RegionID: ReferenceRegion, Security: 0.2,
		SecurityBand: "low", Constellation: "Kimotoro", X: 1, Y: 2, Z: 3,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertNames(ctx, []EveName{{ID: 60003760, Name: "Jita IV - Moon 4", Category: "station", SystemID: 30000142}}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		metric string
		value  float64
	}{
		{"kills", 120},
		{"isk_lost", 1e10},
	} {
		if _, err := s.Market.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value)
			VALUES ('battles', ?, ?, ?, ?)`, today, "03:00 | Jita | The Forge | Low Sec", row.metric, row.value); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		metric string
		value  float64
	}{
		{"trade_value", 1e12},
		{"produced_value", 1e12},
		{"destroyed_value", 1e11},
		{"npc_bounties", 1e9},
	} {
		if _, err := s.Market.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value)
			VALUES ('region_figures', ?, ?, ?, ?)`, month, "The Forge", row.metric, row.value); err != nil {
			t.Fatal(err)
		}
	}
	issued := now.Add(-time.Hour).Format(time.RFC3339)
	if _, err := s.Contracts.UpsertContracts(ctx, ReferenceRegion, []Contract{{
		ContractID: 1, RegionID: ReferenceRegion, Type: "item_exchange", Price: 1e9, Reward: 5e8,
		StartLocationID: 60003760, EndLocationID: 60003760, DateIssued: issued, DateExpired: now.Add(24 * time.Hour).Format(time.RFC3339),
	}}, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}

	an := NewAnalysisWithStores(s)
	ids, err := an.SystemsWithThreatActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hasSystem := false
	for _, id := range ids {
		if id == 30000142 {
			hasSystem = true
			break
		}
	}
	if !hasSystem {
		t.Fatalf("SystemsWithThreatActivity = %v, want 30000142", ids)
	}

	in, err := an.loadVulnerabilityInputs(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if in.battles["Jita"].Kills != 120 {
		t.Fatalf("battles = %+v", in.battles)
	}
	if in.contracts[30000142].Contracts != 1 {
		t.Fatalf("contracts = %+v", in.contracts)
	}

	sv, err := an.ComputeSystemVulnerability(ctx, 30000142)
	if err != nil {
		t.Fatal(err)
	}
	if got := sv.Metrics["sourceCount"]; got != 3 {
		t.Fatalf("sourceCount = %v, want 3", got)
	}
	if sv.Confidence != 100 || sv.Tier == "" || sv.Score < 0 || sv.Score > 100 {
		t.Fatalf("vulnerability = %+v", sv)
	}
	if err := an.UpsertSystemVulnerability(ctx, sv); err != nil {
		t.Fatal(err)
	}
	stored, err := s.Market.SystemVulnerabilityByID(ctx, 30000142)
	if err != nil || stored.Tier != sv.Tier {
		t.Fatalf("stored vulnerability = %+v, %v", stored, err)
	}
}
