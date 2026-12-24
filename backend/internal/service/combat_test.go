package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newCombatTestDB(t *testing.T) (*Database, *Combat) {
	t.Helper()
	ctx := context.Background()
	db, err := NewDatabase("sqlite", filepath.Join(t.TempDir(), "combat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, r := range []Region{
		{RegionID: 10000002, Name: "The Forge", SpaceClass: "Empire"},
		{RegionID: 10000043, Name: "Domain", SpaceClass: "Empire"},
		{RegionID: 10000060, Name: "Delve", SpaceClass: "Null Sec"},
	} {
		if err := db.UpsertRegion(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.exec(ctx, `UPDATE regions SET active_orders=100 WHERE region_id IN (10000002,10000043)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.exec(ctx, `INSERT INTO solar_systems (system_id, name, region_id, security, security_band, constellation) VALUES
		(30000142, 'Jita', 10000002, 0.95, 'high', 'Kimotoro'),
		(30002187, 'Amarr', 10000043, 0.9, 'high', 'Domain'),
		(30001000, 'Delve Hub', 10000060, 0.0, 'null', 'Delve Const'),
		(30002000, 'Delve Two', 10000060, 0.0, 'null', 'Delve Const')`); err != nil {
		t.Fatal(err)
	}
	typeSeed := []struct {
		id               int
		name, group, cat string
		catID            int
		base             float64
	}{
		{1001, "Rifter", "Frigate", "Ship", 6, 0},
		{1002, "Drake", "Battlecruiser", "Ship", 6, 0},
		{1003, "Naglfar", "Dreadnought", "Ship", 6, 0},
		{1004, "Avatar", "Titan", "Ship", 6, 0},
		{1005, "Keepstar", "Citadel", "Structure", 65, 0},
		{1006, "Occator", "Deep Space Transport", "Ship", 6, 0},
		{1007, "Charon", "Freighter", "Ship", 6, 0},
		{1008, "Abaddon", "Battleship", "Ship", 6, 0},
		{1009, "Stabber", "Cruiser", "Ship", 6, 0},
		{1010, "Thrasher", "Destroyer", "Ship", 6, 0},
		{34, "Tritanium", "Mineral", "Material", 4, 5},
		{35, "Module A", "Module", "Module", 7, 0},
		{36, "Module B", "Module", "Module", 7, 0},
		{37, "Module C", "Module", "Module", 7, 3},
	}
	for _, tt := range typeSeed {
		if _, err := db.exec(ctx, `INSERT INTO sde_types (type_id, name, group_name, category_name, category_id, base_price)
			VALUES (?,?,?,?,?,?)`, tt.id, tt.name, tt.group, tt.cat, tt.catID, tt.base); err != nil {
			t.Fatal(err)
		}
		if _, err := db.exec(ctx, `INSERT INTO types (type_id, name, average_price, adjusted_price) VALUES (?,?,0,0)`, tt.id, tt.name); err != nil {
			t.Fatal(err)
		}
	}
	return db, NewCombat(db)
}

func setTypePrices(t *testing.T, db *Database, id int, avg, adj float64) {
	t.Helper()
	if _, err := db.exec(context.Background(), `UPDATE types SET average_price=?, adjusted_price=? WHERE type_id=?`, avg, adj, id); err != nil {
		t.Fatal(err)
	}
}

func seedSnapshot(t *testing.T, db *Database, region int, day string, prices map[int]float64) {
	t.Helper()
	rows := make([]Snapshot, 0, len(prices))
	for id, price := range prices {
		rows = append(rows, Snapshot{TypeID: id, SellMin: ptr(price), SellP5: ptr(price), SellVolume: 100, BuyVolume: 100})
	}
	if err := db.ReplaceSnapshot(context.Background(), region, day, rows); err != nil {
		t.Fatal(err)
	}
}

func TestClassifyShipClass(t *testing.T) {
	cases := []struct {
		catID      int
		cat, group string
		want       string
	}{
		{65, "Structure", "Citadel", "structure"},
		{7, "Ship", "Upwell Structure", "structure"},
		{7, "Deployable", "Mobile Tractor Unit", "structure"},
		{6, "Ship", "Titan", "supercapital"},
		{6, "Ship", "Supercarrier", "supercapital"},
		{6, "Ship", "Dreadnought", "capital"},
		{6, "Ship", "Lancer Dreadnought", "capital"},
		{6, "Ship", "Force Auxiliary", "capital"},
		{6, "Ship", "Jump Freighter", "freighter"},
		{6, "Ship", "Freighter", "freighter"},
		{6, "Ship", "Deep Space Transport", "industrial"},
		{6, "Ship", "Mining Barge", "industrial"},
		{6, "Ship", "Hauler", "industrial"},
		{6, "Ship", "Battleship", "battleship"},
		{6, "Ship", "Battlecruiser", "battlecruiser"},
		{6, "Ship", "Cruiser", "cruiser"},
		{6, "Ship", "Destroyer", "destroyer"},
		{6, "Ship", "Frigate", "frigate"},
		{6, "Ship", "Unknown Thing", "other"},
	}
	for _, tc := range cases {
		if got := ClassifyShipClass(tc.catID, tc.cat, tc.group); got != tc.want {
			t.Errorf("class(%d,%q,%q)=%q want %q", tc.catID, tc.cat, tc.group, got, tc.want)
		}
	}
}

func mkKM(id int64, at time.Time, sys int, vChar, vCorp, vAll int64, ship int, attackers ...AttackerInput) KillmailInput {
	return KillmailInput{
		KillmailID: id, OccurredAt: at, SystemID: sys, VictimCharacterID: vChar,
		VictimCorporationID: vCorp, VictimAllianceID: vAll, VictimShipTypeID: ship, Attackers: attackers,
	}
}

func attacker(charID int64) AttackerInput {
	return AttackerInput{CharacterID: charID, ShipTypeID: 1001}
}

func TestBuildBattleGroups(t *testing.T) {
	t0 := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	k1 := mkKM(1, t0, 30000142, 1, 0, 0, 1001, attacker(2))
	k2 := mkKM(2, t0.Add(10*time.Minute), 30000142, 3, 0, 0, 1001, attacker(2))
	k3 := mkKM(3, t0.Add(26*time.Minute), 30000142, 4, 0, 0, 1001, attacker(5))
	for i := range []int{0, 1, 2} {
		_ = i
	}
	k1.DestroyedISK, k2.DestroyedISK, k3.DestroyedISK = 60e6, 60e6, 60e6
	groups := BuildBattleGroups([]KillmailInput{k3, k1, k2}, BattleGroupOptions{})
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d: %+v", len(groups), groups)
	}
	if len(groups[0].Killmails) != 2 || groups[0].Killmails[0].KillmailID != 1 || groups[0].Killmails[1].KillmailID != 2 {
		t.Fatalf("first group = %+v", groups[0].Killmails)
	}
	if groups[0].IsSkirmish {
		t.Error("2-kill 120M group should not be skirmish")
	}
	if len(groups[1].Killmails) != 1 || !groups[1].IsSkirmish {
		t.Errorf("second group should be a 1-kill skirmish: %+v", groups[1])
	}
	if groups[0].Method != "participant_component" || groups[0].Confidence != 70 {
		t.Errorf("method/confidence = %s/%v", groups[0].Method, groups[0].Confidence)
	}

	// Component split: A+C connected through attacker 11, B separate.
	a := mkKM(10, t0, 30000142, 10, 0, 0, 1001, attacker(11))
	b := mkKM(11, t0.Add(2*time.Minute), 30000142, 20, 0, 0, 1001, attacker(21))
	c := mkKM(12, t0.Add(4*time.Minute), 30000142, 30, 0, 0, 1001, attacker(11))
	groups = BuildBattleGroups([]KillmailInput{c, b, a}, BattleGroupOptions{})
	if len(groups) != 2 {
		t.Fatalf("component split expected 2 groups, got %d", len(groups))
	}
	if len(groups[0].Killmails) != 2 || groups[0].Killmails[0].KillmailID != 10 || groups[0].Killmails[1].KillmailID != 12 {
		t.Errorf("component A+C = %+v", groups[0].Killmails)
	}
	if len(groups[1].Killmails) != 1 || groups[1].Killmails[0].KillmailID != 11 || !groups[1].IsSkirmish {
		t.Errorf("isolated component B = %+v", groups[1])
	}

	// Isolated victim (no attackers) forms its own group.
	iso := mkKM(20, t0.Add(3*time.Minute), 30000142, 40, 0, 0, 1001)
	groups = BuildBattleGroups([]KillmailInput{a, c, iso}, BattleGroupOptions{MinKills: 2})
	if len(groups) != 2 {
		t.Fatalf("isolated victim expected 2 groups, got %d", len(groups))
	}

	// Skirmish threshold by count and by value, and scope propagation.
	low1 := mkKM(30, t0, 30000142, 50, 0, 0, 1001, attacker(51))
	low2 := mkKM(31, t0.Add(time.Minute), 30000142, 52, 0, 0, 1001, attacker(51))
	low1.DestroyedISK, low2.DestroyedISK = 10e6, 10e6
	groups = BuildBattleGroups([]KillmailInput{low1, low2}, BattleGroupOptions{Scope: "region"})
	if len(groups) != 1 || !groups[0].IsSkirmish || groups[0].Scope != "region" {
		t.Errorf("20M 2-kill group should be skirmish: %+v", groups)
	}
	low1.DestroyedISK, low2.DestroyedISK = 60e6, 60e6
	groups = BuildBattleGroups([]KillmailInput{low1, low2}, BattleGroupOptions{})
	if len(groups) != 1 || groups[0].IsSkirmish {
		t.Errorf("120M 2-kill group should not be skirmish: %+v", groups)
	}
}

func TestValuationCascade(t *testing.T) {
	ctx := context.Background()
	db, c := newCombatTestDB(t)
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	month := now.Format("2006-01")
	battleAt := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	if battleAt.After(now) {
		battleAt = now.Add(-time.Minute)
	}
	setTypePrices(t, db, 34, 5, 0) // ccp_average
	setTypePrices(t, db, 36, 0, 7) // ccp_adjusted
	// type 37 uses sde base_price 3 (base_price_estimate)
	seedSnapshot(t, db, 10000043, day, map[int]float64{35: 10000}) // Domain regional snapshot
	seedSnapshot(t, db, 10000002, day, map[int]float64{1004: 1e9}) // Forge snapshot for Battle 2
	if _, err := db.exec(ctx, `INSERT INTO snapshot_monthly (region_id, type_id, month, sell_p5, days) VALUES
		(10000043, 1002, ?, 40000000, 10), (10000002, 1001, ?, 800000, 10)`, month, month); err != nil {
		t.Fatal(err)
	}
	if err := c.UpsertInsurancePrices(ctx, []InsurancePrice{
		{TypeID: 1002, Level: "basic", Cost: 1000000, Payout: 10e6},
		{TypeID: 1002, Level: "platinum", Cost: 2000000, Payout: 40e6},
		{TypeID: 1004, Level: "basic", Cost: 1000000, Payout: 100e6},
		{TypeID: 1004, Level: "platinum", Cost: 2000000, Payout: 400e6},
		{TypeID: 1001, Level: "basic", Cost: 100000, Payout: 200000},
		{TypeID: 1001, Level: "platinum", Cost: 200000, Payout: 800000},
	}, now); err != nil {
		t.Fatal(err)
	}
	km := KillmailInput{
		KillmailID: 5001, OccurredAt: battleAt, SystemID: 30002187, VictimCharacterID: 11,
		VictimCorporationID: 12, VictimAllianceID: 13, VictimShipTypeID: 1002,
		Attackers: []AttackerInput{{CharacterID: 21, ShipTypeID: 1001}},
		Items: []ItemInput{
			{ItemTypeID: 1002, QuantityDestroyed: 1, Flag: 0}, // duplicate hull should be skipped
			{ItemTypeID: 35, QuantityDestroyed: 2, QuantityDropped: 1, Flag: 1},
			{ItemTypeID: 34, QuantityDestroyed: 100, Flag: 1},
			{ItemTypeID: 36, QuantityDropped: 1, Flag: 1},
			{ItemTypeID: 37, QuantityDestroyed: 1, Flag: 1},
			{ItemTypeID: 999, QuantityDestroyed: 4, Flag: 1},
		},
	}
	res, err := c.ImportKillmails(ctx, ImportRequest{
		Source: "manual", Title: "Valuation Cascade", ExplicitBattle: true,
		Killmails: []KillmailInput{km},
		Names:     map[int]string{11: "Victim Pilot", 21: "Attacker Pilot"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.BattleIDs) != 1 {
		t.Fatalf("battle ids %v", res.BattleIDs)
	}
	bid := res.BattleIDs[0]
	detail, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Battle.Title != "Valuation Cascade" {
		t.Errorf("title = %q", detail.Battle.Title)
	}
	kmDetail := detail.Killmails[0]
	const wantDestroyed = 40e6 + 2*10000 + 100*5 + 3
	const wantDropped = 10000.0 + 7
	const wantGross = wantDestroyed + wantDropped
	if !near(kmDetail.DestroyedISK, wantDestroyed) {
		t.Errorf("destroyed = %.2f want %.2f", kmDetail.DestroyedISK, wantDestroyed)
	}
	if !near(kmDetail.DroppedISK, wantDropped) {
		t.Errorf("dropped = %.2f want %.2f", kmDetail.DroppedISK, wantDropped)
	}
	if !near(kmDetail.GrossLossISK, wantGross) || !near(kmDetail.InsuranceEstISK, 20e6) {
		t.Errorf("gross/insurance = %.2f / %.2f", kmDetail.GrossLossISK, kmDetail.InsuranceEstISK)
	}
	if !near(kmDetail.NetLossISK, wantGross-20e6) {
		t.Errorf("net = %.2f want %.2f", kmDetail.NetLossISK, wantGross-20e6)
	}
	// Coverage 106/110 and weighted confidence 5955/110.
	if !near(kmDetail.PriceCoverage, 106.0/110.0) {
		t.Errorf("coverage = %v want %v", kmDetail.PriceCoverage, 106.0/110.0)
	}
	if !near(kmDetail.Confidence, 5955.0/110.0) {
		t.Errorf("confidence = %v want %v", kmDetail.Confidence, 5955.0/110.0)
	}
	if len(kmDetail.Items) != 6 {
		t.Fatalf("items = %d, want 6: %+v", len(kmDetail.Items), kmDetail.Items)
	}
	hull := kmDetail.Items[0]
	if !hull.IsHull || hull.ItemIndex != 0 || hull.TypeID != 1002 || !near(hull.UnitValue, 40e6) || hull.ValueBasis != "regional_monthly_p5" || hull.Confidence != 85 {
		t.Errorf("hull item = %+v", hull)
	}
	basisByType := map[int]KillmailItemDetail{}
	for _, it := range kmDetail.Items {
		basisByType[it.TypeID] = it
	}
	if it := basisByType[35]; it.ValueBasis != "regional_snapshot_p5" || it.Confidence != 100 || !near(it.UnitValue, 10000) {
		t.Errorf("item35 = %+v", it)
	}
	if it := basisByType[34]; it.ValueBasis != "ccp_average" || it.Confidence != 55 || !near(it.UnitValue, 5) {
		t.Errorf("item34 = %+v", it)
	}
	if it := basisByType[36]; it.ValueBasis != "ccp_adjusted" || it.Confidence != 45 || !near(it.UnitValue, 7) {
		t.Errorf("item36 = %+v", it)
	}
	if it := basisByType[37]; it.ValueBasis != "base_price_estimate" || it.Confidence != 25 || !near(it.UnitValue, 3) {
		t.Errorf("item37 = %+v", it)
	}
	if it := basisByType[999]; it.ValueBasis != "unpriced" || it.Confidence != 0 || it.UnitValue != 0 {
		t.Errorf("unpriced = %+v", it)
	}
	// Hull duplicate skipped: only one 1002 line.
	hullLines := 0
	for _, it := range kmDetail.Items {
		if it.TypeID == 1002 {
			hullLines++
		}
	}
	if hullLines != 1 {
		t.Errorf("duplicate hull lines = %d", hullLines)
	}
	val := detail.Valuation
	if !near(val.DestroyedISK, wantDestroyed) || !near(val.GrossLossISK, wantGross) ||
		!near(val.InsuranceBasicISK, 10e6) || !near(val.InsuranceExpectedISK, 20e6) || !near(val.InsuranceMaxISK, 40e6) ||
		!near(val.ReplacementDemandISK, wantDestroyed) {
		t.Errorf("valuation = %+v", val)
	}
	if val.MarketBasis != "regional_monthly_p5" {
		t.Errorf("market_basis = %s", val.MarketBasis)
	}
	if !near(val.Coverage, 106.0/110.0) {
		t.Errorf("val coverage = %v", val.Coverage)
	}
	if val.Breakdown.CoveragePct <= 96 || val.Breakdown.CoveragePct >= 97 {
		t.Errorf("coverage pct = %v", val.Breakdown.CoveragePct)
	}
	basisShareSum := 0.0
	basisISKSum := 0.0
	for _, b := range val.Breakdown.BasisMix {
		basisShareSum += b.SharePct
		basisISKSum += b.ISK
	}
	if math.Abs(basisShareSum-100) > 0.1 || !near(basisISKSum, wantGross) {
		t.Errorf("basis mix shares=%.2f isk=%.2f: %+v", basisShareSum, basisISKSum, val.Breakdown.BasisMix)
	}
	if val.Breakdown.Insurance.AssumedLevelProbability != 0.5 {
		t.Errorf("insurance probability = %v", val.Breakdown.Insurance.AssumedLevelProbability)
	}
	if len(val.Breakdown.TopItems) == 0 || val.Breakdown.TopItems[0].TypeID != 1002 || !near(val.Breakdown.TopItems[0].ISK, 40e6) {
		t.Errorf("top items = %+v", val.Breakdown.TopItems)
	}
	// Battle 2: Forge snapshot fallback for a Titan with no Domain data.
	res2, err := c.ImportKillmails(ctx, ImportRequest{
		Source: "manual", ExplicitBattle: true,
		Killmails: []KillmailInput{{
			KillmailID: 5002, OccurredAt: battleAt, SystemID: 30002187, VictimCharacterID: 31,
			VictimShipTypeID: 1004, Attackers: []AttackerInput{{CharacterID: 21, ShipTypeID: 1001}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := c.GetBattleDetail(ctx, res2.BattleIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if d2.Valuation.MarketBasis != "forge_snapshot_p5" || !near(d2.Valuation.DestroyedISK, 1e9) ||
		d2.Valuation.Confidence != 70 || !near(d2.Valuation.InsuranceExpectedISK, 200e6) {
		t.Errorf("battle2 valuation = %+v", d2.Valuation)
	}
	// Battle 3: Forge monthly fallback.
	res3, err := c.ImportKillmails(ctx, ImportRequest{
		Source: "manual", ExplicitBattle: true,
		Killmails: []KillmailInput{{
			KillmailID: 5003, OccurredAt: battleAt, SystemID: 30002187, VictimCharacterID: 32,
			VictimShipTypeID: 1001, Attackers: []AttackerInput{{CharacterID: 21, ShipTypeID: 1001}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d3, err := c.GetBattleDetail(ctx, res3.BattleIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if d3.Valuation.MarketBasis != "forge_monthly_p5" || !near(d3.Valuation.DestroyedISK, 800000) ||
		d3.Valuation.Confidence != 70 {
		t.Errorf("battle3 valuation = %+v", d3.Valuation)
	}

	// Revalue creates a new valuation version and picks up a price change.
	if _, err := db.exec(ctx, `UPDATE snapshot_monthly SET sell_p5=45000000 WHERE region_id=10000043 AND type_id=1002 AND month=?`, month); err != nil {
		t.Fatal(err)
	}
	updated, err := c.RevalueBattle(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if !near(updated.Valuation.DestroyedISK, 45e6+2*10000+100*5+3) {
		t.Errorf("revalued destroyed = %.2f", updated.Valuation.DestroyedISK)
	}
	if len(updated.ValuationHistory) != 2 {
		t.Errorf("valuation history len = %d, want 2", len(updated.ValuationHistory))
	}
	if updated.ValuationHistory[0].ID <= updated.ValuationHistory[1].ID {
		t.Errorf("valuation history not newest first: %+v", updated.ValuationHistory)
	}
	if !near(updated.Battle.ReplacementDemandISK, updated.Valuation.DestroyedISK) {
		t.Errorf("battle replacement not updated: %+v", updated.Battle)
	}
}

func TestImportDedupeMergeAndParticipants(t *testing.T) {
	ctx := context.Background()
	db, c := newCombatTestDB(t)
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	t0 := now.Add(-2 * time.Hour).Truncate(time.Second)
	seedSnapshot(t, db, 10000002, day, map[int]float64{1001: 30e6, 34: 4})
	if err := c.UpsertInsurancePrices(ctx, []InsurancePrice{
		{TypeID: 1001, Level: "basic", Cost: 1e6, Payout: 10e6},
		{TypeID: 1001, Level: "platinum", Cost: 2e6, Payout: 40e6},
	}, now); err != nil {
		t.Fatal(err)
	}
	names := map[int]string{
		100: "Victim One", 4: "Victim Two", 200: "Corp A", 400: "Corp B",
		300: "Alliance X", 2: "Attacker Two", 3: "Attacker Three", 5: "Attacker Five",
	}
	k1 := KillmailInput{
		KillmailID: 6001, OccurredAt: t0, SystemID: 30000142, VictimCharacterID: 100,
		VictimCorporationID: 200, VictimAllianceID: 300, VictimShipTypeID: 1001,
		Attackers: []AttackerInput{
			{CharacterID: 2, CorporationID: 200, AllianceID: 300, ShipTypeID: 1001, FinalBlow: true},
			{CharacterID: 3, CorporationID: 400, AllianceID: 300, ShipTypeID: 1008},
		},
		Items: []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 100, Flag: 1}},
	}
	k2 := KillmailInput{
		KillmailID: 6002, OccurredAt: t0.Add(5 * time.Minute), SystemID: 30000142, VictimCharacterID: 4,
		VictimCorporationID: 400, VictimAllianceID: 300, VictimShipTypeID: 1001,
		Attackers: []AttackerInput{
			{CharacterID: 2, CorporationID: 200, AllianceID: 300, ShipTypeID: 1001},
			{CharacterID: 5, ShipTypeID: 1001},
		},
		Items: []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 100, Flag: 1}},
	}
	res, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", Killmails: []KillmailInput{k1, k2}, Names: names})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.BattleIDs) != 1 || res.KillmailCount != 2 || res.NewKillmails != 2 {
		t.Fatalf("import result = %+v", res)
	}
	bid := res.BattleIDs[0]
	detail, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	const perKill = 30e6 + 400
	const total = 2 * perKill
	if detail.Battle.KillmailCount != 2 || !near(detail.Battle.DestroyedISK, total) || !near(detail.Battle.GrossLossISK, total) {
		t.Errorf("battle aggregates = %+v", detail.Battle)
	}
	if detail.Battle.GroupingMethod != "participant_component" || detail.Battle.GroupingConfidence != 70 {
		t.Errorf("grouping = %s/%v", detail.Battle.GroupingMethod, detail.Battle.GroupingConfidence)
	}
	if detail.Battle.IsSkirmish {
		t.Errorf("60M battlegroup should not be a skirmish")
	}
	if !strings.Contains(detail.Battle.Title, "Jita") || detail.Battle.SystemName != "Jita" ||
		detail.Battle.RegionName != "The Forge" || detail.Battle.SecurityBand != "high" ||
		detail.Battle.Constellation != "Kimotoro" {
		t.Errorf("battle metadata = %+v", detail.Battle)
	}
	// Participants: shared kill credit, deduplicated entities per killmail.
	part := map[string]BattleParticipant{}
	for _, p := range detail.Participants {
		part[p.Role+":"+p.EntityType+":"+itoa64(p.EntityID)] = p
	}
	ch2 := part["attacker:character:2"]
	if ch2.Kills != 2 || !near(ch2.ISKDestroyed, total) || ch2.Name != "Attacker Two" {
		t.Errorf("char2 attacker = %+v", ch2)
	}
	all300Att := part["attacker:alliance:300"]
	if all300Att.Kills != 2 || !near(all300Att.ISKDestroyed, total) {
		t.Errorf("alliance attacker = %+v", all300Att)
	}
	all300Vic := part["victim:alliance:300"]
	if all300Vic.Losses != 2 || !near(all300Vic.ISKLost, total) {
		t.Errorf("alliance victim = %+v", all300Vic)
	}
	corp200Vic := part["victim:corporation:200"]
	if corp200Vic.Losses != 1 || !near(corp200Vic.ISKLost, perKill) {
		t.Errorf("corp200 victim = %+v", corp200Vic)
	}
	corp200Att := part["attacker:corporation:200"]
	if corp200Att.Kills != 2 || !near(corp200Att.ISKDestroyed, total) {
		t.Errorf("corp200 attacker = %+v", corp200Att)
	}
	vic100 := part["victim:character:100"]
	if vic100.Losses != 1 || !near(vic100.ISKLost, perKill) || vic100.Name != "Victim One" {
		t.Errorf("victim100 = %+v", vic100)
	}
	if len(vic100.Ships) != 1 || vic100.Ships[0].TypeID != 1001 || vic100.Ships[0].Name != "Rifter" {
		t.Errorf("victim ships = %+v", vic100.Ships)
	}
	if len(detail.Killmails) != 2 || len(detail.Killmails[0].Attackers) != 2 ||
		detail.Killmails[0].Attackers[0].CharacterName != "Attacker Two" {
		t.Errorf("killmail attackers = %+v", detail.Killmails[0].Attackers)
	}
	if detail.Killmails[0].VictimShipClass != "frigate" || detail.Killmails[0].VictimShipName != "Rifter" {
		t.Errorf("victim ship metadata = %+v", detail.Killmails[0])
	}
	if len(detail.Timeline) != 2 || len(detail.ShipBreakdown) != 1 || detail.ShipBreakdown[0].Losses != 2 {
		t.Errorf("timeline/ship breakdown = %+v / %+v", detail.Timeline, detail.ShipBreakdown)
	}

	// Re-import identical killmails: same battle, no double count.
	resAgain, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", Killmails: []KillmailInput{k1, k2}, Names: names})
	if err != nil {
		t.Fatal(err)
	}
	if len(resAgain.BattleIDs) != 1 || resAgain.BattleIDs[0] != bid || resAgain.NewKillmails != 0 {
		t.Errorf("re-import result = %+v", resAgain)
	}
	again, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if again.Battle.KillmailCount != 2 || !near(again.Battle.DestroyedISK, total) {
		t.Errorf("re-import double counted: %+v", again.Battle)
	}
	// Overlapping import: existing k1 + new k3 attaches k3 to the same battle.
	k3 := KillmailInput{
		KillmailID: 6003, OccurredAt: t0.Add(8 * time.Minute), SystemID: 30000142, VictimCharacterID: 4,
		VictimCorporationID: 400, VictimAllianceID: 300, VictimShipTypeID: 1001,
		Attackers: []AttackerInput{{CharacterID: 2, CorporationID: 200, AllianceID: 300, ShipTypeID: 1001}},
		Items:     []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 100, Flag: 1}},
	}
	resOverlap, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", Killmails: []KillmailInput{k1, k3}, Names: names})
	if err != nil {
		t.Fatal(err)
	}
	if len(resOverlap.BattleIDs) != 1 || resOverlap.BattleIDs[0] != bid || resOverlap.NewKillmails != 1 {
		t.Errorf("overlap result = %+v", resOverlap)
	}
	overlap, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if overlap.Battle.KillmailCount != 3 || !near(overlap.Battle.DestroyedISK, 3*perKill) {
		t.Errorf("overlap aggregates = %+v", overlap.Battle)
	}
	foundAddAudit := false
	for _, a := range toAnySlice(overlap.Provenance["merge_audit"]) {
		m, ok := a.(map[string]any)
		if ok && m["action"] == "add_killmails" {
			foundAddAudit = true
		}
	}
	if !foundAddAudit {
		t.Errorf("expected add_killmails merge audit in provenance: %+v", overlap.Provenance)
	}

	// Create two separate battles, then merge them with an explicit overlapping import.
	other1 := mkKM(7001, t0.Add(6*time.Hour), 30000142, 900, 0, 0, 1001, attacker(901))
	other1.Items = []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 100, Flag: 1}}
	other2 := mkKM(7002, t0.Add(12*time.Hour), 30000142, 910, 0, 0, 1001, attacker(911))
	other2.Items = []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 100, Flag: 1}}
	r1, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", Killmails: []KillmailInput{other1}})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", Killmails: []KillmailInput{other2}})
	if err != nil {
		t.Fatal(err)
	}
	if r1.BattleIDs[0] == r2.BattleIDs[0] {
		t.Fatalf("expected distinct battles")
	}
	target, merged := r1.BattleIDs[0], r2.BattleIDs[0]
	if merged < target {
		target, merged = merged, target
	}
	rMerge, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", ExplicitBattle: true, Killmails: []KillmailInput{other1, other2}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rMerge.BattleIDs) != 1 || rMerge.BattleIDs[0] != target || len(rMerge.MergedInto) != 1 || rMerge.MergedInto[0] != merged {
		t.Errorf("merge result = %+v (target=%d merged=%d)", rMerge, target, merged)
	}
	if _, err := c.GetBattleDetail(ctx, merged); !errors.Is(err, ErrNotFound) {
		t.Errorf("merged battle should be gone, err=%v", err)
	}
	mergedDetail, err := c.GetBattleDetail(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if mergedDetail.Battle.KillmailCount != 2 || !near(mergedDetail.Battle.DestroyedISK, 2*perKill) {
		t.Errorf("merged aggregates = %+v", mergedDetail.Battle)
	}
	if mergedDetail.Battle.GroupingMethod != "explicit" || mergedDetail.Battle.GroupingConfidence != 100 {
		t.Errorf("merged grouping = %s/%v", mergedDetail.Battle.GroupingMethod, mergedDetail.Battle.GroupingConfidence)
	}
	foundMergeAudit := false
	for _, a := range toAnySlice(mergedDetail.Provenance["merge_audit"]) {
		m, ok := a.(map[string]any)
		if ok && m["action"] == "merge_battles" {
			foundMergeAudit = true
		}
	}
	if !foundMergeAudit {
		t.Errorf("expected merge_battles audit: %+v", mergedDetail.Provenance)
	}
	// Row count in battle_killmails must stay deduplicated.
	var kmRows int
	if err := db.queryRow(ctx, `SELECT COUNT(*) FROM battle_killmails WHERE killmail_id IN (7001,7002)`).Scan(&kmRows); err != nil || kmRows != 2 {
		t.Errorf("killmail rows = %d err=%v", kmRows, err)
	}
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestManualImportJobsAndPayloads(t *testing.T) {
	ctx := context.Background()
	db, c := newCombatTestDB(t)
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	seedSnapshot(t, db, 10000002, day, map[int]float64{1001: 30e6, 34: 4})
	if err := c.UpsertInsurancePrices(ctx, []InsurancePrice{
		{TypeID: 1001, Level: "basic", Cost: 1e6, Payout: 10e6},
		{TypeID: 1001, Level: "platinum", Cost: 2e6, Payout: 40e6},
	}, now); err != nil {
		t.Fatal(err)
	}
	kt := now.Add(-30 * time.Minute).Truncate(time.Second).Format(time.RFC3339)
	p1 := map[string]any{
		"killmail_id": 8001, "killmail_hash": strings.Repeat("a", 64), "killmail_time": kt,
		"solar_system_id": 30000142,
		"victim": map[string]any{
			"character_id": 501, "corporation_id": 502, "alliance_id": 503, "ship_type_id": 1001,
			"items": []map[string]any{{"item_type_id": 34, "quantity_destroyed": 100, "flag": 1, "singleton": 0}},
		},
		"attackers": []map[string]any{{"character_id": 601, "corporation_id": 502, "ship_type_id": 1001, "final_blow": true, "damage_done": 1000}},
	}
	p2 := map[string]any{
		"killmail_id": 8002, "killmail_time": kt,
		"solar_system_id": 30000142,
		"victim":          map[string]any{"character_id": 504, "ship_type_id": 1001},
		"attackers":       []map[string]any{{"character_id": 601, "ship_type_id": 1001}},
	}
	raw1, _ := json.Marshal(p1)
	raw2, _ := json.Marshal(p2)
	req := ImportJobRequest{
		Source: "manual", Group: true, Title: "Manual Job",
		KillmailPayloads: []json.RawMessage{raw1, raw2},
		IdempotencyKey:   "job-key-1",
	}
	if err := validateImportJobRequest(&ImportJobRequest{}, 2000); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("empty import request should fail validation: %v", err)
	}
	job, err := c.CreateImportJob(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(job.JobID) != 32 || job.Status != "queued" || len(job.Warnings) != 0 {
		t.Errorf("job = %+v", job)
	}
	// Idempotency returns the same job.
	dup, err := c.CreateImportJob(ctx, req)
	if err != nil || dup.JobID != job.JobID {
		t.Errorf("idempotent job = %+v err=%v", dup, err)
	}
	pending, err := c.ListPendingImportJobs(ctx, 10)
	if err != nil || len(pending) != 1 || pending[0].JobID != job.JobID || len(pending[0].Request.KillmailPayloads) != 2 {
		t.Fatalf("pending = %+v err=%v", pending, err)
	}
	if err := c.ProcessManualImportJob(ctx, job.JobID); err != nil {
		t.Fatal(err)
	}
	done, err := c.GetImportJob(ctx, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != "completed" || done.KillmailCount != 2 || done.ResultBattleID <= 0 ||
		done.StartedAt == "" || done.FinishedAt == "" || done.Error != "" {
		t.Errorf("completed job = %+v", done)
	}
	if _, err := c.GetBattleDetail(ctx, done.ResultBattleID); err != nil {
		t.Errorf("result battle: %v", err)
	}
	// Duplicate processing is a no-op.
	if err := c.ProcessManualImportJob(ctx, job.JobID); err != nil {
		t.Errorf("repeat process: %v", err)
	}

	// Reference-only job fails with a clear ingestion-worker message.
	refJob, err := c.CreateImportJob(ctx, ImportJobRequest{Source: "zkill", Reference: "https://zkillboard.com/related/30000142/"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.ProcessManualImportJob(ctx, refJob.JobID)
	if err == nil || !strings.Contains(err.Error(), "ingestion worker") {
		t.Errorf("reference job err = %v", err)
	}
	failed, _ := c.GetImportJob(ctx, refJob.JobID)
	if failed.Status != "failed" || !strings.Contains(failed.Error, "ingestion worker") || failed.FinishedAt == "" {
		t.Errorf("failed job = %+v", failed)
	}

	// CSV job with one row and JSON items/attackers.
	csvText := "killmail_id,occurred_at,system_id,region_id,victim_character_id,victim_ship_type_id,items_json,attackers_json\n" +
		"8010," + kt + `,30000142,10000002,700,1001,"[{""item_type_id"":34,""quantity_destroyed"":10,""flag"":1}]","[{""character_id"":601,""ship_type_id"":1001}]"` + "\n"
	csvJob, err := c.CreateImportJob(ctx, ImportJobRequest{Source: "manual-csv", CSV: csvText})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ProcessManualImportJob(ctx, csvJob.JobID); err != nil {
		t.Fatal(err)
	}
	csvDone, _ := c.GetImportJob(ctx, csvJob.JobID)
	if csvDone.Status != "completed" || csvDone.KillmailCount != 1 || csvDone.ResultBattleID <= 0 {
		t.Errorf("csv job = %+v", csvDone)
	}
	badCSVJob, err := c.CreateImportJob(ctx, ImportJobRequest{Source: "manual-csv", CSV: "killmail_id,occurred_at\n1,bad\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ProcessManualImportJob(ctx, badCSVJob.JobID); err == nil {
		t.Error("malformed csv should fail")
	}
	badDone, _ := c.GetImportJob(ctx, badCSVJob.JobID)
	if badDone.Status != "failed" || badDone.Error == "" {
		t.Errorf("bad csv job = %+v", badDone)
	}

	// Raw payload gzip+base64 roundtrip and pruning.
	body := []byte(`{"hello":"world"}`)
	expires := now.Add(time.Hour)
	if err := c.SaveRawPayload(ctx, "manual", "ref-1", "", body, expires); err != nil {
		t.Fatal(err)
	}
	var b64 string
	var size int
	if err := db.queryRow(ctx, `SELECT body_b64, size_bytes FROM combat_raw_payloads WHERE ref='ref-1'`).Scan(&b64, &size); err != nil {
		t.Fatal(err)
	}
	if size != len(body) {
		t.Errorf("raw size = %d", size)
	}
	compressed, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	_ = zr.Close()
	if !bytes.Equal(got, body) {
		t.Errorf("raw payload roundtrip = %q", got)
	}
	// Prune after expiry and after the 7-day job retention window.
	if err := c.PruneCombatRawPayloads(ctx, now.Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var rawCount int
	if err := db.queryRow(ctx, `SELECT COUNT(*) FROM combat_raw_payloads`).Scan(&rawCount); err != nil || rawCount != 0 {
		t.Errorf("raw payloads after prune = %d err=%v", rawCount, err)
	}
	if _, err := c.GetImportJob(ctx, job.JobID); !errors.Is(err, ErrNotFound) {
		t.Errorf("old completed job should be pruned, err=%v", err)
	}
}

func TestImpactBaselinesRollupsAndViews(t *testing.T) {
	ctx := context.Background()
	db, c := newCombatTestDB(t)
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	battleAt := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC)
	if battleAt.After(now) {
		battleAt = now.Add(-time.Minute)
	}
	seedSnapshot(t, db, 10000060, day, map[int]float64{1003: 2e9, 34: 4})
	if err := c.UpsertInsurancePrices(ctx, []InsurancePrice{
		{TypeID: 1003, Level: "basic", Cost: 1e6, Payout: 100e9},
		{TypeID: 1003, Level: "platinum", Cost: 2e6, Payout: 400e9},
	}, now); err != nil {
		t.Fatal(err)
	}
	// MER region figures (latest month row) and battles baseline samples.
	monthDay := now.Format("2006-01") + "-01"
	if _, err := db.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value) VALUES
		('region_figures', ?, 'Delve', 'trade_value', 300e9),
		('region_figures', ?, 'Delve', 'produced_value', 1000e9)`, monthDay, monthDay); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		sampleDay := now.AddDate(0, 0, -i).Format("2006-01-02")
		if _, err := db.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value) VALUES
			('battles', ?, '03:00 | Delve Hub | Delve | Null Sec', 'isk_destroyed', ?)`, sampleDay, float64(i)*1e8); err != nil {
			t.Fatal(err)
		}
	}
	// MER kills_region: Delve merges with today's imported kills; Domain is MER-only.
	if _, err := db.exec(ctx, `INSERT INTO mer_series (dataset, day, k, metric, value) VALUES
		('kills_region', ?, 'Delve', 'kills', 100),
		('kills_region', ?, 'Delve', 'isk_destroyed', 7e9),
		('kills_region', ?, 'Domain', 'kills', 50),
		('kills_region', ?, 'Domain', 'isk_destroyed', 3e9)`, day, day, day, day); err != nil {
		t.Fatal(err)
	}
	km1 := KillmailInput{
		KillmailID: 9001, OccurredAt: battleAt, SystemID: 30001000, VictimCharacterID: 701,
		VictimCorporationID: 702, VictimAllianceID: 703, VictimShipTypeID: 1003,
		Attackers: []AttackerInput{{CharacterID: 801, CorporationID: 802, ShipTypeID: 1001}},
		Items:     []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 10, Flag: 1}},
	}
	km2 := KillmailInput{
		KillmailID: 9002, OccurredAt: battleAt.Add(3 * time.Minute), SystemID: 30001000,
		VictimCharacterID: 704, VictimShipTypeID: 1003,
		Attackers: []AttackerInput{{CharacterID: 801, CorporationID: 802, ShipTypeID: 1001}},
		Items:     []ItemInput{{ItemTypeID: 34, QuantityDestroyed: 10, Flag: 1}},
	}
	res, err := c.ImportKillmails(ctx, ImportRequest{Source: "manual", ExplicitBattle: true, Killmails: []KillmailInput{km1, km2}})
	if err != nil {
		t.Fatal(err)
	}
	bid := res.BattleIDs[0]
	const perKill = 2e9 + 40
	const total = 2 * perKill
	detail, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if !near(detail.Battle.DestroyedISK, total) || detail.Battle.IsSkirmish {
		t.Errorf("battle = %+v", detail.Battle)
	}
	imp := detail.Impact
	if imp.ImpactScore < 0 || imp.ImpactScore > 100 || imp.Confidence < 0 || imp.Confidence > 100 {
		t.Errorf("impact out of bounds: %+v", imp)
	}
	wantScale := clamp01(math.Log10(1+total) / math.Log10(1+combatImpactScaleCapISK))
	if !near(imp.ScaleScore, wantScale) {
		t.Errorf("scale = %v want %v", imp.ScaleScore, wantScale)
	}
	if imp.BaselineSample != 7 {
		t.Errorf("lazy baseline sample = %d want 7", imp.BaselineSample)
	}
	if !strings.Contains(imp.BaselineSource, "mer_battles+imported") {
		t.Errorf("lazy baseline source = %s", imp.BaselineSource)
	}
	if imp.RarityPct < 99 {
		t.Errorf("rarity pct = %v, want near 100 for max sample", imp.RarityPct)
	}
	if !near(imp.TradeAbsorptionPct, 4e9/70e9*100) {
		t.Errorf("trade absorption pct = %v want %v", imp.TradeAbsorptionPct, 4e9/70e9*100)
	}
	if !near(imp.ProductionPct, 4e9/1000e9*100) {
		t.Errorf("production pct = %v want %v", imp.ProductionPct, 4e9/1000e9*100)
	}
	if imp.StrategicShare != 1 {
		t.Errorf("strategic share = %v, want 1", imp.StrategicShare)
	}
	if !near(imp.TempoScore, 0.25) {
		t.Errorf("tempo score = %v, want 0.25", imp.TempoScore)
	}
	wantImpact := 100 * (0.25*imp.ScaleScore + 0.25*(imp.RarityPct/100) + 0.15*imp.AbsorptionScore +
		0.10*imp.ProductionScore + 0.15*imp.StrategicShare + 0.10*imp.TempoScore)
	if !near(imp.ImpactScore, clampF(wantImpact, 0, 100)) {
		t.Errorf("impact score = %v want %v", imp.ImpactScore, wantImpact)
	}
	if !near(imp.Confidence, 80) {
		t.Errorf("impact confidence = %v want 80", imp.Confidence)
	}
	if imp.Components["weights"] == nil || imp.Components["inputs"] == nil {
		t.Errorf("components missing: %+v", imp.Components)
	}

	if err := c.RunBaselineRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	var sampleN int
	var sourceMix string
	if err := db.queryRow(ctx, `SELECT sample_n, source_mix FROM combat_baselines WHERE region_id=10000060 AND window_days=90`).
		Scan(&sampleN, &sourceMix); err != nil {
		t.Fatal(err)
	}
	if sampleN != 7 || sourceMix != "mer_battles+imported" {
		t.Errorf("stored baseline = %d %q", sampleN, sourceMix)
	}
	var b180 int
	if err := db.queryRow(ctx, `SELECT sample_n FROM combat_baselines WHERE region_id=0 AND window_days=180`).Scan(&b180); err != nil || b180 != 7 {
		t.Errorf("global 180 baseline = %d err=%v", b180, err)
	}
	// Stored baseline is used after revalue.
	revalued, err := c.RevalueBattle(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if revalued.Impact.BaselineSource != "mer_battles+imported" || revalued.Impact.BaselineSample != 7 {
		t.Errorf("stored baseline source = %s sample=%d", revalued.Impact.BaselineSource, revalued.Impact.BaselineSample)
	}
	if !near(revalued.Impact.RarityPct, 100) {
		t.Errorf("stored rarity = %v", revalued.Impact.RarityPct)
	}

	rollup, err := c.RunRollup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rollup.Rows < 2 || rollup.ImportedKills != 2 || rollup.MERKills != 150 {
		t.Errorf("rollup result = %+v", rollup)
	}
	var rowKills, rowImpKills int
	var rowMerKills float64
	var rowMerISK float64
	var coverage string
	if err := db.queryRow(ctx, `SELECT kills, imported_kills, mer_kills, mer_isk_destroyed, source_coverage
		FROM combat_region_daily WHERE region_id=10000060 AND day=?`, day).Scan(&rowKills, &rowImpKills, &rowMerKills, &rowMerISK, &coverage); err != nil {
		t.Fatal(err)
	}
	if rowKills != 2 || rowImpKills != 2 || !near(rowMerKills, 100) || !near(rowMerISK, 7e9) || coverage != "imported+mer" {
		t.Errorf("merged rollup row kills=%d imp=%d merKills=%.0f merISK=%.0f coverage=%s", rowKills, rowImpKills, rowMerKills, rowMerISK, coverage)
	}
	var domainCoverage string
	if err := db.queryRow(ctx, `SELECT source_coverage FROM combat_region_daily WHERE region_id=10000043 AND day=?`, day).Scan(&domainCoverage); err != nil || domainCoverage != "mer" {
		t.Errorf("domain coverage = %q err=%v", domainCoverage, err)
	}

	region, err := c.RegionCombatSummary(ctx, 10000060, 30)
	if err != nil {
		t.Fatal(err)
	}
	if region.RegionName != "Delve" || region.Summary.Battles != 1 || region.Summary.Kills != 2 ||
		!near(region.Summary.DestroyedISK, total) || region.Summary.CapitalLosses != 2 ||
		!near(region.Summary.ReplacementDemandISK, total) || region.Summary.MERKills != 100 ||
		!near(region.Summary.MERISKDestroyed, 7e9) {
		t.Errorf("region summary = %+v", region.Summary)
	}
	if region.Baseline.SampleN != 7 || region.Baseline.SourceMix != "mer_battles+imported" {
		t.Errorf("region baseline = %+v", region.Baseline)
	}
	if !near(region.Context.TradeDailyISK, 10e9) || !near(region.Context.MonthlyProducedValue, 1000e9) ||
		region.Context.TradeSource != "mer_region_figures" || region.Context.ProductionSource != "mer_region_figures" {
		t.Errorf("region context = %+v", region.Context)
	}
	if !near(region.Context.TradeAbsorptionPct, 4e9/70e9*100) || !near(region.Context.ProductionPressurePct, 4e9/1000e9*100) {
		t.Errorf("region percentages = %+v", region.Context)
	}
	if len(region.Series) != 1 || region.Series[0].SourceCoverage != "imported+mer" {
		t.Errorf("region series = %+v", region.Series)
	}
	if len(region.Systems) != 1 || region.Systems[0].SystemName != "Delve Hub" || region.Systems[0].Kills != 2 {
		t.Errorf("region systems = %+v", region.Systems)
	}
	if len(region.TopHulls) != 1 || region.TopHulls[0].TypeID != 1003 || region.TopHulls[0].ShipClass != "capital" || region.TopHulls[0].Losses != 2 {
		t.Errorf("region hulls = %+v", region.TopHulls)
	}
	if len(region.Battles) != 1 || !region.Sources.Imported || !region.Sources.MER {
		t.Errorf("region battles/sources = %+v / %+v", region.Battles, region.Sources)
	}

	list, err := c.ListBattles(ctx, BattleFilter{RegionID: 10000060})
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 1 || list.Count != 1 || !near(list.Summary.DestroyedISK, total) || list.Summary.Battles != 1 {
		t.Errorf("list = %+v", list)
	}
	for name, filter := range map[string]BattleFilter{
		"ship_class_capital":  {RegionID: 10000060, ShipClass: "capital"},
		"ship_class_capitals": {RegionID: 10000060, ShipClass: "capitals"},
		"type_id_hull":        {RegionID: 10000060, TypeID: 1003},
		"type_id_item":        {RegionID: 10000060, TypeID: 34},
		"q_system":            {RegionID: 10000060, Q: "delve hub"},
		"from_day":            {RegionID: 10000060, From: day + "T00:00:00Z", To: day + "T23:59:59Z"},
		"min_value":           {RegionID: 10000060, MinValue: ptr(1e9)},
		"impact":              {RegionID: 10000060, MinImpact: ptr(0.0), Sort: "impact"},
		"skirmish_include":    {RegionID: 10000060},
	} {
		r, err := c.ListBattles(ctx, filter)
		if err != nil || r.Total != 1 {
			t.Errorf("filter %s: total=%d err=%v", name, r.Total, err)
		}
	}
	excluded := false
	for name, filter := range map[string]BattleFilter{
		"ship_class_structure": {RegionID: 10000060, ShipClass: "structure"},
		"max_value":            {RegionID: 10000060, MaxValue: ptr(1.0)},
		"min_impact":           {RegionID: 10000060, MinImpact: ptr(100.1)},
	} {
		r, err := c.ListBattles(ctx, filter)
		if err != nil || r.Total != 0 {
			t.Errorf("excluded filter %s: total=%d err=%v", name, r.Total, err)
		}
	}
	if r, err := c.ListBattles(ctx, BattleFilter{RegionID: 10000060, Skirmish: &excluded}); err != nil || r.Total != 1 {
		t.Errorf("skirmish=0 should keep non-skirmish battles: %+v err=%v", r, err)
	}
	// Unknown region filter yields nothing.
	empty, err := c.ListBattles(ctx, BattleFilter{RegionID: 999})
	if err != nil || empty.Total != 0 || len(empty.Battles) != 0 {
		t.Errorf("unknown region list = %+v err=%v", empty, err)
	}

	// Pagination and sorting of battle killmails.
	page, err := c.GetBattleKillmails(ctx, bid, "value", "desc", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Count != 1 || len(page.Killmails) != 1 || len(page.Killmails[0].Items) == 0 {
		t.Errorf("killmail page = %+v", page)
	}
	page2, err := c.GetBattleKillmails(ctx, bid, "time", "asc", 10, 1)
	if err != nil || page2.Count != 1 || page2.Killmails[0].KillmailID != 9002 {
		t.Errorf("killmail page2 = %+v err=%v", page2, err)
	}
	single, err := c.GetKillmail(ctx, 9001)
	if err != nil {
		t.Fatal(err)
	}
	if single.BattleID != bid || single.Battle == nil || single.Battle.ID != bid || len(single.Items) != 2 {
		t.Errorf("single killmail = %+v", single)
	}
	exp, err := c.ExportBattleKillmails(ctx, bid)
	if err != nil || len(exp) != 2 {
		t.Errorf("export killmails = %d err=%v", len(exp), err)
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
	if _, err := c.SystemCombatSummary(ctx, 999999, 90); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown system err=%v", err)
	}
	if _, err := c.RegionCombatSummary(ctx, 999999, 30); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown region err=%v", err)
	}

	over, err := c.Overview(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if over.Totals.Battles != 1 || over.Totals.Kills != 2 || !near(over.Totals.DestroyedISK, total) ||
		over.Totals.RegionsWithBattles != 1 || len(over.RecentBattles) != 1 ||
		len(over.TopRegions) != 1 || over.TopRegions[0].RegionID != 10000060 ||
		over.Insurance.Types != 1 || over.Insurance.Stale || over.Rollup.Rows < 2 ||
		len(over.Warnings) != 0 {
		t.Errorf("overview = %+v", over)
	}
	if over.RecentImports == nil {
		t.Error("recent_imports must be an array")
	}

	// Low-confidence neutral fallback when no baseline and no region exist.
	_, cFresh := newCombatTestDB(t)
	fb, err := cFresh.ComputeBattleImpact(ctx, &BattleAggregate{
		ID: 999999, RegionID: 999999, DestroyedISK: 1e7, ReplacementDemandISK: 1e7, Confidence: 50,
	}, &BattleValuation{DestroyedISK: 1e7, ReplacementDemandISK: 1e7, Confidence: 50, Coverage: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if fb.BaselineSource != "none" || fb.BaselineSample != 0 || fb.RarityPct != 50 || fb.ImpactScore < 0 || fb.ImpactScore > 100 {
		t.Errorf("fallback impact = %+v", fb)
	}
	if fb.Confidence > 60 {
		t.Errorf("fallback confidence should be low: %v", fb.Confidence)
	}

	// Valuation refresh picks up a changed price and versions the valuation.
	seedSnapshot(t, db, 10000060, day, map[int]float64{1003: 3e9, 34: 4})
	if err := c.RunValuationRefresh(ctx, 45, 50); err != nil {
		t.Fatal(err)
	}
	afterRefresh, err := c.GetBattleDetail(ctx, bid)
	if err != nil {
		t.Fatal(err)
	}
	if !near(afterRefresh.Valuation.DestroyedISK, 2*(3e9+40)) {
		t.Errorf("refreshed destroyed = %.2f want %.2f", afterRefresh.Valuation.DestroyedISK, 2*(3e9+40))
	}
	if len(afterRefresh.ValuationHistory) < 2 {
		t.Errorf("expected versioned valuation history, got %d", len(afterRefresh.ValuationHistory))
	}
	if afterRefresh.Impact.BaselineSample != 7 {
		t.Errorf("impact not recomputed after refresh: %+v", afterRefresh.Impact)
	}
}
