package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
)

// Cross-market direction values describe the profitable route implied by the
// sign of gap_pct. Positive gaps mean the region is more expensive than the
// hub (buy in the hub, sell in the region); negative gaps mean the reverse.
const (
	CrossMarketDirectionHubToRegion = "hub_to_region"
	CrossMarketDirectionRegionToHub = "region_to_hub"
	CrossMarketDirectionBoth        = "both"
	CrossMarketDirectionFlat        = "flat"

	// CrossMarketGapDefinition is the canonical definition of gap_pct, shared
	// with API responses so docs/UI copy matches the stored sign convention.
	CrossMarketGapDefinition = "gap_pct = (region_price - hub_price) / hub_price * 100; positive means the region is more expensive than the hub (buy hub, sell region); negative means the region is cheaper (buy region, sell hub)"
)

// CrossMarketDirection returns the route direction for a gap value.
func CrossMarketDirection(gapPct float64) string {
	switch {
	case gapPct > 1e-9:
		return CrossMarketDirectionHubToRegion
	case gapPct < -1e-9:
		return CrossMarketDirectionRegionToHub
	default:
		return CrossMarketDirectionFlat
	}
}

// CrossMarketGap is the profit and risk of one route: buying a type in a hub
// and selling it in a region (or the reverse, when gap_pct is negative).
// Prices are ISK per unit before taxes; gap_pct is (region-hub)/hub*100 and
// direction names the route implied by its sign. ProfitUnit is positive for
// the route named by direction.
type CrossMarketGap struct {
	TypeID       int     `json:"type_id"`
	RegionID     int     `json:"region_id"`
	HubID        int     `json:"hub_id"`
	SnapshotDay  string  `json:"snapshot_day"`
	RegionPrice  float64 `json:"region_price"`
	HubPrice     float64 `json:"hub_price"`
	GapPct       float64 `json:"gap_pct"`
	Direction    string  `json:"direction"`
	RegionVolume int64   `json:"region_volume"`
	HubVolume    int64   `json:"hub_volume"`
	RegionOrders int     `json:"region_orders"`
	HubOrders    int     `json:"hub_orders"`
	Confidence   float64 `json:"confidence"`
	ProfitUnit   float64 `json:"profit_unit"`
}

const (
	// CrossMarketSalesTax is EVE's sales tax on ISK above the applied margin.
	CrossMarketSalesTax = 0.0337
	// CrossMarketBrokerFee is the 1.5% fee taken when a market order fills.
	CrossMarketBrokerFee = 0.015
	// CrossMarketMinGapPct is the smallest spread the ingestion job stores.
	CrossMarketMinGapPct = 2
	// CrossMarketMinConfidence is the smallest confidence the ingestion job
	// stores, so one-sided or thin books do not clutter the comparison table.
	CrossMarketMinConfidence = 20
	// CrossMarketRowCap is the maximum number of rows one run writes.
	CrossMarketRowCap = 2500
)

// CrossMarketGap returns the live gap between a region and a hub. The region
// and hub order books must both have a current snapshot with a sell price.
func (a *Analysis) CrossMarketGap(ctx context.Context, typeID, regionID, hubID int) (*CrossMarketGap, error) {
	g, err := BuildCrossMarketGap(ctx, a, typeID, regionID, hubID)
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// BuildCrossMarketGap computes a live gap between a region and a hub by
// reading both current order books.
func BuildCrossMarketGap(ctx context.Context, a *Analysis, typeID, regionID, hubID int) (CrossMarketGap, error) {
	if typeID <= 0 || regionID <= 0 || hubID <= 0 {
		return CrossMarketGap{}, ErrInvalidInput
	}
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, []int{typeID}, []int{regionID, hubID})
	if err != nil {
		return CrossMarketGap{}, err
	}
	regionSnap, hubSnap, ok := snapshotsFor(snaps, typeID, regionID, hubID)
	if !ok {
		return CrossMarketGap{}, ErrGapUnavailable
	}
	return a.CrossMarketGapSnapshot(ctx, typeID, regionID, hubID, regionSnap, hubSnap)
}

