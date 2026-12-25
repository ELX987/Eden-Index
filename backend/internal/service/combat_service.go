package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// NormalizeTimeBound accepts a YYYY-MM-DD day or an RFC3339 timestamp and
// returns a UTC RFC3339 string suitable for started_at comparisons. An empty
// input returns an empty string.
func NormalizeTimeBound(raw string, endOfDay bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) == 10 {
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return "", fmt.Errorf("%w: invalid date %q", ErrInvalidInput, raw)
		}
		t = t.UTC()
		if endOfDay {
			t = t.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
		}
		return t.Format(time.RFC3339), nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339), nil
		}
	}
	return "", fmt.Errorf("%w: invalid time %q", ErrInvalidInput, raw)
}

const battleSummaryCols = `id, source, source_id, source_url, title, started_at, ended_at, region_id, region_name,
	system_id, system_name, constellation, security, security_band, scope, grouping_method, grouping_confidence,
	is_skirmish, killmail_count, destroyed_isk, dropped_isk, gross_loss_isk, insurance_est_isk, net_loss_isk,
	replacement_demand_isk, confidence, impact_score, valuation_as_of, imported_at`

func scanBattleSummary(sc interface{ Scan(...any) error }) (BattleSummary, error) {
	var b BattleSummary
	var skirmish int
	err := sc.Scan(&b.ID, &b.Source, &b.SourceID, &b.SourceURL, &b.Title, &b.StartedAt, &b.EndedAt,
		&b.RegionID, &b.RegionName, &b.SystemID, &b.SystemName, &b.Constellation, &b.Security, &b.SecurityBand,
		&b.Scope, &b.GroupingMethod, &b.GroupingConfidence, &skirmish, &b.KillmailCount, &b.DestroyedISK,
		&b.DroppedISK, &b.GrossLossISK, &b.InsuranceEstISK, &b.NetLossISK, &b.ReplacementDemandISK,
		&b.Confidence, &b.ImpactScore, &b.ValuationAsOf, &b.ImportedAt)
	if err != nil {
		return b, err
	}
	b.IsSkirmish = skirmish != 0
	return b, nil
}

func getBattleSummaryQR(ctx context.Context, qr queryRunner, id int) (BattleSummary, error) {
	b, err := scanBattleSummary(qr.queryRow(ctx, `SELECT `+battleSummaryCols+` FROM battles WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return BattleSummary{}, ErrNotFound
	}
	return b, err
}

// GetBattleSummary returns one battle summary or ErrNotFound.
func (c *Combat) GetBattleSummary(ctx context.Context, id int) (BattleSummary, error) {
	return getBattleSummaryQR(ctx, c.DB, id)
}

func listBattleSummariesQR(ctx context.Context, qr queryRunner, where, order string, args []any, limit, offset int) ([]BattleSummary, error) {
	q := `SELECT ` + battleSummaryCols + ` FROM battles` + where + ` ORDER BY ` + order
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
		if offset > 0 {
			q += ` OFFSET ?`
			args = append(args, offset)
		}
	}
	rows, err := qr.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BattleSummary{}
	for rows.Next() {
		b, err := scanBattleSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListBattles filters, sorts and paginates battles and returns filtered-set
// aggregates in summary.
func (c *Combat) ListBattles(ctx context.Context, f BattleFilter) (BattleListResponse, error) {
	resp := BattleListResponse{
		Limit:   f.Limit,
		Offset:  f.Offset,
		Battles: []BattleSummary{},
	}
	if resp.Limit <= 0 {
		resp.Limit = 25
	}
	if resp.Limit > 100 {
		resp.Limit = 100
	}
	if resp.Offset < 0 {
		resp.Offset = 0
	}
	var where []string
	var args []any
	if f.RegionID > 0 {
		where = append(where, "region_id=?")
		args = append(args, f.RegionID)
	}
	if f.SystemID > 0 {
		where = append(where, "system_id=?")
		args = append(args, f.SystemID)
	}
	if f.From != "" {
		where = append(where, "started_at >= ?")
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, "started_at <= ?")
		args = append(args, f.To)
	}
	if src := strings.TrimSpace(f.Source); src != "" {
		if strings.EqualFold(src, "related") {
			src = "zkill-related"
		}
		where = append(where, "LOWER(source)=LOWER(?)")
		args = append(args, cleanString(src, 64))
	}
	if f.MinValue != nil {
		where = append(where, "destroyed_isk >= ?")
		args = append(args, *f.MinValue)
	}
	if f.MaxValue != nil {
		where = append(where, "destroyed_isk <= ?")
		args = append(args, *f.MaxValue)
	}
	if f.MinImpact != nil {
		where = append(where, "impact_score >= ?")
		args = append(args, *f.MinImpact)
	}
	if f.MaxImpact != nil {
		where = append(where, "impact_score <= ?")
		args = append(args, *f.MaxImpact)
	}
	if f.MinConfidence != nil {
		where = append(where, "confidence >= ?")
		args = append(args, *f.MinConfidence)
	}
	if f.Skirmish != nil && !*f.Skirmish {
		where = append(where, "is_skirmish=0")
	}
	if f.ShipClass != "" {
		class := strings.ToLower(strings.TrimSpace(f.ShipClass))
		switch class {
		case "capitals", "capital", "supercapital":
			where = append(where, `EXISTS (SELECT 1 FROM battle_killmails bk WHERE bk.battle_id=battles.id AND bk.victim_ship_class IN ('capital','supercapital'))`)
		default:
			where = append(where, `EXISTS (SELECT 1 FROM battle_killmails bk WHERE bk.battle_id=battles.id AND bk.victim_ship_class=?)`)
			args = append(args, class)
		}
	}
	if f.TypeID > 0 {
		where = append(where, `EXISTS (SELECT 1 FROM battle_killmails bk WHERE bk.battle_id=battles.id AND
			(bk.victim_ship_type_id=? OR EXISTS (SELECT 1 FROM killmail_items ki WHERE ki.killmail_id=bk.killmail_id AND ki.item_type_id=?)))`)
		args = append(args, f.TypeID, f.TypeID)
	}
	if q := cleanString(f.Q, 100); q != "" {
		pattern := "%" + strings.ToLower(q) + "%"
		where = append(where, `(LOWER(title) LIKE ? OR LOWER(system_name) LIKE ? OR LOWER(region_name) LIKE ?)`)
		args = append(args, pattern, pattern, pattern)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	var sumDestroyed, sumDropped, avgImpact, maxImpact float64
	var sumKills int
	err := c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(destroyed_isk),0), COALESCE(SUM(dropped_isk),0),
		COALESCE(SUM(killmail_count),0), COALESCE(AVG(impact_score),0), COALESCE(MAX(impact_score),0)
		FROM battles`+whereSQL, args...).Scan(&total, &sumDestroyed, &sumDropped, &sumKills, &avgImpact, &maxImpact)
	if err != nil {
		return resp, err
	}
	order := "started_at DESC, id DESC"
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "", "recent":
		order = "started_at DESC, id DESC"
	case "destroyed":
		order = "destroyed_isk DESC, id DESC"
	case "impact":
		order = "impact_score DESC, id DESC"
	case "confidence":
		order = "confidence DESC, id DESC"
	case "kills":
		order = "killmail_count DESC, id DESC"
	}
	pageArgs := append([]any{}, args...)
	battles, err := listBattleSummariesQR(ctx, c.DB, whereSQL, order, pageArgs, resp.Limit, resp.Offset)
	if err != nil {
		return resp, err
	}
	resp.Total = total
	resp.Count = len(battles)
	resp.Battles = battles
	resp.Summary = BattleListSummary{
		DestroyedISK:  sumDestroyed,
		DroppedISK:    sumDropped,
		KillmailCount: sumKills,
		Battles:       total,
		AvgImpact:     avgImpact,
		MaxImpact:     maxImpact,
	}
	return resp, nil
}

