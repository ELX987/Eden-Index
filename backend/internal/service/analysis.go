package service

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"
)

// ReferenceRegion is the region used for "vs Jita" comparisons (The Forge).
const ReferenceRegion = 10000002

// PLEX is traded in CCP's global PLEX market rather than a geographic region.
// PlexRegion is the synthetic region id ESI uses for that market; PlexTypeID
// is the PLEX item itself.
const (
	PlexRegion = 19000001
	PlexTypeID = 44992
)

// IsPlexType reports whether a type belongs to the global PLEX market.
func IsPlexType(typeID int) bool { return typeID == PlexTypeID }

// Analysis implements the market analysis algorithms on top of Database.
type Analysis struct {
	DB        *Database
	contracts *Database
	industry  *Database
	stores    *Stores

	mu          sync.Mutex
	groups      []MarketGroup
	children    map[int][]int
	groupByID   map[int]MarketGroup
	groupsAt    time.Time
	regionCache map[int]Region
	regionsAt   time.Time

	cc contractCache // valued public contracts (contract_analysis.go)
}

func NewAnalysis(db *Database) *Analysis {
	return NewAnalysisWithStores(SingleStore(db))
}

func NewAnalysisWithStores(s *Stores) *Analysis {
	if s == nil {
		s = &Stores{}
	}
	return &Analysis{DB: s.Market, contracts: s.Contracts, industry: s.Industry, stores: s}
}

// MonthOf formats a time as 'YYYY-MM'.
func MonthOf(t time.Time) string { return t.UTC().Format("2006-01") }

// PrevMonth returns the month before 'YYYY-MM'.
func PrevMonth(m string) string {
	t, err := time.Parse("2006-01", m)
	if err != nil {
		return ""
	}
	return t.AddDate(0, -1, 0).Format("2006-01")
}

func pct(now, before float64) *float64 {
	if before == 0 || math.IsNaN(now) || math.IsNaN(before) {
		return nil
	}
	v := (now/before - 1) * 100
	return &v
}

func ptr[T any](v T) *T { return &v }

// ---------------------------------------------------------------------------
// Cached lookups

func (a *Analysis) loadGroups(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.groups != nil && time.Since(a.groupsAt) < 10*time.Minute {
		return nil
	}
	groups, err := a.DB.ListMarketGroups(ctx)
	if err != nil {
		return err
	}
	a.groups = groups
	a.children = map[int][]int{}
	a.groupByID = map[int]MarketGroup{}
	for _, g := range groups {
		a.groupByID[g.MarketGroupID] = g
		parent := 0
		if g.ParentID != nil {
			parent = *g.ParentID
		}
		a.children[parent] = append(a.children[parent], g.MarketGroupID)
	}
	a.groupsAt = time.Now()
	return nil
}

// Regions returns regions keyed by id (cached briefly).
func (a *Analysis) Regions(ctx context.Context) (map[int]Region, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.regionCache != nil && time.Since(a.regionsAt) < time.Minute {
		return a.regionCache, nil
	}
	list, err := a.DB.ListRegions(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[int]Region, len(list))
	for _, r := range list {
		m[r.RegionID] = r
	}
	a.regionCache, a.regionsAt = m, time.Now()
	return m, nil
}