// CrossMarketGapSnapshot computes a gap from two already loaded snapshots.
// It is the shared math used by BuildCrossMarketGap and batch jobs that read
// a whole region/hub book at once.
func (a *Analysis) CrossMarketGapSnapshot(ctx context.Context, typeID, regionID, hubID int, region, hub Snapshot) (CrossMarketGap, error) {
	if typeID <= 0 || regionID <= 0 || hubID <= 0 {
		return CrossMarketGap{}, ErrInvalidInput
	}
	return crossMarketGapFromSnapshots(typeID, regionID, hubID, region, hub)
}

// snapshotsFor splits a multi-region snapshot set into the requested region
// and hub rows. It accepts a hub station id because CurrentSnapshotsForTypes
// serves hubs and regions from the same table.
func snapshotsFor(snaps []Snapshot, typeID, regionID, hubID int) (Snapshot, Snapshot, bool) {
	var region, hub Snapshot
	var foundRegion, foundHub bool
	for _, s := range snaps {
		if s.TypeID != typeID {
			continue
		}
		switch s.RegionID {
		case regionID:
			region, foundRegion = s, true
		case hubID:
			hub, foundHub = s, true
		}
	}
	return region, hub, foundRegion && foundHub
}

// crossMarketGapFromSnapshots calculates a gap from two already loaded rows.
// It is the single definition of the gap math used by the API and ingestion.
func crossMarketGapFromSnapshots(typeID, regionID, hubID int, region, hub Snapshot) (CrossMarketGap, error) {
	regionPrice := snapshotSellPrice(region)
	hubPrice := snapshotSellPrice(hub)
	if regionPrice == nil || hubPrice == nil || *hubPrice <= 0 {
		return CrossMarketGap{}, ErrGapUnavailable
	}
	rp, hp := *regionPrice, *hubPrice
	day := region.Day
	if day == "" {
		day = hub.Day
	}
	if day == "" {
		day = time.Now().UTC().Format("2006-01-02")
	}
	gap := (rp - hp) / hp * 100
	direction := CrossMarketDirection(gap)
	// Compute profit for the route actually implied by the gap sign so the
	// reverse direction is symmetric rather than reporting a negative profit.
	var profit float64
	if direction == CrossMarketDirectionRegionToHub {
		profit = hp*(1-CrossMarketSalesTax) - rp*(1+CrossMarketBrokerFee)
	} else {
		profit = rp*(1-CrossMarketSalesTax) - hp*(1+CrossMarketBrokerFee)
	}
	return CrossMarketGap{
		TypeID:       typeID,
		RegionID:     regionID,
		HubID:        hubID,
		SnapshotDay:  day,
		RegionPrice:  rp,
		HubPrice:     hp,
		GapPct:       gap,
		Direction:    direction,
		RegionVolume: region.SellVolume + region.BuyVolume,
		HubVolume:    hub.SellVolume + hub.BuyVolume,
		RegionOrders: region.SellOrders + region.BuyOrders,
		HubOrders:    hub.SellOrders + hub.BuyOrders,
		Confidence:   crossMarketConfidence(gap, profit, hp, region.SellVolume+region.BuyVolume, hub.SellVolume+hub.BuyVolume, region.SellOrders+region.BuyOrders, hub.SellOrders+hub.BuyOrders),
		ProfitUnit:   profit,
	}, nil
}

// snapshotSellPrice uses the P5 sell price when the index reports one and
// falls back to the cheapest sell offer otherwise.
func snapshotSellPrice(s Snapshot) *float64 {
	if s.SellP5 != nil {
		return s.SellP5
	}
	return s.SellMin
}

func crossMarketConfidence(gapPct, profitUnit, hubPrice float64, regionVolume, hubVolume int64, regionOrders, hubOrders int) float64 {
	if hubPrice <= 0 {
		return 0
	}
	liquidity := 1 - math.Exp(-float64(min(regionVolume, hubVolume))/50000)
	margin := clamp(math.Abs(profitUnit/hubPrice)/0.02, 0, 1)
	gap := clamp(math.Abs(gapPct)/15, 0, 1)
	orders := 1 - math.Exp(-float64(min(regionOrders, hubOrders))/50)
	return clamp(100*(0.40*liquidity+0.25*margin+0.15*gap+0.20*orders), 0, 100)
}

