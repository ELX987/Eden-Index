package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestCombatSplitStoresRoutingAndNoRollupImport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dsns := StoreDSNs{
		Market:    filepath.Join(dir, "market.db"),
		Contracts: filepath.Join(dir, "contracts.db"),
		Industry:  filepath.Join(dir, "industry.db"),
		Combat:    filepath.Join(dir, "combat.db"),
	}
	s, err := OpenStores("sqlite", dsns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	month := now.Format("2006-01")
	monthDay := month + "-01"
	battleAt := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC)
	if battleAt.After(now) {
		battleAt = now.Add(-time.Minute)
	}

	// Reference rows are seeded through synced writers so the Combat database
	// receives local copies of regions, systems, names, types and SDE metadata.
	for _, r := range []Region{
		{RegionID: 10000060, Name: "Delve", SpaceClass: "Null Sec"},
		{RegionID: 10000043, Name: "Domain", SpaceClass: "Empire"},
	} {
		if err := s.Market.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Market.SetRegionSnapshotMeta(ctx, 10000060, day, 100, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.SetRegionSnapshotMeta(ctx, 10000043, day, 100, 10); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertSolarSystems(ctx, []SolarSystem{
		{SystemID: 30001000, Name: "Delve Hub", RegionID: 10000060, Security: 0.0, SecurityBand: "null", Constellation: "Delve Const"},
		{SystemID: 30002187, Name: "Amarr", RegionID: 10000043, Security: 0.9, SecurityBand: "high", Constellation: "Domain"},
	}); err != nil {
		t.Fatal(err)
	}
	groupID := 1857
	if err := s.Market.UpsertTypeNames(ctx, []Type{
		{TypeID: 1003, Name: "Naglfar", MarketGroupID: &groupID},
		{TypeID: 1001, Name: "Rifter", MarketGroupID: &groupID},
		{TypeID: 34, Name: "Tritanium", MarketGroupID: &groupID},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Market.UpsertNames(ctx, []EveName{
		{ID: 701, Name: "Split Victim", Category: "character"},
		{ID: 702, Name: "Split Corp", Category: "corporation"},
		{ID: 703, Name: "Split Alliance", Category: "alliance"},
		{ID: 704, Name: "Split Victim Two", Category: "character"},
		{ID: 801, Name: "Split Attacker", Category: "character"},
		{ID: 802, Name: "Attacker Corp", Category: "corporation"},
	}); err != nil {
		t.Fatal(err)
	}
	sdeTypes := []SDEType{
		{TypeID: 1003, Name: "Naglfar", GroupID: 30, GroupName: "Dreadnought", CategoryID: 6, CategoryName: "Ship", PortionSize: 1, Published: true},
		{TypeID: 1001, Name: "Rifter", GroupID: 25, GroupName: "Frigate", CategoryID: 6, CategoryName: "Ship", PortionSize: 1, Published: true},
		{TypeID: 34, Name: "Tritanium", GroupID: 18, GroupName: "Mineral", CategoryID: 4, CategoryName: "Material", PortionSize: 1, Published: true, BasePrice: 5},
	}
	if err := s.Industry.ReplaceSDE(ctx, SDEImport{Build: "split-test", Source: "fixture", TypeCount: len(sdeTypes)}, sdeTypes, nil); err != nil {
		t.Fatal(err)
	}

	// Market-owned tables live on the Market database only.
	if err := s.Market.ReplaceSnapshot(ctx, 10000060, day, []Snapshot{
		{TypeID: 1003, SellMin: ptr(2e9), SellP5: ptr(2e9), SellVolume: 10, BuyVolume: 5},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Market.exec(ctx, `INSERT INTO snapshot_monthly (region_id, type_id, month, sell_p5, days)
		VALUES (10000060, 34, ?, 5, 10)`, month); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Market.exec(ctx, `INSERT INTO market_history (region_id, type_id, day, average, highest, lowest, volume, order_count, outlier)
		VALUES (10000043, 34, ?, 6, 7, 5, 1000, 10, 0)`, day); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		dataset, k, metric string
		value              float64
	}{
		{"region_figures", "Delve", "trade_value", 300e9},
		{"region_figures", "Delve", "produced_value", 1000e9},
	} {
		if _, err := s.Market.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value) VALUES (?,?,?,?,?)`,
			r.dataset, monthDay, r.k, r.metric, r.value); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 6; i++ {
		sampleDay := now.AddDate(0, 0, -i).Format("2006-01-02")
		if _, err := s.Market.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value) VALUES
			('battles', ?, '03:00 | Delve Hub | Delve | Null Sec', 'isk_destroyed', ?)`,
			sampleDay, float64(i)*1e8); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Market.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value) VALUES
		('kills_region', ?, 'Delve', 'kills', 100),
		('kills_region', ?, 'Delve', 'isk_destroyed', 7e9),
		('kills_region', ?, 'Domain', 'kills', 50),
		('kills_region', ?, 'Domain', 'isk_destroyed', 3e9)`, day, day, day, day); err != nil {
		t.Fatal(err)
	}

	c := NewCombatWithStores(s)
	if err := c.UpsertInsurancePrices(ctx, []InsurancePrice{
		{TypeID: 1003, Level: "basic", Cost: 1e6, Payout: 1e9},
		{TypeID: 1003, Level: "platinum", Cost: 2e6, Payout: 2e9},
	}, now); err != nil {
		t.Fatal(err)
	}

	km1 := KillmailInput{
		KillmailID: 9101, OccurredAt: battleAt, SystemID: 30001000, VictimCharacterID: 701,
		VictimCorporationID: 702, VictimAllianceID: 703, VictimShipTypeID: 1003,
		Attackers: []AttackerInput{{CharacterID: 801, CorporationID: 802, ShipTypeID: 1001}},
		Items:     []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 10, Flag: 1}},
	}
	km2 := KillmailInput{
		KillmailID: 9102, OccurredAt: battleAt.Add(3 * time.Minute), SystemID: 30001000,
		VictimCharacterID: 704, VictimShipTypeID: 1003,
		Attackers: []AttackerInput{{CharacterID: 801, CorporationID: 802, ShipTypeID: 1001}},
		Items:     []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 10, Flag: 1}},
	}
	res, err := c.ImportKillmailsNoRollup(ctx, ImportRequest{
		Source: "manual", ExplicitBattle: true, Killmails: []KillmailInput{km1, km2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.BattleIDs) != 1 || res.KillmailCount != 2 || res.NewKillmails != 2 {
		t.Fatalf("import result = %+v", res)
	}
	bid := res.BattleIDs[0]

	// No-rollup import must not populate combat_region_daily.
	var rollupRows int
	if err := s.Combat.queryRow(ctx, `SELECT COUNT(*) FROM combat_region_daily`).Scan(&rollupRows); err != nil || rollupRows != 0 {
		t.Errorf("combat_region_daily rows after no-rollup import = %d err=%v, want 0", rollupRows, err)
	}

	const perKill = 2e9 + 10*5
	const total = 2 * perKill
	detail, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if !near(detail.Battle.DestroyedISK, total) || !near(detail.Valuation.DestroyedISK, total) {
		t.Errorf("valued destroyed = battle %.2f valuation %.2f, want %.2f", detail.Battle.DestroyedISK, detail.Valuation.DestroyedISK, total)
	}
	if detail.Valuation.MarketBasis != "regional_snapshot_p5" {
		t.Errorf("market basis = %q, want regional_snapshot_p5", detail.Valuation.MarketBasis)
	}
	if !near(detail.Valuation.InsuranceBasicISK, 2e9) || !near(detail.Valuation.InsuranceExpectedISK, 2e9) ||
		!near(detail.Valuation.InsuranceMaxISK, 4e9) {
		t.Errorf("insurance basic/expected/max = %.0f/%.0f/%.0f", detail.Valuation.InsuranceBasicISK,
			detail.Valuation.InsuranceExpectedISK, detail.Valuation.InsuranceMaxISK)
	}
	if len(detail.Killmails) != 2 {
		t.Fatalf("killmails = %d, want 2", len(detail.Killmails))
	}
	kmDetail := detail.Killmails[0]
	basisByType := map[int]string{}
	for _, it := range kmDetail.Items {
		basisByType[it.TypeID] = it.ValueBasis
	}
	if basisByType[1003] != "regional_snapshot_p5" || basisByType[34] != "regional_monthly_p5" {
		t.Errorf("item bases = %+v, want hull snapshot and item monthly", basisByType)
	}
	if kmDetail.VictimShipClass != "capital" || kmDetail.VictimShipName != "Naglfar" ||
		kmDetail.VictimCharacterName != "Split Victim" || kmDetail.VictimCorporationName != "Split Corp" {
		t.Errorf("victim metadata = name=%q corp=%q ship=%q class=%q", kmDetail.VictimCharacterName,
			kmDetail.VictimCorporationName, kmDetail.VictimShipName, kmDetail.VictimShipClass)
	}
	if len(kmDetail.Attackers) != 1 || kmDetail.Attackers[0].CharacterName != "Split Attacker" {
		t.Errorf("attackers = %+v", kmDetail.Attackers)
	}

	if err := c.RunBaselineRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	var sampleN int
	var sourceMix string
	if err := s.Combat.queryRow(ctx, `SELECT sample_n, source_mix FROM combat_baselines WHERE region_id=10000060 AND window_days=90`).
		Scan(&sampleN, &sourceMix); err != nil {
		t.Fatal(err)
	}
	if sampleN != 7 || sourceMix != "mer_battles+imported" {
		t.Errorf("stored baseline = %d %q, want 7 mer_battles+imported", sampleN, sourceMix)
	}

	rollup, err := c.RunRollup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rollup.Rows < 2 || rollup.ImportedKills != 2 || rollup.MERKills != 150 {
		t.Errorf("rollup result = %+v, want rows>=2 imported=2 mer=150", rollup)
	}
	var rowKills, rowImpKills int
	var rowMerKills, rowMerISK float64
	var rowCoverage string
	if err := s.Combat.queryRow(ctx, `SELECT kills, imported_kills, mer_kills, mer_isk_destroyed, source_coverage
		FROM combat_region_daily WHERE region_id=10000060 AND day=?`, day).
		Scan(&rowKills, &rowImpKills, &rowMerKills, &rowMerISK, &rowCoverage); err != nil {
		t.Fatal(err)
	}
	if rowKills != 2 || rowImpKills != 2 || !near(rowMerKills, 100) || !near(rowMerISK, 7e9) || rowCoverage != "imported+mer" {
		t.Errorf("Delve rollup row kills=%d imported=%d merKills=%.0f merISK=%.0f coverage=%q",
			rowKills, rowImpKills, rowMerKills, rowMerISK, rowCoverage)
	}
	var domainCoverage string
	if err := s.Combat.queryRow(ctx, `SELECT source_coverage FROM combat_region_daily WHERE region_id=10000043 AND day=?`, day).
		Scan(&domainCoverage); err != nil || domainCoverage != "mer" {
		t.Errorf("Domain rollup coverage = %q err=%v, want mer", domainCoverage, err)
	}

	region, err := c.RegionCombatSummary(ctx, 10000060, 30)
	if err != nil {
		t.Fatal(err)
	}
	if region.RegionName != "Delve" || region.Summary.Battles != 1 || region.Summary.Kills != 2 ||
		!near(region.Summary.DestroyedISK, total) || region.Summary.CapitalLosses != 2 ||
		!near(region.Summary.MERKills, 100) || !near(region.Summary.MERISKDestroyed, 7e9) {
		t.Errorf("region summary = %+v", region.Summary)
	}
	if region.Baseline.SampleN != 7 || region.Baseline.SourceMix != "mer_battles+imported" {
		t.Errorf("region baseline = %+v", region.Baseline)
	}
	if !near(region.Context.TradeDailyISK, 10e9) || !near(region.Context.MonthlyProducedValue, 1000e9) ||
		region.Context.TradeSource != "mer_region_figures" || region.Context.ProductionSource != "mer_region_figures" {
		t.Errorf("Delve region context = %+v", region.Context)
	}
	if len(region.Series) != 1 || region.Series[0].SourceCoverage != "imported+mer" {
		t.Errorf("region series = %+v", region.Series)
	}
	if len(region.Systems) != 1 || region.Systems[0].SystemName != "Delve Hub" || region.Systems[0].Kills != 2 {
		t.Errorf("region systems = %+v", region.Systems)
	}
	if len(region.TopHulls) != 1 || region.TopHulls[0].TypeID != 1003 || region.TopHulls[0].ShipClass != "capital" ||
		region.TopHulls[0].Losses != 2 {
		t.Errorf("region hulls = %+v", region.TopHulls)
	}
	if len(region.Battles) != 1 || !region.Sources.Imported || !region.Sources.MER {
		t.Errorf("region battles/sources = %+v / %+v", region.Battles, region.Sources)
	}

	// Domain has no MER region_figures trade value, so trade context falls back
	// to the Market database's market_history table.
	domain, err := c.RegionCombatSummary(ctx, 10000043, 30)
	if err != nil {
		t.Fatal(err)
	}
	if domain.RegionName != "Domain" || domain.Context.TradeSource != "market_history_30d" ||
		!near(domain.Context.TradeDailyISK, 200) {
		t.Errorf("Domain context trade source=%.0f/%q region=%q", domain.Context.TradeDailyISK,
			domain.Context.TradeSource, domain.RegionName)
	}
	if !near(domain.Summary.MERKills, 50) || !near(domain.Summary.MERISKDestroyed, 3e9) {
		t.Errorf("Domain summary = %+v", domain.Summary)
	}

	sys, err := c.SystemCombatSummary(ctx, 30001000, 90)
	if err != nil {
		t.Fatal(err)
	}
	if sys.SystemName != "Delve Hub" || sys.RegionName != "Delve" || sys.Summary.Battles != 1 ||
		sys.Summary.Kills != 2 || !near(sys.Summary.DestroyedISK, total) || len(sys.Battles) != 1 ||
		len(sys.RecentKillmails) != 2 || len(sys.TopHulls) != 1 {
		t.Errorf("system summary = %+v", sys)
	}

	over, err := c.Overview(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if over.Totals.Battles != 1 || over.Totals.Kills != 2 || !near(over.Totals.DestroyedISK, total) ||
		over.Totals.RegionsWithBattles != 1 || len(over.RecentBattles) != 1 ||
		len(over.TopRegions) != 1 || over.TopRegions[0].RegionID != 10000060 ||
		over.Insurance.Types != 1 || over.Rollup.Rows < 2 {
		t.Errorf("overview = %+v", over)
	}

	if err := s.Market.ReplaceSnapshot(ctx, 10000060, day, []Snapshot{
		{TypeID: 1003, SellMin: ptr(3e9), SellP5: ptr(3e9), SellVolume: 10, BuyVolume: 5},
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := c.RevalueBattle(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	const revalPerKill = 3e9 + 10*5
	if !near(updated.Valuation.DestroyedISK, 2*revalPerKill) {
		t.Errorf("revalued destroyed = %.2f, want %.2f", updated.Valuation.DestroyedISK, 2*revalPerKill)
	}
	if len(updated.ValuationHistory) != 2 || updated.ValuationHistory[0].ID <= updated.ValuationHistory[1].ID {
		t.Errorf("valuation history = %+v", updated.ValuationHistory)
	}
	if updated.Impact.BaselineSample != 7 || updated.Impact.BaselineSource != "mer_battles+imported" {
		t.Errorf("revalued impact baseline sample=%d source=%q", updated.Impact.BaselineSample, updated.Impact.BaselineSource)
	}

	// Combat domain tables must never exist on the Market database; market
	// tables must never exist on the Combat database.
	for _, table := range TablesForDomain(DomainCombat) {
		exists, err := s.Market.tableExists(ctx, table)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Errorf("Market database unexpectedly contains combat table %s", table)
		}
	}
	for _, table := range []string{"market_snapshots", "snapshot_monthly", "market_history", "mer_series"} {
		exists, err := s.Combat.tableExists(ctx, table)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Errorf("Combat database unexpectedly contains market table %s", table)
		}
	}
}