// Descendants returns groupID and all groups below it.
func (a *Analysis) Descendants(ctx context.Context, groupID int) ([]int, error) {
	if err := a.loadGroups(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []int{groupID}
	for i := 0; i < len(out); i++ {
		out = append(out, a.children[out[i]]...)
	}
	return out, nil
}

// GroupPath returns the breadcrumb from the root to groupID.
func (a *Analysis) GroupPath(ctx context.Context, groupID int) ([]MarketGroup, error) {
	if err := a.loadGroups(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var path []MarketGroup
	seen := map[int]bool{}
	for id := groupID; id != 0 && !seen[id]; {
		seen[id] = true
		g, ok := a.groupByID[id]
		if !ok {
			break
		}
		path = append([]MarketGroup{g}, path...)
		if g.ParentID == nil {
			break
		}
		id = *g.ParentID
	}
	return path, nil
}

// Group returns one market group and its direct children.
func (a *Analysis) Group(ctx context.Context, groupID int) (*MarketGroup, []MarketGroup, error) {
	if err := a.loadGroups(ctx); err != nil {
		return nil, nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var kids []MarketGroup
	for _, id := range a.children[groupID] {
		kids = append(kids, a.groupByID[id])
	}
	sort.Slice(kids, func(i, j int) bool { return kids[i].Name < kids[j].Name })
	if groupID == 0 {
		return nil, kids, nil
	}
	g, ok := a.groupByID[groupID]
	if !ok {
		return nil, nil, nil
	}
	return &g, kids, nil
}

// refPrice picks the most robust available price from a snapshot.
func refPrice(s *Snapshot) *float64 {
	if s == nil {
		return nil
	}
	if s.SellP5 != nil {
		return s.SellP5
	}
	return s.SellMin
}

// ---------------------------------------------------------------------------
// Item comparison across all regions

type RegionPrice struct {
	RegionID    int       `json:"region_id"`
	RegionName  string    `json:"region_name"`
	SpaceClass  string    `json:"space_class"`
	Snapshot    *Snapshot `json:"snapshot,omitempty"`
	VsRefPct    *float64  `json:"vs_ref_pct,omitempty"`
	MonthAvg    *float64  `json:"month_avg,omitempty"`
	PrevAvg     *float64  `json:"prev_month_avg,omitempty"`
	MoMPct      *float64  `json:"mom_pct,omitempty"`
	Avg30       *float64  `json:"avg_30d,omitempty"`
	Volume30    int64     `json:"volume_30d"`
	ISKVolume30 float64   `json:"isk_volume_30d"`
	HistoryDays int       `json:"history_days"`
	// Volatility30 is the standard deviation of daily log returns over the
	// last 30 days, in percent (needs at least 10 trading days).
	Volatility30 *float64 `json:"volatility_30d,omitempty"`
	// Trend30 compares the last 7 trading days' average with the first 7.
	Trend30 *float64 `json:"trend_30d,omitempty"`
}

type ItemComparison struct {
	Type            *Type         `json:"type"`
	Path            []MarketGroup `json:"path"`
	ReferenceRegion int           `json:"reference_region"`
	Month           string        `json:"month"`
	PrevMonth       string        `json:"prev_month"`
	Regions         []RegionPrice `json:"regions"`
	Hubs            []HubPrice    `json:"hubs"`
}

// HubPrice is the station-level order book of a trade hub.
type HubPrice struct {
	Hub
	Snapshot  *Snapshot `json:"snapshot,omitempty"`
	VsRefPct  *float64  `json:"vs_ref_pct,omitempty"` // vs Jita 4-4
	SpreadPct *float64  `json:"spread_pct,omitempty"` // (sell - buy) / sell
}

func (a *Analysis) CompareItem(ctx context.Context, typeID int) (*ItemComparison, error) {
	t, err := a.DB.GetType(ctx, typeID)
	if err != nil || t == nil {
		return nil, err
	}
	referenceRegion := ReferenceRegion
	if IsPlexType(typeID) {
		referenceRegion = PlexRegion
	}
	regions, err := a.Regions(ctx)
	if err != nil {
		return nil, err
	}
	snaps, err := a.DB.CurrentSnapshotsForType(ctx, typeID)
	if err != nil {
		return nil, err
	}
	month := MonthOf(time.Now())
	prev := PrevMonth(month)
	monthly, err := a.DB.Monthly(ctx, []int{typeID}, nil, []string{month, prev})
	if err != nil {
		return nil, err
	}
	from := time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02")
	hist, err := a.DB.History(ctx, typeID, nil, from)
	if err != nil {
		return nil, err
	}

	rows := map[int]*RegionPrice{}
	get := func(id int) *RegionPrice {
		if r, ok := rows[id]; ok {
			return r
		}
		reg := regions[id]
		r := &RegionPrice{RegionID: id, RegionName: reg.Name, SpaceClass: reg.SpaceClass}
		rows[id] = r
		return r
	}
	var ref *Snapshot
	for i := range snaps {
		s := &snaps[i]
		get(s.RegionID).Snapshot = s
		if s.RegionID == referenceRegion {
			ref = s
		}
	}
	for _, m := range monthly {
		r := get(m.RegionID)
		if m.Month == month {
			r.MonthAvg = ptr(m.AvgPrice)
		} else {
			r.PrevAvg = ptr(m.AvgPrice)
		}
	}
	isk := map[int]float64{}
	for _, h := range hist {
		r := get(h.RegionID)
		r.Volume30 += h.Volume
		r.HistoryDays++
		isk[h.RegionID] += h.Average * float64(h.Volume)
	}
	out := &ItemComparison{Type: t, ReferenceRegion: referenceRegion, Month: month, PrevMonth: prev}
	hubIDs := make([]int, len(Hubs))
	for i, h := range Hubs {
		hubIDs[i] = h.StationID
	}
	hubSnaps, err := a.DB.CurrentSnapshotsForTypes(ctx, []int{typeID}, hubIDs)
	if err != nil {
		return nil, err
	}
	byHub := map[int]*Snapshot{}
	for i := range hubSnaps {
		byHub[hubSnaps[i].RegionID] = &hubSnaps[i]
	}
	jita := refPrice(byHub[ReferenceHub])
	for _, h := range Hubs {
		hp := HubPrice{Hub: h, Snapshot: byHub[h.StationID]}
		if p := refPrice(hp.Snapshot); p != nil {
			if jita != nil {
				hp.VsRefPct = pct(*p, *jita)
			}
			if hp.Snapshot.BuyMax != nil && *p > 0 {
				hp.SpreadPct = ptr((*p - *hp.Snapshot.BuyMax) / *p * 100)
			}
		}
		out.Hubs = append(out.Hubs, hp)
	}
	if t.MarketGroupID != nil {
		out.Path, _ = a.GroupPath(ctx, *t.MarketGroupID)
	}
	refP := refPrice(ref)
	series := map[int][]float64{}
	for _, h := range hist {
		if h.Average > 0 {
			series[h.RegionID] = append(series[h.RegionID], h.Average)
		}
	}
	for id, s := range series {
		r := rows[id]
		r.Volatility30, r.Trend30 = Volatility(s), Trend(s)
	}
	for id, r := range rows {
		if r.MonthAvg != nil && r.PrevAvg != nil {
			r.MoMPct = pct(*r.MonthAvg, *r.PrevAvg)
		}
		if r.Volume30 > 0 {
			r.ISKVolume30 = isk[id]
			r.Avg30 = ptr(isk[id] / float64(r.Volume30))
		}
		if p := refPrice(r.Snapshot); p != nil && refP != nil {
			r.VsRefPct = pct(*p, *refP)
		}
		out.Regions = append(out.Regions, *r)
	}
	sort.Slice(out.Regions, func(i, j int) bool {
		return out.Regions[i].ISKVolume30+float64(snapVol(out.Regions[i].Snapshot)) >
			out.Regions[j].ISKVolume30+float64(snapVol(out.Regions[j].Snapshot))
	})
	return out, nil
}

func snapVol(s *Snapshot) int64 {
	if s == nil {
		return 0
	}
	return s.SellVolume + s.BuyVolume
}

// ---------------------------------------------------------------------------
// Group overview: Category -> Subcategory -> Items for one region and month.

type GroupItem struct {
	TypeID     int      `json:"type_id"`
	Name       string   `json:"name"`
	SellP5     *float64 `json:"sell_p5,omitempty"`
	SellMin    *float64 `json:"sell_min,omitempty"`
	BuyMax     *float64 `json:"buy_max,omitempty"`
	SellVolume int64    `json:"sell_volume"`
	BuyVolume  int64    `json:"buy_volume"`
	RefSellP5  *float64 `json:"ref_sell_p5,omitempty"`
	VsRefPct   *float64 `json:"vs_ref_pct,omitempty"`
	MonthAvg   *float64 `json:"month_avg,omitempty"`
	PrevAvg    *float64 `json:"prev_month_avg,omitempty"`
	MoMPct     *float64 `json:"mom_pct,omitempty"`
	// MoMSource is "trades" (ESI trade history) or "orders" (monthly average
	// of Eden Index's own daily order-book snapshots, used as a fallback).
	MoMSource string  `json:"mom_source,omitempty"`
	MonthVol  int64   `json:"month_volume"`
	MonthISK  float64 `json:"month_isk"`
}

type SubgroupStat struct {
	MarketGroup
	Types          int      `json:"types"`
	Listed         int      `json:"listed"`
	MedianVsRefPct *float64 `json:"median_vs_ref_pct,omitempty"`
	MedianMoMPct   *float64 `json:"median_mom_pct,omitempty"`
	MonthISK       float64  `json:"month_isk"`
}

type GroupOverview struct {
	Group           *MarketGroup   `json:"group"`
	Path            []MarketGroup  `json:"path"`
	RegionID        int            `json:"region_id"`
	ReferenceRegion int            `json:"reference_region"`
	Month           string         `json:"month"`
	PrevMonth       string         `json:"prev_month"`
	Subgroups       []SubgroupStat `json:"subgroups"`
	Items           []GroupItem    `json:"items"`
	TotalItems      int            `json:"total_items"`
	MedianVsRefPct  *float64       `json:"median_vs_ref_pct,omitempty"`
	MedianMoMPct    *float64       `json:"median_mom_pct,omitempty"`
}

func median(vals []float64) *float64 {
	if len(vals) == 0 {
		return nil
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return ptr(s[n/2])
	}
	return ptr((s[n/2-1] + s[n/2]) / 2)
}

// GroupOverview analyses every item below a market group in one region.
// groupID 0 means the market root (summaries of top-level categories only).
func (a *Analysis) GroupOverview(ctx context.Context, groupID, regionID int, month string, itemLimit int) (*GroupOverview, error) {
	if month == "" {
		month = MonthOf(time.Now())
	}
	prev := PrevMonth(month)
	g, kids, err := a.Group(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := &GroupOverview{Group: g, RegionID: regionID, ReferenceRegion: ReferenceRegion, Month: month, PrevMonth: prev}
	if groupID != 0 {
		if g == nil {
			return nil, nil
		}
		out.Path, _ = a.GroupPath(ctx, groupID)
	}

	desc, err := a.Descendants(ctx, groupID)
	if err != nil {
		return nil, err
	}
	types, err := a.DB.TypesInGroups(ctx, desc)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(types))
	for i, t := range types {
		ids[i] = t.TypeID
	}
	regionFilter := []int{regionID}
	if regionID != ReferenceRegion {
		regionFilter = append(regionFilter, ReferenceRegion)
	}
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, ids, regionFilter)
	if err != nil {
		return nil, err
	}
	local, ref := map[int]*Snapshot{}, map[int]*Snapshot{}
	for i := range snaps {
		s := &snaps[i]
		if s.RegionID == regionID {
			local[s.TypeID] = s
		}
		if s.RegionID == ReferenceRegion {
			ref[s.TypeID] = s
		}
	}
	monthly, err := a.DB.Monthly(ctx, ids, []int{regionID}, []string{month, prev})
	if err != nil {
		return nil, err
	}
	cur, before := map[int]MonthlyStat{}, map[int]MonthlyStat{}
	for _, m := range monthly {
		if m.Month == month {
			cur[m.TypeID] = m
		} else {
			before[m.TypeID] = m
		}
	}
	snapMonthly, err := a.DB.SnapshotMonthly(ctx, ids, []int{regionID}, []string{month, prev})
	if err != nil {
		return nil, err
	}
	snapCur, snapPrev := map[int]*float64{}, map[int]*float64{}
	for _, m := range snapMonthly {
		if m.SellP5 == nil || m.Days < 3 {
			continue // too few days to be a monthly figure
		}
		if m.Month == month {
			snapCur[m.TypeID] = m.SellP5
		} else {
			snapPrev[m.TypeID] = m.SellP5
		}
	}

	items := make([]GroupItem, 0, len(types))
	byType := map[int]*GroupItem{}
	for _, t := range types {
		it := GroupItem{TypeID: t.TypeID, Name: t.Name}
		if s := local[t.TypeID]; s != nil {
			it.SellP5, it.SellMin, it.BuyMax = s.SellP5, s.SellMin, s.BuyMax
			it.SellVolume, it.BuyVolume = s.SellVolume, s.BuyVolume
		}
		if r := refPrice(ref[t.TypeID]); r != nil {
			it.RefSellP5 = r
			if p := refPrice(local[t.TypeID]); p != nil {
				it.VsRefPct = pct(*p, *r)
			}
		}
		if m, ok := cur[t.TypeID]; ok {
			it.MonthAvg, it.MonthVol, it.MonthISK = ptr(m.AvgPrice), m.Volume, m.ISKVolume
		}
		if m, ok := before[t.TypeID]; ok {
			it.PrevAvg = ptr(m.AvgPrice)
		}
		if it.MonthAvg != nil && it.PrevAvg != nil {
			it.MoMPct = pct(*it.MonthAvg, *it.PrevAvg)
			it.MoMSource = "trades"
		} else if c, p := snapCur[t.TypeID], snapPrev[t.TypeID]; c != nil && p != nil && *p > 0 {
			it.MoMPct, it.MoMSource = pct(*c, *p), "orders"
		}
		items = append(items, it)
	}
	for i := range items {
		byType[items[i].TypeID] = &items[i]
	}

	summarise := func(typeIDs []int) (vs, mom []float64, listed int, isk float64) {
		for _, id := range typeIDs {
			it := byType[id]
			if it == nil {
				continue
			}
			if it.SellP5 != nil {
				listed++
			}
			if it.VsRefPct != nil {
				vs = append(vs, *it.VsRefPct)
			}
			if it.MoMPct != nil {
				mom = append(mom, *it.MoMPct)
			}
			isk += it.MonthISK
		}
		return
	}
	all := make([]int, len(items))
	for i, it := range items {
		all[i] = it.TypeID
	}
	vs, mom, _, _ := summarise(all)
	out.MedianVsRefPct, out.MedianMoMPct = median(vs), median(mom)

	// Per-subgroup summaries for drill-down.
	for _, k := range kids {
		kd, _ := a.Descendants(ctx, k.MarketGroupID)
		in := map[int]bool{}
		for _, id := range kd {
			in[id] = true
		}
		var tids []int
		for _, t := range types {
			if t.MarketGroupID != nil && in[*t.MarketGroupID] {
				tids = append(tids, t.TypeID)
			}
		}
		vs, mom, listed, isk := summarise(tids)
		out.Subgroups = append(out.Subgroups, SubgroupStat{MarketGroup: k, Types: len(tids), Listed: listed,
			MedianVsRefPct: median(vs), MedianMoMPct: median(mom), MonthISK: isk})
	}

	// Most liquid items first.
	sort.SliceStable(items, func(i, j int) bool {
		wi := items[i].MonthISK + float64(items[i].SellVolume)*valueOr(items[i].SellP5, 0)*0.001
		wj := items[j].MonthISK + float64(items[j].SellVolume)*valueOr(items[j].SellP5, 0)*0.001
		if wi != wj {
			return wi > wj
		}
		return items[i].Name < items[j].Name
	})
	out.TotalItems = len(items)
	if groupID == 0 {
		items = nil // root view: categories only
	} else if itemLimit > 0 && len(items) > itemLimit {
		items = items[:itemLimit]
	}
	out.Items = items
	return out, nil
}

func valueOr(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}

// ---------------------------------------------------------------------------
// Movers: biggest month-over-month changes in a region.

type Mover struct {
	TypeID   int     `json:"type_id"`
	Name     string  `json:"name"`
	MonthAvg float64 `json:"month_avg"`
	PrevAvg  float64 `json:"prev_month_avg"`
	MoMPct   float64 `json:"mom_pct"`
	MonthISK float64 `json:"month_isk"`
	Volume   int64   `json:"month_volume"`
}

type MoversResult struct {
	RegionID  int     `json:"region_id"`
	Month     string  `json:"month"`
	PrevMonth string  `json:"prev_month"`
	Gainers   []Mover `json:"gainers"`
	Losers    []Mover `json:"losers"`
	Liquid    []Mover `json:"most_traded"`
}

func (a *Analysis) Movers(ctx context.Context, regionID int, month string, limit int) (*MoversResult, error) {
	if month == "" {
		month = MonthOf(time.Now())
	}
	prev := PrevMonth(month)
	ids, err := a.DB.TypesWithHistory(ctx, regionID)
	if err != nil {
		return nil, err
	}
	out := &MoversResult{RegionID: regionID, Month: month, PrevMonth: prev}
	if len(ids) == 0 {
		return out, nil
	}
	monthly, err := a.DB.Monthly(ctx, ids, []int{regionID}, []string{month, prev})
	if err != nil {
		return nil, err
	}
	cur, before := map[int]MonthlyStat{}, map[int]MonthlyStat{}
	for _, m := range monthly {
		if m.Month == month {
			cur[m.TypeID] = m
		} else {
			before[m.TypeID] = m
		}
	}
	types, err := a.DB.GetTypes(ctx, ids)
	if err != nil {
		return nil, err
	}
	var movers []Mover
	for id, c := range cur {
		p, ok := before[id]
		if !ok || p.AvgPrice == 0 || c.DaysTraded < 3 || p.DaysTraded < 5 {
			continue // too thin to be meaningful
		}
		movers = append(movers, Mover{TypeID: id, Name: types[id].Name, MonthAvg: c.AvgPrice, PrevAvg: p.AvgPrice,
			MoMPct: (c.AvgPrice/p.AvgPrice - 1) * 100, MonthISK: c.ISKVolume, Volume: c.Volume})
	}
	sort.Slice(movers, func(i, j int) bool { return movers[i].MoMPct > movers[j].MoMPct })
	for _, m := range movers {
		if m.MoMPct > 0 && len(out.Gainers) < limit {
			out.Gainers = append(out.Gainers, m)
		}
	}
	for i := len(movers) - 1; i >= 0 && len(out.Losers) < limit; i-- {
		if movers[i].MoMPct < 0 {
			out.Losers = append(out.Losers, movers[i])
		}
	}
	sort.Slice(movers, func(i, j int) bool { return movers[i].MonthISK > movers[j].MonthISK })
	if len(movers) > limit {
		movers = movers[:limit]
	}
	out.Liquid = movers
	return out, nil
}

// ---------------------------------------------------------------------------
// Heatmap: price divergence vs the reference region for items x regions.

type HeatmapResult struct {
	GroupID         int          `json:"group_id"`
	ReferenceRegion int          `json:"reference_region"`
	Regions         []Region     `json:"regions"`
	Types           []Type       `json:"types"`
	RefPrices       []*float64   `json:"ref_prices"`
	Cells           [][]*float64 `json:"cells"` // [type][region] percent vs reference
	RegionMedian    []*float64   `json:"region_median"`
}

func (a *Analysis) Heatmap(ctx context.Context, groupID int, regionIDs []int, maxTypes int) (*HeatmapResult, error) {
	regions, err := a.Regions(ctx)
	if err != nil {
		return nil, err
	}
	if len(regionIDs) == 0 {
		// Default: the busiest markets, plus the special spaces.
		list := make([]Region, 0, len(regions))
		for _, r := range regions {
			if r.ActiveOrders > 0 && r.RegionID != ReferenceRegion {
				list = append(list, r)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ActiveOrders > list[j].ActiveOrders })
		for i, r := range list {
			if i < 14 || r.SpaceClass == "Pochven" || r.SpaceClass == "Zarzakh" {
				regionIDs = append(regionIDs, r.RegionID)
			}
		}
	}
	desc, err := a.Descendants(ctx, groupID)
	if err != nil {
		return nil, err
	}
	types, err := a.DB.TypesInGroups(ctx, desc)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(types))
	for i, t := range types {
		ids[i] = t.TypeID
	}
	all := append([]int{ReferenceRegion}, regionIDs...)
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, ids, all)
	if err != nil {
		return nil, err
	}
	price := map[[2]int]float64{}
	refVol := map[int]float64{}
	for i := range snaps {
		s := &snaps[i]
		if p := refPrice(s); p != nil {
			price[[2]int{s.TypeID, s.RegionID}] = *p
			if s.RegionID == ReferenceRegion {
				refVol[s.TypeID] = *p * float64(s.SellVolume)
			}
		}
	}
	// Keep the items with the deepest reference market.
	var keep []Type
	for _, t := range types {
		if _, ok := price[[2]int{t.TypeID, ReferenceRegion}]; ok {
			keep = append(keep, t)
		}
	}
	sort.Slice(keep, func(i, j int) bool { return refVol[keep[i].TypeID] > refVol[keep[j].TypeID] })
	if maxTypes > 0 && len(keep) > maxTypes {
		keep = keep[:maxTypes]
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].Name < keep[j].Name })

	out := &HeatmapResult{GroupID: groupID, ReferenceRegion: ReferenceRegion, Types: keep}
	for _, id := range regionIDs {
		out.Regions = append(out.Regions, regions[id])
	}
	colVals := make([][]float64, len(regionIDs))
	for _, t := range keep {
		ref := price[[2]int{t.TypeID, ReferenceRegion}]
		out.RefPrices = append(out.RefPrices, ptr(ref))
		row := make([]*float64, len(regionIDs))
		for j, rid := range regionIDs {
			if p, ok := price[[2]int{t.TypeID, rid}]; ok {
				row[j] = pct(p, ref)
				if row[j] != nil {
					colVals[j] = append(colVals[j], *row[j])
				}
			}
		}
		out.Cells = append(out.Cells, row)
	}
	for _, v := range colVals {
		out.RegionMedian = append(out.RegionMedian, median(v))
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Arbitrage / hauling opportunities between two regions.

type ArbitrageParams struct {
	From         int     `json:"from"`
	To           int     `json:"to"`
	Mode         string  `json:"mode"`          // "instant" (sell to buy orders) or "list" (undercut sell orders)
	SalesTaxPct  float64 `json:"sales_tax_pct"` // e.g. 3.37
	BrokerPct    float64 `json:"broker_pct"`    // applied when listing
	MinMarginPct float64 `json:"min_margin_pct"`
	MaxMarginPct float64 `json:"max_margin_pct"` // above this a "deal" is almost always a bait order
	MinProfit    float64 `json:"min_profit"`     // ISK per unit
	MaxPrice     float64 `json:"max_price"`      // max buy price per unit (0 = no limit)
	Limit        int     `json:"limit"`
}

type ArbitrageRow struct {
	TypeID      int      `json:"type_id"`
	Name        string   `json:"name"`
	BuyAt       float64  `json:"buy_at"`
	SellAt      float64  `json:"sell_at"`
	ProfitUnit  float64  `json:"profit_per_unit"`
	MarginPct   float64  `json:"margin_pct"`
	Units       int64    `json:"units"`
	Profit      float64  `json:"profit_total"`
	SourceStock int64    `json:"source_stock"`
	TargetDepth int64    `json:"target_depth"`
	Volume      *float64 `json:"packaged_volume,omitempty"`
	ISKPerM3    *float64 `json:"isk_per_m3,omitempty"`
	DailyVolume *float64 `json:"dest_daily_volume,omitempty"` // 30d average units/day at the destination, when history is known
	DestAvg30   *float64 `json:"dest_avg_30d,omitempty"`
}

func (a *Analysis) Arbitrage(ctx context.Context, p ArbitrageParams) ([]ArbitrageRow, error) {
	src, err := a.DB.CurrentBook(ctx, p.From)
	if err != nil {
		return nil, err
	}
	dst, err := a.DB.CurrentBook(ctx, p.To)
	if err != nil {
		return nil, err
	}
	dstBy := make(map[int]*Snapshot, len(dst))
	for i := range dst {
		dstBy[dst[i].TypeID] = &dst[i]
	}
	feeMult := 1 - p.SalesTaxPct/100
	if p.Mode == "list" {
		feeMult -= p.BrokerPct / 100
	}
	// Recent trade history at the destination (only known for items whose
	// history has been fetched) is used to sanity-check prices and demand.
	candidates := make([]int, 0, len(src))
	for i := range src {
		if dstBy[src[i].TypeID] != nil {
			candidates = append(candidates, src[i].TypeID)
		}
	}
	tradeRegion := p.To
	if h, ok := HubByID(p.To); ok {
		tradeRegion = h.RegionID // history is only published per region
	}
	trade, err := a.DB.RecentTrade(ctx, tradeRegion, candidates, time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02"))
	if err != nil {
		return nil, err
	}

	var rows []ArbitrageRow
	for i := range src {
		s := &src[i]
		d := dstBy[s.TypeID]
		if d == nil || s.SellMin == nil || s.SellVolume == 0 {
			continue
		}
		// Buy from the cheap end of the source book (p5 is a realistic fill).
		buy := *s.SellMin
		if s.SellP5 != nil {
			buy = *s.SellP5
		}
		if p.MaxPrice > 0 && buy > p.MaxPrice {
			continue
		}
		tr, hasTrade := trade[s.TypeID]
		var avg30, daily float64
		if hasTrade && tr.Volume > 0 {
			avg30 = tr.ISK / float64(tr.Volume)
			daily = float64(tr.Volume) / 30
		}
		var sell float64
		var depth int64
		if p.Mode == "list" {
			if d.SellP5 == nil {
				continue
			}
			sell, depth = *d.SellP5, d.SellVolume
			if d.SellMin != nil && *d.SellMin < sell {
				sell = *d.SellMin // must undercut the cheapest order
			}
			// Asking prices far above what actually trades won't fill.
			if avg30 > 0 && sell > avg30*1.2 {
				sell = avg30 * 1.2
			}
		} else {
			if d.BuyMax == nil || d.BuyP5 == nil {
				continue
			}
			sell, depth = *d.BuyP5, d.BuyVolume
		}
		profit := sell*feeMult - buy
		if profit <= 0 || profit < p.MinProfit {
			continue
		}
		margin := profit / buy * 100
		if margin < p.MinMarginPct || (p.MaxMarginPct > 0 && margin > p.MaxMarginPct) {
			continue
		}
		units := max(s.SellVolume/20, 1) // ~5% of the source book is realistically fillable
		if p.Mode == "list" {
			// You can't expect to sell more than what is already listed there,
			// or about a week of demand when history is known.
			units = min(units, max(depth, 1))
			if daily > 0 {
				units = min(units, max(int64(daily*7), 1))
			}
		} else if depth > 0 {
			units = min(units, max(depth/20, 1))
		}
		row := ArbitrageRow{TypeID: s.TypeID, BuyAt: buy, SellAt: sell, ProfitUnit: profit, MarginPct: margin,
			Units: units, Profit: profit * float64(units), SourceStock: s.SellVolume, TargetDepth: depth}
		if daily > 0 {
			row.DailyVolume, row.DestAvg30 = ptr(daily), ptr(avg30)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Profit > rows[j].Profit })
	if p.Limit > 0 && len(rows) > p.Limit {
		rows = rows[:p.Limit]
	}
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.TypeID
	}
	types, err := a.DB.GetTypes(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		t := types[rows[i].TypeID]
		rows[i].Name = t.Name
		if t.PackagedVolume != nil && *t.PackagedVolume > 0 {
			rows[i].Volume = t.PackagedVolume
			rows[i].ISKPerM3 = ptr(rows[i].ProfitUnit / *t.PackagedVolume)
		}
	}
	return rows, nil
}

// ---------------------------------------------------------------------------
// Eden Index: a regional price index. For a basket of items (the tracked
// types), each region's index is the geometric mean of its price relative to
// The Forge, x100. 100 = Jita parity; 115 = 15% more expensive on average.

type IndexPoint struct {
	Month string   `json:"month"`
	Index *float64 `json:"index"`
	Items int      `json:"items"`
}

type RegionIndex struct {
	RegionID     int          `json:"region_id"`
	RegionName   string       `json:"region_name"`
	SpaceClass   string       `json:"space_class"`
	Current      *float64     `json:"current"`       // from live order books
	CurrentItems int          `json:"current_items"` // basket items priced
	Series       []IndexPoint `json:"series"`        // monthly, from trade history
}

type EdenIndex struct {
	BasketSize int           `json:"basket_size"`
	Months     []string      `json:"months"`
	Regions    []RegionIndex `json:"regions"`
	Inflation  []IndexPoint  `json:"reference_inflation"` // Forge basket vs first month, x100
}

func (a *Analysis) EdenIndex(ctx context.Context, basket []int, months int) (*EdenIndex, error) {
	regions, err := a.Regions(ctx)
	if err != nil {
		return nil, err
	}
	out := &EdenIndex{BasketSize: len(basket)}
	if len(basket) == 0 {
		return out, nil
	}
	now := time.Now().UTC()
	var monthList []string
	for i := months - 1; i >= 0; i-- {
		monthList = append(monthList, MonthOf(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -i, 0)))
	}
	out.Months = monthList
	monthly, err := a.DB.Monthly(ctx, basket, nil, monthList)
	if err != nil {
		return nil, err
	}
	// avg[month][region][type]
	avg := map[string]map[int]map[int]float64{}
	for _, m := range monthly {
		if m.AvgPrice <= 0 {
			continue
		}
		if avg[m.Month] == nil {
			avg[m.Month] = map[int]map[int]float64{}
		}
		if avg[m.Month][m.RegionID] == nil {
			avg[m.Month][m.RegionID] = map[int]float64{}
		}
		avg[m.Month][m.RegionID][m.TypeID] = m.AvgPrice
	}
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, basket, nil)
	if err != nil {
		return nil, err
	}
	cur := map[int]map[int]float64{}
	for i := range snaps {
		s := &snaps[i]
		if p := refPrice(s); p != nil && *p > 0 {
			if cur[s.RegionID] == nil {
				cur[s.RegionID] = map[int]float64{}
			}
			cur[s.RegionID][s.TypeID] = *p
		}
	}
	for id, r := range regions {
		if r.ActiveOrders == 0 && cur[id] == nil {
			continue
		}
		ri := RegionIndex{RegionID: id, RegionName: r.Name, SpaceClass: r.SpaceClass}
		ri.Current, ri.CurrentItems = geoMeanRatio(cur[id], cur[ReferenceRegion])
		for _, m := range monthList {
			idx, n := geoMeanRatio(avg[m][id], avg[m][ReferenceRegion])
			ri.Series = append(ri.Series, IndexPoint{Month: m, Index: idx, Items: n})
		}
		if ri.Current == nil && ri.CurrentItems == 0 {
			hasSeries := false
			for _, p := range ri.Series {
				if p.Index != nil {
					hasSeries = true
				}
			}
			if !hasSeries {
				continue
			}
		}
		out.Regions = append(out.Regions, ri)
	}
	sort.Slice(out.Regions, func(i, j int) bool {
		return valueOr(out.Regions[i].Current, 1e9) < valueOr(out.Regions[j].Current, 1e9)
	})
	// Reference inflation: Forge basket priced against the first month that has data.
	var base map[int]float64
	for _, m := range monthList {
		f := avg[m][ReferenceRegion]
		if base == nil && len(f) > 0 {
			base = f
		}
		idx, n := geoMeanRatio(f, base)
		out.Inflation = append(out.Inflation, IndexPoint{Month: m, Index: idx, Items: n})
	}
	return out, nil
}

