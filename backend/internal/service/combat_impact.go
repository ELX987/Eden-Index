package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type baselineStats struct {
	RegionID   int
	WindowDays int
	SampleN    int
	P50        float64
	P75        float64
	P90        float64
	P95        float64
	P99        float64
	MaxValue   float64
	Mean       float64
	SourceMix  string
}

func percentileSorted(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := (p / 100) * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo < 0 {
		lo = 0
	}
	if hi >= len(sorted) {
		hi = len(sorted) - 1
	}
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo] + (sorted[hi]-sorted[lo])*frac
}

func statsFromSamples(regionID, windowDays int, samples []float64, sourceMix string) baselineStats {
	sort.Float64s(samples)
	st := baselineStats{RegionID: regionID, WindowDays: windowDays, SampleN: len(samples), SourceMix: sourceMix}
	if len(samples) == 0 {
		return st
	}
	st.P50 = percentileSorted(samples, 50)
	st.P75 = percentileSorted(samples, 75)
	st.P90 = percentileSorted(samples, 90)
	st.P95 = percentileSorted(samples, 95)
	st.P99 = percentileSorted(samples, 99)
	st.MaxValue = samples[len(samples)-1]
	sum := 0.0
	for _, v := range samples {
		sum += v
	}
	st.Mean = sum / float64(len(samples))
	return st
}

