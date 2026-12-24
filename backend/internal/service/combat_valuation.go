package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// preparedKillmail is a validated, name-resolved killmail ready for grouping
// and valuation.
type preparedKillmail struct {
	Input                 KillmailInput
	Hash                  string
	SystemName            string
	RegionName            string
	Constellation         string
	Security              float64
	SecurityBand          string
	VictimCharacterName   string
	VictimCorporationName string
	VictimAllianceName    string
	VictimShipName        string
	VictimShipClass       string
	Attackers             []AttackerInput
	Items                 []ItemInput
}

type valuedItem struct {
	Index        int
	TypeID       int
	Name         string
	QtyDestroyed int
	QtyDropped   int
	Flag         int
	Singleton    int
	IsBPC        int
	IsHull       int
	UnitValue    float64
	Basis        string
	Confidence   float64
	LagDays      int
	Priced       bool
}

type valuedKillmail struct {
	Prepared             *preparedKillmail
	Items                []valuedItem
	DestroyedISK         float64
	DroppedISK           float64
	GrossLossISK         float64
	InsuranceBasicISK    float64
	InsuranceExpectedISK float64
	InsuranceMaxISK      float64
	NetLossISK           float64
	ReplacementDemandISK float64
	Coverage             float64
	Confidence           float64
	LagDays              int
	Warnings             []string
}

type dailyPriceRow struct {
	day   time.Time
	price float64
}

type monthlyPriceRow struct {
	month time.Time
	price float64
}

type priceBook struct {
	meta      map[int]combatTypeMeta
	daily     map[int]map[int][]dailyPriceRow
	monthly   map[int]map[int][]monthlyPriceRow
	insurance map[int]map[string]float64
}

