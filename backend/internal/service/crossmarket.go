package service

import (
	"context"
	"math"
	"time"
)

// CrossMarketGap is the profit and risk of one route: buying a type in a hub
// and selling it in a region (or the reverse, when gap_pct is negative).
// Prices are ISK per unit before taxes; gap_pct is (region-hub)/hub*100.
type CrossMarketGap struct {
	TypeID       int     `json:"type_id"`
	RegionID     int     `json:"region_id"`
	HubID        int     `json:"hub_id"`
	SnapshotDay  string  `json:"snapshot_day"`
	RegionPrice  float64 `json:"region_price"`
	HubPrice     float64 `json:"hub_price"`
	GapPct       float64 `json:"gap_pct"`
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
	profit := rp*(1-CrossMarketSalesTax) - hp*(1+CrossMarketBrokerFee)
	return CrossMarketGap{
		TypeID:       typeID,
		RegionID:     regionID,
		HubID:        hubID,
		SnapshotDay:  day,
		RegionPrice:  rp,
		HubPrice:     hp,
		GapPct:       gap,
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
// hub. Gaps are limited to the last sinceDays days; minGapPct is inclusive.
func (a *Analysis) TopCrossMarketGaps(ctx context.Context, regionID, hubID, minGapPct, limit, sinceDays int) ([]CrossMarketGap, error) {
	if regionID <= 0 || hubID <= 0 {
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
	cutoff := time.Now().UTC().AddDate(0, 0, -sinceDays).Format("2006-01-02")
	gaps, err := a.DB.crossMarketGapList(ctx, regionID, hubID, minGapPct, limit, cutoff)
	if err != nil {
		return nil, err
	}
	return gaps, nil
}

// CrossMarketGapList returns stored gaps for one region/hub pair, newest day
// first through the confidence and spread ordering.
func (d *Database) CrossMarketGapList(ctx context.Context, regionID, hubID, minGapPct, limit int) ([]CrossMarketGap, error) {
	return d.crossMarketGapList(ctx, regionID, hubID, minGapPct, limit, "")
}

func (d *Database) crossMarketGapList(ctx context.Context, regionID, hubID, minGapPct, limit int, sinceDay string) ([]CrossMarketGap, error) {
	if regionID <= 0 || hubID <= 0 {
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
	var q string
	var args []any
	if sinceDay != "" {
		q = `SELECT m.type_id, m.region_id, m.hub_id, m.snapshot_day, m.region_price, m.hub_price, m.gap_pct,
				m.region_volume, m.hub_volume, m.region_orders, m.hub_orders, m.confidence, m.profit_unit
			FROM market_cross_comparison m
			WHERE m.region_id=? AND m.hub_id=? AND m.gap_pct>=? AND m.snapshot_day>=? AND
				m.snapshot_day = (SELECT MAX(m2.snapshot_day) FROM market_cross_comparison m2
					WHERE m2.region_id=m.region_id AND m2.hub_id=m.hub_id AND m2.type_id=m.type_id)`
		args = []any{regionID, hubID, float64(minGapPct), sinceDay}
	} else {
		q = `SELECT type_id, region_id, hub_id, snapshot_day, region_price, hub_price, gap_pct,
				region_volume, hub_volume, region_orders, hub_orders, confidence, profit_unit
			FROM market_cross_comparison
			WHERE region_id=? AND hub_id=? AND gap_pct>=?`
		args = []any{regionID, hubID, float64(minGapPct)}
	}
	q += ` ORDER BY confidence DESC, gap_pct DESC LIMIT ?`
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
		out = append(out, g)
	}
	return out, rows.Err()
}

// RecordCrossMarketGap upserts a computed gap, replacing any previous row for
// the same type/region/hub/day.
func (d *Database) RecordCrossMarketGap(ctx context.Context, g CrossMarketGap) error {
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
