package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
)

// ZkillGroup is one ship group's 30-day activity from Zkillboard.
type ZkillGroup struct {
	Name         string  `json:"name"`
	Kills        float64 `json:"kills"`
	ISKDestroyed float64 `json:"isk_destroyed"`
}

// ZkillStats is the external Zkillboard activity snapshot for one solar
// system over a 30-day window. Kills are ships destroyed; mining counts are
// destroyed/lost hulls in mining groups and ratting counts destroyed Ishtar,
// Gila and Thunderchild hulls. It supplements the MER/ESI threat inputs.
type ZkillStats struct {
	SystemID            int          `json:"system_id"`
	Kills               float64      `json:"kills_30d"`
	ISKDestroyed        float64      `json:"isk_destroyed_30d"`
	ISKLost             float64      `json:"isk_lost_30d"`
	CapitalEngagements  int          `json:"capital_engagements_30d"`
	SuperEngagements    int          `json:"super_engagements_30d"`
	BlackOpsEngagements int          `json:"blackops_engagements_30d"`
	MiningShips         int          `json:"mining_ships_30d"`
	RattingShips        int          `json:"ratting_ships_30d"`
	ActivePilots        float64      `json:"active_pilots_30d"`
	ActivityScore       float64      `json:"activity_score"`
	TopGroups           []ZkillGroup `json:"top_groups,omitempty"`
	ComputedAt          string       `json:"computed_at"`
	Source              string       `json:"source"`
}

// UpsertZkillStats stores the latest Zkillboard snapshot for a system.
func (d *Database) UpsertZkillStats(ctx context.Context, z ZkillStats) error {
	top := []byte("[]")
	if len(z.TopGroups) > 0 {
		b, err := json.Marshal(z.TopGroups)
		if err != nil {
			return err
		}
		top = b
	}
	computed := z.ComputedAt
	if computed == "" {
		computed = nowStr()
	}
	source := z.Source
	if source == "" {
		source = "zkillboard"
	}
	if z.ActivityScore == 0 {
		z.ActivityScore = zkillActivityScore(z)
	}
	_, err := d.exec(ctx, `INSERT INTO system_zkill
		(system_id, computed_at, kills_30d, isk_destroyed_30d, isk_lost_30d,
		 capital_engagements_30d, super_engagements_30d, blackops_engagements_30d,
		 mining_ships_30d, ratting_ships_30d, active_pilots_30d, activity_score,
		 top_groups, source)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (system_id) DO UPDATE SET
			computed_at=excluded.computed_at, kills_30d=excluded.kills_30d,
			isk_destroyed_30d=excluded.isk_destroyed_30d, isk_lost_30d=excluded.isk_lost_30d,
			capital_engagements_30d=excluded.capital_engagements_30d,
			super_engagements_30d=excluded.super_engagements_30d,
			blackops_engagements_30d=excluded.blackops_engagements_30d,
			mining_ships_30d=excluded.mining_ships_30d, ratting_ships_30d=excluded.ratting_ships_30d,
			active_pilots_30d=excluded.active_pilots_30d, activity_score=excluded.activity_score,
			top_groups=excluded.top_groups, source=excluded.source`,
		z.SystemID, computed, z.Kills, z.ISKDestroyed, z.ISKLost,
		z.CapitalEngagements, z.SuperEngagements, z.BlackOpsEngagements,
		z.MiningShips, z.RattingShips, z.ActivePilots, z.ActivityScore,
		string(top), source)
	return err
}