const killmailCols = `killmail_id, battle_id, occurred_at, system_id, region_id, victim_character_id,
	victim_character_name, victim_corporation_id, victim_corporation_name, victim_alliance_id,
	victim_alliance_name, victim_ship_type_id, victim_ship_name, victim_ship_class, attacker_count,
	destroyed_isk, dropped_isk, gross_loss_isk, insurance_est_isk, net_loss_isk, total_value_isk,
	valuation_as_of, valuation_lag_days, price_coverage, confidence, source, attackers_json`

func scanKillmail(sc interface{ Scan(...any) error }) (KillmailSummary, error) {
	var k KillmailSummary
	var attackersJSON string
	err := sc.Scan(&k.KillmailID, &k.BattleID, &k.OccurredAt, &k.SystemID, &k.RegionID,
		&k.VictimCharacterID, &k.VictimCharacterName, &k.VictimCorporationID, &k.VictimCorporationName,
		&k.VictimAllianceID, &k.VictimAllianceName, &k.VictimShipTypeID, &k.VictimShipName,
		&k.VictimShipClass, &k.AttackerCount, &k.DestroyedISK, &k.DroppedISK, &k.GrossLossISK,
		&k.InsuranceEstISK, &k.NetLossISK, &k.TotalValueISK, &k.ValuationAsOf, &k.ValuationLagDays,
		&k.PriceCoverage, &k.Confidence, &k.Source, &attackersJSON)
	if err != nil {
		return k, err
	}
	k.Attackers = []StoredAttacker{}
	if strings.TrimSpace(attackersJSON) != "" {
		_ = json.Unmarshal([]byte(attackersJSON), &k.Attackers)
		if k.Attackers == nil {
			k.Attackers = []StoredAttacker{}
		}
	}
	k.Items = []KillmailItemDetail{}
	return k, nil
}