// TopCrossMarketGaps returns the strongest stored gaps between a region and a
// hub in the default hub-to-region direction. Gaps are limited to the last
// sinceDays days; minGapPct is inclusive.
func (a *Analysis) TopCrossMarketGaps(ctx context.Context, regionID, hubID int, minGapPct float64, limit, sinceDays int) ([]CrossMarketGap, error) {
	return a.TopCrossMarketGapsDirection(ctx, regionID, hubID, minGapPct, CrossMarketDirectionHubToRegion, limit, sinceDays)
}

// TopCrossMarketGapsDirection returns stored gaps filtered symmetrically by
// absolute gap magnitude and selected by route direction (hub_to_region,
// region_to_hub, or both).
func (a *Analysis) TopCrossMarketGapsDirection(ctx context.Context, regionID, hubID int, minGapPct float64, direction string, limit, sinceDays int) ([]CrossMarketGap, error) {
	if regionID <= 0 || hubID <= 0 {
		return nil, ErrInvalidInput
	}
	if math.IsNaN(minGapPct) || math.IsInf(minGapPct, 0) {
		return nil, ErrInvalidInput
	}
	if minGapPct < 0 {
		minGapPct = 0
	}
	if limit <= 0 {
		return nil, ErrInvalidInput
	}
	if sinceDays < 1 {
		sinceDays = 2
	}
	dir, err := normalizeCrossMarketDirection(direction)
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -sinceDays).Format("2006-01-02")
	gaps, err := a.DB.crossMarketGapList(ctx, regionID, hubID, minGapPct, dir, limit, cutoff)
	if err != nil {
		return nil, err
	}
	return gaps, nil
}

func normalizeCrossMarketDirection(direction string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case "", CrossMarketDirectionHubToRegion:
		return CrossMarketDirectionHubToRegion, nil
	case CrossMarketDirectionRegionToHub:
		return CrossMarketDirectionRegionToHub, nil
	case CrossMarketDirectionBoth, "absolute", "all":
		return CrossMarketDirectionBoth, nil
	default:
		return "", fmt.Errorf("%w: direction must be hub_to_region, region_to_hub or both", ErrInvalidInput)
	}
}

// CrossMarketGapList returns stored gaps for one region/hub pair, newest day
// first through the confidence and spread ordering.
func (d *Database) CrossMarketGapList(ctx context.Context, regionID, hubID int, minGapPct float64, limit int) ([]CrossMarketGap, error) {
	return d.CrossMarketGapListDirection(ctx, regionID, hubID, minGapPct, CrossMarketDirectionHubToRegion, limit)
}

// CrossMarketGapListDirection returns stored gaps in the requested direction.
func (d *Database) CrossMarketGapListDirection(ctx context.Context, regionID, hubID int, minGapPct float64, direction string, limit int) ([]CrossMarketGap, error) {
	dir, err := normalizeCrossMarketDirection(direction)
	if err != nil {
		return nil, err
	}
	return d.crossMarketGapList(ctx, regionID, hubID, minGapPct, dir, limit, "")
}