// ZkillRefreshSystems returns up to limit systems for the Zkillboard job:
// systems that already have a Zkill snapshot come first so existing rows are
// refreshed (and not orphaned when the catalog expands), followed by the
// highest-scoring systems without one.
func (d *Database) ZkillRefreshSystems(ctx context.Context, limit int) ([]int, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := d.query(ctx, `SELECT st.system_id
		FROM system_stats st
		LEFT JOIN system_zkill z ON z.system_id = st.system_id
		ORDER BY CASE WHEN z.system_id IS NOT NULL THEN 0 ELSE 1 END, st.score DESC, st.system_id
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int, 0, limit)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// ZkillStats returns the stored Zkillboard snapshot for a system, or nil when
// no row exists.
func (d *Database) ZkillStats(ctx context.Context, systemID int) (*ZkillStats, error) {
	var z ZkillStats
	var top, computed, source string
	err := d.queryRow(ctx, `SELECT system_id, kills_30d, isk_destroyed_30d, isk_lost_30d,
			capital_engagements_30d, super_engagements_30d, blackops_engagements_30d,
			mining_ships_30d, ratting_ships_30d, active_pilots_30d, activity_score,
			COALESCE(top_groups, ''), COALESCE(computed_at, ''), COALESCE(source, '')
		FROM system_zkill WHERE system_id=?`, systemID).Scan(
		&z.SystemID, &z.Kills, &z.ISKDestroyed, &z.ISKLost,
		&z.CapitalEngagements, &z.SuperEngagements, &z.BlackOpsEngagements,
		&z.MiningShips, &z.RattingShips, &z.ActivePilots, &z.ActivityScore,
		&top, &computed, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if top != "" {
		_ = json.Unmarshal([]byte(top), &z.TopGroups)
	}
	if z.ActivityScore == 0 {
		z.ActivityScore = zkillActivityScore(z)
	}
	z.ComputedAt = computed
	z.Source = source
	return &z, nil
}

// ZkillStatsStale reports whether a system's snapshot is missing or older
// than maxAge.
func (d *Database) ZkillStatsStale(ctx context.Context, systemID int, maxAge time.Duration) (bool, error) {
	var computed string
	err := d.queryRow(ctx, `SELECT COALESCE(computed_at, '') FROM system_zkill WHERE system_id=?`, systemID).Scan(&computed)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	t, err := time.Parse(time.RFC3339, computed)
	if err != nil {
		return true, nil
	}
	return time.Since(t) > maxAge, nil
}

// zkillActivityScore turns the raw external activity into a 0-100 score using
// log scaling so a single busy system cannot flatten every other system. The
// vulnerability blend itself lives in vulnerability.go.
func zkillActivityScore(z ZkillStats) float64 {
	logScale := func(v, max float64) float64 {
		if v <= 0 || max <= 0 {
			return 0
		}
		return clamp100(100 * math.Log10(1+v) / math.Log10(1+max))
	}
	kills := logScale(z.Kills, 5000)
	isk := logScale(z.ISKDestroyed, 1e12)
	capital := logScale(float64(z.CapitalEngagements), 200)
	super := logScale(float64(z.SuperEngagements), 50)
	blackops := logScale(float64(z.BlackOpsEngagements), 100)
	mining := logScale(float64(z.MiningShips), 500)
	ratting := logScale(float64(z.RattingShips), 2000)
	score := 0.30*kills + 0.20*isk + 0.15*capital + 0.12*super +
		0.08*blackops + 0.08*mining + 0.07*ratting
	return round1(clamp100(score))
}

// newZkillStatsFromRow builds a snapshot from the flattened system_zkill
// columns used by the vulnerability list/detail joins.
func newZkillStatsFromRow(systemID int, kills, iskDestroyed, iskLost float64,
	capitalEng, superEng, blackopsEng, mining, ratting int,
	activePilots, activityScore float64, topGroups, computedAt, source string) *ZkillStats {
	z := &ZkillStats{
		SystemID:            systemID,
		Kills:               kills,
		ISKDestroyed:        iskDestroyed,
		ISKLost:             iskLost,
		CapitalEngagements:  capitalEng,
		SuperEngagements:    superEng,
		BlackOpsEngagements: blackopsEng,
		MiningShips:         mining,
		RattingShips:        ratting,
		ActivePilots:        activePilots,
		ActivityScore:       activityScore,
		ComputedAt:          computedAt,
		Source:              source,
	}
	if topGroups != "" {
		_ = json.Unmarshal([]byte(topGroups), &z.TopGroups)
	}
	if z.ActivityScore == 0 {
		z.ActivityScore = zkillActivityScore(*z)
	}
	return z
}