func loadKillmailItemsQR(ctx context.Context, qr queryRunner, ids []int64) (map[int64][]KillmailItemDetail, error) {
	out := map[int64][]KillmailItemDetail{}
	if len(ids) == 0 {
		return out, nil
	}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := qr.query(ctx, `SELECT killmail_id, item_index, item_type_id, item_name, quantity_destroyed,
			quantity_dropped, flag, singleton, is_bpc, is_hull, unit_value, value_basis, confidence
			FROM killmail_items WHERE killmail_id IN (`+placeholders(len(chunk))+`) ORDER BY killmail_id, item_index`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var kid int64
			var it KillmailItemDetail
			var singleton, isBPC, isHull int
			if err := rows.Scan(&kid, &it.ItemIndex, &it.TypeID, &it.Name, &it.QuantityDestroyed,
				&it.QuantityDropped, &it.Flag, &singleton, &isBPC, &isHull, &it.UnitValue, &it.ValueBasis,
				&it.Confidence); err != nil {
				rows.Close()
				return nil, err
			}
			it.Singleton = singleton != 0
			it.IsBPC = isBPC != 0
			it.IsHull = isHull != 0
			out[kid] = append(out[kid], it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadKillmailDetailsQR(ctx context.Context, qr queryRunner, where, order string, args []any, limit, offset int, withItems bool) ([]KillmailDetail, error) {
	q := `SELECT ` + killmailCols + ` FROM battle_killmails` + where + ` ORDER BY ` + order
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
		if offset > 0 {
			q += ` OFFSET ?`
			args = append(args, offset)
		}
	}
	rows, err := qr.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []KillmailDetail{}
	ids := []int64{}
	for rows.Next() {
		k, err := scanKillmail(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, KillmailDetail{KillmailSummary: k})
		ids = append(ids, k.KillmailID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if withItems && len(ids) > 0 {
		items, err := loadKillmailItemsQR(ctx, qr, ids)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if list, ok := items[out[i].KillmailID]; ok {
				out[i].Items = list
			} else {
				out[i].Items = []KillmailItemDetail{}
			}
		}
	}
	return out, nil
}

func latestBattleValuationQR(ctx context.Context, qr queryRunner, battleID int) (BattleValuation, error) {
	val := BattleValuation{
		BattleID:           battleID,
		MethodologyVersion: CombatMethodologyVersion,
		Breakdown: ValuationBreakdown{
			BasisMix:  []BasisShare{},
			TopItems:  []TopItem{},
			Warnings:  []string{},
			Insurance: InsuranceBreakdown{AssumedLevelProbability: combatInsuranceAssumeProb},
		},
	}
	var breakdownJSON string
	err := qr.queryRow(ctx, `SELECT id, battle_id, as_of, methodology_version, destroyed_isk, dropped_isk,
		gross_loss_isk, insurance_basic_isk, insurance_expected_isk, insurance_max_isk, net_loss_isk,
		replacement_demand_isk, market_basis, coverage, confidence, lag_days, breakdown_json
		FROM battle_valuations WHERE battle_id=? ORDER BY id DESC LIMIT 1`, battleID).Scan(
		&val.ID, &val.BattleID, &val.AsOf, &val.MethodologyVersion, &val.DestroyedISK, &val.DroppedISK,
		&val.GrossLossISK, &val.InsuranceBasicISK, &val.InsuranceExpectedISK, &val.InsuranceMaxISK,
		&val.NetLossISK, &val.ReplacementDemandISK, &val.MarketBasis, &val.Coverage, &val.Confidence,
		&val.LagDays, &breakdownJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return val, nil
	}
	if err != nil {
		return val, err
	}
	if strings.TrimSpace(breakdownJSON) != "" {
		var bd ValuationBreakdown
		if err := json.Unmarshal([]byte(breakdownJSON), &bd); err == nil {
			if bd.BasisMix == nil {
				bd.BasisMix = []BasisShare{}
			}
			if bd.TopItems == nil {
				bd.TopItems = []TopItem{}
			}
			if bd.Warnings == nil {
				bd.Warnings = []string{}
			}
			val.Breakdown = bd
		}
	}
	return val, nil
}

func loadBattleImpactQR(ctx context.Context, qr queryRunner, battleID int) (BattleImpact, error) {
	out := BattleImpact{BattleID: battleID, Components: map[string]any{}}
	var compJSON string
	err := qr.queryRow(ctx, `SELECT battle_id, region_id, impact_score, scale_score, rarity_pct,
		absorption_score, production_score, strategic_share, tempo_score, trade_absorption_pct,
		production_pct, baseline_window, baseline_sample, baseline_source, confidence, computed_at,
		components_json FROM battle_impact WHERE battle_id=?`, battleID).Scan(
		&out.BattleID, &out.RegionID, &out.ImpactScore, &out.ScaleScore, &out.RarityPct,
		&out.AbsorptionScore, &out.ProductionScore, &out.StrategicShare, &out.TempoScore,
		&out.TradeAbsorptionPct, &out.ProductionPct, &out.BaselineWindow, &out.BaselineSample,
		&out.BaselineSource, &out.Confidence, &out.ComputedAt, &compJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if strings.TrimSpace(compJSON) != "" {
		var comp map[string]any
		if err := json.Unmarshal([]byte(compJSON), &comp); err == nil && comp != nil {
			out.Components = comp
		}
	}
	return out, nil
}

func (c *Combat) battleProvenance(ctx context.Context, battleID int) (map[string]any, error) {
	var raw string
	err := c.DB.queryRow(ctx, `SELECT provenance_json FROM battles WHERE id=?`, battleID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
			out = map[string]any{}
		}
	}
	return out, nil
}

// GetBattleDetail returns the full drill-down for a battle.
func (c *Combat) GetBattleDetail(ctx context.Context, battleID int) (*BattleDetail, error) {
	summary, err := getBattleSummaryQR(ctx, c.DB, battleID)
	if err != nil {
		return nil, err
	}
	provenance, err := c.battleProvenance(ctx, battleID)
	if err != nil {
		return nil, err
	}
	valuation, err := latestBattleValuationQR(ctx, c.DB, battleID)
	if err != nil {
		return nil, err
	}
	impact, err := loadBattleImpactQR(ctx, c.DB, battleID)
	if err != nil {
		return nil, err
	}
	if impact.RegionID == 0 {
		impact.RegionID = summary.RegionID
	}
	detail := &BattleDetail{
		Battle: BattleHeader{
			BattleSummary: summary,
			Provenance:    provenance,
			Valuation:     valuation,
			Impact:        impact,
		},
		Valuation:        valuation,
		Impact:           impact,
		Timeline:         []BattleTimelineBucket{},
		ShipBreakdown:    []BattleShipBreakdown{},
		ItemBreakdown:    []BattleItemBreakdown{},
		Participants:     []BattleParticipant{},
		Killmails:        []KillmailDetail{},
		ValuationHistory: []ValuationHistoryRow{},
		Provenance:       provenance,
	}
	// Timeline in 5-minute UTC buckets.
	trows, err := c.DB.query(ctx, `SELECT occurred_at, destroyed_isk, dropped_isk FROM battle_killmails
		WHERE battle_id=? ORDER BY occurred_at, killmail_id`, battleID)
	if err != nil {
		return nil, err
	}
	type bucket struct {
		t         time.Time
		kills     int
		destroyed float64
		dropped   float64
	}
	buckets := map[int64]*bucket{}
	for trows.Next() {
		var occ string
		var destroyed, dropped float64
		if err := trows.Scan(&occ, &destroyed, &dropped); err != nil {
			trows.Close()
			return nil, err
		}
		t, err := parseCombatTime(occ)
		if err != nil {
			continue
		}
		trunc := t.UTC().Truncate(5 * time.Minute)
		key := trunc.Unix()
		b := buckets[key]
		if b == nil {
			b = &bucket{t: trunc}
			buckets[key] = b
		}
		b.kills++
		b.destroyed += destroyed
		b.dropped += dropped
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return nil, err
	}
	keys := make([]int64, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		b := buckets[k]
		detail.Timeline = append(detail.Timeline, BattleTimelineBucket{
			Time:         b.t.UTC().Format(time.RFC3339),
			Kills:        b.kills,
			DestroyedISK: b.destroyed,
			DroppedISK:   b.dropped,
		})
	}
	// Ship breakdown.
	srows, err := c.DB.query(ctx, `SELECT victim_ship_type_id, COALESCE(MAX(victim_ship_name),''),
		COALESCE(MAX(victim_ship_class),''), COUNT(*), COALESCE(SUM(destroyed_isk),0)
		FROM battle_killmails WHERE battle_id=? GROUP BY victim_ship_type_id
		ORDER BY COALESCE(SUM(destroyed_isk),0) DESC, COUNT(*) DESC, victim_ship_type_id ASC LIMIT 100`, battleID)
	if err != nil {
		return nil, err
	}
	for srows.Next() {
		var row BattleShipBreakdown
		if err := srows.Scan(&row.TypeID, &row.Name, &row.ShipClass, &row.Losses, &row.DestroyedISK); err != nil {
			srows.Close()
			return nil, err
		}
		if row.Name == "" {
			row.Name = fmt.Sprintf("#%d", row.TypeID)
		}
		detail.ShipBreakdown = append(detail.ShipBreakdown, row)
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return nil, err
	}
	// Item breakdown.
	ibrows, err := c.DB.query(ctx, `SELECT ki.item_type_id, COALESCE(MAX(ki.item_name),''),
		COALESCE(SUM(ki.quantity_destroyed),0), COALESCE(SUM(ki.quantity_dropped),0),
		COALESCE(SUM(ki.quantity_destroyed*ki.unit_value),0), COALESCE(SUM(ki.quantity_dropped*ki.unit_value),0)
		FROM killmail_items ki JOIN battle_killmails bk ON bk.killmail_id=ki.killmail_id
		WHERE bk.battle_id=? GROUP BY ki.item_type_id
		ORDER BY COALESCE(SUM(ki.quantity_destroyed*ki.unit_value),0) DESC, ki.item_type_id ASC LIMIT 500`, battleID)
	if err != nil {
		return nil, err
	}
	for ibrows.Next() {
		var row BattleItemBreakdown
		if err := ibrows.Scan(&row.TypeID, &row.Name, &row.QuantityDestroyed, &row.QuantityDropped,
			&row.ISKDestroyed, &row.ISKDropped); err != nil {
			ibrows.Close()
			return nil, err
		}
		if row.Name == "" {
			row.Name = fmt.Sprintf("#%d", row.TypeID)
		}
		detail.ItemBreakdown = append(detail.ItemBreakdown, row)
	}
	ibrows.Close()
	if err := ibrows.Err(); err != nil {
		return nil, err
	}
	// Participants.
	prows, err := c.DB.query(ctx, `SELECT entity_type, entity_id, entity_name, role, kills, losses,
		isk_destroyed, isk_lost, ships_json, first_seen, last_seen FROM battle_participants
		WHERE battle_id=? ORDER BY (kills+losses) DESC, (isk_destroyed+isk_lost) DESC, entity_type ASC,
		entity_id ASC LIMIT 500`, battleID)
	if err != nil {
		return nil, err
	}
	for prows.Next() {
		var p BattleParticipant
		var shipsJSON string
		if err := prows.Scan(&p.EntityType, &p.EntityID, &p.Name, &p.Role, &p.Kills, &p.Losses,
			&p.ISKDestroyed, &p.ISKLost, &shipsJSON, &p.FirstSeen, &p.LastSeen); err != nil {
			prows.Close()
			return nil, err
		}
		p.Ships = []ParticipantShip{}
		if strings.TrimSpace(shipsJSON) != "" {
			_ = json.Unmarshal([]byte(shipsJSON), &p.Ships)
			if p.Ships == nil {
				p.Ships = []ParticipantShip{}
			}
		}
		detail.Participants = append(detail.Participants, p)
	}
	prows.Close()
	if err := prows.Err(); err != nil {
		return nil, err
	}
	// Killmails (first 100, chronological).
	kmWhere := " WHERE battle_id=?"
	kmArgs := []any{battleID}
	kms, err := loadKillmailDetailsQR(ctx, c.DB, kmWhere, "occurred_at ASC, killmail_id ASC", kmArgs, 100, 0, true)
	if err != nil {
		return nil, err
	}
	detail.Killmails = kms
	if err := c.DB.queryRow(ctx, `SELECT COUNT(*) FROM battle_killmails WHERE battle_id=?`, battleID).Scan(&detail.KillmailTotal); err != nil {
		return nil, err
	}
	// Regional context (best-effort; domain region 0 is not an error).
	if summary.RegionID > 0 {
		rc, err := c.RegionCombatSummary(ctx, summary.RegionID, 30)
		if err == nil {
			detail.RegionalContext = *rc
		} else {
			detail.RegionalContext = emptyRegionSummary(summary.RegionID, summary.RegionName, 30)
			detail.RegionalContext.Warnings = append(detail.RegionalContext.Warnings, "regional context unavailable: "+err.Error())
		}
	} else {
		detail.RegionalContext = emptyRegionSummary(0, "", 30)
		detail.RegionalContext.Warnings = append(detail.RegionalContext.Warnings, "battle has no resolved region")
	}
	// Valuation history.
	vhrows, err := c.DB.query(ctx, `SELECT id, as_of, destroyed_isk, dropped_isk, gross_loss_isk,
		net_loss_isk, confidence, lag_days, market_basis FROM battle_valuations WHERE battle_id=?
		ORDER BY id DESC LIMIT 50`, battleID)
	if err != nil {
		return nil, err
	}
	for vhrows.Next() {
		var v ValuationHistoryRow
		if err := vhrows.Scan(&v.ID, &v.AsOf, &v.DestroyedISK, &v.DroppedISK, &v.GrossLossISK,
			&v.NetLossISK, &v.Confidence, &v.LagDays, &v.MarketBasis); err != nil {
			vhrows.Close()
			return nil, err
		}
		detail.ValuationHistory = append(detail.ValuationHistory, v)
	}
	vhrows.Close()
	if err := vhrows.Err(); err != nil {
		return nil, err
	}
	return detail, nil
}

// GetBattleKillmails returns a sorted, paginated killmail list for a battle.
func (c *Combat) GetBattleKillmails(ctx context.Context, battleID int, sortBy, order string, limit, offset int) (KillmailListResponse, error) {
	resp := KillmailListResponse{Limit: limit, Offset: offset, Killmails: []KillmailDetail{}}
	if _, err := getBattleSummaryQR(ctx, c.DB, battleID); err != nil {
		return resp, err
	}
	if resp.Limit <= 0 {
		resp.Limit = 50
	}
	if resp.Limit > 200 {
		resp.Limit = 200
	}
	if resp.Offset < 0 {
		resp.Offset = 0
	}
	dir := "DESC"
	switch strings.ToLower(strings.TrimSpace(order)) {
	case "asc":
		dir = "ASC"
	case "desc", "":
		dir = "DESC"
	default:
		return resp, fmt.Errorf("%w: order must be asc or desc", ErrInvalidInput)
	}
	orderSQL := "occurred_at " + dir + ", killmail_id " + dir
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "", "time":
		orderSQL = "occurred_at " + dir + ", killmail_id " + dir
	case "value":
		orderSQL = "gross_loss_isk " + dir + ", killmail_id " + dir
	default:
		return resp, fmt.Errorf("%w: sort must be time or value", ErrInvalidInput)
	}
	var total int
	if err := c.DB.queryRow(ctx, `SELECT COUNT(*) FROM battle_killmails WHERE battle_id=?`, battleID).Scan(&total); err != nil {
		return resp, err
	}
	where := " WHERE battle_id=?"
	args := []any{battleID}
	kms, err := loadKillmailDetailsQR(ctx, c.DB, where, orderSQL, args, resp.Limit, resp.Offset, true)
	if err != nil {
		return resp, err
	}
	resp.Total = total
	resp.Count = len(kms)
	resp.Killmails = kms
	return resp, nil
}

// ExportBattleKillmails returns every killmail of a battle (without items) for
// CSV/JSON exports.
func (c *Combat) ExportBattleKillmails(ctx context.Context, battleID int) ([]KillmailDetail, error) {
	if _, err := getBattleSummaryQR(ctx, c.DB, battleID); err != nil {
		return nil, err
	}
	return loadKillmailDetailsQR(ctx, c.DB, " WHERE battle_id=?", "occurred_at ASC, killmail_id ASC", []any{battleID}, 0, 0, false)
}

// GetKillmail returns one killmail detail plus its battle summary link.
func (c *Combat) GetKillmail(ctx context.Context, killmailID int64) (*KillmailResponse, error) {
	if killmailID <= 0 {
		return nil, ErrNotFound
	}
	km, err := scanKillmail(c.DB.queryRow(ctx, `SELECT `+killmailCols+` FROM battle_killmails WHERE killmail_id=?`, killmailID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	items, err := loadKillmailItemsQR(ctx, c.DB, []int64{killmailID})
	if err != nil {
		return nil, err
	}
	if list, ok := items[killmailID]; ok {
		km.Items = list
	}
	if km.Items == nil {
		km.Items = []KillmailItemDetail{}
	}
	resp := &KillmailResponse{KillmailDetail: KillmailDetail{KillmailSummary: km}}
	if summary, err := getBattleSummaryQR(ctx, c.DB, km.BattleID); err == nil {
		resp.Battle = &summary
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Regional, system and overview views

func emptyRegionSummary(regionID int, regionName string, window int) RegionCombatSummary {
	return RegionCombatSummary{
		RegionID:   regionID,
		RegionName: regionName,
		WindowDays: window,
		AsOf:       nowStr(),
		Series:     []RegionDailyRow{},
		Systems:    []RegionSystemCombat{},
		TopHulls:   []RegionHullLoss{},
		Battles:    []BattleSummary{},
		Warnings:   []string{},
		Baseline:   RegionBaseline{WindowDays: 90},
	}
}

func tradeContextQR(ctx context.Context, marketQR queryRunner, regionID int, regionName string, now time.Time) (float64, string, error) {
	monthly, err := latestRegionFigureQR(ctx, marketQR, regionName, "trade_value")
	if err != nil {
		return 0, "", err
	}
	if monthly > 0 {
		return monthly / 30, "mer_region_figures", nil
	}
	if regionID <= 0 {
		return 0, "none", nil
	}
	var histTotal float64
	fromDay := now.AddDate(0, 0, -30).Format("2006-01-02")
	toDay := now.Format("2006-01-02")
	if err := marketQR.queryRow(ctx, `SELECT COALESCE(SUM(average*volume),0) FROM market_history
		WHERE region_id=? AND day>=? AND day<=? AND outlier=0`, regionID, fromDay, toDay).Scan(&histTotal); err != nil {
		return 0, "", err
	}
	if histTotal > 0 {
		return histTotal / 30, "market_history_30d", nil
	}
	return 0, "none", nil
}

func loadBestBaselineQR(ctx context.Context, qr queryRunner, regionID int) (*baselineStats, error) {
	for _, win := range []int{90, 180} {
		b, err := loadStoredBaseline(ctx, qr, regionID, win)
		if err != nil {
			return nil, err
		}
		if b != nil && b.SampleN > 0 {
			return b, nil
		}
	}
	if regionID != 0 {
		for _, win := range []int{90, 180} {
			b, err := loadStoredBaseline(ctx, qr, 0, win)
			if err != nil {
				return nil, err
			}
			if b != nil && b.SampleN > 0 {
				return b, nil
			}
		}
	}
	return nil, nil
}

func regionSeriesRows(ctx context.Context, combatQR, marketQR queryRunner, regionID int, regionName, fromDay, toDay, cutoff string) ([]RegionDailyRow, error) {
	rows, err := combatQR.query(ctx, `SELECT day, kills, isk_destroyed, isk_dropped, battles, unique_pilots,
		capital_losses, structure_losses, imported_kills, imported_isk_destroyed, imported_battles,
		mer_kills, mer_isk_destroyed, source_coverage FROM combat_region_daily
		WHERE region_id=? AND day>=? AND day<=? ORDER BY day`, regionID, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	out := []RegionDailyRow{}
	for rows.Next() {
		var r RegionDailyRow
		if err := rows.Scan(&r.Day, &r.Kills, &r.ISKDestroyed, &r.ISKDropped, &r.Battles, &r.UniquePilots,
			&r.CapitalLosses, &r.StructureLosses, &r.ImportedKills, &r.ImportedISKDestroyed,
			&r.ImportedBattles, &r.MERKills, &r.MERISKDestroyed, &r.SourceCoverage); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	// Fallback when rollups have not been built yet: compute in memory.
	byDay := map[string]*RegionDailyRow{}
	ensure := func(day string) *RegionDailyRow {
		r := byDay[day]
		if r == nil {
			r = &RegionDailyRow{Day: day}
			byDay[day] = r
		}
		return r
	}
	irows, err := combatQR.query(ctx, `SELECT substr(occurred_at,1,10) AS day, COUNT(*), COALESCE(SUM(destroyed_isk),0),
		COALESCE(SUM(dropped_isk),0), COUNT(DISTINCT battle_id),
		COUNT(DISTINCT CASE WHEN victim_character_id > 0 THEN victim_character_id END),
		COALESCE(SUM(CASE WHEN victim_ship_class IN ('capital','supercapital') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN victim_ship_class='structure' THEN 1 ELSE 0 END),0)
		FROM battle_killmails WHERE region_id=? AND occurred_at>=? GROUP BY substr(occurred_at,1,10)`, regionID, cutoff)
	if err != nil {
		return nil, err
	}
	for irows.Next() {
		var day string
		var kills, battles, pilots, caps, structs int
		var destroyed, dropped float64
		if err := irows.Scan(&day, &kills, &destroyed, &dropped, &battles, &pilots, &caps, &structs); err != nil {
			irows.Close()
			return nil, err
		}
		r := ensure(day)
		r.ImportedKills = kills
		r.ImportedBattles = battles
		r.ImportedISKDestroyed = destroyed
		r.Battles = battles
		r.Kills = kills
		r.ISKDestroyed = destroyed
		r.ISKDropped = dropped
		r.UniquePilots = pilots
		r.CapitalLosses = caps
		r.StructureLosses = structs
	}
	irows.Close()
	if err := irows.Err(); err != nil {
		return nil, err
	}
	if regionName != "" {
		mrows, err := marketQR.query(ctx, `SELECT day, metric, value FROM mer_series WHERE dataset='kills_region'
			AND k=? AND day>=? AND day<=? AND metric IN ('kills','isk_destroyed','isk_lost')`, regionName, fromDay, toDay)
		if err != nil {
			return nil, err
		}
		type merAgg struct {
			kills, destroyed, lost float64
			hasD, hasL             bool
		}
		m := map[string]*merAgg{}
		for mrows.Next() {
			var day, metric string
			var value float64
			if err := mrows.Scan(&day, &metric, &value); err != nil {
				mrows.Close()
				return nil, err
			}
			a := m[day]
			if a == nil {
				a = &merAgg{}
				m[day] = a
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
			return nil, err
		}
		for day, a := range m {
			r := ensure(day)
			r.MERKills = a.kills
			if a.hasD {
				r.MERISKDestroyed = a.destroyed
			} else if a.hasL {
				r.MERISKDestroyed = a.lost
			}
			if r.ImportedKills == 0 && r.ImportedBattles == 0 {
				r.Kills = int(a.kills + 0.5)
				r.ISKDestroyed = r.MERISKDestroyed
			}
		}
	}
	days := make([]string, 0, len(byDay))
	for d := range byDay {
		days = append(days, d)
	}
	sort.Strings(days)
	for _, d := range days {
		r := byDay[d]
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
		out = append(out, *r)
	}
	return out, nil
}

// RegionCombatSummary returns the regional combat overview for a window.
func (c *Combat) RegionCombatSummary(ctx context.Context, regionID int, windowDays int) (*RegionCombatSummary, error) {
	if regionID <= 0 {
		return nil, ErrNotFound
	}
	var regionName string
	err := c.DB.queryRow(ctx, `SELECT name FROM regions WHERE region_id=?`, regionID).Scan(&regionName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	regionName = cleanString(regionName, 200)
	if windowDays <= 0 {
		windowDays = 30
	}
	if windowDays < 7 {
		windowDays = 7
	}
	if windowDays > 365 {
		windowDays = 365
	}
	now := time.Now().UTC()
	fromDay := now.AddDate(0, 0, -windowDays).Format("2006-01-02")
	toDay := now.Format("2006-01-02")
	cutoff := fromDay + "T00:00:00Z"
	sum := emptyRegionSummary(regionID, regionName, windowDays)
	series, err := regionSeriesRows(ctx, c.DB, c.Market, regionID, regionName, fromDay, toDay, cutoff)
	if err != nil {
		return nil, err
	}
	sum.Series = series
	var merKills, merISK float64
	for _, r := range series {
		merKills += r.MERKills
		merISK += r.MERISKDestroyed
	}
	var impKills, impPilots, impCaps, impStructs int
	var impDestroyed, impDropped float64
	err = c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(destroyed_isk),0), COALESCE(SUM(dropped_isk),0),
		COUNT(DISTINCT CASE WHEN victim_character_id > 0 THEN victim_character_id END),
		COALESCE(SUM(CASE WHEN victim_ship_class IN ('capital','supercapital') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN victim_ship_class='structure' THEN 1 ELSE 0 END),0)
		FROM battle_killmails WHERE region_id=? AND occurred_at>=?`, regionID, cutoff).Scan(
		&impKills, &impDestroyed, &impDropped, &impPilots, &impCaps, &impStructs)
	if err != nil {
		return nil, err
	}
	var battlesCount int
	var replacement, avgImpact, maxImpact, avgConf float64
	err = c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(replacement_demand_isk),0),
		COALESCE(AVG(impact_score),0), COALESCE(MAX(impact_score),0), COALESCE(AVG(confidence),0)
		FROM battles WHERE region_id=? AND started_at>=?`, regionID, cutoff).Scan(
		&battlesCount, &replacement, &avgImpact, &maxImpact, &avgConf)
	if err != nil {
		return nil, err
	}
	tot := RegionCombatTotals{
		Battles:              battlesCount,
		Kills:                impKills,
		DestroyedISK:         impDestroyed,
		DroppedISK:           impDropped,
		ReplacementDemandISK: replacement,
		UniquePilots:         impPilots,
		CapitalLosses:        impCaps,
		StructureLosses:      impStructs,
		ImportedKills:        impKills,
		ImportedISKDestroyed: impDestroyed,
		MERKills:             merKills,
		MERISKDestroyed:      merISK,
		AvgImpact:            avgImpact,
		MaxImpact:            maxImpact,
	}
	if impKills == 0 && merKills > 0 {
		tot.Kills = int(merKills + 0.5)
		tot.DestroyedISK = merISK
	}
	sum.Summary = tot
	if battlesCount > 0 {
		sum.Confidence = clampF(avgConf, 0, 100)
	} else if merKills > 0 {
		sum.Confidence = 40
	}
	// Baseline.
	if b, err := loadBestBaselineQR(ctx, c.DB, regionID); err != nil {
		return nil, err
	} else if b != nil {
		sum.Baseline = RegionBaseline{
			WindowDays: b.WindowDays, SampleN: b.SampleN, P50: b.P50, P75: b.P75, P90: b.P90,
			P95: b.P95, P99: b.P99, MaxValue: b.MaxValue, SourceMix: b.SourceMix,
		}
	}
	// Market/production context.
	tradeDaily, tradeSource, err := tradeContextQR(ctx, c.Market, regionID, regionName, now)
	if err != nil {
		return nil, err
	}
	produced, err := latestRegionFigureQR(ctx, c.Market, regionName, "produced_value")
	if err != nil {
		return nil, err
	}
	prodSource := "none"
	if produced > 0 {
		prodSource = "mer_region_figures"
	}
	ctxOut := RegionCombatContext{
		TradeDailyISK:        tradeDaily,
		MonthlyProducedValue: produced,
		TradeSource:          tradeSource,
		ProductionSource:     prodSource,
	}
	if tradeDaily > 0 {
		ctxOut.TradeAbsorptionPct = replacement / mathMax(tradeDaily*7, 1) * 100
	}
	if produced > 0 {
		ctxOut.ProductionPressurePct = replacement / mathMax(produced, 1) * 100
	}
	sum.Context = ctxOut
	// Systems.
	srows, err := c.DB.query(ctx, `SELECT bk.system_id, COALESCE(s.name,''), COUNT(*),
		COALESCE(SUM(bk.destroyed_isk),0), COUNT(DISTINCT bk.battle_id)
		FROM battle_killmails bk LEFT JOIN solar_systems s ON s.system_id=bk.system_id
		WHERE bk.region_id=? AND bk.occurred_at>=? GROUP BY bk.system_id, s.name
		ORDER BY COALESCE(SUM(bk.destroyed_isk),0) DESC, bk.system_id ASC LIMIT 25`, regionID, cutoff)
	if err != nil {
		return nil, err
	}
	for srows.Next() {
		var row RegionSystemCombat
		if err := srows.Scan(&row.SystemID, &row.SystemName, &row.Kills, &row.ISKDestroyed, &row.Battles); err != nil {
			srows.Close()
			return nil, err
		}
		if row.SystemName == "" {
			row.SystemName = fmt.Sprintf("#%d", row.SystemID)
		}
		sum.Systems = append(sum.Systems, row)
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return nil, err
	}
	// Top hulls.
	hrows, err := c.DB.query(ctx, `SELECT victim_ship_type_id, COALESCE(MAX(victim_ship_name),''),
		COALESCE(MAX(victim_ship_class),''), COUNT(*), COALESCE(SUM(destroyed_isk),0)
		FROM battle_killmails WHERE region_id=? AND occurred_at>=? GROUP BY victim_ship_type_id
		ORDER BY COALESCE(SUM(destroyed_isk),0) DESC, COUNT(*) DESC, victim_ship_type_id ASC LIMIT 15`, regionID, cutoff)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var row RegionHullLoss
		if err := hrows.Scan(&row.TypeID, &row.Name, &row.ShipClass, &row.Losses, &row.ISKDestroyed); err != nil {
			hrows.Close()
			return nil, err
		}
		if row.Name == "" {
			row.Name = fmt.Sprintf("#%d", row.TypeID)
		}
		sum.TopHulls = append(sum.TopHulls, row)
	}
	hrows.Close()
	if err := hrows.Err(); err != nil {
		return nil, err
	}
	// Recent battles (up to 20).
	batches, err := listBattleSummariesQR(ctx, c.DB, ` WHERE region_id=? AND started_at>=?`,
		"started_at DESC, id DESC", []any{regionID, cutoff}, 20, 0)
	if err != nil {
		return nil, err
	}
	sum.Battles = batches
	sum.Sources = RegionCombatSources{
		MER:      merKills > 0 || merISK > 0 || tradeSource == "mer_region_figures" || prodSource == "mer_region_figures",
		Imported: impKills > 0 || battlesCount > 0,
	}
	if impKills == 0 {
		sum.Warnings = append(sum.Warnings, "no imported battles in this region window")
	}
	if !sum.Sources.MER {
		sum.Warnings = append(sum.Warnings, "no MER kills data for this region window")
	}
	if produced <= 0 {
		sum.Warnings = append(sum.Warnings, "no MER production data for region")
	}
	if sum.Baseline.SampleN == 0 {
		sum.Warnings = append(sum.Warnings, "no stored combat baseline for region")
	}
	return &sum, nil
}

func mathMax(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// SystemCombatSummary returns the system-level combat drill-down.
func (c *Combat) SystemCombatSummary(ctx context.Context, systemID int, windowDays int) (*SystemCombatSummary, error) {
	var sys SolarSystem
	err := c.DB.queryRow(ctx, `SELECT system_id, name, region_id, security, security_band, COALESCE(constellation,'')
		FROM solar_systems WHERE system_id=?`, systemID).Scan(&sys.SystemID, &sys.Name, &sys.RegionID,
		&sys.Security, &sys.SecurityBand, &sys.Constellation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	regionName, err := regionNameQR(ctx, c.DB, sys.RegionID)
	if err != nil {
		return nil, err
	}
	if windowDays <= 0 {
		windowDays = 90
	}
	if windowDays < 7 {
		windowDays = 7
	}
	if windowDays > 365 {
		windowDays = 365
	}
	now := time.Now().UTC()
	fromDay := now.AddDate(0, 0, -windowDays).Format("2006-01-02")
	cutoff := fromDay + "T00:00:00Z"
	out := &SystemCombatSummary{
		SystemID:        sys.SystemID,
		SystemName:      cleanString(sys.Name, 200),
		RegionID:        sys.RegionID,
		RegionName:      regionName,
		Security:        sys.Security,
		SecurityBand:    sys.SecurityBand,
		Constellation:   sys.Constellation,
		WindowDays:      windowDays,
		Battles:         []BattleSummary{},
		RecentKillmails: []KillmailSummary{},
		TopHulls:        []RegionHullLoss{},
		Warnings:        []string{},
	}
	var kills, pilots, caps, structs int
	var destroyed, dropped float64
	err = c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(destroyed_isk),0), COALESCE(SUM(dropped_isk),0),
		COUNT(DISTINCT CASE WHEN victim_character_id > 0 THEN victim_character_id END),
		COALESCE(SUM(CASE WHEN victim_ship_class IN ('capital','supercapital') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN victim_ship_class='structure' THEN 1 ELSE 0 END),0)
		FROM battle_killmails WHERE system_id=? AND occurred_at>=?`, systemID, cutoff).Scan(
		&kills, &destroyed, &dropped, &pilots, &caps, &structs)
	if err != nil {
		return nil, err
	}
	var battlesCount int
	err = c.DB.queryRow(ctx, `SELECT COUNT(DISTINCT battle_id) FROM battle_killmails WHERE system_id=? AND occurred_at>=?`,
		systemID, cutoff).Scan(&battlesCount)
	if err != nil {
		return nil, err
	}
	out.Summary = SystemCombatTotals{
		Battles:         battlesCount,
		Kills:           kills,
		DestroyedISK:    destroyed,
		DroppedISK:      dropped,
		UniquePilots:    pilots,
		CapitalLosses:   caps,
		StructureLosses: structs,
	}
	batches, err := listBattleSummariesQR(ctx, c.DB, ` WHERE system_id=? AND started_at>=?`,
		"started_at DESC, id DESC", []any{systemID, cutoff}, 20, 0)
	if err != nil {
		return nil, err
	}
	out.Battles = batches
	// Recent killmails (summary only).
	krows, err := c.DB.query(ctx, `SELECT `+killmailCols+` FROM battle_killmails WHERE system_id=?
		AND occurred_at>=? ORDER BY occurred_at DESC, killmail_id DESC LIMIT 25`, systemID, cutoff)
	if err != nil {
		return nil, err
	}
	for krows.Next() {
		k, err := scanKillmail(krows)
		if err != nil {
			krows.Close()
			return nil, err
		}
		out.RecentKillmails = append(out.RecentKillmails, k)
	}
	krows.Close()
	if err := krows.Err(); err != nil {
		return nil, err
	}
	hrows, err := c.DB.query(ctx, `SELECT victim_ship_type_id, COALESCE(MAX(victim_ship_name),''),
		COALESCE(MAX(victim_ship_class),''), COUNT(*), COALESCE(SUM(destroyed_isk),0)
		FROM battle_killmails WHERE system_id=? AND occurred_at>=? GROUP BY victim_ship_type_id
		ORDER BY COALESCE(SUM(destroyed_isk),0) DESC, COUNT(*) DESC, victim_ship_type_id ASC LIMIT 10`, systemID, cutoff)
	if err != nil {
		return nil, err
	}
	for hrows.Next() {
		var row RegionHullLoss
		if err := hrows.Scan(&row.TypeID, &row.Name, &row.ShipClass, &row.Losses, &row.ISKDestroyed); err != nil {
			hrows.Close()
			return nil, err
		}
		if row.Name == "" {
			row.Name = fmt.Sprintf("#%d", row.TypeID)
		}
		out.TopHulls = append(out.TopHulls, row)
	}
	hrows.Close()
	if err := hrows.Err(); err != nil {
		return nil, err
	}
	if kills == 0 {
		out.Warnings = append(out.Warnings, "no imported killmails for this system window")
	}
	return out, nil
}

// Overview returns the global combat overview for a window.
func (c *Combat) Overview(ctx context.Context, windowDays int) (*CombatOverview, error) {
	if windowDays <= 0 {
		windowDays = 30
	}
	if windowDays < 7 {
		windowDays = 7
	}
	if windowDays > 365 {
		windowDays = 365
	}
	now := time.Now().UTC()
	fromDay := now.AddDate(0, 0, -windowDays).Format("2006-01-02")
	cutoff := fromDay + "T00:00:00Z"
	out := &CombatOverview{
		AsOf:          now.Format(time.RFC3339),
		RecentBattles: []BattleSummary{},
		TopRegions:    []OverviewRegionRow{},
		RecentImports: []ImportJob{},
		Warnings:      []string{},
	}
	var battles int
	var replacement float64
	if err := c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(replacement_demand_isk),0) FROM battles
		WHERE started_at>=?`, cutoff).Scan(&battles, &replacement); err != nil {
		return nil, err
	}
	var kills int
	var destroyed, dropped float64
	if err := c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(destroyed_isk),0), COALESCE(SUM(dropped_isk),0)
		FROM battle_killmails WHERE occurred_at>=?`, cutoff).Scan(&kills, &destroyed, &dropped); err != nil {
		return nil, err
	}
	var regionsWithBattles int
	if err := c.DB.queryRow(ctx, `SELECT COUNT(DISTINCT region_id) FROM battles WHERE started_at>=? AND region_id>0`, cutoff).
		Scan(&regionsWithBattles); err != nil {
		return nil, err
	}
	out.Totals = OverviewTotals{
		Battles:              battles,
		Kills:                kills,
		DestroyedISK:         destroyed,
		DroppedISK:           dropped,
		ReplacementDemandISK: replacement,
		ImportedKillmails:    kills,
		RegionsWithBattles:   regionsWithBattles,
	}
	recent, err := listBattleSummariesQR(ctx, c.DB, "", "started_at DESC, id DESC", nil, 10, 0)
	if err != nil {
		return nil, err
	}
	out.RecentBattles = recent
	// Top regions by destroyed ISK in the window.
	rrows, err := c.DB.query(ctx, `SELECT bk.region_id, COALESCE(r.name,''), COUNT(DISTINCT bk.battle_id),
		COUNT(*), COALESCE(SUM(bk.destroyed_isk),0) FROM battle_killmails bk
		LEFT JOIN regions r ON r.region_id=bk.region_id
		WHERE bk.occurred_at>=? AND bk.region_id>0 GROUP BY bk.region_id, r.name
		ORDER BY COALESCE(SUM(bk.destroyed_isk),0) DESC LIMIT 8`, cutoff)
	if err != nil {
		return nil, err
	}
	for rrows.Next() {
		var row OverviewRegionRow
		if err := rrows.Scan(&row.RegionID, &row.RegionName, &row.Battles, &row.Kills, &row.ISKDestroyed); err != nil {
			rrows.Close()
			return nil, err
		}
		if row.RegionName == "" {
			row.RegionName = fmt.Sprintf("#%d", row.RegionID)
		}
		if err := c.DB.queryRow(ctx, `SELECT COALESCE(MAX(impact_score),0) FROM battles WHERE region_id=? AND started_at>=?`,
			row.RegionID, cutoff).Scan(&row.MaxImpact); err != nil {
			rrows.Close()
			return nil, err
		}
		out.TopRegions = append(out.TopRegions, row)
	}
	rrows.Close()
	if err := rrows.Err(); err != nil {
		return nil, err
	}
	imports, err := c.recentImportJobs(ctx, 10)
	if err != nil {
		return nil, err
	}
	if imports == nil {
		imports = []ImportJob{}
	}
	out.RecentImports = imports
	types, fetched, err := insuranceStatusQR(ctx, c.DB)
	if err != nil {
		return nil, err
	}
	stale := true
	if fetched != "" {
		if t, err := parseCombatTime(fetched); err == nil {
			stale = now.Sub(t) > 7*24*time.Hour
		}
	}
	out.Insurance = OverviewInsurance{Types: types, FetchedAt: fetched, Stale: stale}
	if err := c.DB.queryRow(ctx, `SELECT COUNT(*), COALESCE(MAX(day),'') FROM combat_region_daily`).
		Scan(&out.Rollup.Rows, &out.Rollup.LatestDay); err != nil {
		return nil, err
	}
	if battles == 0 {
		out.Warnings = append(out.Warnings, "no imported battles in this window yet")
	}
	if types == 0 {
		out.Warnings = append(out.Warnings, "insurance prices have not been fetched")
	} else if stale {
		out.Warnings = append(out.Warnings, "insurance prices are stale")
	}
	if out.Rollup.Rows == 0 {
		out.Warnings = append(out.Warnings, "combat rollups have not been built yet")
	}
	return out, nil
}