// computeBaselineSamplesQR collects MER battle ISK values and imported battle
// destroyed ISK values inside the window. MER keys are "HH:00 | System | Region
// | Band"; keys without a region field fall back to mapping the system name
// through solar_systems.
func computeBaselineSamplesQR(ctx context.Context, marketQR, combatQR queryRunner, regionID, windowDays int, now time.Time) ([]float64, string, error) {
	cutoffDay := now.UTC().AddDate(0, 0, -windowDays).Format("2006-01-02")
	regionByName, err := regionIDByName(ctx, combatQR)
	if err != nil {
		return nil, "", err
	}
	var systemToRegion map[string]int
	rows, err := marketQR.query(ctx, `SELECT day, k, metric, value FROM mer_series
		WHERE dataset='battles' AND day>=? AND metric IN ('isk_destroyed','isk_lost') ORDER BY day, k`, cutoffDay)
	if err != nil {
		return nil, "", err
	}
	type merBattleAgg struct {
		destroyed, lost float64
		hasD, hasL      bool
	}
	merAgg := map[string]*merBattleAgg{}
	var merKeys []string
	for rows.Next() {
		var day, k, metric string
		var value float64
		if err := rows.Scan(&day, &k, &metric, &value); err != nil {
			rows.Close()
			return nil, "", err
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
			continue
		}
		key := day + "|" + k
		a := merAgg[key]
		if a == nil {
			a = &merBattleAgg{}
			merAgg[key] = a
			merKeys = append(merKeys, key)
		}
		switch metric {
		case "isk_destroyed":
			a.destroyed += value
			a.hasD = true
		case "isk_lost":
			a.lost += value
			a.hasL = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	samples := []float64{}
	hasMer := false
	for _, key := range merKeys {
		sep := strings.IndexByte(key, '|')
		if sep < 0 {
			continue
		}
		k := key[sep+1:]
		a := merAgg[key]
		val := 0.0
		if a.hasD {
			val = a.destroyed
		} else if a.hasL {
			val = a.lost
		}
		if val <= 0 {
			continue
		}
		fields := strings.Split(k, "|")
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}
		rid := 0
		if len(fields) >= 3 && fields[2] != "" {
			rid = regionByName[fields[2]]
		} else if len(fields) >= 2 && fields[1] != "" {
			if systemToRegion == nil {
				systemToRegion = map[string]int{}
				srows, err := combatQR.query(ctx, `SELECT name, region_id FROM solar_systems`)
				if err != nil {
					return nil, "", err
				}
				for srows.Next() {
					var name string
					var id int
					if err := srows.Scan(&name, &id); err != nil {
						srows.Close()
						return nil, "", err
					}
					systemToRegion[strings.TrimSpace(name)] = id
				}
				srows.Close()
				if err := srows.Err(); err != nil {
					return nil, "", err
				}
			}
			rid = systemToRegion[fields[1]]
		}
		if rid <= 0 {
			continue
		}
		if regionID == 0 || rid == regionID {
			samples = append(samples, val)
			hasMer = true
		}
	}
	cutoffStamp := cutoffDay + "T00:00:00Z"
	irows, err := combatQR.query(ctx, `SELECT region_id, destroyed_isk FROM battles WHERE started_at >= ? AND destroyed_isk > 0`, cutoffStamp)
	if err != nil {
		return nil, "", err
	}
	hasImported := false
	for irows.Next() {
		var rid int
		var isk float64
		if err := irows.Scan(&rid, &isk); err != nil {
			irows.Close()
			return nil, "", err
		}
		if isk <= 0 {
			continue
		}
		if regionID == 0 {
			if rid > 0 {
				samples = append(samples, isk)
				hasImported = true
			}
		} else if rid == regionID {
			samples = append(samples, isk)
			hasImported = true
		}
	}
	irows.Close()
	if err := irows.Err(); err != nil {
		return nil, "", err
	}
	sort.Float64s(samples)
	mix := ""
	switch {
	case hasMer && hasImported:
		mix = "mer_battles+imported"
	case hasMer:
		mix = "mer_battles"
	case hasImported:
		mix = "imported"
	}
	return samples, mix, nil
}

func loadStoredBaseline(ctx context.Context, qr queryRunner, regionID, windowDays int) (*baselineStats, error) {
	var b baselineStats
	err := qr.queryRow(ctx, `SELECT region_id, window_days, sample_n, p50, p75, p90, p95, p99, max_value, mean_value, source_mix
		FROM combat_baselines WHERE region_id=? AND window_days=?`, regionID, windowDays).Scan(
		&b.RegionID, &b.WindowDays, &b.SampleN, &b.P50, &b.P75, &b.P90, &b.P95, &b.P99, &b.MaxValue, &b.Mean, &b.SourceMix)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func rarityFromBaseline(destroyed float64, b *baselineStats) float64 {
	if b == nil || b.SampleN <= 0 {
		return 0.5
	}
	if destroyed <= 0 {
		return 0
	}
	if b.MaxValue > 0 && destroyed >= b.MaxValue {
		return 1
	}
	if b.P50 <= 0 {
		return 0.5
	}
	thresholds := []struct {
		x, p float64
	}{
		{b.P50, 0.50}, {b.P75, 0.75}, {b.P90, 0.90}, {b.P95, 0.95}, {b.P99, 0.99}, {b.MaxValue, 1.0},
	}
	prevX, prevP := 0.0, 0.0
	for _, th := range thresholds {
		if th.x <= prevX {
			continue
		}
		if destroyed <= th.x {
			return clamp01(prevP + (th.p-prevP)*(destroyed-prevX)/(th.x-prevX))
		}
		prevX, prevP = th.x, th.p
	}
	return 1
}

func latestRegionFigureQR(ctx context.Context, marketQR queryRunner, regionName, metric string) (float64, error) {
	if strings.TrimSpace(regionName) == "" {
		return 0, nil
	}
	var value float64
	err := marketQR.queryRow(ctx, `SELECT value FROM mer_series WHERE dataset='region_figures' AND k=? AND metric=?
		ORDER BY day DESC LIMIT 1`, regionName, metric).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, nil
	}
	return value, nil
}

func regionNameQR(ctx context.Context, qr queryRunner, regionID int) (string, error) {
	if regionID <= 0 {
		return "", nil
	}
	var name string
	err := qr.queryRow(ctx, `SELECT name FROM regions WHERE region_id=?`, regionID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimSpace(name), err
}

// ComputeBattleImpact computes and stores the 0-100 battle impact score and
// its confidence for an aggregate battle and its latest valuation.
func (c *Combat) ComputeBattleImpact(ctx context.Context, battle *BattleAggregate, valuation *BattleValuation) (BattleImpact, error) {
	if battle == nil {
		return BattleImpact{}, fmt.Errorf("%w: battle aggregate is required", ErrInvalidInput)
	}
	return computeBattleImpactQR(ctx, c.Market, c.DB, battle, valuation)
}

func computeBattleImpactQR(ctx context.Context, marketQR, combatQR queryRunner, battle *BattleAggregate, valuation *BattleValuation) (BattleImpact, error) {
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)
	out := BattleImpact{
		BattleID:       battle.ID,
		RegionID:       battle.RegionID,
		BaselineWindow: 90,
		ComputedAt:     stamp,
		Components:     map[string]any{},
	}
	destroyed := battle.DestroyedISK
	replacement := battle.ReplacementDemandISK
	valConfidence := battle.Confidence
	coverage := 0.0
	if valuation != nil {
		if destroyed <= 0 {
			destroyed = valuation.DestroyedISK
		}
		if replacement <= 0 {
			replacement = valuation.ReplacementDemandISK
		}
		valConfidence = valuation.Confidence
		coverage = valuation.Coverage
	}
	valConfidence = clampF(valConfidence, 0, 100)
	coverage = clamp01(coverage)
	warnings := []string{}

	// 1. Scale: log10(1+destroyed)/log10(1+100B), clamped.
	scale := 0.0
	if destroyed > 0 {
		scale = clamp01(math.Log10(1+destroyed) / math.Log10(1+combatImpactScaleCapISK))
	}

	// 2. Rarity: percentile of baseline values, with lazy regional/global
	// fallback and neutral 0.5 when no baseline exists.
	baseline, err := loadStoredBaseline(ctx, combatQR, battle.RegionID, 90)
	if err != nil {
		return out, err
	}
	baselineScope := "region"
	if baseline == nil || baseline.SampleN == 0 {
		samples, mix, err := computeBaselineSamplesQR(ctx, marketQR, combatQR, battle.RegionID, 90, now)
		if err != nil {
			return out, err
		}
		if len(samples) > 0 {
			st := statsFromSamples(battle.RegionID, 90, samples, mix)
			baseline = &st
			baselineScope = "lazy_region"
		}
	}
	if baseline == nil || baseline.SampleN == 0 {
		baseline, err = loadStoredBaseline(ctx, combatQR, 0, 90)
		if err != nil {
			return out, err
		}
		baselineScope = "global"
		if baseline == nil || baseline.SampleN == 0 {
			samples, mix, err := computeBaselineSamplesQR(ctx, marketQR, combatQR, 0, 90, now)
			if err != nil {
				return out, err
			}
			if len(samples) > 0 {
				st := statsFromSamples(0, 90, samples, mix)
				baseline = &st
				baselineScope = "lazy_global"
			}
		}
	}
	rarity := 0.5
	baselineSource := "none"
	baselineSample := 0
	baselineWindow := 90
	if baseline != nil && baseline.SampleN > 0 {
		rarity = rarityFromBaseline(destroyed, baseline)
		baselineSource = baseline.SourceMix
		if baselineSource == "" {
			baselineSource = "stored"
		}
		if baselineScope != "region" {
			baselineSource = baselineScope + ":" + baselineSource
		}
		baselineSample = baseline.SampleN
		baselineWindow = baseline.WindowDays
	} else {
		warnings = append(warnings, "no combat baseline available; rarity neutral at 50%")
		baselineScope = "none"
	}
	out.RarityPct = rarity * 100
	out.BaselineSample = baselineSample
	out.BaselineSource = baselineSource
	out.BaselineWindow = baselineWindow

	// 3. Absorption and production context from MER region figures (with
	// market_history fallback for trade).
	rName := battle.RegionName
	if rName == "" {
		rName, err = regionNameQR(ctx, combatQR, battle.RegionID)
		if err != nil {
			return out, err
		}
	}
	tradeMonthly, err := latestRegionFigureQR(ctx, marketQR, rName, "trade_value")
	if err != nil {
		return out, err
	}
	tradeDaily := 0.0
	tradeSource := "none"
	if tradeMonthly > 0 {
		tradeDaily = tradeMonthly / 30
		tradeSource = "mer_region_figures"
	}
	if tradeDaily <= 0 && battle.RegionID > 0 {
		var histTotal float64
		fromDay := now.AddDate(0, 0, -30).Format("2006-01-02")
		toDay := now.Format("2006-01-02")
		err := marketQR.queryRow(ctx, `SELECT COALESCE(SUM(average*volume),0) FROM market_history
			WHERE region_id=? AND day>=? AND day<=? AND outlier=0`, battle.RegionID, fromDay, toDay).Scan(&histTotal)
		if err != nil {
			return out, err
		}
		if histTotal > 0 {
			tradeDaily = histTotal / 30
			tradeSource = "market_history_30d"
		}
	}
	absorptionRaw := 0.0
	absorptionScore := 0.0
	if tradeDaily > 0 {
		tradeWindow := math.Max(tradeDaily*7, 1)
		absorptionRaw = replacement / tradeWindow
		absorptionScore = clamp01(absorptionRaw)
	} else {
		warnings = append(warnings, "no regional trade data; absorption is 0")
	}
	out.AbsorptionScore = absorptionScore
	out.TradeAbsorptionPct = absorptionRaw * 100

	produced, err := latestRegionFigureQR(ctx, marketQR, rName, "produced_value")
	if err != nil {
		return out, err
	}
	productionRaw := 0.0
	productionScore := 0.0
	productionSource := "none"
	if produced > 0 {
		productionSource = "mer_region_figures"
		productionRaw = replacement / math.Max(produced, 1)
		productionScore = clamp01(productionRaw)
	} else {
		warnings = append(warnings, "no MER production data for region; production pressure is 0")
	}
	out.ProductionScore = productionScore
	out.ProductionPct = productionRaw * 100

	// 4. Strategic share: capital + supercapital + structure + freighter losses
	// (freighter/jump freighter are capital-adjacent logistics targets).
	strategicClasses := map[string]bool{
		"capital": true, "supercapital": true, "structure": true, "freighter": true,
	}
	strategicISK := 0.0
	strategicSplit := map[string]float64{}
	srows, err := combatQR.query(ctx, `SELECT COALESCE(victim_ship_class,''), COALESCE(SUM(destroyed_isk),0)
		FROM battle_killmails WHERE battle_id=? GROUP BY victim_ship_class`, battle.ID)
	if err != nil {
		return out, err
	}
	for srows.Next() {
		var class string
		var isk float64
		if err := srows.Scan(&class, &isk); err != nil {
			srows.Close()
			return out, err
		}
		strategicSplit[class] = isk
		if strategicClasses[strings.ToLower(class)] {
			strategicISK += isk
		}
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return out, err
	}
	strategicShare := 0.0
	if destroyed > 0 {
		strategicShare = clamp01(strategicISK / destroyed)
	}
	out.StrategicShare = strategicShare

	// 5. Tempo: battles in the region last 7 days vs the prior 7 days.
	tempoScore := 0.0
	last7, prev7, last30 := 0, 0, 0
	if battle.RegionID > 0 {
		c7 := now.AddDate(0, 0, -7).Format(time.RFC3339)
		c14 := now.AddDate(0, 0, -14).Format(time.RFC3339)
		c30 := now.AddDate(0, 0, -30).Format(time.RFC3339)
		err := combatQR.queryRow(ctx, `SELECT
			COALESCE(SUM(CASE WHEN started_at >= ? THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN started_at >= ? AND started_at < ? THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN started_at >= ? THEN 1 ELSE 0 END),0)
			FROM battles WHERE region_id=? AND started_at >= ?`, c7, c14, c7, c30, battle.RegionID, c30).Scan(&last7, &prev7, &last30)
		if err != nil {
			return out, err
		}
	}
	tempoRatio := float64(last7) / float64(max(prev7, 1))
	tempoScore = clamp01((tempoRatio - 0.5) / 2)
	out.TempoScore = tempoScore

	// 6. Impact score.
	out.ScaleScore = scale
	impact := 100 * (0.25*scale + 0.25*rarity + 0.15*absorptionScore + 0.10*productionScore +
		0.15*strategicShare + 0.10*tempoScore)
	out.ImpactScore = clampF(impact, 0, 100)

	// 7. Confidence: valuation 50%, baseline sample 10%, region visibility 25%,
	// price coverage 15%.
	conf := 50 * (valConfidence / 100)
	switch {
	case baselineSample >= 20:
		conf += 10
	case baselineSample >= 5:
		conf += 5
	}
	visibility := 5.0
	visibilityLabel := "unknown"
	if battle.RegionID > 0 {
		var activeOrders int
		var spaceClass string
		err := combatQR.queryRow(ctx, `SELECT active_orders, COALESCE(space_class,'') FROM regions WHERE region_id=?`, battle.RegionID).
			Scan(&activeOrders, &spaceClass)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		lowerClass := strings.ToLower(spaceClass)
		switch {
		case strings.Contains(lowerClass, "wormhole"):
			visibility = 5
			visibilityLabel = "wormhole"
		case activeOrders > 0:
			visibility = 25
			visibilityLabel = "market"
		case err == nil:
			visibility = 10
			visibilityLabel = "low_visibility"
		default:
			visibility = 5
			visibilityLabel = "unknown"
		}
	}
	conf += visibility
	conf += 15 * coverage
	out.Confidence = clampF(conf, 0, 100)

	out.Components = map[string]any{
		"weights": map[string]float64{
			"scale": 0.25, "rarity": 0.25, "absorption": 0.15,
			"production": 0.10, "strategic_share": 0.15, "tempo": 0.10,
		},
		"components": map[string]float64{
			"scale": scale, "rarity": rarity, "absorption": absorptionScore,
			"production": productionScore, "strategic_share": strategicShare, "tempo": tempoScore,
		},
		"baseline": map[string]any{
			"window_days": baselineWindow,
			"sample_n":    baselineSample,
			"source":      baselineSource,
			"scope":       baselineScope,
		},
		"inputs": map[string]any{
			"destroyed_isk":              destroyed,
			"replacement_demand_isk":     replacement,
			"trade_daily_isk":            tradeDaily,
			"trade_window_isk":           tradeDaily * 7,
			"trade_source":               tradeSource,
			"produced_value":             produced,
			"production_source":          productionSource,
			"strategic_isk":              strategicISK,
			"strategic_split":            strategicSplit,
			"tempo_last_7d":              last7,
			"tempo_prev_7d":              prev7,
			"tempo_last_30d":             last30,
			"tempo_ratio":                tempoRatio,
			"valuation_confidence":       valConfidence,
			"price_coverage":             coverage,
			"region_visibility":          visibilityLabel,
			"region_visibility_pts":      visibility,
			"scale_cap_isk":              combatImpactScaleCapISK,
			"strategic_classes_included": []string{"capital", "supercapital", "structure", "freighter"},
		},
		"warnings": warnings,
	}
	compJSON, err := json.Marshal(out.Components)
	if err != nil {
		return out, err
	}
	_, err = combatQR.exec(ctx, `INSERT INTO battle_impact (battle_id, region_id, impact_score, scale_score, rarity_pct,
		absorption_score, production_score, strategic_share, tempo_score, trade_absorption_pct, production_pct,
		baseline_window, baseline_sample, baseline_source, confidence, computed_at, components_json)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (battle_id) DO UPDATE SET region_id=excluded.region_id, impact_score=excluded.impact_score,
			scale_score=excluded.scale_score, rarity_pct=excluded.rarity_pct, absorption_score=excluded.absorption_score,
			production_score=excluded.production_score, strategic_share=excluded.strategic_share,
			tempo_score=excluded.tempo_score, trade_absorption_pct=excluded.trade_absorption_pct,
			production_pct=excluded.production_pct, baseline_window=excluded.baseline_window,
			baseline_sample=excluded.baseline_sample, baseline_source=excluded.baseline_source,
			confidence=excluded.confidence, computed_at=excluded.computed_at, components_json=excluded.components_json`,
		out.BattleID, out.RegionID, out.ImpactScore, out.ScaleScore, out.RarityPct, out.AbsorptionScore,
		out.ProductionScore, out.StrategicShare, out.TempoScore, out.TradeAbsorptionPct, out.ProductionPct,
		out.BaselineWindow, out.BaselineSample, out.BaselineSource, out.Confidence, out.ComputedAt, string(compJSON))
	if err != nil {
		return out, err
	}
	if _, err := combatQR.exec(ctx, `UPDATE battles SET impact_score=? WHERE id=?`, out.ImpactScore, battle.ID); err != nil {
		return out, err
	}
	return out, nil
}

// RunBaselineRefresh rebuilds combat_baselines for all regions and the global
// region 0 for 90- and 180-day windows from MER battles and imported battles.
func (c *Combat) RunBaselineRefresh(ctx context.Context) error {
	now := time.Now().UTC()
	rows, err := c.DB.query(ctx, `SELECT region_id FROM regions ORDER BY region_id`)
	if err != nil {
		return err
	}
	regionIDs := []int{0}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if id > 0 {
			regionIDs = append(regionIDs, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var stats []baselineStats
	for _, window := range []int{90, 180} {
		for _, rid := range regionIDs {
			samples, mix, err := computeBaselineSamplesQR(ctx, c.Market, c.DB, rid, window, now)
			if err != nil {
				return err
			}
			if len(samples) == 0 {
				continue
			}
			stats = append(stats, statsFromSamples(rid, window, samples, mix))
		}
	}
	tx, err := c.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qr := &txRunner{tx: tx, d: c.DB}
	if _, err := qr.exec(ctx, `DELETE FROM combat_baselines WHERE window_days IN (90,180)`); err != nil {
		return err
	}
	stamp := now.Format(time.RFC3339)
	for _, st := range stats {
		if st.SampleN == 0 {
			continue
		}
		if _, err := qr.exec(ctx, `INSERT INTO combat_baselines (region_id, window_days, sample_n, p50, p75, p90, p95,
			p99, max_value, mean_value, source_mix, computed_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			st.RegionID, st.WindowDays, st.SampleN, st.P50, st.P75, st.P90, st.P95, st.P99, st.MaxValue, st.Mean,
			st.SourceMix, stamp); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RunRollup rebuilds combat_region_daily for the retained window from imported
// killmails and MER kills_region rows.
func (c *Combat) RunRollup(ctx context.Context) (RollupResult, error) {
	res := RollupResult{}
	now := time.Now().UTC()
	startDay := now.AddDate(0, 0, -400).Format("2006-01-02")
	today := now.Format("2006-01-02")
	var minImported, maxImported string
	if err := c.DB.queryRow(ctx, `SELECT COALESCE(MIN(substr(occurred_at,1,10)),''), COALESCE(MAX(substr(occurred_at,1,10)),'')
		FROM battle_killmails`).Scan(&minImported, &maxImported); err != nil {
		return res, err
	}
	var minMER, maxMER string
	if err := c.Market.queryRow(ctx, `SELECT COALESCE(MIN(day),''), COALESCE(MAX(day),'')
		FROM mer_series WHERE dataset='kills_region'`).Scan(&minMER, &maxMER); err != nil {
		return res, err
	}
	if minImported != "" && minImported < startDay {
		startDay = minImported
	}
	if minMER != "" && minMER < startDay {
		startDay = minMER
	}
	endDay := today
	for _, d := range []string{maxImported, maxMER} {
		if d != "" && d > endDay {
			endDay = d
		}
	}
	if startDay > endDay {
		startDay = endDay
	}
	type dayKey struct {
		regionID int
		day      string
	}
	rowsOut := map[dayKey]*RegionDailyRow{}
	ensure := func(regionID int, day string) *RegionDailyRow {
		k := dayKey{regionID, day}
		r := rowsOut[k]
		if r == nil {
			r = &RegionDailyRow{Day: day}
			rowsOut[k] = r
		}
		return r
	}
	// Imported killmail aggregates.
	irows, err := c.DB.query(ctx, `SELECT region_id, substr(occurred_at,1,10) AS day, COUNT(*),
		COALESCE(SUM(destroyed_isk),0), COALESCE(SUM(dropped_isk),0), COUNT(DISTINCT battle_id),
		COUNT(DISTINCT CASE WHEN victim_character_id > 0 THEN victim_character_id END),
		COALESCE(SUM(CASE WHEN victim_ship_class IN ('capital','supercapital') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN victim_ship_class='structure' THEN 1 ELSE 0 END),0)
		FROM battle_killmails WHERE substr(occurred_at,1,10) >= ?
		GROUP BY region_id, substr(occurred_at,1,10)`, startDay)
	if err != nil {
		return res, err
	}
	type impAgg struct {
		kills, battles, pilots, caps, structs int
		destroyed, dropped                    float64
	}
	imported := map[dayKey]impAgg{}
	for irows.Next() {
		var rid, kills, battles, pilots, caps, structs int
		var day string
		var destroyed, dropped float64
		if err := irows.Scan(&rid, &day, &kills, &destroyed, &dropped, &battles, &pilots, &caps, &structs); err != nil {
			irows.Close()
			return res, err
		}
		if rid <= 0 {
			continue
		}
		k := dayKey{rid, day}
		imported[k] = impAgg{kills: kills, battles: battles, pilots: pilots, caps: caps, structs: structs, destroyed: destroyed, dropped: dropped}
	}
	irows.Close()
	if err := irows.Err(); err != nil {
		return res, err
	}
	for k, a := range imported {
		r := ensure(k.regionID, k.day)
		r.ImportedKills = a.kills
		r.ImportedBattles = a.battles
		r.ImportedISKDestroyed = a.destroyed
		r.Battles = a.battles
		r.Kills = a.kills
		r.ISKDestroyed = a.destroyed
		r.ISKDropped = a.dropped
		r.UniquePilots = a.pilots
		r.CapitalLosses = a.caps
		r.StructureLosses = a.structs
	}
	// MER kills_region monthly rows.
	regionByName, err := regionIDByName(ctx, c.DB)
	if err != nil {
		return res, err
	}
	mrows, err := c.Market.query(ctx, `SELECT day, k, metric, value FROM mer_series
		WHERE dataset='kills_region' AND day>=? AND metric IN ('kills','isk_destroyed','isk_lost') ORDER BY day, k`, startDay)
	if err != nil {
		return res, err
	}
	type merKillAgg struct {
		kills, destroyed, lost float64
		hasD, hasL             bool
	}
	merAgg := map[string]*merKillAgg{}
	var merKeys []string
	for mrows.Next() {
		var day, k, metric string
		var value float64
		if err := mrows.Scan(&day, &k, &metric, &value); err != nil {
			mrows.Close()
			return res, err
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			continue
		}
		key := day + "|" + k
		a := merAgg[key]
		if a == nil {
			a = &merKillAgg{}
			merAgg[key] = a
			merKeys = append(merKeys, key)
		}
		switch metric {
		case "kills":
			a.kills += value
		case "isk_destroyed":
			a.destroyed += value
			a.hasD = true
		case "isk_lost":
			a.lost += value
			a.hasL = true
		}
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return res, err
	}
	for _, key := range merKeys {
		sep := strings.IndexByte(key, '|')
		if sep < 0 {
			continue
		}
		day := key[:sep]
		kName := strings.TrimSpace(key[sep+1:])
		rid := regionByName[kName]
		if rid <= 0 {
			continue
		}
		a := merAgg[key]
		isk := 0.0
		if a.hasD {
			isk = a.destroyed
		} else if a.hasL {
			isk = a.lost
		}
		r := ensure(rid, day)
		r.MERKills = a.kills
		r.MERISKDestroyed = isk
		if r.ImportedKills == 0 && r.ImportedBattles == 0 {
			r.Kills = int(math.Round(a.kills))
			r.ISKDestroyed = isk
		}
	}
	// Coverage flags and deterministic ordering.
	type rollupRow struct {
		rid int
		row RegionDailyRow
	}
	list := make([]rollupRow, 0, len(rowsOut))
	daySet := map[string]bool{}
	regionSet := map[int]bool{}
	for k, r := range rowsOut {
		hasImp := r.ImportedKills > 0 || r.ImportedBattles > 0
		hasMer := r.MERKills > 0 || r.MERISKDestroyed > 0
		switch {
		case hasImp && hasMer:
			r.SourceCoverage = "imported+mer"
		case hasImp:
			r.SourceCoverage = "imported"
		case hasMer:
			r.SourceCoverage = "mer"
		}
		if strings.TrimSpace(r.Day) == "" {
			continue
		}
		list = append(list, rollupRow{rid: k.regionID, row: *r})
		daySet[r.Day] = true
		regionSet[k.regionID] = true
		res.Rows++
		res.ImportedKills += r.ImportedKills
		res.ImportedBattles += r.ImportedBattles
		res.MERKills += r.MERKills
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].row.Day != list[j].row.Day {
			return list[i].row.Day < list[j].row.Day
		}
		if list[i].rid != list[j].rid {
			return list[i].rid < list[j].rid
		}
		return list[i].row.SourceCoverage < list[j].row.SourceCoverage
	})
	tx, err := c.DB.DB.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	qr := &txRunner{tx: tx, d: c.DB}
	if _, err := qr.exec(ctx, `DELETE FROM combat_region_daily WHERE day>=? AND day<=?`, startDay, endDay); err != nil {
		return res, err
	}
	stamp := now.Format(time.RFC3339)
	for _, rr := range list {
		r := rr.row
		rid := rr.rid
		if rid <= 0 {
			continue
		}
		if _, err := qr.exec(ctx, `INSERT INTO combat_region_daily (day, region_id, kills, isk_destroyed, isk_dropped,
			battles, unique_pilots, capital_losses, structure_losses, imported_kills, imported_isk_destroyed,
			imported_battles, mer_kills, mer_isk_destroyed, source_coverage, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (region_id, day) DO UPDATE SET kills=excluded.kills, isk_destroyed=excluded.isk_destroyed,
				isk_dropped=excluded.isk_dropped, battles=excluded.battles, unique_pilots=excluded.unique_pilots,
				capital_losses=excluded.capital_losses, structure_losses=excluded.structure_losses,
				imported_kills=excluded.imported_kills, imported_isk_destroyed=excluded.imported_isk_destroyed,
				imported_battles=excluded.imported_battles, mer_kills=excluded.mer_kills,
				mer_isk_destroyed=excluded.mer_isk_destroyed, source_coverage=excluded.source_coverage,
				updated_at=excluded.updated_at`,
			r.Day, rid, r.Kills, r.ISKDestroyed, r.ISKDropped, r.Battles, r.UniquePilots, r.CapitalLosses,
			r.StructureLosses, r.ImportedKills, r.ImportedISKDestroyed, r.ImportedBattles, r.MERKills,
			r.MERISKDestroyed, r.SourceCoverage, stamp); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Days = len(daySet)
	res.Regions = len(regionSet)
	res.FromDay = startDay
	res.ToDay = endDay
	return res, nil
}

// RunValuationRefresh revalues recent battles (newest-first processing order
// is by stale updated_at/imported_at) and recomputes their impact.
func (c *Combat) RunValuationRefresh(ctx context.Context, recentDays int, limit int) error {
	if recentDays <= 0 {
		recentDays = 45
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -recentDays).Format(time.RFC3339)
	rows, err := c.DB.query(ctx, `SELECT id FROM battles WHERE started_at >= ? ORDER BY updated_at ASC, imported_at ASC LIMIT ?`, cutoff, limit)
	if err != nil {
		return err
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var firstErr error
	for _, id := range ids {
		if _, err := c.RevalueBattle(ctx, id); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