func (d *Database) crossMarketGapList(ctx context.Context, regionID, hubID int, minGapPct float64, direction string, limit int, sinceDay string) ([]CrossMarketGap, error) {
	if regionID <= 0 || hubID <= 0 {
		return nil, ErrInvalidInput
	}
	if math.IsNaN(minGapPct) || math.IsInf(minGapPct, 0) {
		return nil, ErrInvalidInput
	}
	if minGapPct < 0 {
		minGapPct = 0
	}
	if limit <= 0 {
		return nil, ErrInvalidInput
	}
	if limit > 100 {
		limit = 100
	}
	dir, err := normalizeCrossMarketDirection(direction)
	if err != nil {
		return nil, err
	}
	pred := "gap_pct>=?"
	arg := minGapPct
	order := "confidence DESC, gap_pct DESC"
	switch dir {
	case CrossMarketDirectionRegionToHub:
		pred = "gap_pct<=?"
		arg = -minGapPct
		order = "confidence DESC, gap_pct ASC"
	case CrossMarketDirectionBoth:
		pred = "ABS(gap_pct)>=?"
		arg = minGapPct
		order = "confidence DESC, ABS(gap_pct) DESC"
	}
	var q string
	var args []any
	if sinceDay != "" {
		q = `SELECT m.type_id, m.region_id, m.hub_id, m.snapshot_day, m.region_price, m.hub_price, m.gap_pct,
				m.region_volume, m.hub_volume, m.region_orders, m.hub_orders, m.confidence, m.profit_unit
			FROM market_cross_comparison m
			WHERE m.region_id=? AND m.hub_id=? AND ` + strings.ReplaceAll(pred, "gap_pct", "m.gap_pct") + ` AND m.snapshot_day>=? AND
				m.snapshot_day = (SELECT MAX(m2.snapshot_day) FROM market_cross_comparison m2
					WHERE m2.region_id=m.region_id AND m2.hub_id=m.hub_id AND m2.type_id=m.type_id)`
		args = []any{regionID, hubID, arg, sinceDay}
	} else {
		q = `SELECT type_id, region_id, hub_id, snapshot_day, region_price, hub_price, gap_pct,
				region_volume, hub_volume, region_orders, hub_orders, confidence, profit_unit
			FROM market_cross_comparison
			WHERE region_id=? AND hub_id=? AND ` + pred
		args = []any{regionID, hubID, arg}
	}
	q += ` ORDER BY ` + order + ` LIMIT ?`
	args = append(args, limit)
	rows, err := d.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CrossMarketGap, 0)
	for rows.Next() {
		var g CrossMarketGap
		if err := rows.Scan(&g.TypeID, &g.RegionID, &g.HubID, &g.SnapshotDay, &g.RegionPrice, &g.HubPrice,
			&g.GapPct, &g.RegionVolume, &g.HubVolume, &g.RegionOrders, &g.HubOrders, &g.Confidence, &g.ProfitUnit); err != nil {
			return nil, err
		}
		g.Direction = CrossMarketDirection(g.GapPct)
		if g.Direction == CrossMarketDirectionRegionToHub && g.ProfitUnit < 0 {
			g.ProfitUnit = g.HubPrice*(1-CrossMarketSalesTax) - g.RegionPrice*(1+CrossMarketBrokerFee)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RecordCrossMarketGap upserts a computed gap, replacing any previous row for
// the same type/region/hub/day.
func (d *Database) RecordCrossMarketGap(ctx context.Context, g CrossMarketGap) error {
	if math.IsNaN(g.GapPct) || math.IsInf(g.GapPct, 0) {
		return ErrInvalidInput
	}
	if g.Direction != "" && g.Direction != CrossMarketDirection(g.GapPct) {
		return fmt.Errorf("%w: direction %q does not match gap_pct sign", ErrInvalidInput, g.Direction)
	}
	_, err := d.exec(ctx, `INSERT INTO market_cross_comparison
		(type_id, region_id, hub_id, snapshot_day, region_price, hub_price, gap_pct,
			region_volume, hub_volume, region_orders, hub_orders, confidence, profit_unit, computed_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (type_id, region_id, hub_id, snapshot_day) DO UPDATE SET
			region_price=excluded.region_price,
			hub_price=excluded.hub_price,
			gap_pct=excluded.gap_pct,
			region_volume=excluded.region_volume,
			hub_volume=excluded.hub_volume,
			region_orders=excluded.region_orders,
			hub_orders=excluded.hub_orders,
			confidence=excluded.confidence,
			profit_unit=excluded.profit_unit,
			computed_at=excluded.computed_at`,
		g.TypeID, g.RegionID, g.HubID, g.SnapshotDay, g.RegionPrice, g.HubPrice, g.GapPct,
		g.RegionVolume, g.HubVolume, g.RegionOrders, g.HubOrders, g.Confidence, g.ProfitUnit, nowStr())
	return err
}

// CrossMarketGapCount returns the number of stored gaps for one region/hub.
func (d *Database) CrossMarketGapCount(ctx context.Context, regionID, hubID int) (int, error) {
	var n int
	err := d.queryRow(ctx, `SELECT COUNT(*) FROM market_cross_comparison WHERE region_id=? AND hub_id=?`, regionID, hubID).Scan(&n)
	return n, err
}