func parseDayUTC(day string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(day))
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func parseMonthUTC(month string) (time.Time, bool) {
	m := strings.TrimSpace(month)
	if len(m) < 7 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01", m[:7])
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// loadPriceBook batches all price and insurance lookups for a battle/group so
// valuation never issues per-item queries.
func loadPriceBook(ctx context.Context, marketQR, combatQR queryRunner, meta map[int]combatTypeMeta, typeIDs []int, regionIDs []int, minDay, maxDay time.Time) (*priceBook, error) {
	pb := &priceBook{
		meta:      meta,
		daily:     map[int]map[int][]dailyPriceRow{},
		monthly:   map[int]map[int][]monthlyPriceRow{},
		insurance: map[int]map[string]float64{},
	}
	typeUniq := map[int]bool{}
	types := make([]int, 0, len(typeIDs))
	for _, id := range typeIDs {
		if id > 0 && !typeUniq[id] {
			typeUniq[id] = true
			types = append(types, id)
		}
	}
	sort.Ints(types)
	regionUniq := map[int]bool{combatForgeRegionID: true}
	for _, id := range regionIDs {
		if id > 0 {
			regionUniq[id] = true
		}
	}
	regions := make([]int, 0, len(regionUniq))
	for id := range regionUniq {
		regions = append(regions, id)
	}
	sort.Ints(regions)
	if len(types) == 0 {
		return pb, nil
	}
	if minDay.IsZero() {
		minDay = time.Now().UTC()
	}
	if maxDay.IsZero() {
		maxDay = minDay
	}
	minDay = minDay.UTC()
	maxDay = maxDay.UTC()
	fromDay := minDay.AddDate(0, 0, -45).Format("2006-01-02")
	toDay := maxDay.AddDate(0, 0, 45).Format("2006-01-02")
	minMonth := time.Date(minDay.Year(), minDay.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -12, 0).Format("2006-01")
	maxMonth := maxDay.Format("2006-01")

	regionArgs := make([]any, len(regions))
	for i, id := range regions {
		regionArgs[i] = id
	}
	for start := 0; start < len(types); start += 500 {
		chunk := types[start:min(start+500, len(types))]
		args := make([]any, 0, len(regions)+len(chunk)+2)
		args = append(args, regionArgs...)
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, fromDay, toDay)
		rows, err := marketQR.query(ctx, `SELECT region_id, type_id, day, sell_p5, sell_min FROM market_snapshots
			WHERE region_id IN (`+placeholders(len(regions))+`) AND type_id IN (`+placeholders(len(chunk))+`)
			AND day>=? AND day<=? ORDER BY day`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rid, tid int
			var day string
			var p5, smin sql.NullFloat64
			if err := rows.Scan(&rid, &tid, &day, &p5, &smin); err != nil {
				rows.Close()
				return nil, err
			}
			price := 0.0
			if p5.Valid && p5.Float64 > 0 {
				price = p5.Float64
			} else if smin.Valid && smin.Float64 > 0 {
				price = smin.Float64
			}
			dt, ok := parseDayUTC(day)
			if price <= 0 || !ok {
				continue
			}
			m := pb.daily[rid]
			if m == nil {
				m = map[int][]dailyPriceRow{}
				pb.daily[rid] = m
			}
			m[tid] = append(m[tid], dailyPriceRow{day: dt, price: price})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}

		argsM := make([]any, 0, len(regions)+len(chunk)+2)
		argsM = append(argsM, regionArgs...)
		for _, id := range chunk {
			argsM = append(argsM, id)
		}
		argsM = append(argsM, minMonth, maxMonth)
		rows, err = marketQR.query(ctx, `SELECT region_id, type_id, month, sell_p5 FROM snapshot_monthly
			WHERE region_id IN (`+placeholders(len(regions))+`) AND type_id IN (`+placeholders(len(chunk))+`)
			AND month>=? AND month<=? ORDER BY month`, argsM...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rid, tid int
			var month string
			var p5 sql.NullFloat64
			if err := rows.Scan(&rid, &tid, &month, &p5); err != nil {
				rows.Close()
				return nil, err
			}
			if !p5.Valid || p5.Float64 <= 0 {
				continue
			}
			mt, ok := parseMonthUTC(month)
			if !ok {
				continue
			}
			m := pb.monthly[rid]
			if m == nil {
				m = map[int][]monthlyPriceRow{}
				pb.monthly[rid] = m
			}
			m[tid] = append(m[tid], monthlyPriceRow{month: mt, price: p5.Float64})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}

		argsI := make([]any, len(chunk))
		for i, id := range chunk {
			argsI[i] = id
		}
		rows, err = combatQR.query(ctx, `SELECT type_id, LOWER(level), payout FROM insurance_prices
			WHERE type_id IN (`+placeholders(len(chunk))+`)`, argsI...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var tid int
			var level string
			var payout float64
			if err := rows.Scan(&tid, &level, &payout); err != nil {
				rows.Close()
				return nil, err
			}
			if payout < 0 {
				payout = 0
			}
			m := pb.insurance[tid]
			if m == nil {
				m = map[string]float64{}
				pb.insurance[tid] = m
			}
			m[strings.ToLower(strings.TrimSpace(level))] = payout
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return pb, nil
}

type selectedPrice struct {
	Value      float64
	Basis      string
	Confidence float64
	LagDays    int
	Priced     bool
}

func (pb *priceBook) nearestDaily(regionID, typeID int, day time.Time) (float64, int, bool) {
	rows := pb.daily[regionID][typeID]
	if len(rows) == 0 {
		return 0, 0, false
	}
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	var before *dailyPriceRow
	var after *dailyPriceRow
	for i := range rows {
		r := &rows[i]
		diff := day.Sub(r.day)
		if diff >= 0 {
			if before == nil || r.day.After(before.day) {
				before = r
			}
		} else if after == nil || r.day.Before(after.day) {
			after = r
		}
	}
	pick := before
	if pick == nil {
		pick = after
	}
	if pick == nil {
		return 0, 0, false
	}
	lag := int(math.Abs(day.Sub(pick.day).Hours() / 24))
	if lag > 45 {
		return 0, 0, false
	}
	return pick.price, lag, true
}

func (pb *priceBook) nearestMonthly(regionID, typeID int, day time.Time) (float64, int, bool) {
	rows := pb.monthly[regionID][typeID]
	if len(rows) == 0 {
		return 0, 0, false
	}
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	battleMonth := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	var best *monthlyPriceRow
	for i := range rows {
		r := &rows[i]
		if r.month.After(battleMonth) {
			continue
		}
		monthsBack := (battleMonth.Year()-r.month.Year())*12 + int(battleMonth.Month()-r.month.Month())
		if monthsBack > 12 {
			continue
		}
		if best == nil || r.month.After(best.month) {
			best = r
		}
	}
	if best == nil {
		return 0, 0, false
	}
	lag := int(math.Abs(day.Sub(best.month).Hours() / 24))
	return best.price, lag, true
}

// price applies the documented fallback cascade for one item type at a battle
// region and date.
func (pb *priceBook) price(typeID, regionID int, day time.Time) selectedPrice {
	if typeID <= 0 {
		return selectedPrice{Basis: "unpriced"}
	}
	if regionID > 0 {
		if v, lag, ok := pb.nearestDaily(regionID, typeID, day); ok {
			return selectedPrice{Value: v, Basis: "regional_snapshot_p5", Confidence: 100, LagDays: lag, Priced: true}
		}
		if v, lag, ok := pb.nearestMonthly(regionID, typeID, day); ok {
			return selectedPrice{Value: v, Basis: "regional_monthly_p5", Confidence: 85, LagDays: lag, Priced: true}
		}
	}
	if regionID != combatForgeRegionID {
		if v, lag, ok := pb.nearestDaily(combatForgeRegionID, typeID, day); ok {
			return selectedPrice{Value: v, Basis: "forge_snapshot_p5", Confidence: 70, LagDays: lag, Priced: true}
		}
		if v, lag, ok := pb.nearestMonthly(combatForgeRegionID, typeID, day); ok {
			return selectedPrice{Value: v, Basis: "forge_monthly_p5", Confidence: 70, LagDays: lag, Priced: true}
		}
	}
	if m, ok := pb.meta[typeID]; ok {
		if m.AveragePrice > 0 {
			return selectedPrice{Value: m.AveragePrice, Basis: "ccp_average", Confidence: 55, Priced: true}
		}
		if m.AdjustedPrice > 0 {
			return selectedPrice{Value: m.AdjustedPrice, Basis: "ccp_adjusted", Confidence: 45, Priced: true}
		}
		if m.BasePrice > 0 {
			return selectedPrice{Value: m.BasePrice, Basis: "base_price_estimate", Confidence: 25, Priced: true}
		}
	}
	return selectedPrice{Value: 0, Basis: "unpriced", Confidence: 0}
}

func insuranceForHull(rates map[string]float64) (basic, expected, maxPayout float64, ok bool) {
	if len(rates) == 0 {
		return 0, 0, 0, false
	}
	basic = rates["basic"]
	for _, v := range rates {
		if v > maxPayout {
			maxPayout = v
		}
	}
	if maxPayout <= 0 {
		return 0, 0, 0, false
	}
	expected = maxPayout * combatInsuranceAssumeProb
	return basic, expected, maxPayout, true
}

// valueKillmail applies hull dedupe, item pricing, insurance, coverage and
// confidence for one prepared killmail.
func valueKillmail(p *preparedKillmail, pb *priceBook) valuedKillmail {
	v := valuedKillmail{Prepared: p, Warnings: []string{}}
	day := time.Date(p.Input.OccurredAt.Year(), p.Input.OccurredAt.Month(), p.Input.OccurredAt.Day(), 0, 0, 0, 0, time.UTC)
	hullPrice := pb.price(p.Input.VictimShipTypeID, p.Input.RegionID, day)
	v.Items = append(v.Items, valuedItem{
		Index:        0,
		TypeID:       p.Input.VictimShipTypeID,
		Name:         p.VictimShipName,
		QtyDestroyed: 1,
		Flag:         0,
		IsHull:       1,
		UnitValue:    hullPrice.Value,
		Basis:        hullPrice.Basis,
		Confidence:   hullPrice.Confidence,
		LagDays:      hullPrice.LagDays,
		Priced:       hullPrice.Priced,
	})
	itemIndex := 1
	for _, it := range p.Items {
		if it.ItemTypeID <= 0 {
			continue
		}
		if it.Flag == 0 && it.ItemTypeID == p.Input.VictimShipTypeID {
			continue // duplicate hull at flag 0
		}
		qd, qdr := it.QuantityDestroyed, it.QuantityDropped
		if qd < 0 {
			qd = 0
		}
		if qdr < 0 {
			qdr = 0
		}
		if qd+qdr <= 0 {
			continue
		}
		ip := pb.price(it.ItemTypeID, p.Input.RegionID, day)
		v.Items = append(v.Items, valuedItem{
			Index:        itemIndex,
			TypeID:       it.ItemTypeID,
			Name:         combatTypeName(pb.meta, it.ItemTypeID),
			QtyDestroyed: qd,
			QtyDropped:   qdr,
			Flag:         it.Flag,
			Singleton:    b2i(it.Singleton),
			IsBPC:        b2i(it.IsBPC),
			UnitValue:    ip.Value,
			Basis:        ip.Basis,
			Confidence:   ip.Confidence,
			LagDays:      ip.LagDays,
			Priced:       ip.Priced,
		})
		itemIndex++
	}
	totalWeight := 0.0
	pricedWeight := 0.0
	confWeighted := 0.0
	lagWeighted := 0.0
	for _, it := range v.Items {
		weight := float64(it.QtyDestroyed + it.QtyDropped)
		if it.IsHull == 1 {
			weight = 1
		}
		if weight <= 0 {
			continue
		}
		totalWeight += weight
		if it.Priced && it.Basis != "unpriced" {
			pricedWeight += weight
			lagWeighted += float64(it.LagDays) * weight
		}
		confWeighted += it.Confidence * weight
		v.DestroyedISK += float64(it.QtyDestroyed) * it.UnitValue
		v.DroppedISK += float64(it.QtyDropped) * it.UnitValue
	}
	if totalWeight > 0 {
		v.Coverage = pricedWeight / totalWeight
		v.Confidence = clampF(confWeighted/totalWeight, 0, 100)
	}
	if pricedWeight > 0 {
		v.LagDays = int(math.Round(lagWeighted / pricedWeight))
	}
	basic, expected, maxPayout, ok := insuranceForHull(pb.insurance[p.Input.VictimShipTypeID])
	if ok {
		v.InsuranceBasicISK = basic
		v.InsuranceExpectedISK = expected
		v.InsuranceMaxISK = maxPayout
	} else {
		v.Warnings = append(v.Warnings, fmt.Sprintf("no insurance prices for hull %d", p.Input.VictimShipTypeID))
		if v.Confidence > 0 {
			v.Confidence = clampF(v.Confidence-5, 0, 100)
		}
	}
	v.GrossLossISK = v.DestroyedISK + v.DroppedISK
	v.ReplacementDemandISK = v.DestroyedISK
	v.NetLossISK = math.Max(0, v.GrossLossISK-v.InsuranceExpectedISK)
	return v
}

// computeBattleValuationQR aggregates the stored killmails/items of a battle,
// inserts a new versioned battle_valuations row and updates the battle
// aggregate columns.
func computeBattleValuationQR(ctx context.Context, qr queryRunner, battleID int, pb *priceBook) (BattleValuation, error) {
	val := BattleValuation{
		BattleID:           battleID,
		AsOf:               nowStr(),
		MethodologyVersion: CombatMethodologyVersion,
		Breakdown: ValuationBreakdown{
			BasisMix:  []BasisShare{},
			TopItems:  []TopItem{},
			Warnings:  []string{},
			Insurance: InsuranceBreakdown{AssumedLevelProbability: combatInsuranceAssumeProb},
		},
	}
	rows, err := qr.query(ctx, `SELECT victim_ship_type_id, destroyed_isk, dropped_isk, gross_loss_isk, insurance_est_isk,
		net_loss_isk, confidence, valuation_lag_days FROM battle_killmails WHERE battle_id=?`, battleID)
	if err != nil {
		return val, err
	}
	grossWeight := 0.0
	confWeighted := 0.0
	lagWeighted := 0.0
	kmCount := 0
	missingInsurance := map[int]bool{}
	for rows.Next() {
		var shipID int
		var destroyed, dropped, gross, ins, net, conf float64
		var lag int
		if err := rows.Scan(&shipID, &destroyed, &dropped, &gross, &ins, &net, &conf, &lag); err != nil {
			rows.Close()
			return val, err
		}
		kmCount++
		val.DestroyedISK += destroyed
		val.DroppedISK += dropped
		val.GrossLossISK += gross
		val.InsuranceExpectedISK += ins
		val.NetLossISK += net
		basic, _, maxPayout, ok := insuranceForHull(pb.insurance[shipID])
		if ok {
			val.InsuranceBasicISK += basic
			val.InsuranceMaxISK += maxPayout
		} else {
			missingInsurance[shipID] = true
		}
		w := gross
		if w <= 0 {
			w = 1
		}
		grossWeight += w
		confWeighted += conf * w
		lagWeighted += float64(lag) * w
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return val, err
	}
	val.ReplacementDemandISK = val.DestroyedISK
	if grossWeight > 0 {
		val.Confidence = clampF(confWeighted/grossWeight, 0, 100)
		val.LagDays = int(math.Round(lagWeighted / grossWeight))
	}

	itemRows, err := qr.query(ctx, `SELECT ki.item_type_id, ki.item_name, ki.value_basis, ki.quantity_destroyed,
		ki.quantity_dropped, ki.flag, ki.singleton, ki.is_bpc, ki.is_hull, ki.unit_value, ki.confidence
		FROM killmail_items ki JOIN battle_killmails bk ON bk.killmail_id = ki.killmail_id
		WHERE bk.battle_id=?`, battleID)
	if err != nil {
		return val, err
	}
	type topAgg struct {
		name string
		qty  int
		isk  float64
	}
	top := map[int]*topAgg{}
	basisISK := map[string]float64{}
	totalWeight := 0.0
	pricedWeight := 0.0
	for itemRows.Next() {
		var typeID, qd, qdr, flag, singleton, isBPC, isHull int
		var name, basis string
		var unit, conf float64
		if err := itemRows.Scan(&typeID, &name, &basis, &qd, &qdr, &flag, &singleton, &isBPC, &isHull, &unit, &conf); err != nil {
			itemRows.Close()
			return val, err
		}
		_ = flag
		_ = singleton
		_ = isBPC
		val.Breakdown.ItemCount++
		weight := float64(qd + qdr)
		if isHull == 1 {
			weight = 1
		}
		if weight < 0 {
			weight = 0
		}
		totalWeight += weight
		priced := basis != "" && basis != "unpriced" && unit > 0
		if priced {
			val.Breakdown.PricedItems++
			pricedWeight += weight
		} else {
			val.Breakdown.UnpricedItems++
		}
		lineValue := float64(qd+qdr) * unit
		basisISK[basis] += lineValue
		a := top[typeID]
		if a == nil {
			a = &topAgg{name: combatTypeName(pb.meta, typeID)}
			top[typeID] = a
		}
		if name != "" && a.name == "" {
			a.name = name
		}
		a.qty += qd + qdr
		a.isk += lineValue
	}
	itemRows.Close()
	if err := itemRows.Err(); err != nil {
		return val, err
	}
	if totalWeight > 0 {
		val.Coverage = pricedWeight / totalWeight
	}
	val.Breakdown.CoveragePct = val.Coverage * 100
	val.Breakdown.LagDays = val.LagDays
	val.Breakdown.Insurance = InsuranceBreakdown{
		Basic:                   val.InsuranceBasicISK,
		Expected:                val.InsuranceExpectedISK,
		Max:                     val.InsuranceMaxISK,
		AssumedLevelProbability: combatInsuranceAssumeProb,
	}
	totalBasis := 0.0
	for b, isk := range basisISK {
		if isk > 0 {
			totalBasis += isk
		}
		if b == "" {
			basisISK["unpriced"] += isk
			delete(basisISK, "")
		}
	}
	for b, isk := range basisISK {
		share := 0.0
		if totalBasis > 0 {
			share = isk / totalBasis * 100
		}
		val.Breakdown.BasisMix = append(val.Breakdown.BasisMix, BasisShare{Basis: b, ISK: isk, SharePct: round2(share)})
	}
	sort.Slice(val.Breakdown.BasisMix, func(i, j int) bool {
		if val.Breakdown.BasisMix[i].ISK != val.Breakdown.BasisMix[j].ISK {
			return val.Breakdown.BasisMix[i].ISK > val.Breakdown.BasisMix[j].ISK
		}
		return val.Breakdown.BasisMix[i].Basis < val.Breakdown.BasisMix[j].Basis
	})
	if len(val.Breakdown.BasisMix) > 0 && totalBasis > 0 {
		val.MarketBasis = val.Breakdown.BasisMix[0].Basis
	} else {
		val.MarketBasis = "unpriced"
	}
	topList := make([]TopItem, 0, len(top))
	for id, a := range top {
		name := a.name
		if name == "" {
			name = fmt.Sprintf("#%d", id)
		}
		topList = append(topList, TopItem{TypeID: id, Name: name, Quantity: a.qty, ISK: a.isk})
	}
	sort.Slice(topList, func(i, j int) bool {
		if topList[i].ISK != topList[j].ISK {
			return topList[i].ISK > topList[j].ISK
		}
		return topList[i].TypeID < topList[j].TypeID
	})
	if len(topList) > 10 {
		topList = topList[:10]
	}
	val.Breakdown.TopItems = topList
	if kmCount == 0 {
		val.Breakdown.Warnings = append(val.Breakdown.Warnings, "battle has no killmails")
	}
	if val.Breakdown.UnpricedItems > 0 {
		val.Breakdown.Warnings = append(val.Breakdown.Warnings, fmt.Sprintf("%d unpriced item lines", val.Breakdown.UnpricedItems))
	}
	if totalWeight > 0 && val.Coverage < 0.8 {
		val.Breakdown.Warnings = append(val.Breakdown.Warnings, fmt.Sprintf("price coverage is %.0f%%", val.Coverage*100))
	}
	if len(missingInsurance) > 0 {
		val.Breakdown.Warnings = append(val.Breakdown.Warnings, fmt.Sprintf("insurance prices missing for %d hull(s)", len(missingInsurance)))
	}
	if val.Breakdown.ItemCount == 0 {
		val.Breakdown.Warnings = append(val.Breakdown.Warnings, "no item lines stored")
	}

	bdJSON, err := json.Marshal(val.Breakdown)
	if err != nil {
		return val, err
	}
	stamp := val.AsOf
	err = qr.queryRow(ctx, `INSERT INTO battle_valuations (battle_id, as_of, methodology_version, destroyed_isk, dropped_isk,
		gross_loss_isk, insurance_basic_isk, insurance_expected_isk, insurance_max_isk, net_loss_isk, replacement_demand_isk,
		market_basis, coverage, confidence, lag_days, breakdown_json, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`,
		battleID, val.AsOf, val.MethodologyVersion, val.DestroyedISK, val.DroppedISK, val.GrossLossISK,
		val.InsuranceBasicISK, val.InsuranceExpectedISK, val.InsuranceMaxISK, val.NetLossISK, val.ReplacementDemandISK,
		val.MarketBasis, val.Coverage, val.Confidence, val.LagDays, string(bdJSON), stamp).Scan(&val.ID)
	if err != nil {
		return val, err
	}
	_, err = qr.exec(ctx, `UPDATE battles SET destroyed_isk=?, dropped_isk=?, gross_loss_isk=?, insurance_est_isk=?,
		net_loss_isk=?, replacement_demand_isk=?, confidence=?, valuation_as_of=?, methodology_version=?, updated_at=?
		WHERE id=?`,
		val.DestroyedISK, val.DroppedISK, val.GrossLossISK, val.InsuranceExpectedISK, val.NetLossISK,
		val.ReplacementDemandISK, val.Confidence, val.AsOf, val.MethodologyVersion, stamp, battleID)
	if err != nil {
		return val, err
	}
	return val, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func insertValuedItems(ctx context.Context, qr queryRunner, killmailID int64, items []valuedItem) error {
	if _, err := qr.exec(ctx, `DELETE FROM killmail_items WHERE killmail_id=?`, killmailID); err != nil {
		return err
	}
	for _, it := range items {
		name := cleanString(it.Name, 200)
		if _, err := qr.exec(ctx, `INSERT INTO killmail_items (killmail_id, item_index, item_type_id, item_name,
			quantity_destroyed, quantity_dropped, flag, singleton, is_bpc, is_hull, unit_value, value_basis, confidence)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			killmailID, it.Index, it.TypeID, name, it.QtyDestroyed, it.QtyDropped, it.Flag,
			it.Singleton, it.IsBPC, it.IsHull, it.UnitValue, it.Basis, it.Confidence); err != nil {
			return err
		}
	}
	return nil
}

// RevalueBattle re-prices a stored battle from its persisted killmails/items,
// inserts a new valuation version, recomputes participants and impact, and
// returns the refreshed detail.
func (c *Combat) RevalueBattle(ctx context.Context, battleID int) (*BattleDetail, error) {
	var regionID int
	var regionName string
	var systemID int
	var startedAt, endedAt string
	err := c.DB.queryRow(ctx, `SELECT region_id, region_name, system_id, started_at, ended_at
		FROM battles WHERE id=?`, battleID).Scan(&regionID, &regionName, &systemID, &startedAt, &endedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	type kmRow struct {
		km   KillmailInput
		args struct {
			hash      string
			source    string
			occurred  string
			systemID  int
			regionID  int
			vCharName string
			vCorpName string
			vAllName  string
		}
	}
	rows, err := c.DB.query(ctx, `SELECT killmail_id, killmail_hash, occurred_at, system_id, region_id,
		victim_character_id, victim_corporation_id, victim_alliance_id, victim_ship_type_id, attackers_json, source,
		victim_character_name, victim_corporation_name, victim_alliance_name
		FROM battle_killmails WHERE battle_id=? ORDER BY occurred_at, killmail_id`, battleID)
	if err != nil {
		return nil, err
	}
	var kms []*kmRow
	var kmIDs []int64
	typeSet := map[int]bool{}
	regionSet := map[int]bool{}
	var minDay, maxDay time.Time
	for rows.Next() {
		var r kmRow
		var occ string
		var attackersJSON string
		var vChar, vCorp, vAll int64
		if err := rows.Scan(&r.km.KillmailID, &r.args.hash, &occ, &r.args.systemID, &r.args.regionID,
			&vChar, &vCorp, &vAll, &r.km.VictimShipTypeID, &attackersJSON, &r.args.source,
			&r.args.vCharName, &r.args.vCorpName, &r.args.vAllName); err != nil {
			rows.Close()
			return nil, err
		}
		r.km.Hash = r.args.hash
		r.km.SystemID = r.args.systemID
		r.km.RegionID = r.args.regionID
		r.km.VictimCharacterID = vChar
		r.km.VictimCorporationID = vCorp
		r.km.VictimAllianceID = vAll
		r.km.Source = r.args.source
		r.args.occurred = occ
		t, err := parseCombatTime(occ)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("killmail %d: %w", r.km.KillmailID, err)
		}
		r.km.OccurredAt = t
		if minDay.IsZero() || t.Before(minDay) {
			minDay = t
		}
		if maxDay.IsZero() || t.After(maxDay) {
			maxDay = t
		}
		if attackersJSON != "" {
			_ = json.Unmarshal([]byte(attackersJSON), &r.km.Attackers)
		}
		if r.km.VictimShipTypeID > 0 {
			typeSet[r.km.VictimShipTypeID] = true
		}
		if r.km.RegionID > 0 {
			regionSet[r.km.RegionID] = true
		}
		kms = append(kms, &r)
		kmIDs = append(kmIDs, r.km.KillmailID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(kms) == 0 {
		return nil, ErrNotFound
	}
	// Load stored item inputs (excluding the synthetic hull row).
	itemInputs := map[int64][]ItemInput{}
	for start := 0; start < len(kmIDs); start += 500 {
		chunk := kmIDs[start:min(start+500, len(kmIDs))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		irows, err := c.DB.query(ctx, `SELECT killmail_id, item_type_id, quantity_destroyed, quantity_dropped, flag,
			singleton, is_bpc, is_hull FROM killmail_items WHERE killmail_id IN (`+placeholders(len(chunk))+`)
			ORDER BY killmail_id, item_index`, args...)
		if err != nil {
			return nil, err
		}
		for irows.Next() {
			var kid int64
			var it ItemInput
			var singleton, isBPC, isHull int
			if err := irows.Scan(&kid, &it.ItemTypeID, &it.QuantityDestroyed, &it.QuantityDropped, &it.Flag,
				&singleton, &isBPC, &isHull); err != nil {
				irows.Close()
				return nil, err
			}
			if isHull == 1 {
				continue
			}
			it.Singleton = singleton != 0
			it.IsBPC = isBPC != 0
			itemInputs[kid] = append(itemInputs[kid], it)
			if it.ItemTypeID > 0 {
				typeSet[it.ItemTypeID] = true
			}
		}
		irows.Close()
		if err := irows.Err(); err != nil {
			return nil, err
		}
	}
	typeIDs := make([]int, 0, len(typeSet))
	for id := range typeSet {
		typeIDs = append(typeIDs, id)
	}
	regions := make([]int, 0, len(regionSet))
	for id := range regionSet {
		regions = append(regions, id)
	}
	meta, err := loadTypeMeta(ctx, c.DB, typeIDs)
	if err != nil {
		return nil, err
	}
	pb, err := loadPriceBook(ctx, c.Market, c.DB, meta, typeIDs, regions, minDay, maxDay)
	if err != nil {
		return nil, err
	}
	tx, err := c.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	qr := &txRunner{tx: tx, d: c.DB}
	stamp := nowStr()
	for _, kr := range kms {
		km := kr.km
		km.Items = itemInputs[km.KillmailID]
		prep := &preparedKillmail{
			Input:           km,
			Hash:            km.Hash,
			VictimShipName:  combatTypeName(meta, km.VictimShipTypeID),
			VictimShipClass: combatShipClass(meta, km.VictimShipTypeID),
			Attackers:       km.Attackers,
			Items:           km.Items,
		}
		val := valueKillmail(prep, pb)
		if _, err := qr.exec(ctx, `UPDATE battle_killmails SET destroyed_isk=?, dropped_isk=?, gross_loss_isk=?,
			insurance_est_isk=?, net_loss_isk=?, total_value_isk=?, valuation_as_of=?, valuation_lag_days=?,
			price_coverage=?, confidence=? WHERE killmail_id=?`,
			val.DestroyedISK, val.DroppedISK, val.GrossLossISK, val.InsuranceExpectedISK, val.NetLossISK,
			val.GrossLossISK, stamp, val.LagDays, val.Coverage, val.Confidence, km.KillmailID); err != nil {
			return nil, err
		}
		if err := insertValuedItems(ctx, qr, km.KillmailID, val.Items); err != nil {
			return nil, err
		}
	}
	valuation, err := computeBattleValuationQR(ctx, qr, battleID, pb)
	if err != nil {
		return nil, err
	}
	if err := recomputeParticipantsQR(ctx, qr, battleID); err != nil {
		return nil, err
	}
	var kmCount int
	if err := qr.queryRow(ctx, `SELECT COUNT(*) FROM battle_killmails WHERE battle_id=?`, battleID).Scan(&kmCount); err != nil {
		return nil, err
	}
	agg := &BattleAggregate{
		ID:                   battleID,
		RegionID:             regionID,
		RegionName:           regionName,
		SystemID:             systemID,
		StartedAt:            startedAt,
		EndedAt:              endedAt,
		DestroyedISK:         valuation.DestroyedISK,
		DroppedISK:           valuation.DroppedISK,
		GrossLossISK:         valuation.GrossLossISK,
		InsuranceEstISK:      valuation.InsuranceExpectedISK,
		NetLossISK:           valuation.NetLossISK,
		ReplacementDemandISK: valuation.ReplacementDemandISK,
		KillmailCount:        kmCount,
		Confidence:           valuation.Confidence,
	}
	if _, err := computeBattleImpactQR(ctx, c.Market, qr, agg, &valuation); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.GetBattleDetail(ctx, battleID)
}

func formatFloat(v float64, prec int) string {
	return strconv.FormatFloat(v, 'f', prec, 64)
}