// Volatility returns the standard deviation of daily log returns, in percent.
func Volatility(prices []float64) *float64 {
	if len(prices) < 10 {
		return nil
	}
	rets := make([]float64, 0, len(prices)-1)
	for i := 1; i < len(prices); i++ {
		if prices[i-1] > 0 && prices[i] > 0 {
			rets = append(rets, math.Log(prices[i]/prices[i-1]))
		}
	}
	if len(rets) < 5 {
		return nil
	}
	var mean float64
	for _, r := range rets {
		mean += r
	}
	mean /= float64(len(rets))
	var ss float64
	for _, r := range rets {
		ss += (r - mean) * (r - mean)
	}
	return ptr(math.Sqrt(ss/float64(len(rets)-1)) * 100)
}

// Trend compares the average of the last 7 points with the first 7, in percent.
func Trend(prices []float64) *float64 {
	if len(prices) < 14 {
		return nil
	}
	avg := func(v []float64) float64 {
		var s float64
		for _, x := range v {
			s += x
		}
		return s / float64(len(v))
	}
	return pct(avg(prices[len(prices)-7:]), avg(prices[:7]))
}

// ---------------------------------------------------------------------------
// Category trend: how a market group's prices move month by month in a region,
// and how they compare with Jita, using trade history where available and the
// monthly order-book rollup otherwise.

type TrendPoint struct {
	Month       string   `json:"month"`
	RegionLevel *float64 `json:"region_level"` // price level vs first month, x100
	RefLevel    *float64 `json:"ref_level"`    // same for The Forge
	VsRef       *float64 `json:"vs_ref"`       // region price vs Jita, x100
	Items       int      `json:"items"`
}

type GroupTrend struct {
	GroupID  int          `json:"group_id"`
	RegionID int          `json:"region_id"`
	Types    int          `json:"types"`
	Points   []TrendPoint `json:"points"`
}

// geoMeanRatio returns exp(mean(log(a/b))) x 100 over keys present in both,
// ignoring absurd ratios from thin markets.
func geoMeanRatio(a, b map[int]float64) (*float64, int) {
	var sum float64
	n := 0
	for k, x := range a {
		y, ok := b[k]
		if !ok || x <= 0 || y <= 0 {
			continue
		}
		r := x / y
		if r < 0.2 || r > 5 {
			continue
		}
		sum += math.Log(r)
		n++
	}
	if n == 0 {
		return nil, 0
	}
	return ptr(math.Exp(sum/float64(n)) * 100), n
}

func (a *Analysis) GroupTrend(ctx context.Context, groupID, regionID, months int) (*GroupTrend, error) {
	desc, err := a.Descendants(ctx, groupID)
	if err != nil {
		return nil, err
	}
	types, err := a.DB.TypesInGroups(ctx, desc)
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(types))
	for _, t := range types {
		ids = append(ids, t.TypeID)
	}
	if len(ids) > 3000 {
		ids = ids[:3000]
	}
	now := time.Now().UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var monthList []string
	for i := months - 1; i >= 0; i-- {
		monthList = append(monthList, MonthOf(first.AddDate(0, -i, 0)))
	}
	regions := []int{regionID}
	if regionID != ReferenceRegion {
		regions = append(regions, ReferenceRegion)
	}
	// price[month][region][type]; trade history wins over order-book averages.
	price := map[string]map[int]map[int]float64{}
	set := func(m string, r, t int, v float64) {
		if price[m] == nil {
			price[m] = map[int]map[int]float64{}
		}
		if price[m][r] == nil {
			price[m][r] = map[int]float64{}
		}
		price[m][r][t] = v
	}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		snaps, err := a.DB.SnapshotMonthly(ctx, chunk, regions, monthList)
		if err != nil {
			return nil, err
		}
		for _, s := range snaps {
			if s.SellP5 != nil && s.Days >= 3 {
				set(s.Month, s.RegionID, s.TypeID, *s.SellP5)
			}
		}
		trades, err := a.DB.Monthly(ctx, chunk, regions, monthList)
		if err != nil {
			return nil, err
		}
		for _, m := range trades {
			if m.AvgPrice > 0 && m.DaysTraded >= 3 {
				set(m.Month, m.RegionID, m.TypeID, m.AvgPrice)
			}
		}
	}
	out := &GroupTrend{GroupID: groupID, RegionID: regionID, Types: len(ids)}
	var baseRegion, baseRef map[int]float64
	for _, m := range monthList {
		local, ref := price[m][regionID], price[m][ReferenceRegion]
		if baseRegion == nil && len(local) > 0 {
			baseRegion = local
		}
		if baseRef == nil && len(ref) > 0 {
			baseRef = ref
		}
		p := TrendPoint{Month: m}
		p.RegionLevel, _ = geoMeanRatio(local, baseRegion)
		p.RefLevel, _ = geoMeanRatio(ref, baseRef)
		p.VsRef, p.Items = geoMeanRatio(local, ref)
		if regionID == ReferenceRegion {
			p.Items = len(local)
		}
		out.Points = append(out.Points, p)
	}
	return out, nil
}
